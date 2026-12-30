package sftpsvc

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/uploadfilter"
	"github.com/pkg/sftp"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func assertContent(t *testing.T, p, want string) {
	t.Helper()
	if got, err := os.ReadFile(p); err != nil || string(got) != want {
		t.Fatalf("%s = %q (%v), want %q", p, got, err, want)
	}
}

func TestUploadPath(t *testing.T) {
	c, remoteRoot := connect(t)
	ctx, local := context.Background(), t.TempDir()
	srcFile := filepath.Join(local, "hello.txt")
	mustWrite(t, srcFile, "hello")

	// File into existing dir keeps basename; explicit path overwrites; missing parent & trailing slash fail.
	sum, err := c.UploadPath(ctx, srcFile, remoteRoot, TransferOptions{})
	if err != nil || sum.Files != 1 || sum.Dirs != 0 || sum.Bytes != 5 || sum.RemotePath != filepath.Join(remoteRoot, "hello.txt") {
		t.Fatalf("upload into dir: %+v %v", sum, err)
	}
	assertContent(t, sum.RemotePath, "hello")

	explicit := filepath.Join(remoteRoot, "renamed.txt")
	mustWrite(t, srcFile, "updated!")
	if sum, err = c.UploadPath(ctx, srcFile, explicit, TransferOptions{}); err != nil || sum.Bytes != 8 {
		t.Fatalf("explicit upload: %+v %v", sum, err)
	}
	assertContent(t, explicit, "updated!")
	if _, err := c.UploadPath(ctx, srcFile, filepath.Join(remoteRoot, "no-parent", "x"), TransferOptions{}); err == nil {
		t.Fatal("expected error for missing remote parent")
	}
	if _, err := c.UploadPath(ctx, srcFile, filepath.Join(remoteRoot, "missing-dir")+"/", TransferOptions{}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("trailing slash missing dir: got %v, want not exist", err)
	}
	if sum, err = c.UploadPath(ctx, srcFile, "rel.txt", TransferOptions{}); err != nil || sum.RemotePath != filepath.Join(remoteRoot, "rel.txt") {
		t.Fatalf("relative upload: %+v %v", sum, err)
	}
	if sum, err = c.UploadPath(ctx, srcFile, "~/tilde.txt", TransferOptions{}); err != nil || sum.RemotePath != filepath.Join(remoteRoot, "tilde.txt") {
		t.Fatalf("tilde upload: %+v %v", sum, err)
	}

	// Recursive directory upload (new path, into existing dir, "." source, and file/dir collision).
	srcDir := filepath.Join(local, "pkg")
	mustWrite(t, filepath.Join(srcDir, "a.txt"), "aaa")
	mustWrite(t, filepath.Join(srcDir, "sub", "b.txt"), "bbbb")
	wantSkipped := 0
	if os.Symlink(filepath.Join(local, "missing"), filepath.Join(srcDir, "broken")) == nil {
		wantSkipped++
	}
	if os.Symlink(filepath.Join(srcDir, "sub"), filepath.Join(srcDir, "dirlink")) == nil {
		wantSkipped++
	}
	dstNew := filepath.Join(remoteRoot, "out")
	if sum, err = c.UploadPath(ctx, srcDir, dstNew, TransferOptions{}); err != nil || sum.Files != 2 || sum.Dirs != 2 || sum.Bytes != 7 || sum.Skipped != wantSkipped {
		t.Fatalf("dir upload: %+v %v", sum, err)
	}
	assertContent(t, filepath.Join(dstNew, "sub", "b.txt"), "bbbb")

	existing := filepath.Join(remoteRoot, "existing")
	must(t, os.Mkdir(existing, 0o755))
	if sum, err = c.UploadPath(ctx, srcDir, existing, TransferOptions{}); err != nil || sum.RemotePath != filepath.Join(existing, "pkg") {
		t.Fatalf("dir into existing: %+v %v", sum, err)
	}
	t.Chdir(srcDir)
	if sum, err = c.UploadPath(ctx, ".", existing, TransferOptions{}); err != nil || sum.RemotePath != filepath.Join(existing, "pkg") {
		t.Fatalf("dot upload: %+v %v", sum, err)
	}
	conflictDir := filepath.Join(remoteRoot, "conflict")
	must(t, os.MkdirAll(filepath.Join(conflictDir, "hello.txt"), 0o755))
	if _, err := c.UploadPath(ctx, srcFile, conflictDir, TransferOptions{}); !errors.Is(err, ErrDstIsDir) {
		t.Fatalf("expected ErrDstIsDir, got %v", err)
	}
}

