package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/locales"
	"golang.org/x/crypto/ssh"
)

// No shell commands are ever run by the test server.
func quickDeletePane(t *testing.T, fail bool) (*App, *conn, *atomic.Int32) {
	t.Helper()
	srv := startServer(t)
	srv.SFTPRoot = t.TempDir()
	var sent atomic.Int32
	srv.Exec = func(ch ssh.Channel, cmd string) int {
		sent.Add(1)
		io.Copy(io.Discard, ch)
		if fail {
			io.WriteString(ch, "BD")
			io.WriteString(ch.Stderr(), "permission denied")
			return 84
		}
		io.WriteString(ch, "BDE")
		return 0
	}
	s := session.New(session.Config{
		Addr: srv.Addr, User: srv.User, HostKey: ssh.FixedHostKey(srv.HostKey.PublicKey()),
		Credentials: func(context.Context) (session.Credentials, error) {
			return session.Credentials{Password: srv.Password}, nil
		},
	}, session.Options{NoShell: true}, 80, 24)
	s.Start()
	t.Cleanup(s.Close)
	for deadline := time.Now().Add(5 * time.Second); s.Client() == nil; {
		if time.Now().After(deadline) || s.Status().Err != nil {
			t.Fatalf("test SSH connection: %+v", s.Status())
		}
		time.Sleep(5 * time.Millisecond)
	}
	client, err := sftpsvc.New(s.Client())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	cn := &conn{id: 1, kind: layout.Files, host: assets.Host{Address: srv.Addr, User: srv.User}, fs: newFilesState(nil), s: s}
	cn.fs.remote.client, cn.fs.remote.connects, cn.fs.remote.home = client, s.Status().Connects, "/home/demo"
	return &App{conns: map[int]*conn{cn.id: cn}}, cn, &sent
}

// TestQuickDeleteOffered: the delete dialog offers the quick delete, off,
// only where the server can run it, and sends nothing until confirmed.
func TestQuickDeleteOffered(t *testing.T) {
	a, cn, sent := quickDeletePane(t, false)
	file := sftpsvc.Entry{Name: "-a '$(x) [1]"}
	dir := sftpsvc.Entry{Name: "folder", IsDir: true}
	both := []sftpsvc.Entry{file, dir}
	for _, tc := range []struct {
		name    string
		entries []sftpsvc.Entry
		want    bool
	}{
		{"file", []sftpsvc.Entry{file}, true},
		{"folder", []sftpsvc.Entry{dir}, true},
		{"mixed", both, true},
		{"local", both, false},
		{"sudo", both, false},
		{"docker", both, false},
		{"editor", both, false},
		{"windows", both, false},
		{"archiving", both, false},
		{"home", []sftpsvc.Entry{{Name: "demo", IsDir: true}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remote := tc.name != "local"
			cn.host.SFTPSudo = tc.name == "sudo"
			cn.dockerTarget, cn.ed, cn.fs.working = nil, nil, nil
			cn.fs.remote.home = "/home/demo"
			dir := "/home/demo/work"
			switch tc.name {
			case "docker":
				cn.dockerTarget = &dockerTarget{}
			case "editor":
				cn.ed = &edWin{}
			case "windows":
				cn.fs.remote.home, dir = "/C:/Users/demo", "/C:/Users/demo/work"
			case "archiving":
				cn.fs.working = &fileWork{}
			case "home":
				dir = "/home"
			}
			sd := cn.fs.side(remote)
			sd.show(dir, tc.entries)
			sd.chosen.Clear()
			for _, e := range tc.entries {
				sd.chosen.Add(e.Name)
			}
			a.askDelete(cn, remote, sd.picked())
			del := cn.fs.del
			if !cn.fs.delOpen || del == nil || del.remote != remote || !slices.Equal(del.paths, sd.paths(remote, sd.picked())) {
				t.Fatalf("delete did not ask about the selected paths: %+v", del)
			}
			if (del.quick != nil) != tc.want {
				t.Fatalf("quick delete offered = %t, want %t", del.quick != nil, tc.want)
			}
			if del.quick != nil && (del.quick.on || del.quick.detailed) {
				t.Fatal("quick delete chosen for the user")
			}
			if sent.Load() != 0 {
				t.Fatal("sent a command before confirmation")
			}
		})
	}
}

