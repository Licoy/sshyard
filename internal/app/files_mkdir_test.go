package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/Licoy/sshyard/internal/sftpsvc"
)

func TestFilesCreateFolderPath(t *testing.T) {
	a, cn, pump := comparisonPane(t)
	for _, remote := range []bool{false, true} {
		side := cn.fs.side(remote)
		root := side.dir
		ask := &nameAsk{kind: askMkdir, remote: remote, value: "dir/dir-01/dir-02"}
		if err := a.doAsk(cn, ask); err != nil {
			t.Fatalf("remote=%v: %v", remote, err)
		}
		if remote {
			pump.next(t)
		}
		if side.dir != root || len(side.listed) != 1 || side.listed[0].Name != "dir" || !side.listed[0].IsDir {
			t.Fatalf("remote=%v: did not refresh %q: %q %+v", remote, root, side.dir, side.listed)
		}
		if info, err := os.Stat(filepath.Join(root, "dir", "dir-01", "dir-02")); err != nil || !info.IsDir() {
			t.Fatalf("remote=%v: missing nested folder: %v", remote, err)
		}
		if err := a.doAsk(cn, ask); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("remote=%v: repeat creation: %v", remote, err)
		}
		for _, kind := range []askKind{askNewFile, askRename} {
			name := &nameAsk{kind: kind, remote: remote, path: filepath.Join(root, "dir"), value: "dir/file"}
			if err := a.doAsk(cn, name); !errors.Is(err, sftpsvc.ErrBadName) {
				t.Fatalf("remote=%v: operation %d accepted nested name: %v", remote, kind, err)
			}
		}
	}
}

func TestEditorCreateFolderPath(t *testing.T) {
	root := t.TempDir()
	a := &App{}
	cn := &conn{fs: &filesState{}, ed: &edWin{local: true}}
	tree := &cn.ed.tree
	tree.reset(root)
	if err := a.doAsk(cn, &nameAsk{kind: askMkdir, dir: root, value: "first/second/third"}); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(root, "first", "second")
	if tree.root != root || tree.want != filepath.Join(parent, "third") || !tree.out.Open.Has(parent) {
		t.Fatalf("unexpected tree root %q, wanted path %q", tree.root, tree.want)
	}
}