func TestDownloadPath(t *testing.T) {
	c, remoteRoot := connect(t)
	ctx, local := context.Background(), t.TempDir()
	mod := time.Date(2025, 6, 15, 12, 30, 0, 0, time.UTC)
	remoteFile := filepath.Join(remoteRoot, "script.sh")
	mustWrite(t, remoteFile, "#!/bin/sh\necho hi\n")
	must(t, os.Chmod(remoteFile, 0o755))
	must(t, os.Chtimes(remoteFile, mod, mod))

	sum, err := c.DownloadPath(ctx, remoteFile, local, TransferOptions{})
	if err != nil || sum.Files != 1 || sum.LocalPath != filepath.Join(local, "script.sh") {
		t.Fatalf("download file: %+v %v", sum, err)
	}
	if fi, err := os.Stat(sum.LocalPath); err != nil || fi.Mode().Perm()&0o111 != 0 || fi.ModTime().Unix() != mod.Unix() {
		t.Fatalf("mode/mtime err=%v fi=%v, want no exec & %v", err, fi, mod)
	}
	explicit := filepath.Join(local, "copy.txt")
	mustWrite(t, remoteFile, "new-data")
	if sum, err = c.DownloadPath(ctx, remoteFile, explicit, TransferOptions{}); err != nil || sum.Bytes != 8 {
		t.Fatalf("explicit download: %+v %v", sum, err)
	}
	assertContent(t, explicit, "new-data")
	if _, err := c.DownloadPath(ctx, remoteFile, filepath.Join(local, "missing", "x"), TransferOptions{}); err == nil {
		t.Fatal("expected error for missing local parent")
	}
	if _, err := c.DownloadPath(ctx, remoteFile, filepath.Join(local, "missing-dir")+string(filepath.Separator), TransferOptions{}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("trailing slash missing local dir: got %v, want not exist", err)
	}

	// Recursive download: unsafe names & broken/dir symlinks skipped, file symlinks followed, dir collision rejected.
	remoteDir := filepath.Join(remoteRoot, "bundle")
	mustWrite(t, filepath.Join(remoteDir, "one.txt"), "11")
	mustWrite(t, filepath.Join(remoteDir, "sub", "two.txt"), "222")
	mustWrite(t, filepath.Join(remoteDir, "CON.txt"), "bad")
	wantFiles, wantBytes, wantSkipped := 2, int64(5), 1
	if os.Symlink("one.txt", filepath.Join(remoteDir, "link.txt")) == nil {
		wantFiles, wantBytes = wantFiles+1, wantBytes+2
	}
	if os.Symlink("nowhere", filepath.Join(remoteDir, "broken")) == nil {
		wantSkipped++
	}
	if os.Symlink("sub", filepath.Join(remoteDir, "dirlink")) == nil {
		wantSkipped++
	}
	dstDir := filepath.Join(local, "dl-bundle")
	if sum, err = c.DownloadPath(ctx, remoteDir, dstDir, TransferOptions{}); err != nil || sum.Files != wantFiles || sum.Dirs != 2 || sum.Bytes != wantBytes || sum.Skipped != wantSkipped {
		t.Fatalf("dir download: %+v %v", sum, err)
	}
	assertContent(t, filepath.Join(dstDir, "sub", "two.txt"), "222")
	if _, err := os.Stat(filepath.Join(dstDir, "CON.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unsafe name should be skipped: %v", err)
	}
	must(t, os.MkdirAll(filepath.Join(local, "dl-collide", "bundle", "one.txt"), 0o755))
	if _, err := c.DownloadPath(ctx, remoteDir, filepath.Join(local, "dl-collide"), TransferOptions{}); !errors.Is(err, ErrDstIsDir) {
		t.Fatalf("local dir collision err = %v, want ErrDstIsDir", err)
	}

	// Local symlink target rejected; depth limit & cancellation honored.
	outside := filepath.Join(t.TempDir(), "outside.txt")
	mustWrite(t, outside, "safe")
	symDst := filepath.Join(local, "sym")
	must(t, os.MkdirAll(symDst, 0o755))
	if os.Symlink(outside, filepath.Join(symDst, "script.sh")) == nil {
		if _, err := c.DownloadPath(ctx, remoteFile, symDst, TransferOptions{}); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("expected ErrUnsafePath, got %v", err)
		}
		assertContent(t, outside, "safe")
	}
	must(t, os.MkdirAll(filepath.Join(remoteRoot, "d1", "d2", "d3"), 0o755))
	oldDepth := PlanMaxDepth
	PlanMaxDepth = 2
	t.Cleanup(func() { PlanMaxDepth = oldDepth })
	if _, err := c.DownloadPath(ctx, filepath.Join(remoteRoot, "d1"), filepath.Join(local, "deep"), TransferOptions{}); !errors.Is(err, ErrPlanTooDeep) {
		t.Fatalf("expected ErrPlanTooDeep, got %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.DownloadPath(cctx, remoteFile, local, TransferOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled download err = %v", err)
	}
}

func TestSyncDir(t *testing.T) {
	c, remoteRoot := connect(t)
	ctx, localDir := context.Background(), t.TempDir()
	fileA := filepath.Join(localDir, "a.txt")
	mustWrite(t, fileA, "alpha")
	mustWrite(t, filepath.Join(localDir, "sub", "b.txt"), "beta")

	if _, err := c.SyncDir(ctx, localDir, filepath.Join(remoteRoot, "no-parent", "app"), false, TransferOptions{}); err == nil {
		t.Fatal("expected error for missing remote parent")
	}
	remoteDir := filepath.Join(remoteRoot, "app")
	if sum, err := c.SyncDir(ctx, localDir, remoteDir, false, TransferOptions{}); err != nil || sum.Uploaded != 2 || sum.Dirs != 2 || sum.Bytes != 9 {
		t.Fatalf("initial sync: %+v %v", sum, err)
	}
	if sum, err := c.SyncDir(ctx, localDir, remoteDir, false, TransferOptions{}); err != nil || sum.Uploaded != 0 || sum.Skipped != 2 {
		t.Fatalf("incremental skip: %+v %v", sum, err)
	}
	later := time.Now().Add(5 * time.Second).Truncate(time.Second)
	mustWrite(t, fileA, "alpha-2")
	must(t, os.Chtimes(fileA, later, later))
	if sum, err := c.SyncDir(ctx, localDir, remoteDir, false, TransferOptions{}); err != nil || sum.Uploaded != 1 || sum.Skipped != 1 {
		t.Fatalf("changed file sync: %+v %v", sum, err)
	}

	extraDir := filepath.Join(remoteDir, "old")
	mustWrite(t, filepath.Join(remoteDir, "extra.txt"), "keep")
	mustWrite(t, filepath.Join(extraDir, "nested.txt"), "keep")
	if sum, err := c.SyncDir(ctx, localDir, remoteDir, false, TransferOptions{}); err != nil || sum.Deleted != 0 {
		t.Fatalf("keep extra: %+v %v", sum, err)
	}
	if sum, err := c.SyncDir(ctx, localDir, remoteDir, true, TransferOptions{}); err != nil || sum.Deleted != 3 {
		t.Fatalf("delete extra: %+v %v", sum, err)
	}
	if _, err := os.Stat(extraDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("extra dir not deleted: %v", err)
	}

	conflictPath := filepath.Join(remoteDir, "a.txt")
	must(t, os.Remove(conflictPath))
	mustWrite(t, filepath.Join(conflictPath, "child", "x"), "x")
	if _, err := c.SyncDir(ctx, localDir, remoteDir, false, TransferOptions{}); err == nil {
		t.Fatal("expected conflict error with deleteExtra=false")
	}
	if sum, err := c.SyncDir(ctx, localDir, remoteDir, true, TransferOptions{}); err != nil || sum.Uploaded != 1 || sum.Deleted < 3 {
		t.Fatalf("resolve conflict: %+v %v", sum, err)
	}
	assertContent(t, conflictPath, "alpha-2")
}

