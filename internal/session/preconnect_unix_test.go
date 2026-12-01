//go:build !windows

package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func sh(command string) PreConnect {
	return PreConnect{Shell: Shell{ID: "/bin/sh", Path: "/bin/sh"}, Command: command, Timeout: 5 * time.Second}
}

// TestPreConnectRun: the command runs with the host's names and goes on
// with 0; another code fails with the end of what it printed.
func TestPreConnectRun(t *testing.T) {
	p := sh(`test "$SSHYARD_HOST" = example.com`)
	p.Env = []string{"SSHYARD_HOST=example.com"}
	if err := p.Run(context.Background()); err != nil {
		t.Fatalf("ok command: %v", err)
	}
	err := sh("echo connecting; echo refused >&2; exit 3").Run(context.Background())
	var pe *PreConnectError
	if !errors.As(err, &pe) || pe.Code != 3 || pe.TimedOut || pe.Output != "connecting\nrefused" {
		t.Fatalf("%#v", err)
	}
	if strings.Contains(err.Error(), "refused") {
		t.Fatal("the message holds the output")
	}
	err = sh("no-such-command-here").Run(context.Background())
	if !errors.As(err, &pe) || pe.Code != 127 {
		t.Fatalf("%#v", err)
	}
}

// TestPreConnectTimeout: a command that runs too long is ended, with what
// it started.
func TestPreConnectTimeout(t *testing.T) {
	p := sh("sleep 30 & wait")
	p.Timeout = 200 * time.Millisecond
	start := time.Now()
	err := p.Run(context.Background())
	var pe *PreConnectError
	if !errors.As(err, &pe) || !pe.TimedOut || pe.Code != -1 {
		t.Fatalf("%#v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %v", d)
	}
}

// TestPreConnectCanceled: closing the session ends the command, which is
// then not a failure of its own.
func TestPreConnectCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	err := sh("sleep 30").Run(ctx)
	if !errors.Is(err, context.Canceled) || errors.As(err, new(*PreConnectError)) {
		t.Fatalf("%#v", err)
	}
}

// TestPreConnectBackground: a command that leaves a program running in
// the background, holding its output, succeeds once it exits.
func TestPreConnectBackground(t *testing.T) {
	start := time.Now()
	if err := sh("sleep 10 & echo started").Run(context.Background()); err != nil {
		t.Fatalf("%v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %v", d)
	}
}
