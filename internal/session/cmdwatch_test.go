package session

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// TestUserEnters checks that user-initiated submissions containing \r or \n
// via Send, Write, and CaptureInput increment UserEnters, while non-enter
// input, replyInput, sendInternal, and ErrInputBusy writes do not, and that
// Enters keeps its existing \r-only behavior.
func TestUserEnters(t *testing.T) {
	var out strings.Builder
	s := &Session{status: Status{State: Connected}}
	s.stdin = &serializedInput{WriteCloser: nopWriteCloser{&out}, enters: &s.enters, userEnters: &s.userEnters}

	if err := s.Send([]byte("ls")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "ls written", func() bool { s.stdin.mu.Lock(); defer s.stdin.mu.Unlock(); return out.Len() == 2 })
	if got := s.UserEnters(); got != 0 {
		t.Fatalf("UserEnters after non-enter Send = %d, want 0", got)
	}
	if got := s.Enters(); got != 0 {
		t.Fatalf("Enters after non-enter Send = %d, want 0", got)
	}

	// Send with \r increments both UserEnters and Enters.
	if err := s.Send([]byte("\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "cr written", func() bool { s.stdin.mu.Lock(); defer s.stdin.mu.Unlock(); return out.Len() == 3 })
	if got := s.UserEnters(); got != 1 {
		t.Fatalf("UserEnters after Send \\r = %d, want 1", got)
	}
	if got := s.Enters(); got != 1 {
		t.Fatalf("Enters after Send \\r = %d, want 1", got)
	}

	// Send with \n increments UserEnters but preserves Enters (\r only).
	if err := s.Send([]byte("pwd\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "lf written", func() bool { s.stdin.mu.Lock(); defer s.stdin.mu.Unlock(); return out.Len() == 7 })
	if got := s.UserEnters(); got != 2 {
		t.Fatalf("UserEnters after Send \\n = %d, want 2", got)
	}
	if got := s.Enters(); got != 1 {
		t.Fatalf("Enters after Send \\n = %d, want 1", got)
	}

	// Write with \r and \n increments UserEnters.
	if _, err := s.Write([]byte("echo 1\r")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write([]byte("echo 2\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write([]byte("plain")); err != nil {
		t.Fatal(err)
	}
	if got := s.UserEnters(); got != 4 {
		t.Fatalf("UserEnters after Write = %d, want 4", got)
	}
	if got := s.Enters(); got != 2 {
		t.Fatalf("Enters after Write = %d, want 2", got)
	}

	// CaptureInput writes increment UserEnters on \r or \n only.
	w, err := s.CaptureInput()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("cmd1\r")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("cmd2\n")); err != nil {
		t.Fatal(err)
	}
	if got := s.UserEnters(); got != 6 {
		t.Fatalf("UserEnters after CaptureInput = %d, want 6", got)
	}
	if got := s.Enters(); got != 3 {
		t.Fatalf("Enters after CaptureInput = %d, want 3", got)
	}

	// replyInput does not increment UserEnters or Enters.
	beforeLen := out.Len()
	s.replyInput([]byte("\x1b[0n\r\n"))
	waitFor(t, "reply written", func() bool { s.stdin.mu.Lock(); defer s.stdin.mu.Unlock(); return out.Len() == beforeLen+6 })
	if got := s.UserEnters(); got != 6 {
		t.Fatalf("UserEnters after replyInput = %d, want 6", got)
	}
	if got := s.Enters(); got != 3 {
		t.Fatalf("Enters after replyInput = %d, want 3", got)
	}

	// sendInternal does not increment UserEnters (while \r still increments Enters).
	beforeLen = out.Len()
	if err := s.stdin.sendInternal([]byte(" cd /srv\r")); err != nil {
		t.Fatal(err)
	}
	if err := s.stdin.sendInternal([]byte("auto\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "internal written", func() bool { s.stdin.mu.Lock(); defer s.stdin.mu.Unlock(); return out.Len() == beforeLen+14 })
	if got := s.UserEnters(); got != 6 {
		t.Fatalf("UserEnters after sendInternal = %d, want 6", got)
	}
	if got := s.Enters(); got != 4 {
		t.Fatalf("Enters after sendInternal = %d, want 4", got)
	}

	// Refused busy writes must not increment UserEnters.
	gate := &gatedInput{entered: make(chan struct{}), release: make(chan struct{})}
	s.stdin = &serializedInput{WriteCloser: gate, enters: &s.enters, userEnters: &s.userEnters}
	done := make(chan error, 1)
	go func() { _, err := s.Write([]byte("paste")); done <- err }()
	<-gate.entered
	if err := s.Send([]byte("ignored\r")); !errors.Is(err, ErrInputBusy) {
		close(gate.release)
		t.Fatalf("busy Send err = %v, want ErrInputBusy", err)
	}
	if _, err := s.Write([]byte("ignored\n")); !errors.Is(err, ErrInputBusy) {
		close(gate.release)
		t.Fatalf("busy Write err = %v, want ErrInputBusy", err)
	}
	close(gate.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := s.UserEnters(); got != 6 {
		t.Fatalf("UserEnters after busy rejections = %d, want 6", got)
	}
}

// TestUserEntersEnterShell checks that automatic cd/Start commands sent by
// enterShell do not increment UserEnters, while subsequent user input does,
// and that stream sessions also wire UserEnters.
func TestUserEntersEnterShell(t *testing.T) {
	srv := server(t)
	s := New(
		Config{Addr: srv.Addr, User: "demo", Credentials: password("secret"), HostKey: trusted(t, srv).Callback()},
		Options{Dir: "/srv", Start: func(context.Context, *ssh.Client) string { return "startup" }},
		80, 24,
	)
	defer s.Close()
	s.Start()
	waitText(t, s, "you said: startup")
	if got := s.UserEnters(); got != 0 {
		t.Fatalf("UserEnters after enterShell = %d, want 0", got)
	}
	if got := s.Enters(); got == 0 {
		t.Fatalf("Enters after enterShell = %d, want > 0", got)
	}
	if err := s.Send([]byte("hello\r")); err != nil {
		t.Fatal(err)
	}
	waitText(t, s, "you said: hello")
	if got := s.UserEnters(); got != 1 {
		t.Fatalf("UserEnters after user command = %d, want 1", got)
	}

	// Stream sessions (local/telnet/serial) also track UserEnters.
	f := newFakeStream()
	st := New(Config{}, Options{Open: opener(f)}, 80, 24)
	defer st.Close()
	st.Start()
	waitState(t, st, Connected)
	if err := st.Send([]byte("status\r")); err != nil {
		t.Fatal(err)
	}
	waitTyped(t, f, "status\r")
	if got := st.UserEnters(); got != 1 {
		t.Fatalf("stream session UserEnters = %d, want 1", got)
	}
}

// TestLastOutput checks that LastOutput is zero before any output and
// records a non-zero timestamp after output is written.
func TestLastOutput(t *testing.T) {
	s := New(Config{}, Options{}, 80, 24)
	if got := s.LastOutput(); !got.IsZero() {
		t.Fatalf("LastOutput before output = %v, want zero", got)
	}

	before := time.Now()
	w := &termWriter{s: s}
	if _, err := w.Write([]byte("hello\r\n")); err != nil {
		t.Fatal(err)
	}
	after := time.Now()
	got := s.LastOutput()
	if got.IsZero() {
		t.Fatal("LastOutput after output is zero")
	}
	if got.Before(before) || got.After(after) {
		t.Fatalf("LastOutput = %v, want within [%v, %v]", got, before, after)
	}

	// A second write does not move LastOutput backwards.
	time.Sleep(time.Millisecond)
	if _, err := w.Write([]byte("more")); err != nil {
		t.Fatal(err)
	}
	if next := s.LastOutput(); next.Before(got) {
		t.Fatalf("LastOutput moved backwards: %v < %v", next, got)
	}
}

// TestIdleBody verifies idleBody safety invariants (no single quotes or
// newlines) and runs both tagged and untagged bodies against fake /proc
// trees as well as inside a persistent sh probe shell.
func TestIdleBody(t *testing.T) {
	for _, tag := range []string{"0123abcd", ""} {
		body := idleBody(tag)
		if strings.ContainsAny(body, "'\n") {
			t.Fatalf("idleBody(%q) contains single quote or newline: %q", tag, body)
		}
	}
	if runtime.GOOS == "windows" {
		t.Skip("no sh")
	}

	// Untagged /proc fixture (does not require grep -z).
	t.Run("untagged", func(t *testing.T) {
		root := t.TempDir()
		writeProc := func(pid, ppid, comm, pgrp, tpgid, stdin string) {
			d := filepath.Join(root, pid)
			os.MkdirAll(filepath.Join(d, "fd"), 0o755)
			os.WriteFile(filepath.Join(d, "comm"), []byte(comm+"\n"), 0o644)
			os.WriteFile(filepath.Join(d, "stat"), []byte(pid+" ("+comm+") S "+ppid+" "+pgrp+" "+pid+" 34816 "+tpgid+" 4194560"), 0o644)
			os.Symlink(stdin, filepath.Join(d, "fd", "0"))
		}
		writeProc("90", "1", "sshd", "90", "-1", "/dev/null")
		writeProc("100", "90", "sshd", "100", "-1", "/dev/null")
		writeProc("101", "100", "bash", "101", "101", "/dev/pts/0")
		writeProc("103", "100", "sftp-server", "103", "-1", "pipe:[7]")
		writeProc("300", "100", "bash", "300", "-1", "pipe:[8]")
		writeProc("301", "300", "sh", "300", "-1", "pipe:[8]")

		run := func() (string, error) {
			t.Helper()
			script := strings.Replace(idleBody(""), "p=/proc", "p="+root, 1)
			script = strings.Replace(script, "m=$$", "m=301", 1)
			out, err := exec.Command("sh", "-c", script).Output()
			return strings.TrimSpace(string(out)), err
		}

		if got, err := run(); err != nil || got != "idle" {
			t.Fatalf("untagged idle = %q %v", got, err)
		}
		writeProc("101", "100", "bash", "101", "102", "/dev/pts/0")
		if got, err := run(); err != nil || got != "busy" {
			t.Fatalf("untagged busy = %q %v", got, err)
		}
		// Two terminal shells under the same sshd cannot be distinguished.
		writeProc("104", "100", "zsh", "104", "104", "/dev/pts/1")
		if got, err := run(); err == nil {
			t.Fatalf("two untagged shells succeeded: %q", got)
		}
	})

	if err := exec.Command("sh", "-c", `printf 'a\0b\0' | grep -qzx b`).Run(); err != nil {
		t.Skip("this grep has no -z")
	}

	// Tagged /proc fixture including tmux* daemon skipping and parenthesized comm.
	t.Run("tagged", func(t *testing.T) {
		root := t.TempDir()
		tag := "0123abcd"
		tagged := "HOME=/root\x00" + TagEnv + "=" + tag + "\x00TERM=xterm\x00"
		writeProc := func(pid, ppid, comm, env, pgrp, tpgid string) {
			d := filepath.Join(root, pid)
			os.MkdirAll(d, 0o755)
			os.WriteFile(filepath.Join(d, "comm"), []byte(comm+"\n"), 0o644)
			os.WriteFile(filepath.Join(d, "environ"), []byte(env), 0o644)
			os.WriteFile(filepath.Join(d, "stat"), []byte(pid+" ("+comm+") S "+ppid+" "+pgrp+" "+pid+" 34816 "+tpgid+" 4194560"), 0o644)
		}
		// PID 10 sorts before PID 101 and has an untagged parent (1): must be skipped as tmux*.
		writeProc("1", "0", "systemd", "HOME=/\x00", "1", "-1")
		writeProc("10", "1", "tmux: server", tagged, "10", "-1")
		writeProc("100", "1", "sshd: demo@pts/0", "HOME=/\x00", "100", "-1")
		writeProc("101", "100", "bash", tagged, "101", "101")
		writeProc("102", "101", "sleep", tagged, "102", "102")

		run := func(tg string) (string, error) {
			t.Helper()
			script := strings.Replace(idleBody(tg), "p=/proc", "p="+root, 1)
			out, err := exec.Command("sh", "-c", script).Output()
			return strings.TrimSpace(string(out)), err
		}

		if got, err := run(tag); err != nil || got != "idle" {
			t.Fatalf("tagged idle (with tmux daemon) = %q %v", got, err)
		}
		writeProc("101", "100", "sh) (1", tagged, "101", "102")
		if got, err := run(tag); err != nil || got != "busy" {
			t.Fatalf("tagged busy (parenthesized comm) = %q %v", got, err)
		}
		if got, err := run("nope"); err == nil {
			t.Fatalf("unknown tag succeeded: %q", got)
		}

		// Truncated stat (missing $6) exits non-zero.
		os.WriteFile(filepath.Join(root, "101", "stat"), []byte("101 (bash) S 100 101 101"), 0o644)
		if got, err := run(tag); err == nil {
			t.Fatalf("truncated stat succeeded: %q", got)
		}

		// Round-trip through a persistent sh probe shell (probeRequest + probeAnswer).
		writeProc("101", "100", "bash", tagged, "101", "101")
		sh := exec.Command("sh")
		in, _ := sh.StdinPipe()
		out, _ := sh.StdoutPipe()
		if err := sh.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { in.Close(); sh.Wait() }()
		r := bufio.NewReader(out)
		ask := func(tg, mark string) (bool, error) {
			t.Helper()
			req := strings.Replace(probeRequest(idleBody(tg), mark), "p=/proc", "p="+root, 1)
			io.WriteString(in, req)
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					t.Fatalf("probe sh ended: %v", err)
				}
				if raw, found, ok := probeAnswer(line, mark); ok {
					if !found {
						return false, ErrNoShellIdle
					}
					return parseShellIdle(raw)
				}
			}
		}
		if idle, err := ask(tag, "1111111111111111"); err != nil || !idle {
			t.Fatalf("probeRequest idle = %v %v", idle, err)
		}
		writeProc("101", "100", "bash", tagged, "101", "102")
		if idle, err := ask(tag, "2222222222222222"); err != nil || idle {
			t.Fatalf("probeRequest busy = %v %v", idle, err)
		}
		if _, err := ask("nope", "3333333333333333"); !errors.Is(err, ErrNoShellIdle) {
			t.Fatalf("probeRequest unknown tag err = %v, want ErrNoShellIdle", err)
		}
	})
}

// TestProbeShellIdle tests parseShellIdle and Session.ProbeShellIdle across
// idle, busy, unexpected output, not-found, fallback, disconnected, and
// canceled-context paths.
func TestProbeShellIdle(t *testing.T) {
	for _, tc := range []struct {
		in   string
		idle bool
		err  error
	}{
		{"idle", true, nil},
		{"idle\n", true, nil},
		{"busy", false, nil},
		{"busy\n", false, nil},
		{"", false, ErrNoShellIdle},
		{"IDLE", false, ErrNoShellIdle},
		{"idle extra", false, ErrNoShellIdle},
		{"idle\nbusy", false, ErrNoShellIdle},
		{"unknown", false, ErrNoShellIdle},
	} {
		idle, err := parseShellIdle(tc.in)
		if idle != tc.idle || !errors.Is(err, tc.err) {
			t.Errorf("parseShellIdle(%q) = (%v, %v), want (%v, %v)", tc.in, idle, err, tc.idle, tc.err)
		}
	}

	// Disconnected session returns a connection error (not ErrNoShellIdle).
	disc := New(Config{}, Options{}, 80, 24)
	if idle, err := disc.ProbeShellIdle(context.Background()); err == nil || errors.Is(err, ErrNoShellIdle) || idle {
		t.Fatalf("disconnected ProbeShellIdle = (%v, %v)", idle, err)
	}

	// Persistent probe shell shared with ProbeCwd.
	var reply atomic.Value
	reply.Store("idle")
	s, shells, oneShots, _ := probeServer(t, func(line, mark string) string {
		if strings.Contains(line, `readlink "$d/cwd"`) {
			return mark + " 0 /srv " + mark + "\n"
		}
		switch v := reply.Load().(string); v {
		case "notfound":
			return mark + " 1  " + mark + "\n"
		case "silent":
			return ""
		default:
			return mark + " 0 " + v + " " + mark + "\n"
		}
	})

	if idle, err := s.ProbeShellIdle(context.Background()); err != nil || !idle {
		t.Fatalf("ProbeShellIdle(idle) = (%v, %v)", idle, err)
	}
	reply.Store("busy")
	if idle, err := s.ProbeShellIdle(context.Background()); err != nil || idle {
		t.Fatalf("ProbeShellIdle(busy) = (%v, %v)", idle, err)
	}
	if d, err := s.ProbeCwd(context.Background()); err != nil || d != "/srv" {
		t.Fatalf("ProbeCwd on shared probe shell = (%q, %v)", d, err)
	}
	reply.Store("notfound")
	if idle, err := s.ProbeShellIdle(context.Background()); !errors.Is(err, ErrNoShellIdle) || idle {
		t.Fatalf("ProbeShellIdle(notfound) = (%v, %v), want ErrNoShellIdle", idle, err)
	}
	reply.Store("bogus")
	if idle, err := s.ProbeShellIdle(context.Background()); !errors.Is(err, ErrNoShellIdle) || idle {
		t.Fatalf("ProbeShellIdle(bogus) = (%v, %v), want ErrNoShellIdle", idle, err)
	}
	if n, m := shells.Load(), oneShots.Load(); n != 1 || m != 0 {
		t.Fatalf("%d probe shells, %d one-shots; want 1 and 0", n, m)
	}

	// Context cancellation propagates ctx.Err(), not ErrNoShellIdle.
	reply.Store("silent")
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	_, err := s.ProbeShellIdle(ctx)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled ProbeShellIdle err = %v, want DeadlineExceeded", err)
	}

	// Fallback to one-shot execBody when exec sh is unavailable.
	srv := server(t)
	var mode atomic.Int32 // 0=idle, 1=busy, 2=exit1, 3=weird
	srv.Exec = func(ch ssh.Channel, cmd string) int {
		if cmd == "exec sh" {
			return 127
		}
		switch mode.Load() {
		case 0:
			io.WriteString(ch, "idle\n")
			return 0
		case 1:
			io.WriteString(ch, "busy\n")
			return 0
		case 2:
			return 1
		default:
			io.WriteString(ch, "unexpected\n")
			return 0
		}
	}
	s2 := New(Config{Addr: srv.Addr, User: "demo", HostKey: trusted(t, srv).Callback(), Credentials: password("secret")}, Options{}, 80, 24)
	defer s2.Close()
	s2.Start()
	waitState(t, s2, Connected)

	if idle, err := s2.ProbeShellIdle(context.Background()); err != nil || !idle {
		t.Fatalf("oneshot idle = (%v, %v)", idle, err)
	}
	mode.Store(1)
	if idle, err := s2.ProbeShellIdle(context.Background()); err != nil || idle {
		t.Fatalf("oneshot busy = (%v, %v)", idle, err)
	}
	mode.Store(2)
	if idle, err := s2.ProbeShellIdle(context.Background()); !errors.Is(err, ErrNoShellIdle) || idle {
		t.Fatalf("oneshot exit 1 = (%v, %v), want ErrNoShellIdle", idle, err)
	}
	mode.Store(3)
	if idle, err := s2.ProbeShellIdle(context.Background()); !errors.Is(err, ErrNoShellIdle) || idle {
		t.Fatalf("oneshot unexpected = (%v, %v), want ErrNoShellIdle", idle, err)
	}
}
