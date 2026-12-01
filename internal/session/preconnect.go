package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// PreConnect is a command this computer runs before an SSH host is
// dialed: one that opens a VPN, knocks on a port or renews a
// certificate. The connection goes on only once it exits with 0.
type PreConnect struct {
	// Shell runs Command: Unix shells as a login shell with -c,
	// PowerShell with -Command, CMD with /C, WSL through sh -lc.
	Shell   Shell
	Command string
	// Timeout ends the command, and everything it started in its process
	// group, when it runs longer; 0 is 30 seconds.
	Timeout time.Duration
	// Env are entries set over the app's environment: the host it
	// connects to, never a secret.
	Env []string
}

// PreConnectDefaultTimeout is how long a pre-connect command runs at most
// when its host sets no time.
const PreConnectDefaultTimeout = 30 * time.Second

// preConnectOutput is how much of the end of the command's output is
// kept, to show why it failed.
const preConnectOutput = 4 << 10

// preConnectWait is how long the command's output is read after it has
// exited: a program it left running in the background (a VPN client
// that daemonizes) may hold it open.
const preConnectWait = time.Second

// PreConnectError is a pre-connect command that failed: it exited with
// another code than 0, ran out of time, or could not start. Its message
// never holds the command or its output, which may hold a token.
type PreConnectError struct {
	// Code is the exit code; -1 when it did not exit by itself.
	Code int
	// TimedOut is set when it ran out of time.
	TimedOut bool
	// Output is the end of what it printed, to show the user.
	Output string
	Err    error
}

func (e *PreConnectError) Error() string {
	switch {
	case e.TimedOut:
		return "session: the pre-connect command timed out"
	case e.Code >= 0:
		return fmt.Sprintf("session: the pre-connect command exited with %d", e.Code)
	}
	return "session: the pre-connect command could not run"
}

func (e *PreConnectError) Unwrap() error { return e.Err }

// ErrPreConnectRead is a pre-connect command that could not be read from
// the encrypted store.
var ErrPreConnectRead = errors.New("session: the pre-connect command could not be read")

// Run runs the command in the user's home folder, without input, and
// returns once it exits: nil when with 0. Canceling ctx ends it.
func (p PreConnect) Run(ctx context.Context) error {
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = PreConnectDefaultTimeout
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	path, args, line := preConnectArgs(p.Shell, p.Command)
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = preConnectEnv(p.Shell, p.Env)
	cmd.Dir = localDir("")
	var out tail
	cmd.Stdout, cmd.Stderr = &out, &out
	preConnectProc(cmd, line)
	cmd.Cancel = func() error { killGroup(cmd); return nil }
	cmd.WaitDelay = preConnectWait
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil {
		// It exited with 0; what it started still holds its output.
		err = nil
	}
	if err == nil {
		return nil
	}
	if err := parent.Err(); err != nil {
		// Canceled: the session was closed, or the dial given up.
		return err
	}
	e := &PreConnectError{Code: -1, Output: out.String(), Err: err}
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		e.TimedOut = true
	case errors.As(err, &exit):
		e.Code = exit.ExitCode()
	}
	return e
}

// preConnectArgs is how sh runs command: the program, its arguments and,
// for CMD, the whole command line, which it parses its own way.
func preConnectArgs(sh Shell, command string) (path string, args []string, line string) {
	path = sh.Path
	switch {
	case sh.ID == "pwsh" || sh.ID == "powershell":
		return path, []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", command}, ""
	case sh.ID == "cmd":
		// /S takes the outer quotes away and runs what is between them
		// as typed.
		return path, nil, `"` + path + `" /D /S /C "` + command + `"`
	case sh.ID == "gitbash":
		return path, []string{"--login", "-c", command}, ""
	case strings.HasPrefix(sh.ID, "wsl:"):
		return path, []string{"-d", strings.TrimPrefix(sh.ID, "wsl:"), "--exec", "sh", "-lc", command}, ""
	}
	if path == "" {
		path = "/bin/sh"
	}
	return path, []string{"-l", "-c", command}, ""
}

// preConnectEnv is the app's environment with sh's entries and env over
// it; WSL is told to pass env's names on to the distribution.
func preConnectEnv(sh Shell, env []string) []string {
	out := append(append(os.Environ(), sh.Env...), env...)
	if !strings.HasPrefix(sh.ID, "wsl:") || len(env) == 0 {
		return mergeEnv(out, os.PathSeparator == '\\')
	}
	wslenv := ""
	for _, kv := range out {
		if name, value, ok := strings.Cut(kv, "="); ok && strings.EqualFold(name, "WSLENV") {
			wslenv = value
		}
	}
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		wslenv += ":" + name
	}
	out = append(out, "WSLENV="+strings.TrimPrefix(wslenv, ":"))
	return mergeEnv(out, os.PathSeparator == '\\')
}

// tail keeps the last preConnectOutput bytes written to it.
type tail struct {
	mu  sync.Mutex
	b   []byte
	cut bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if over := len(t.b) - preConnectOutput; over > 0 {
		t.b, t.cut = append(t.b[:0], t.b[over:]...), true
	}
	return len(p), nil
}

// String is the output kept, valid UTF-8, without a partial first line
// when its start was cut off.
func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.b
	if t.cut {
		if i := strings.IndexByte(string(b), '\n'); i >= 0 && i < len(b)-1 {
			b = b[i+1:]
		}
	}
	return strings.TrimRight(strings.ToValidUTF8(string(b), "�"), " \t\r\n")
}
