package rdp

import (
	"os"
	"path/filepath"
)

func openClipboardSource(path string) (*os.File, error) {
	return os.OpenInRoot(filepath.Dir(path), filepath.Base(path))
}
