package sftpsvc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/sshtest"
	"golang.org/x/crypto/ssh"
)

func TestQuickDeleteProtection(t *testing.T) {
	const home = "/home/demo"
	for _, tc := range []struct {
		dir, name string
		folder    bool
	}{
		{"/", "etc", true}, {"/home", "demo", true}, {"", "a", false}, {"relative", "a", false},
		{"/var/../tmp", "a", false}, {"/C:/tmp", "b", false}, {"/tmp", "", false}, {"/tmp", "..", true},
		{"/tmp", ".", true}, {"/tmp", "../home", true}, {"/tmp", "a/b", false}, {"/tmp", "a\x00b", false},
	} {
		if err := CheckQuickDelete(tc.dir, home, []Entry{{Name: "safe"}, {Name: tc.name, IsDir: tc.folder}}); err == nil {
			t.Errorf("accepted unsafe mixed selection %+v", tc)
		}
	}
	if err := CheckQuickDelete("/", home, []Entry{{Name: "file"}, {Name: "link", IsDir: true, Mode: fs.ModeSymlink}}); err != nil {
		t.Fatal(err)
	}
	if err := CheckQuickDelete("/tmp", home, nil); err == nil {
		t.Fatal("accepted empty selection")
	}
}

func TestQuickDeleteBatches(t *testing.T) {
	es := make([]Entry, 1200)
	for i := range es {
		es[i].Name = fmt.Sprintf("%06d-%s", i, strings.Repeat("a", 120))
	}
	script := quickDeleteScript("/tmp", "/home/user", es, false)
	if strings.Contains(script, "find ") || strings.Count(script, "\nrm ") < 2 {
		t.Fatal("expected direct batched removal without counting")
	}
	script = quickDeleteScript("/tmp", "/home/user", es, true)
	if strings.LastIndex(script, " -printf . ") > strings.Index(script, " -delete ") || strings.Count(script, " -delete ") < 2 {
		t.Fatal("all batches must be counted before removal")
	}
	for _, line := range strings.Split(script, "\n") {
		if len(line) > 33<<10 {
			t.Fatal("oversized command")
		}
	}
}

func TestQuickDeleteCounter(t *testing.T) {
	reports := 0
	p := deleteCounter{report: func(d, n int64) {
		reports++
		if n != 4 || d > 4 {
			t.Errorf("unexpected progress %d/%d", d, n)
		}
	}}
	for _, chunk := range []string{"B..", "..D.", ".", "."} {
		p.Write([]byte(chunk))
	}
	if reports != 1 || p.done != 3 || p.total != 4 {
		t.Fatalf("fast updates %+v, callbacks %d", p, reports)
	}
	p.next = time.Time{}
	p.Write([]byte("."))
	p.Write([]byte("E"))
	if reports != 2 || p.done != 4 || p.phase != 'E' || p.invalid {
		t.Fatal("bad progress stream")
	}
	p.Write([]byte("extra"))
	if !p.invalid {
		t.Fatal("unexpected data accepted")
	}
}

