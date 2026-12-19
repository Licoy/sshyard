package sftpsvc

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// MkdirPath creates a new folder below the displayed remote directory,
// including missing parents. Like ResolvePath, Lstat cannot prevent a
// concurrent server-side swap between the check and the next request.
func (c *Client) MkdirPath(dir, rel string) (string, error) {
	err := mkdirPath(rel,
		func(p string) (fs.FileInfo, error) { return c.c.Lstat(path.Join(dir, p)) },
		func(p string) error { return c.c.Mkdir(path.Join(dir, p)) },
	)
	if err != nil {
		return "", err
	}
	return path.Join(dir, rel), nil
}

// MkdirPathLocal pins the displayed folder so even a concurrent replacement
// of a parent with a link cannot take a write outside it.
func MkdirPathLocal(dir, rel string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := mkdirPath(rel, root.Lstat, func(p string) error { return root.Mkdir(p, 0o755) }); err != nil {
		return "", err
	}
	return filepath.Join(dir, rel), nil
}

// Validate the entire input before joining names or creating anything.
// Existing directories may be reused only as parents, never as the leaf.
func mkdirPath(rel string, lstat func(string) (fs.FileInfo, error), mkdir func(string) error) error {
	names := strings.Split(rel, "/")
	if !validFolderPath(names) {
		return ErrUnsafePath
	}
	var p string
	for _, name := range names {
		p = path.Join(p, name)
		info, err := lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := mkdir(p); err != nil {
				return err
			}
		case err != nil:
			return err
		case info.Mode()&fs.ModeSymlink != 0:
			return ErrUnsafePath
		case p == rel:
			return fs.ErrExist
		case !info.IsDir():
			return errParentNotDir
		}
	}
	return nil
}

// Keep a single name's existing platform rules (e.g. "12:30" on Unix),
// but never take a drive prefix. Nested names must be safe on either OS.
func validFolderPath(names []string) bool {
	if len(names) == 1 {
		name := names[0]
		_, drive := ExpandWindowsDriveShorthand(name[:min(len(name), 2)])
		return !drive && !strings.ContainsRune(name, 0) && checkName(name) == nil
	}
	for _, name := range names {
		if SafeName(name) != nil {
			return false
		}
	}
	return true
}
