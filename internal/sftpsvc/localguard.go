package sftpsvc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrProtectedPath: the local side of a transfer is in the folder
// TransferOptions.Protected names.
var ErrProtectedPath = errors.New("sftp: the local path is in SSHYard's own data folder, which is never transferred")

// localGuard keeps a local folder out of transfers. It compares folders,
// not their names: a link, another case or a short name (Windows) leads to
// the same one. The zero value guards nothing.
type localGuard struct{ dir fs.FileInfo }

// guardLocal guards dir, which has to be there to be known; empty is none.
func guardLocal(dir string) (localGuard, error) {
	if dir == "" {
		return localGuard{}, nil
	}
	fi, err := os.Stat(dir)
	return localGuard{fi}, err
}

// is says fi is the guarded folder itself.
func (g localGuard) is(fi fs.FileInfo) bool { return g.dir != nil && os.SameFile(g.dir, fi) }

// check refuses p in the guarded folder, or leading there through links. p
// need not exist.
func (g localGuard) check(p string) error {
	if g.dir == nil {
		return nil
	}
	in, err := g.holds(p, 0)
	if err == nil && in {
		err = fmt.Errorf("%w: %s", ErrProtectedPath, p)
	}
	return err
}

func (g localGuard) holds(p string, links int) (bool, error) {
	p, err := filepath.Abs(p)
	if err != nil {
		return false, err
	}
	// Of a path that is not there yet, what counts is where it would be.
	for {
		real, err := filepath.EvalSymlinks(p)
		if err == nil {
			p = real
			break
		}
		if !errors.Is(err, fs.ErrNotExist) || p == filepath.Dir(p) {
			return false, err
		}
		p = filepath.Dir(p)
	}
	for ; ; p = filepath.Dir(p) {
		if fi, err := os.Stat(p); err == nil && g.is(fi) {
			return true, nil
		}
		// EvalSymlinks leaves a Windows junction as it is.
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&fs.ModeIrregular != 0 && links < 40 {
			if to, err := os.Readlink(p); err == nil {
				if in, err := g.holds(to, links+1); in || err != nil {
					return in, err
				}
			}
		}
		if p == filepath.Dir(p) {
			return false, nil
		}
	}
}