func TestUploadAndSyncFilterAndMode(t *testing.T) {
	c, remoteRoot := connect(t)
	ctx, localDir := context.Background(), t.TempDir()
	mustWrite(t, filepath.Join(localDir, ".git", "HEAD"), "ref")
	mustWrite(t, filepath.Join(localDir, ".gitignore"), "*.log\n")
	mustWrite(t, filepath.Join(localDir, ".DS_Store"), "junk")
	mustWrite(t, filepath.Join(localDir, "ignored.log"), "log")
	mustWrite(t, filepath.Join(localDir, "app.txt"), "app")

	mode := fs.FileMode(0o600)
	opts := TransferOptions{Filter: uploadfilter.Options{IgnoreSystemFiles: true, UseGitignore: true}, UploadMode: &mode}

	upDst := filepath.Join(remoteRoot, "up")
	if sum, err := c.UploadPath(ctx, localDir, upDst, opts); err != nil || sum.Files != 2 || sum.Skipped != 3 {
		t.Fatalf("filtered upload: %+v %v", sum, err)
	}
	if fi, err := os.Stat(filepath.Join(upDst, "app.txt")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("upload mode = %v %v", fi, err)
	}
	for _, skipped := range []string{".DS_Store", "ignored.log", ".git"} {
		if _, err := os.Stat(filepath.Join(upDst, skipped)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s should be skipped: %v", skipped, err)
		}
	}

	syncDst := filepath.Join(remoteRoot, "sync")
	remoteIgnored, dirIgnored, dirStale := filepath.Join(syncDst, "server.log"), filepath.Join(syncDst, "old", "keep.log"), filepath.Join(syncDst, "old", "stale.txt")
	mustWrite(t, remoteIgnored, "keep")
	mustWrite(t, dirIgnored, "keep")
	mustWrite(t, dirStale, "drop")
	if sum, err := c.SyncDir(ctx, localDir, syncDst, true, opts); err != nil || sum.Uploaded != 2 || sum.Deleted != 1 {
		t.Fatalf("filtered sync: %+v %v", sum, err)
	}
	if _, err := os.Stat(dirStale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale file should be deleted: %v", err)
	}
	assertContent(t, remoteIgnored, "keep")
	assertContent(t, dirIgnored, "keep")

	mustWrite(t, filepath.Join(localDir, "conflict"), "file")
	conflictIgnored := filepath.Join(syncDst, "conflict", "keep.log")
	mustWrite(t, conflictIgnored, "keep")
	if _, err := c.SyncDir(ctx, localDir, syncDst, true, opts); err == nil {
		t.Fatal("expected error when conflicting dir holds ignored files")
	}
	assertContent(t, conflictIgnored, "keep")
}

type permGateCmd struct {
	sftp.FileCmder
	reject fs.FileMode
	seen   *[]fs.FileMode
}

func (r permGateCmd) Filecmd(req *sftp.Request) error {
	if req.Method == "Setstat" && req.AttrFlags().Permissions {
		if r.seen != nil {
			*r.seen = append(*r.seen, req.Attributes().FileMode().Perm())
		}
		if req.Attributes().FileMode().Perm() == r.reject {
			return sftp.ErrSSHFxPermissionDenied
		}
	}
	return r.FileCmder.Filecmd(req)
}

type failingRmdirCmd struct {
	sftp.FileCmder
	target string
	err    error
}

func (f failingRmdirCmd) Filecmd(req *sftp.Request) error {
	if req.Method == "Rmdir" && req.Filepath == f.target {
		return f.err
	}
	return f.FileCmder.Filecmd(req)
}

