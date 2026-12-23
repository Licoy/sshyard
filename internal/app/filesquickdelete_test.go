package app

import (
	"context"
	"io"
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

func TestQuickDeleteActions(t *testing.T) {
	a, cn, sent := quickDeletePane(t, false)
	file := sftpsvc.Entry{Name: "-a '$(x) [1]"}
	dir := sftpsvc.Entry{Name: "folder", IsDir: true}
	for _, tc := range []struct {
		name      string
		entries   []sftpsvc.Entry
		wantQuick bool
	}{
		{"file", []sftpsvc.Entry{file}, true},
		{"folder", []sftpsvc.Entry{dir}, true},
		{"mixed", []sftpsvc.Entry{file, dir}, true},
		{"local", []sftpsvc.Entry{file, dir}, false},
		{"sudo", []sftpsvc.Entry{file, dir}, false},
		{"docker", []sftpsvc.Entry{file, dir}, false},
		{"editor", []sftpsvc.Entry{file, dir}, false},
		{"windows", []sftpsvc.Entry{file, dir}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remote := tc.name != "local"
			cn.host.SFTPSudo = tc.name == "sudo"
			cn.dockerTarget, cn.ed = nil, nil
			if tc.name == "docker" {
				cn.dockerTarget = &dockerTarget{}
			}
			if tc.name == "editor" {
				cn.ed = &edWin{}
			}
			sd := cn.fs.side(remote)
			cn.fs.remote.home = "/home/demo"
			dir := "/home/demo/work"
			if tc.name == "windows" {
				cn.fs.remote.home, dir = "/C:/Users/demo", "/C:/Users/demo/work"
			}
			sd.show(dir, tc.entries)
			sd.chosen.Clear()
			for _, e := range tc.entries {
				sd.chosen.Add(e.Name)
			}
			var normal, quick func()
			for _, action := range a.fileEntries(cn, remote, locales.In("en")) {
				if action.Disabled || !action.Danger {
					continue
				}
				switch {
				case action.Key == deleteKey && action.Mods == deleteMods:
					normal = action.Do
				case action.Key == 0:
					quick = action.Do
				}
			}
			if normal == nil {
				t.Fatal("ordinary delete shortcut is unavailable")
			}
			normal()
			fs := cn.fs
			if !fs.delOpen || fs.del == nil || fs.del.quick != nil || fs.del.remote != remote || !slices.Equal(fs.del.paths, sd.paths(remote, sd.picked())) {
				t.Fatalf("ordinary delete did not ask about the selected paths: %+v", fs.del)
			}
			fs.delOpen, fs.del = false, nil
			if (quick != nil) != tc.wantQuick {
				t.Fatalf("separate quick delete available = %t, want %t", quick != nil, tc.wantQuick)
			}
			if quick != nil {
				quick()
				if !fs.delOpen || fs.del == nil || fs.del.quick == nil || fs.del.quick.detailed || !slices.Equal(fs.del.paths, sd.paths(true, sd.picked())) {
					t.Fatalf("expected quick delete confirmation without counting: %+v", fs.del)
				}
				if sent.Load() != 0 || fs.working != nil {
					t.Fatal("sent a command before confirmation")
				}
				fs.delOpen, fs.del = false, nil
			}
		})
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
			a.askQuickDelete(cn, newQuickDeleteAsk(cn, r.picked()), m)
			if !cn.fs.delOpen || cn.fs.del == nil || cn.fs.del.quick == nil {
				t.Fatal("confirmation missing")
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
			a.startQuickDelete(cn, newQuickDeleteAsk(cn, r.picked()), locales.In("en"))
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
