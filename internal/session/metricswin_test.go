package session

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/Licoy/sshyard/internal/sshtest"
	"golang.org/x/crypto/ssh"
)

const winVersion = "SSH-2.0-OpenSSH_for_Windows_9.5"

func windowsServer(t *testing.T) *sshtest.Server {
	t.Helper()
	srv := server(t)
	srv.SetVersion(winVersion)
	return srv
}

// quiet sets metricsQuiet for one test.
func quiet(t *testing.T, d time.Duration) {
	t.Helper()
	old := metricsQuiet
	metricsQuiet = d
	t.Cleanup(func() { metricsQuiet = old })
}

// decodeEncodedCommand is the script a powershell -EncodedCommand runs.
func decodeEncodedCommand(t *testing.T, cmd string) string {
	t.Helper()
	const flag = " -EncodedCommand "
	i := strings.Index(cmd, flag)
	if !strings.HasPrefix(cmd, "powershell ") || i < 0 {
		t.Fatalf("not a PowerShell command: %q", cmd)
	}
	raw, err := base64.StdEncoding.DecodeString(cmd[i+len(flag):])
	if err != nil || len(raw)%2 != 0 {
		t.Fatalf("encoded command %q: %v", cmd, err)
	}
	u := make([]uint16, len(raw)/2)
	for j := range u {
		u[j] = uint16(raw[2*j]) | uint16(raw[2*j+1])<<8
	}
	return string(utf16.Decode(u))
}

func TestWindowsServer(t *testing.T) {
	if WindowsServer(nil) {
		t.Fatal("nil client is Windows")
	}
	if WindowsServer(dialClient(t, server(t))) {
		t.Fatal("test server taken for Windows")
	}
	if !WindowsServer(dialClient(t, windowsServer(t))) {
		t.Fatal("Windows OpenSSH not recognized")
	}
}

func TestWindowsMetricsCommandInterval(t *testing.T) {
	for in, want := range map[int]string{1: " 1", 5: " 5", 10: " 10", 7: " 2", 0: " 2"} {
		boot := decodeEncodedCommand(t, WindowsMetricsCommand(in))
		if !strings.Contains(boot, "[ScriptBlock]::Create(") || !strings.HasSuffix(boot, want) {
			t.Fatalf("interval %d: bootstrap %q", in, boot)
		}
	}
}