func TestUploadAndSyncSafetyAndErrors(t *testing.T) {
	// Rejected explicit UploadMode leaves existing files intact and removes temp files.
	r, _ := queueServer(t)
	h := sftp.InMemHandler()
	h.FileCmd = rejectingUploadMode{h.FileCmd}
	r.srv.SFTPHandlers = func() sftp.Handlers { return h }
	c, err := r.get(t.Context())
	must(t, err)
	f, err := c.c.Create("/existing.txt")
	must(t, err)
	_, _ = f.Write([]byte("original"))
	must(t, f.Close())

	src := filepath.Join(t.TempDir(), "secret.txt")
	mustWrite(t, src, "new")
	mode := fs.FileMode(0o640)
	if _, err := c.UploadPath(t.Context(), src, "/new.txt", TransferOptions{UploadMode: &mode}); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("new file chmod err = %v, want permission", err)
	}
	if _, err := c.c.Lstat("/new.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("new file left behind: %v", err)
	}
	if _, err := c.UploadPath(t.Context(), src, "/existing.txt", TransferOptions{UploadMode: &mode}); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("overwrite chmod err = %v, want permission", err)
	}
	if got, _, err := c.ReadFile("/existing.txt"); err != nil || string(got) != "original" {
		t.Fatalf("existing file damaged: %q %v", got, err)
	}
	if ents, err := c.c.ReadDir("/"); err != nil || len(ents) != 1 || ents[0].Name() != "existing.txt" {
		t.Fatalf("leftover temp files in /: %v %v", ents, err)
	}

	// Non-ignored Rmdir permission error is propagated.
	r2, _ := queueServer(t)
	h2 := sftp.InMemHandler()
	h2.FileCmd = failingRmdirCmd{FileCmder: h2.FileCmd, target: "/sync/old", err: sftp.ErrSSHFxPermissionDenied}
	r2.srv.SFTPHandlers = func() sftp.Handlers { return h2 }
	c2, err := r2.get(t.Context())
	must(t, err)
	must(t, c2.c.MkdirAll("/sync/old"))
	f2, err := c2.c.Create("/sync/old/unignored.txt")
	must(t, err)
	must(t, f2.Close())
	localDir := t.TempDir()
	mustWrite(t, filepath.Join(localDir, "app.txt"), "app")
	if _, err := c2.SyncDir(t.Context(), localDir, "/sync", true, TransferOptions{}); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("expected Rmdir permission error, got %v", err)
	}

	// Real SFTP: symlink file replaced safely; symlink subdir/child-root rejected; failed scan leaves remote clean.
	c3, remoteRoot := connect(t)
	ctx := context.Background()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	mustWrite(t, outside, "safe")
	linkDst := filepath.Join(remoteRoot, "link.txt")
	if os.Symlink(outside, linkDst) == nil {
		must(t, func() error { _, err := c3.UploadPath(ctx, src, linkDst, TransferOptions{}); return err }())
		assertContent(t, outside, "safe")
		if fi, err := os.Lstat(linkDst); err != nil || fi.Mode()&fs.ModeSymlink != 0 {
			t.Fatalf("linkDst should be regular file: %v %v", fi, err)
		}
	}

	outsideDir, localTree := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(localTree, "sub", "evil.txt"), "x")
	remoteTree := filepath.Join(remoteRoot, "tree")
	mergedTree := filepath.Join(remoteTree, filepath.Base(localTree))
	must(t, os.MkdirAll(mergedTree, 0o755))
	if os.Symlink(outsideDir, filepath.Join(mergedTree, "sub")) == nil {
		if _, err := c3.UploadPath(ctx, localTree, remoteTree, TransferOptions{}); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("expected ErrUnsafePath for symlink subdir, got %v", err)
		}
		if _, err := os.Stat(filepath.Join(outsideDir, "evil.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("file escaped symlink subdir: %v", err)
		}
	}
	remoteSymParent := filepath.Join(remoteRoot, "symparent")
	must(t, os.MkdirAll(remoteSymParent, 0o755))
	if os.Symlink(outsideDir, filepath.Join(remoteSymParent, filepath.Base(localTree))) == nil {
		if _, err := c3.UploadPath(ctx, localTree, remoteSymParent, TransferOptions{}); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("expected ErrUnsafePath for symlink child root, got %v", err)
		}
		if _, err := os.Stat(filepath.Join(outsideDir, "sub")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("dir escaped symlink child root: %v", err)
		}
	}

	deep := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(deep, "a", "b"), 0o755))
	oldDepth := PlanMaxDepth
	PlanMaxDepth = 2
	t.Cleanup(func() { PlanMaxDepth = oldDepth })
	for name, fn := range map[string]func(string) error{
		"upload": func(dst string) error { _, err := c3.UploadPath(ctx, deep, dst, TransferOptions{}); return err },
		"sync":   func(dst string) error { _, err := c3.SyncDir(ctx, deep, dst, false, TransferOptions{}); return err },
	} {
		dst := filepath.Join(remoteRoot, "no-mutate-"+name)
		if err := fn(dst); !errors.Is(err, ErrPlanTooDeep) {
			t.Fatalf("%s err = %v, want ErrPlanTooDeep", name, err)
		}
		if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s created remote dir despite scan failure", name)
		}
	}
}

func TestUploadPathChmodFallbackKeeps0600(t *testing.T) {
	src := filepath.Join(t.TempDir(), "fallback.txt")
	mustWrite(t, src, "data")
	_ = os.Chmod(src, 0o644)
	sfi, err := os.Stat(src)
	must(t, err)
	srcPerm := sfi.Mode().Perm()

	r, _ := queueServer(t)
	var seen []fs.FileMode
	h := sftp.InMemHandler()
	h.FileCmd = permGateCmd{FileCmder: h.FileCmd, reject: srcPerm, seen: &seen}
	r.srv.SFTPHandlers = func() sftp.Handlers { return h }
	c, err := r.get(t.Context())
	must(t, err)

	if _, err := c.UploadPath(t.Context(), src, "/fallback.txt", TransferOptions{}); err != nil {
		t.Fatalf("fallback upload: %v", err)
	}
	if len(seen) < 2 || seen[0] != 0o600 || seen[1] != srcPerm {
		t.Fatalf("seen chmods = %v, want [0600 %04o]", seen, srcPerm)
	}
	if _, err := c.c.Lstat("/fallback.txt"); err != nil {
		t.Fatalf("fallback file missing: %v", err)
	}
	mode := srcPerm
	if _, err := c.UploadPath(t.Context(), src, "/explicit.txt", TransferOptions{UploadMode: &mode}); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("explicit mode err = %v, want permission", err)
	}
	if _, err := c.c.Lstat("/explicit.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("explicit file left behind: %v", err)
	}
}

func TestUploadAndSyncUnsafeDestination(t *testing.T) {
	c, remoteRoot := connect(t)
	ctx := context.Background()
	unsafeDir := filepath.Join(remoteRoot, "shared")
	must(t, os.MkdirAll(unsafeDir, 0o755))
	must(t, os.Chmod(unsafeDir, 0o777))
	t.Cleanup(func() { _ = os.Chmod(unsafeDir, 0o755) })

	src := filepath.Join(t.TempDir(), "f.txt")
	mustWrite(t, src, "x")
	if _, err := c.UploadPath(ctx, src, unsafeDir, TransferOptions{}); !errors.Is(err, ErrUnsafeDestination) {
		t.Fatalf("upload into 0777 dir err = %v", err)
	}
	if _, err := c.UploadPath(ctx, src, filepath.Join(unsafeDir, "f.txt"), TransferOptions{}); !errors.Is(err, ErrUnsafeDestination) {
		t.Fatalf("upload into 0777 parent err = %v", err)
	}
	localDir := t.TempDir()
	mustWrite(t, filepath.Join(localDir, "a.txt"), "a")
	if _, err := c.SyncDir(ctx, localDir, unsafeDir, false, TransferOptions{}); !errors.Is(err, ErrUnsafeDestination) {
		t.Fatalf("sync into 0777 dir err = %v", err)
	}

	// Nested world-writable non-sticky subdirectory is rejected by both UploadPath and SyncDir.
	safeParent, nestedLocal := filepath.Join(remoteRoot, "safe"), t.TempDir()
	mustWrite(t, filepath.Join(nestedLocal, "sub", "f.txt"), "x")
	for _, dir := range []string{filepath.Join(safeParent, "sub"), filepath.Join(safeParent, filepath.Base(nestedLocal), "sub")} {
		must(t, os.MkdirAll(dir, 0o755))
		must(t, os.Chmod(dir, 0o777))
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	}
	if _, err := c.UploadPath(ctx, nestedLocal, safeParent, TransferOptions{}); !errors.Is(err, ErrUnsafeDestination) {
		t.Fatalf("upload into nested 0777 subdir err = %v", err)
	}
	if _, err := c.SyncDir(ctx, nestedLocal, safeParent, false, TransferOptions{}); !errors.Is(err, ErrUnsafeDestination) {
		t.Fatalf("sync into nested 0777 subdir err = %v", err)
	}

	// Sticky world-writable directory (like /tmp) is allowed.
	must(t, os.Chmod(unsafeDir, 0o777|fs.ModeSticky))
	if _, err := c.UploadPath(ctx, src, unsafeDir, TransferOptions{}); err != nil {
		t.Fatalf("sticky dir upload: %v", err)
	}
}

