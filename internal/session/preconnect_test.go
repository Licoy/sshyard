package session

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
)

// TestPreConnectArgs: each shell runs the command its own way, Unix
// shells as a login shell so that the user's PATH is there.
func TestPreConnectArgs(t *testing.T) {
	cases := []struct {
		sh   Shell
		path string
		args []string
		line string
	}{
		{Shell{ID: "/bin/zsh", Path: "/bin/zsh", Args: []string{"-l"}}, "/bin/zsh", []string{"-l", "-c", "vpn up"}, ""},
		{Shell{}, "/bin/sh", []string{"-l", "-c", "vpn up"}, ""},
		{Shell{ID: "pwsh", Path: `C:\pwsh.exe`}, `C:\pwsh.exe`, []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "vpn up"}, ""},
		{Shell{ID: "powershell", Path: `C:\ps.exe`}, `C:\ps.exe`, []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "vpn up"}, ""},
		{Shell{ID: "cmd", Path: `C:\cmd.exe`}, `C:\cmd.exe`, nil, `"C:\cmd.exe" /D /S /C "vpn up"`},
		{Shell{ID: "gitbash", Path: `C:\bash.exe`, Args: []string{"--login", "-i"}}, `C:\bash.exe`, []string{"--login", "-c", "vpn up"}, ""},
		{Shell{ID: "wsl:Ubuntu", Path: `C:\wsl.exe`}, `C:\wsl.exe`, []string{"-d", "Ubuntu", "--exec", "sh", "-lc", "vpn up"}, ""},
	}
	for _, c := range cases {
		path, args, line := preConnectArgs(c.sh, "vpn up")
		if path != c.path || strings.Join(args, "|") != strings.Join(c.args, "|") || line != c.line {
			t.Errorf("%q: %q %q %q", c.sh.ID, path, args, line)
		}
	}
}

// TestPreConnectEnvWSL: the host's names reach a WSL distribution.
func TestPreConnectEnvWSL(t *testing.T) {
	t.Setenv("WSLENV", "FOO")
	env := preConnectEnv(Shell{ID: "wsl:Ubuntu", Env: []string{"WSLENV=FOO:COLORTERM"}}, []string{"SSHYARD_HOST=h", "SSHYARD_PORT=22"})
	var got []string
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "WSLENV=") {
			got = append(got, kv)
		}
	}
	if len(got) != 1 || got[0] != "WSLENV=FOO:COLORTERM:SSHYARD_HOST:SSHYARD_PORT" {
		t.Fatalf("%q", got)
	}
}

// TestPreConnectTail: only the end of a long output is kept, from a whole
// line.
func TestPreConnectTail(t *testing.T) {
	var out tail
	out.Write([]byte(strings.Repeat("x", preConnectOutput) + "\nlast line\n"))
	if s := out.String(); s != "last line" {
		t.Fatalf("%q", s)
	}
	var short tail
	short.Write([]byte("a\nb\n"))
	if s := short.String(); s != "a\nb" {
		t.Fatalf("%q", s)
	}
}

// TestDialPreConnectFails: a pre-connect command that fails fails the
// dial before anything is dialed, as an error reconnecting may mend.
func TestDialPreConnectFails(t *testing.T) {
	var dialed atomic.Bool
	failed := &PreConnectError{Code: 2, Output: "no vpn"}
	cfg := Config{
		Addr: "127.0.0.1:1", HostKey: (&KnownHosts{}).Callback(),
		Dial: func(context.Context, string, string) (net.Conn, error) {
			dialed.Store(true)
			return nil, errors.New("dialed")
		},
		PreConnect: func(context.Context) error { return failed },
		Jumps:      []Hop{{Name: "jump", Addr: "127.0.0.1:2"}},
	}
	_, err := Dial(context.Background(), cfg)
	if !errors.Is(err, failed) || dialed.Load() {
		t.Fatalf("err %v, dialed %v", err, dialed.Load())
	}
	if Classify(err) != KindPreConnect || !Classify(err).Retryable() {
		t.Fatalf("kind %v", Classify(err))
	}
	if Classify(ErrPreConnectRead) != KindPreConnect {
		t.Fatal("read error not a pre-connect error")
	}
}

// TestPoolPreConnectOnce: the panes sharing a host's connection run its
// pre-connect command once, and a new connection, after the old one
// broke, runs it again.
func TestPoolPreConnectOnce(t *testing.T) {
	srv := server(t)
	kh := trusted(t, srv)
	p := NewPool()
	var asked, ran atomic.Int32
	running := make(chan struct{})
	cfg := pooled(t, p, srv.Addr, kh, &asked)
	cfg.PreConnect = func(context.Context) error {
		if ran.Add(1) == 1 {
			<-running
		}
		return nil
	}
	a := New(cfg, Options{}, 80, 24)
	a.Start()
	defer a.Close()
	waitFor(t, "the pre-connect status", func() bool { return a.Status().PreConnect })
	b := New(cfg, Options{NoShell: true}, 80, 24)
	b.Start()
	defer b.Close()
	close(running)
	waitState(t, a, Connected)
	waitState(t, b, Connected)
	if ran.Load() != 1 || a.Status().PreConnect {
		t.Fatalf("ran %d times, status %v", ran.Load(), a.Status().PreConnect)
	}
	p.Broken(a.Client())
	c := New(cfg, Options{NoShell: true}, 80, 24)
	c.Start()
	defer c.Close()
	waitState(t, c, Connected)
	if ran.Load() < 2 {
		t.Fatalf("ran %d times after the connection broke", ran.Load())
	}
}
