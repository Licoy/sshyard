//go:build unix

package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestServerBoxKeyFileOpenDoesNotWaitForFIFOWriter(t *testing.T) {
	const childPath = "SSHYARD_TEST_SERVERBOX_FIFO"
	if path := os.Getenv(childPath); path != "" {
		f, err := openServerBoxKeyFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		return
	}
	path := filepath.Join(t.TempDir(), "key-fifo")
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	// Run the open in a subprocess so a blocking regression can be stopped.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestServerBoxKeyFileOpenDoesNotWaitForFIFOWriter$")
	cmd.Env = append(cmd.Environ(), childPath+"="+path)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("open FIFO without a writer: %v (context: %v)\n%s", err, ctx.Err(), output)
	}
}