func TestUploadPathWithoutPosixRename(t *testing.T) {
	c, remoteRoot := connect(t)
	noPosixRename = true
	t.Cleanup(func() { noPosixRename = false })

	ctx, src, dst := context.Background(), filepath.Join(t.TempDir(), "f.txt"), filepath.Join(remoteRoot, "f.txt")
	mustWrite(t, src, "v1")
	if _, err := c.UploadPath(ctx, src, dst, TransferOptions{}); err != nil {
		t.Fatalf("initial non-posix upload: %v", err)
	}
	mustWrite(t, src, "v2")
	if _, err := c.UploadPath(ctx, src, dst, TransferOptions{}); err != nil {
		t.Fatalf("overwrite non-posix upload: %v", err)
	}
	assertContent(t, dst, "v2")
	if ents, err := os.ReadDir(remoteRoot); err != nil || len(ents) != 1 || ents[0].Name() != "f.txt" {
		t.Fatalf("leftovers after non-posix overwrite: %v %v", ents, err)
	}
}

func TestSyncDirSymlinkSubdirReplaced(t *testing.T) {
	c, remoteRoot := connect(t)
	ctx, localTree, outside := context.Background(), t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(localTree, "sub", "inner.txt"), "inner")
	remoteTree := filepath.Join(remoteRoot, "tree")
	must(t, os.MkdirAll(remoteTree, 0o755))
	if os.Symlink(outside, filepath.Join(remoteTree, "sub")) != nil {
		t.Skip("symlinks unavailable")
	}
	if _, err := c.SyncDir(ctx, localTree, remoteTree, true, TransferOptions{}); err != nil {
		t.Fatalf("sync over symlink subdir: %v", err)
	}
	if fi, err := os.Lstat(filepath.Join(remoteTree, "sub")); err != nil || fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
		t.Fatalf("sub should be a real directory: %v %v", fi, err)
	}
	assertContent(t, filepath.Join(remoteTree, "sub", "inner.txt"), "inner")
	if _, err := os.Stat(filepath.Join(outside, "inner.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file escaped symlink subdir: %v", err)
	}
}

// memServer is a client of an SFTP server in memory, which holds any
// name and keeps nothing on this computer's disk.
func memServer(t *testing.T, edit func(*sftp.Handlers)) *Client {
	t.Helper()
	r, _ := queueServer(t)
	h := sftp.InMemHandler()
	if edit != nil {
		edit(&h)
	}
	r.srv.SFTPHandlers = func() sftp.Handlers { return h }
	c, err := r.get(t.Context())
	must(t, err)
	return c
}

func remoteWrite(t *testing.T, c *Client, p, s string) {
	t.Helper()
	must(t, c.c.MkdirAll(path.Dir(p)))
	f, err := c.c.Create(p)
	must(t, err)
	_, err = f.Write([]byte(s))
	must(t, err)
	must(t, f.Close())
}

func TestSyncDirNonUTF8RemoteName(t *testing.T) {
	const gbk = "\xd6\xd0\xce\xc4"
	c, local := memServer(t, nil), t.TempDir()
	mustWrite(t, filepath.Join(local, "a.txt"), "a")
	remoteWrite(t, c, "/app/"+gbk+"/"+gbk+".txt", "old")
	opts := TransferOptions{Filter: uploadfilter.Options{IgnoreSystemFiles: true, UseGitignore: true}}
	if sum, err := c.SyncDir(t.Context(), local, "/app", false, opts); err != nil || sum.Uploaded != 1 || sum.Deleted != 0 {
		t.Fatalf("sync: %+v %v", sum, err)
	}
	if sum, err := c.SyncDir(t.Context(), local, "/app", true, opts); err != nil || sum.Skipped != 1 || sum.Deleted != 2 {
		t.Fatalf("sync with delete: %+v %v", sum, err)
	}
}

