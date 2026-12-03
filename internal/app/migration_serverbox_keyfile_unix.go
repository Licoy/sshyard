//go:build unix

package app

import (
	"os"

	"golang.org/x/sys/unix"
)

func openServerBoxKeyFile(path string) (*os.File, error) {
	// The path may have become a FIFO since Lstat; open without waiting for a writer.
	return os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
}