// TestCollectorWindowsRunsPowerShell: a Windows OpenSSH server gets the
// PowerShell script on stdin, never sh, and its frames are read as usual.
func TestCollectorWindowsRunsPowerShell(t *testing.T) {
	srv := windowsServer(t)
	var cmds atomic.Value
	var stdin atomic.Value
	srv.Exec = func(ch ssh.Channel, cmd string) int {
		cmds.Store(cmd)
		in, _ := io.ReadAll(ch)
		stdin.Store(string(in))
		ch.Write([]byte(twoFrames()))
		for {
			if _, err := io.WriteString(ch, ".\n"); err != nil {
				return 0
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	c := NewCollector()
	defer c.Stop()
	c.Start(dialClient(t, srv), 5, "/data")
	waitFor(t, "cpu", func() bool {
		r, reason := c.View()
		return reason == "" && r.CPUOK && r.CPU == 50
	})
	cmd, _ := cmds.Load().(string)
	if strings.Contains(cmd, "sh -s") || !strings.HasSuffix(decodeEncodedCommand(t, cmd), " 5") {
		t.Fatalf("command %q", cmd)
	}
	if in, _ := stdin.Load().(string); in != windowsMetricsScript {
		t.Fatalf("stdin was not the Windows script: %.80q", in)
	}
}

// TestCollectorTimeoutSticksAcrossClients: a command that prints nothing
// is given up, and a reconnect (a new client) does not run it again until
// Retry.
func TestCollectorTimeoutSticksAcrossClients(t *testing.T) {
	quiet(t, 200*time.Millisecond)
	srv := server(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	var starts atomic.Int32
	srv.Exec = func(ch ssh.Channel, cmd string) int {
		starts.Add(1)
		io.Copy(io.Discard, ch)
		<-release
		return 0
	}
	c := NewCollector()
	defer c.Stop()
	c.Start(dialClient(t, srv), 2, "")
	waitFor(t, "timeout", func() bool {
		_, reason := c.View()
		return reason == ReasonTimeout
	})

	second := dialClient(t, srv)
	c.Start(second, 2, "")
	time.Sleep(400 * time.Millisecond)
	if n := starts.Load(); n != 1 {
		t.Fatalf("a new client ran a timed-out command again: starts %d", n)
	}
	if _, reason := c.View(); reason != ReasonTimeout {
		t.Fatalf("reason %q after a new client", reason)
	}

	c.Retry()
	c.Start(second, 2, "")
	waitFor(t, "retry", func() bool { return starts.Load() == 2 })
}

// TestCollectorHeartbeatsKeepCommand: heartbeats between frames keep a
// command alive past metricsQuiet.
func TestCollectorHeartbeatsKeepCommand(t *testing.T) {
	quiet(t, 150*time.Millisecond)
	srv := server(t)
	var starts atomic.Int32
	srv.Exec = func(ch ssh.Channel, cmd string) int {
		starts.Add(1)
		ch.Write([]byte(twoFrames()))
		for {
			if _, err := io.WriteString(ch, ".\n"); err != nil {
				return 0
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	c := NewCollector()
	defer c.Stop()
	c.Start(dialClient(t, srv), 2, "")
	waitFor(t, "cpu", func() bool {
		r, _ := c.View()
		return r.CPUOK
	})
	time.Sleep(600 * time.Millisecond)
	if _, reason := c.View(); reason != "" || starts.Load() != 1 {
		t.Fatalf("reason %q starts %d", reason, starts.Load())
	}
}

// TestWindowsServerSkipsShProbes: on a Windows OpenSSH server the POSIX
// probes open no exec channel and report themselves unavailable.
func TestWindowsServerSkipsShProbes(t *testing.T) {
	srv := windowsServer(t)
	var execs atomic.Int32
	srv.Exec = func(ch ssh.Channel, cmd string) int {
		execs.Add(1)
		io.Copy(io.Discard, ch)
		return 0
	}
	ctx := context.Background()
	client := dialClient(t, srv)
	if h, err := ReadHistory(ctx, client); err != nil || len(h.Entries) != 0 {
		t.Fatalf("ReadHistory = (%+v, %v)", h, err)
	}
	if _, err := ShellCwd(ctx, client, ""); !errors.Is(err, ErrNoCwd) {
		t.Fatalf("ShellCwd err %v", err)
	}
	if _, err := ReadProcs(ctx, client); !errors.Is(err, ErrNoProcs) {
		t.Fatalf("ReadProcs err %v", err)
	}
	if _, err := DockerList(ctx, client); !errors.Is(err, ErrNoDocker) {
		t.Fatalf("DockerList err %v", err)
	}
	if _, err := TmuxList(ctx, client, ""); !errors.Is(err, ErrNoTmux) {
		t.Fatalf("TmuxList err %v", err)
	}

	s := New(Config{Addr: srv.Addr, User: "demo", Credentials: password("secret"), HostKey: trusted(t, srv).Callback()}, Options{}, 80, 24)
	defer s.Close()
	s.Start()
	waitState(t, s, Connected)
	if _, err := s.ProbeShellIdle(ctx); !errors.Is(err, ErrNoShellIdle) {
		t.Fatalf("ProbeShellIdle err %v", err)
	}
	if _, err := s.ProbeCwd(ctx); !errors.Is(err, ErrNoCwd) {
		t.Fatalf("ProbeCwd err %v", err)
	}
	if n := execs.Load(); n != 0 {
		t.Fatalf("%d exec channels opened on a Windows server", n)
	}
}