func remoteNames(t *testing.T, c *Client, dir string) []string {
	t.Helper()
	fis, err := c.c.ReadDir(dir)
	must(t, err)
	var out []string
	for _, fi := range fis {
		out = append(out, fi.Name())
	}
	slices.Sort(out)
	return out
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

// The chosen folder may itself be a link: what it leads to goes up under
// the link's name, by the rules there, and a sync deletes nothing of it.
func TestTransferFromLinkedRoot(t *testing.T) {
	c, dir := memServer(t, nil), t.TempDir()
	mustWrite(t, filepath.Join(dir, "real", "a.txt"), "a")
	mustWrite(t, filepath.Join(dir, "real", "sub", "b.txt"), "b")
	mustWrite(t, filepath.Join(dir, "real", "sub", "b.tmp"), "b")
	mustWrite(t, filepath.Join(dir, "real", ".gitignore"), "*.tmp\n")
	link := filepath.Join(dir, "link")
	symlink(t, "real", link)
	opts := TransferOptions{Filter: uploadfilter.Options{UseGitignore: true}}
	must(t, c.c.Mkdir("/up"))
	if sum, err := c.UploadPath(t.Context(), link, "/up", opts); err != nil || sum.RemotePath != "/up/link" || sum.Files != 3 || sum.Skipped != 1 {
		t.Fatalf("upload: %+v %v", sum, err)
	}
	if sum, err := c.SyncDir(t.Context(), link, "/up/link", true, opts); err != nil || sum.Deleted != 0 || sum.Uploaded+sum.Skipped != 3 {
		t.Fatalf("sync: %+v %v", sum, err)
	}
	if got := remoteNames(t, c, "/up/link"); !slices.Equal(got, []string{".gitignore", "a.txt", "sub"}) {
		t.Fatalf("remote after sync: %q", got)
	}
}

// What is here but does not go up (a linked folder, a dangling link) is
// not missing here: a sync leaves its remote namesake and all below it.
func TestSyncDirKeepsWhatItSkipped(t *testing.T) {
	c, local, other := memServer(t, nil), t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(local, "sub", "a.txt"), "a")
	mustWrite(t, filepath.Join(other, "x"), "x")
	symlink(t, other, filepath.Join(local, "vendor"))
	symlink(t, other, filepath.Join(local, "sub", "deep"))
	symlink(t, filepath.Join(other, "gone"), filepath.Join(local, "config"))
	for _, p := range []string{"/app/vendor/lib/one", "/app/sub/deep/two", "/app/config", "/app/stale/x", "/app/sub/stale"} {
		remoteWrite(t, c, p, "remote")
	}
	sum, err := c.SyncDir(t.Context(), local, "/app", true, TransferOptions{})
	if err != nil || sum.Uploaded != 1 || sum.Deleted != 3 {
		t.Fatalf("sync: %+v %v", sum, err)
	}
	for _, p := range []string{"/app/vendor/lib/one", "/app/sub/deep/two", "/app/config", "/app/sub/a.txt"} {
		if _, err := c.c.Lstat(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	if got := remoteNames(t, c, "/app"); !slices.Equal(got, []string{"config", "sub", "vendor"}) {
		t.Fatalf("remote: %q", got)
	}
}

// A name that is not safe to act on is left, and so is its folder.
func TestSyncDirKeepsUnsafeRemoteName(t *testing.T) {
	c, local := memServer(t, nil), t.TempDir()
	mustWrite(t, filepath.Join(local, "a.txt"), "a")
	remoteWrite(t, c, `/app/old/x\y`, "remote")
	remoteWrite(t, c, "/app/old/z", "remote")
	if sum, err := c.SyncDir(t.Context(), local, "/app", true, TransferOptions{}); err != nil || sum.Uploaded != 1 || sum.Deleted != 1 {
		t.Fatalf("sync: %+v %v", sum, err)
	}
	if got := remoteNames(t, c, "/app/old"); !slices.Equal(got, []string{`x\y`}) {
		t.Fatalf("remote: %q", got)
	}
}

// homeLister is a server in memory whose sessions start in home, and
// whose realpath leaves links as they are, as some servers do.
type homeLister struct {
	sftp.FileLister
	home string
}

func (l homeLister) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	return l.FileLister.(sftp.LstatFileLister).Lstat(r)
}

func (l homeLister) Readlink(p string) (string, error) {
	return l.FileLister.(sftp.ReadlinkFileLister).Readlink(p)
}

func (l homeLister) RealPath(p string) (string, error) {
	if !path.IsAbs(p) {
		p = path.Join(l.home, p)
	}
	return path.Clean(p), nil
}

// Only ever run on a server in memory: a regression here empties it.
func TestSyncDirDeleteRefusesHomeAndRoot(t *testing.T) {
	c := memServer(t, func(h *sftp.Handlers) { h.FileList = homeLister{h.FileList, "/users/demo"} })
	remoteWrite(t, c, "/users/demo/keep", "keep")
	remoteWrite(t, c, "/users/demo/app/old", "old")
	remoteWrite(t, c, "/etc/conf", "keep")
	must(t, c.c.Symlink("/users/demo", "/alias"))
	must(t, c.c.Symlink("../../../alias", "/users/demo/app/up"))
	must(t, c.c.Symlink("/", "/users/demo/slash"))
	local := t.TempDir()
	mustWrite(t, filepath.Join(local, "a.txt"), "a")
	for _, dir := range []string{"/", "//", "/..", "~", "~/", ".", "./", "app/..", "~/app/..", "/users/demo", "/users/demo/",
		"/users", "/alias", "app/up", "slash", "slash/users"} {
		if sum, err := c.SyncDir(t.Context(), local, dir, true, TransferOptions{}); !errors.Is(err, ErrSyncDeleteTarget) {
			t.Errorf("sync to %q: %+v, %v", dir, sum, err)
		}
	}
	if got := remoteNames(t, c, "/users/demo"); !slices.Equal(got, []string{"app", "keep", "slash"}) {
		t.Fatalf("home after refusals: %q", got)
	}
	// A folder in it, or a sync that deletes nothing, is fine.
	if sum, err := c.SyncDir(t.Context(), local, "app", true, TransferOptions{}); err != nil || sum.Uploaded != 1 || sum.Deleted != 2 {
		t.Fatalf("sync below home: %+v %v", sum, err)
	}
	if sum, err := c.SyncDir(t.Context(), local, "app/new", true, TransferOptions{}); err != nil || sum.Uploaded != 1 {
		t.Fatalf("sync to a new folder: %+v %v", sum, err)
	}
	if sum, err := c.SyncDir(t.Context(), local, "~", false, TransferOptions{}); err != nil || sum.Uploaded != 1 || sum.Deleted != 0 {
		t.Fatalf("sync to home without delete: %+v %v", sum, err)
	}
	if got := remoteNames(t, c, "/etc"); !slices.Equal(got, []string{"conf"}) {
		t.Fatalf("outside home: %q", got)
	}
}

// gate stops a request at the server: the test learns it arrived, and
// ends the wait.
type gate struct {
	arrived, open, done chan struct{}
	once                sync.Once
}

func newGate(t *testing.T) *gate {
	g := &gate{arrived: make(chan struct{}), open: make(chan struct{}), done: make(chan struct{})}
	t.Cleanup(g.release)
	return g
}

func (g *gate) wait() {
	g.once.Do(func() { close(g.arrived) })
	<-g.open
}

func (g *gate) release() {
	select {
	case <-g.open:
	default:
		close(g.open)
	}
}

type gatedPut struct {
	sftp.FileWriter
	before func()
	made   chan struct{}
	write  func()
}

type gatedWriter struct {
	io.WriterAt
	write func()
}

func (w gatedWriter) WriteAt(b []byte, off int64) (int, error) {
	w.write()
	return w.WriterAt.WriteAt(b, off)
}

func (p gatedPut) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	if p.before != nil {
		p.before()
	}
	w, err := p.FileWriter.Filewrite(r)
	if p.made != nil {
		close(p.made)
	}
	if err == nil && p.write != nil {
		w = gatedWriter{w, p.write}
	}
	return w, err
}