func deleteTestClient(t *testing.T, root string, run func(ssh.Channel, string) int) *Client {
	t.Helper()
	srv, err := sshtest.Start("127.0.0.1:0", "demo", "secret")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	srv.SFTPRoot = root
	srv.Exec = run
	conn, err := session.Dial(t.Context(), session.Config{Addr: srv.Addr, User: srv.User, HostKey: ssh.FixedHostKey(srv.HostKey.PublicKey()), Credentials: func(context.Context) (session.Credentials, error) {
		return session.Credentials{Password: srv.Password}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	c, err := New(conn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestQuickDeleteStatus(t *testing.T) {
	for _, tc := range []struct {
		name, out string
		status    int
		want      error
	}{
		{"missing receipt", "B.D.", 0, ErrQuickDeleteUnknown}, {"missing find", "", 82, ErrQuickDeleteUnavailable},
		{"changed", "B..D.E", 0, ErrQuickDeleteChanged}, {"permission", "B.D.E", 84, fs.ErrPermission},
		{"success", "B..D..E", 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := deleteTestClient(t, t.TempDir(), func(ch ssh.Channel, cmd string) int {
				if cmd != "sh -s" {
					t.Errorf("unexpected command %s", cmd)
					return 1
				}
				io.Copy(io.Discard, ch)
				io.WriteString(ch, tc.out)
				if tc.status == 84 {
					io.WriteString(ch.Stderr(), "permission denied")
				}
				return tc.status
			})
			err := c.QuickDelete(t.Context(), "/tmp", "/home/demo", []Entry{{Name: "dir", IsDir: true}}, func(done, total int64) {})
			if tc.status == 84 {
				if err == nil || !strings.Contains(err.Error(), "permission denied") {
					t.Fatalf("lost error: %v", err)
				}
			} else if !errors.Is(err, tc.want) {
				t.Errorf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// 用独立临时目录模拟远端工作目录，不读取或修改开发机的登录目录。
func deleteShell(t *testing.T) (*Client, string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sh := "/bin/sh"
	if runtime.GOOS == "windows" {
		sh = filepath.Join(os.Getenv("ProgramFiles"), "Git", "usr", "bin", "sh.exe")
		if _, err := os.Stat(sh); err != nil {
			t.Skip("no POSIX shell")
		}
	}
	pwd := exec.Command(sh, "-c", "pwd -P")
	pwd.Dir = root
	output, err := pwd.Output()
	if err != nil {
		t.Fatal(err)
	}
	home := strings.TrimSpace(string(output))
	if home == "" || home == "/" || !strings.HasSuffix(home, "/"+filepath.Base(root)) {
		t.Fatalf("unexpected sandbox %q", home)
	}
	c := deleteTestClient(t, root, func(ch ssh.Channel, cmd string) int {
		if cmd != "sh -s" {
			return 1
		}
		script, err := io.ReadAll(ch)
		if err != nil {
			return 1
		}
		run := exec.Command(sh, "-s")
		run.Dir = root
		run.Env = append(os.Environ(), "HOME="+home, "PATH="+filepath.Dir(sh)+string(os.PathListSeparator)+os.Getenv("PATH"))
		run.Stdin, run.Stdout, run.Stderr = strings.NewReader(string(script)), ch, ch.Stderr()
		if err := run.Run(); err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				return ee.ExitCode()
			}
			return 1
		}
		return 0
	})
	return c, root, home
}

func TestQuickDeleteShell(t *testing.T) {
	c, root, home := deleteShell(t)
	if err := os.Mkdir(filepath.Join(root, "keep"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, detail := range []bool{false, true} {
		t.Run(fmt.Sprint(detail), func(t *testing.T) {
			if err := os.MkdirAll(filepath.Join(root, "dir", "sub"), 0700); err != nil {
				t.Fatal(err)
			}
			name := "-中文 '$(touch injected) [1]"
			if runtime.GOOS != "windows" {
				name += "\n*"
			}
			for _, n := range []string{name, "keep/sentinel", "dir/sub/.hidden"} {
				if err := os.WriteFile(filepath.Join(root, n), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			es := []Entry{{Name: name}, {Name: "dir", IsDir: true}, {Name: "link", Mode: fs.ModeSymlink, IsDir: true}}
			expected := int64(5)
			if runtime.GOOS == "windows" {
				// Git 的 POSIX 环境可以在无 Windows 符号链接权限时创建自己的链接。
				bin := filepath.Join(os.Getenv("ProgramFiles"), "Git", "usr", "bin")
				link := exec.Command(filepath.Join(bin, "sh.exe"), "-c", "ln -s keep link && test -L link")
				link.Dir = root
				link.Env = append(os.Environ(), "MSYS=winsymlinks:sys", "PATH="+bin+";"+os.Getenv("PATH"))
				if err := link.Run(); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink("keep", filepath.Join(root, "link")); err != nil {
				t.Fatal(err)
			}
			var report func(int64, int64)
			var done, total int64
			if detail {
				report = func(d, n int64) { done, total = d, n }
			}
			if err := c.QuickDelete(t.Context(), home, home, es, report); err != nil {
				if detail && errors.Is(err, ErrQuickDeleteUnavailable) {
					t.Skip("no GNU find")
				}
				t.Fatal(err)
			}
			if detail && (done != expected || total != expected) {
				t.Fatalf("got %d/%d want %d", done, total, expected)
			}
			after, err := os.ReadDir(root)
			if err != nil || len(after) != 1 || after[0].Name() != "keep" {
				t.Fatalf("remaining %v: %v", after, err)
			}
			if _, err := os.Stat(filepath.Join(root, "keep", "sentinel")); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, wrongHome := range []string{home, home + "/different"} {
		err := c.QuickDelete(t.Context(), home, wrongHome, []Entry{{Name: "keep", IsDir: true}, {Name: "missing"}}, nil)
		if !errors.Is(err, ErrQuickDeleteChanged) {
			t.Fatalf("preflight %v", err)
		}
		if _, err := os.Stat(filepath.Join(root, "keep")); err != nil {
			t.Fatal(err)
		}
	}
}
