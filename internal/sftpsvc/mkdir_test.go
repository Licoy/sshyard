package sftpsvc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMkdirPathLocal(t *testing.T) {
	testMkdirPath(t, t.TempDir(), MkdirPathLocal)
}

func TestMkdirPathSFTP(t *testing.T) {
	c, root := connect(t)
	testMkdirPath(t, root, c.MkdirPath)
}

func TestMkdirPathSCP(t *testing.T) {
	c, root := connectNoSFTP(t)
	testMkdirPath(t, root, c.MkdirPath)
}

func testMkdirPath(t *testing.T, dir string, create func(string, string) (string, error)) {
	t.Helper()
	paths := []string{"dir/dir-01/dir-02", "dir/dir-01/it's a 目录", ".hidden"}
	if runtime.GOOS != "windows" {
		paths = append(paths, "12:30", "CON", "trailing.")
	}
	for _, rel := range paths {
		got, err := create(dir, rel)
		want := filepath.Join(dir, rel)
		if err != nil || got != want {
			t.Fatalf("create %q: %q, %v, want %q", rel, got, err, want)
		}
		if info, err := os.Lstat(want); err != nil || !info.IsDir() {
			t.Fatalf("missing folder %q: %v", want, err)
		}
		if _, err := create(dir, rel); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("existing folder %q: %v", rel, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "dir", "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := create(dir, "dir/file"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("existing file: %v", err)
	}
	if _, err := create(dir, "dir/file/subdir"); !errors.Is(err, errParentNotDir) {
		t.Fatalf("file as parent: %v", err)
	}
	t.Run("links", func(t *testing.T) {
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(dir, "dir", "link")); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlink unavailable: %v", err)
			}
			t.Fatal(err)
		}
		for _, rel := range []string{"dir/link/subdir", "dir/link"} {
			if _, err := create(dir, rel); !errors.Is(err, ErrUnsafePath) {
				t.Fatalf("symlink %q: %v", rel, err)
			}
		}
		if _, err := os.Lstat(filepath.Join(outside, "subdir")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("created through symlink: %v", err)
		}
	})
}

func TestMkdirPathRejectsInvalidInputBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range []string{
		"", ".", "..", "/absolute", "//host/path", "C:/outside", "C:relative", "d:", "a/C:/outside",
		"a\\b", "bad\x00name",
		"a//b", "a/b/", "a/./b", "a/b/../c", "a/../../escape", "a/b\\c", "a/b\x00c", "a/.. /b",
	} {
		if _, err := MkdirPathLocal(dir, rel); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("%q: %v", rel, err)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("invalid input left entries: %v, %v", entries, err)
	}
}