type gatedCmd struct {
	sftp.FileCmder
	before func(*sftp.Request) error
	after  func(*sftp.Request)
}

func (c gatedCmd) Filecmd(r *sftp.Request) error {
	if c.before != nil {
		if err := c.before(r); err != nil {
			return err
		}
	}
	err := c.FileCmder.Filecmd(r)
	if c.after != nil {
		c.after(r)
	}
	return err
}

// A transfer cut while the server holds its request, its channel closed
// with it, leaves the folder as it was: no copy, and the old file there.
func TestUploadCancelLeavesNothing(t *testing.T) {
	const file = "/d/f.txt"
	for name, tc := range map[string]struct {
		noPosix, old, late bool
		gate               func(h *sftp.Handlers, g *gate)
		want               string
	}{
		"writing": {gate: func(h *sftp.Handlers, g *gate) { h.FilePut = gatedPut{FileWriter: h.FilePut, write: g.wait} }},
		"writing over a file": {old: true, want: "old",
			gate: func(h *sftp.Handlers, g *gate) { h.FilePut = gatedPut{FileWriter: h.FilePut, write: g.wait} }},
		// The server makes the copy only after the channel is gone.
		"creating": {late: true, gate: func(h *sftp.Handlers, g *gate) {
			h.FilePut = gatedPut{FileWriter: h.FilePut, before: func() { g.wait(); time.Sleep(100 * time.Millisecond) }, made: g.done}
		}},
		"old file aside": {noPosix: true, old: true, want: "old", gate: func(h *sftp.Handlers, g *gate) {
			h.FileCmd = gatedCmd{FileCmder: h.FileCmd, before: func(r *sftp.Request) error {
				if r.Method == "Rename" && r.Target == file && tempRe.MatchString(path.Base(r.Filepath)) && !backupRe.MatchString(path.Base(r.Filepath)) {
					g.wait()
					return sftp.ErrSSHFxFailure
				}
				return nil
			}}
		}},
		"new file in place": {noPosix: true, old: true, want: "new", gate: func(h *sftp.Handlers, g *gate) {
			h.FileCmd = gatedCmd{FileCmder: h.FileCmd, after: func(r *sftp.Request) {
				if r.Method == "Rename" && r.Target == file {
					g.wait()
				}
			}}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			noPosixRename = tc.noPosix
			t.Cleanup(func() { noPosixRename = false })
			g, armed := newGate(t), sftp.InMemHandler()
			plain := armed
			tc.gate(&armed, g)
			r, _ := queueServer(t)
			r.srv.SFTPHandlers = func() sftp.Handlers { return plain }
			look, err := r.get(t.Context())
			must(t, err)
			must(t, look.c.Mkdir("/d"))
			if tc.old {
				remoteWrite(t, look, file, "old")
			}
			var gated atomic.Bool
			gated.Store(true)
			r.srv.SFTPHandlers = func() sftp.Handlers {
				if gated.CompareAndSwap(true, false) {
					return armed
				}
				return plain
			}
			c, err := NewContext(t.Context(), look.conn)
			must(t, err)
			src := filepath.Join(t.TempDir(), "f.txt")
			mustWrite(t, src, "new")

			ctx, cancel := context.WithCancel(t.Context())
			context.AfterFunc(ctx, func() { c.Close(); g.release() })
			go func() { <-g.arrived; cancel() }()
			if _, err := c.UploadPath(ctx, src, file, TransferOptions{}); !errors.Is(err, context.Canceled) {
				t.Fatalf("upload = %v, want canceled", err)
			}
			if tc.late {
				<-g.done
			}
			var want []string
			if tc.want != "" {
				want = []string{"f.txt"}
				if got, _, err := look.ReadFile(file); err != nil || string(got) != tc.want {
					t.Errorf("%s = %q %v, want %q", file, got, err, tc.want)
				}
			}
			if got := remoteNames(t, look, "/d"); !slices.Equal(got, want) {
				t.Errorf("remote folder: %q, want %q", got, want)
			}
		})
	}
}

