//go:build unix

package rdp

import (
	"os"
	"syscall"
)

// Don't follow a replacement symlink or block on a swapped-in FIFO between
// Lstat and Open. The handle's type and identity are checked after opening.
func openClipboardSource(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