// TestQuickDeleteChoice: confirming deletes over SFTP unless the user
// chose the quick delete, which alone runs a command.
func TestQuickDeleteChoice(t *testing.T) {
	for _, on := range []bool{false, true} {
		root := t.TempDir()
		t.Chdir(root)
		dir := filepath.ToSlash(strings.TrimPrefix(root, filepath.VolumeName(root)))
		write(t, filepath.Join(root, "file"), "")
		a, cn, sent := quickDeletePane(t, false)
		pump := newDispatchPump()
		a.p.Post = pump.post
		r := &cn.fs.remote
		r.show(dir, []sftpsvc.Entry{{Name: "file"}})
		r.only(0)
		a.askDelete(cn, true, r.picked())
		cn.fs.del.quick.on = on
		a.deleteConfirmed(cn, cn.fs.del, locales.In("en"))
		if (cn.fs.working != nil) != on {
			t.Fatalf("quick %t: working %+v", on, cn.fs.working)
		}
		pump.next(t)
		// The test server's command deletes nothing.
		if _, err := os.Stat(filepath.Join(root, "file")); (err == nil) != on || (sent.Load() == 1) != on {
			t.Fatalf("quick %t: %d commands, file %v", on, sent.Load(), err)
		}
	}
}

func TestQuickDeleteStaleConfirmation(t *testing.T) {
	m := locales.In("en")
	for _, tc := range []struct {
		name   string
		change func(*conn)
	}{
		{"selection", func(cn *conn) { cn.fs.remote.only(1) }},
		{"reconnect", func(cn *conn) { cn.fs.remote.connects++ }},
		{"host", func(cn *conn) { cn.host.User = "other" }},
		{"directory", func(cn *conn) { cn.fs.remote.dir = "/tmp" }},
		{"home", func(cn *conn) { cn.fs.remote.home = "/home/other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, cn, sent := quickDeletePane(t, false)
			r := &cn.fs.remote
			r.show("/home/demo/work", []sftpsvc.Entry{{Name: "a"}, {Name: "b"}})
			r.only(0)
			a.askDelete(cn, true, r.picked())
			if cn.fs.del.quick == nil {
				t.Fatal("quick delete not offered")
			}
			q := cn.fs.del.quick
			cn.fs.delOpen, cn.fs.del = false, nil
			tc.change(cn)
			a.startQuickDelete(cn, q, m)
			if r.err == "" || cn.fs.working != nil || sent.Load() != 0 {
				t.Fatalf("stale operation was not rejected: error %q, sent %d", r.err, sent.Load())
			}
		})
	}
}

func TestQuickDeleteRefresh(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail bool
	}{{"success", false}, {"partial failure", true}} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			// A slash-rooted SFTP path on Windows resolves on the current drive.
			t.Chdir(root)
			dir := filepath.ToSlash(strings.TrimPrefix(root, filepath.VolumeName(root)))
			write(t, filepath.Join(root, "remaining"), "")
			a, cn, sent := quickDeletePane(t, tc.fail)
			pump := newDispatchPump()
			a.p.Post = pump.post
			r := &cn.fs.remote
			r.show(dir, []sftpsvc.Entry{{Name: "gone"}, {Name: "remaining"}})
			r.chosen.Add("gone")
			if tc.fail {
				r.chosen.Add("remaining")
			}
			r.remember(dirListing{dir: dir + "/gone"})
			a.startQuickDelete(cn, a.quickDeleteFor(cn, r.picked()), locales.In("en"))
			for cn.fs.working != nil {
				pump.next(t)
			}
			if sent.Load() != 1 || r.listSeq == 0 {
				t.Fatalf("commands %d, refresh sequence %d", sent.Load(), r.listSeq)
			}
			if _, ok := r.cached(dir + "/gone"); ok {
				t.Fatal("stale descendant listing retained")
			}
			pump.next(t)
			if len(r.entries) != 1 || r.entries[0].Name != "remaining" || r.listErr {
				t.Fatalf("stale listing after refresh: %v, %q", r.entries, r.err)
			}
			if tc.fail && !strings.Contains(r.err, "permission denied") || !tc.fail && r.err != "" {
				t.Fatalf("unexpected operation error after refresh: %q", r.err)
			}
		})
	}
}