// A server that stopped answering cannot hold a canceled transfer.
func TestUploadCancelCleanupIsBounded(t *testing.T) {
	old := cleanupWait
	cleanupWait = 200 * time.Millisecond
	t.Cleanup(func() { cleanupWait = old })
	g := newGate(t)
	c := memServer(t, func(h *sftp.Handlers) {
		h.FilePut = gatedPut{FileWriter: h.FilePut, write: g.wait}
		h.FileCmd = gatedCmd{FileCmder: h.FileCmd, before: func(r *sftp.Request) error {
			if r.Method == "Remove" {
				g.wait()
			}
			return nil
		}}
	})
	src := filepath.Join(t.TempDir(), "f.txt")
	mustWrite(t, src, "new")
	ctx, cancel := context.WithCancel(t.Context())
	context.AfterFunc(ctx, func() { c.Close() })
	go func() { <-g.arrived; cancel() }()
	start := time.Now()
	if _, err := c.UploadPath(ctx, src, "/f.txt", TransferOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("upload = %v, want canceled", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("a silent server held the transfer for %v", d)
	}
}

// Whatever way leads there, the protected folder is neither read nor
// written, and a sync takes nothing of it for missing.
func TestTransferLeavesProtectedFolder(t *testing.T) {
	c, home := memServer(t, nil), t.TempDir()
	data := filepath.Join(home, "conf", "SSHYard")
	mustWrite(t, filepath.Join(data, "settings.json"), "private")
	mustWrite(t, filepath.Join(data, "sub", "log"), "private")
	mustWrite(t, filepath.Join(home, "conf", "other"), "fine")
	links := t.TempDir()
	symlink(t, data, filepath.Join(links, "data"))
	symlink(t, filepath.Join(data, "sub"), filepath.Join(links, "sub"))
	symlink(t, filepath.Join(home, "conf"), filepath.Join(links, "conf"))
	symlink(t, filepath.Join(data, "settings.json"), filepath.Join(home, "conf", "alias"))
	opts := TransferOptions{Protected: filepath.Join(links, "data")}
	remoteWrite(t, c, "/r/settings.json", "planted")

	inside := []string{data, filepath.Join(data, "settings.json"), filepath.Join(data, "sub"), filepath.Join(links, "data"), filepath.Join(links, "data", "settings.json"),
		filepath.Join(links, "sub"), filepath.Join(links, "sub", "log"), filepath.Join(links, "conf", "SSHYard", "sub"), filepath.Join(home, "conf", "alias"),
		filepath.Join(home, "conf", "x", "..", "SSHYard")}
	if _, err := os.Stat(filepath.Join(home, "conf", "sshyard")); err == nil {
		inside = append(inside, filepath.Join(home, "conf", "sshyard", "settings.json")) // a file system that ignores case
	}
	for _, p := range inside {
		if _, err := c.UploadPath(t.Context(), p, "/stolen", opts); !errors.Is(err, ErrProtectedPath) {
			t.Errorf("upload %s: %v", p, err)
		}
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			if _, err := c.SyncDir(t.Context(), p, "/stolen", false, opts); !errors.Is(err, ErrProtectedPath) {
				t.Errorf("sync %s: %v", p, err)
			}
		}
		if _, err := c.DownloadPath(t.Context(), "/r/settings.json", p, opts); err == nil {
			t.Errorf("download into %s succeeded", p)
		}
	}
	for _, p := range []string{filepath.Join(data, "new"), filepath.Join(data, "sub", "new")} {
		if _, err := c.DownloadPath(t.Context(), "/r/settings.json", p, opts); !errors.Is(err, ErrProtectedPath) {
			t.Errorf("download to %s: %v", p, err)
		}
	}
	if got := remoteNames(t, c, "/"); !slices.Equal(got, []string{"r"}) {
		t.Fatalf("remote after refusals: %q", got)
	}

	// A tree around it goes up without it.
	remoteWrite(t, c, "/up/conf/SSHYard/keep", "remote")
	if sum, err := c.UploadPath(t.Context(), filepath.Join(home, "conf"), "/tree", opts); err != nil || sum.Files != 1 || sum.Skipped != 2 {
		t.Fatalf("upload around it: %+v %v", sum, err)
	}
	if got := remoteNames(t, c, "/tree"); !slices.Equal(got, []string{"other"}) {
		t.Fatalf("uploaded: %q", got)
	}
	if sum, err := c.SyncDir(t.Context(), home, "/up", true, opts); err != nil || sum.Uploaded != 1 || sum.Deleted != 0 {
		t.Fatalf("sync around it: %+v %v", sum, err)
	}
	if got := remoteNames(t, c, "/up/conf/SSHYard"); !slices.Equal(got, []string{"keep"}) {
		t.Fatalf("synced: %q", got)
	}

	// A download that would merge into it writes nothing at all.
	remoteWrite(t, c, "/m/conf/a", "new")
	remoteWrite(t, c, "/m/conf/SSHYard/settings.json", "planted")
	if _, err := c.DownloadPath(t.Context(), "/m/conf", home, opts); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("download over it: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "conf", "a")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a refused download wrote: %v", err)
	}
	assertContent(t, filepath.Join(data, "settings.json"), "private")
	if ents, err := os.ReadDir(data); err != nil || len(ents) != 2 {
		t.Fatalf("protected folder: %v %v", ents, err)
	}
	if _, err := c.DownloadPath(t.Context(), "/r/settings.json", filepath.Join(home, "conf", "beside"), opts); err != nil {
		t.Fatalf("download beside it: %v", err)
	}
}

func TestUploadPathSCP(t *testing.T) {
	c, remoteRoot := connectNoSFTP(t)
	ctx, src := context.Background(), filepath.Join(t.TempDir(), "secret.txt")
	mustWrite(t, src, "scp-secret")
	mode, dst := fs.FileMode(0o600), filepath.Join(remoteRoot, "secret.txt")
	if _, err := c.UploadPath(ctx, src, dst, TransferOptions{UploadMode: &mode}); err != nil {
		t.Fatalf("SCP upload: %v", err)
	}
	if fi, err := os.Stat(dst); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("SCP mode = %v %v, want 0600", fi, err)
	}
	localDir := t.TempDir()
	mustWrite(t, filepath.Join(localDir, "collide"), "file")
	remoteDir := filepath.Join(remoteRoot, "dir-collision")
	collideDir := filepath.Join(remoteDir, filepath.Base(localDir), "collide")
	must(t, os.MkdirAll(collideDir, 0o755))
	if _, err := c.UploadPath(ctx, localDir, remoteDir, TransferOptions{}); !errors.Is(err, ErrDstIsDir) {
		t.Fatalf("SCP colliding dir err = %v, want ErrDstIsDir", err)
	}
	if entries, err := os.ReadDir(collideDir); err != nil || len(entries) != 0 {
		t.Fatalf("SCP collision polluted dir: %v %v", entries, err)
	}
	dlDst := filepath.Join(t.TempDir(), "secret.txt")
	if sum, err := c.DownloadPath(ctx, dst, dlDst, TransferOptions{}); err != nil || sum.Files != 1 {
		t.Fatalf("SCP download: %+v %v", sum, err)
	}
	assertContent(t, dlDst, "scp-secret")
	syncDst := filepath.Join(remoteRoot, "scp-sync")
	if sum, err := c.SyncDir(ctx, localDir, syncDst, true, TransferOptions{}); err != nil || sum.Uploaded != 1 {
		t.Fatalf("SCP sync: %+v %v", sum, err)
	}
	assertContent(t, filepath.Join(syncDst, "collide"), "file")
}
