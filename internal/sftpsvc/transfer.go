package sftpsvc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/uploadfilter"
)

// TransferOptions configures UploadPath, SyncDir and DownloadPath: upload
// filtering, optional remote permission overrides, and a local folder that
// is neither read nor written.
type TransferOptions struct {
	Filter     uploadfilter.Options
	UploadMode *fs.FileMode
	Protected  string
}

// TransferSummary reports the totals of a completed UploadPath or DownloadPath.
// Dirs counts all directories processed (including existing ones), and Skipped
// counts filtered, non-regular, unsafe-named, or unfollowed symlink entries.
type TransferSummary struct {
	LocalPath  string `json:"local_path"`
	RemotePath string `json:"remote_path"`
	Files      int    `json:"files"`
	Dirs       int    `json:"dirs"`
	Bytes      int64  `json:"bytes"`
	Skipped    int    `json:"skipped,omitempty"`
}

// SyncSummary reports the totals of a completed SyncDir.
// Dirs counts newly created remote directories, and Skipped counts unchanged
// files skipped by timestamp/size comparison.
type SyncSummary struct {
	LocalDir  string `json:"local_dir"`
	RemoteDir string `json:"remote_dir"`
	Uploaded  int    `json:"uploaded"`
	Skipped   int    `json:"skipped"`
	Deleted   int    `json:"deleted"`
	Dirs      int    `json:"dirs"`
	Bytes     int64  `json:"bytes"`
}

type ctxIO struct {
	ctx context.Context
	r   io.Reader
	w   io.Writer
}

func (c ctxIO) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (c ctxIO) Write(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.w.Write(p)
}

func ctxOrErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func doCtx(ctx context.Context, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := withCtx(ctx, func() (struct{}, error) { return struct{}{}, fn() })
	return err
}

// cleanupWait bounds the tidying up after a transfer that ended early: a
// disconnect and the app's close wait for it.
var cleanupWait = 3 * time.Second

// tidy runs undo, which clears away what a transfer that ended early left
// on the server. Once ctx ended or c's channel did (its owner may have
// closed it to interrupt a stalled request), undo runs on a channel of its
// own, a few times: what the old one sent last may take effect after.
func (c *Client) tidy(ctx context.Context, undo func(*Client) error) {
	if ctx.Err() == nil {
		if err := undo(c); err == nil || ctx.Err() == nil && !channelLost(err) {
			return
		}
	}
	tctx, cancel := context.WithTimeout(context.Background(), cleanupWait)
	defer cancel()
	sub, err := c.newOperation(tctx)
	if err != nil {
		return
	}
	// Closing waits for the server's answer, which a silent one never gives.
	defer func() { go sub.Close() }()
	for wait := 50 * time.Millisecond; wait < time.Second; wait *= 2 {
		if doCtx(tctx, func() error { return undo(sub) }) == nil {
			return
		}
		select {
		case <-tctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (c *Client) statCtx(ctx context.Context, p string, follow bool) (fs.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fn := c.c.Lstat
	if follow {
		fn = c.c.Stat
	}
	return withCtx(ctx, func() (fs.FileInfo, error) { return fn(p) })
}

func (c *Client) resolveRemotePath(ctx context.Context, p string) (string, bool, error) {
	if p == "" || strings.ContainsRune(p, 0) {
		return "", false, errors.New("sftp: invalid remote path")
	}
	wantsDir := strings.HasSuffix(p, "/")
	if p == "~" || strings.HasPrefix(p, "~/") || !path.IsAbs(p) {
		home, err := withCtx(ctx, c.Home)
		if err != nil {
			return "", false, err
		}
		if p == "~" {
			return path.Clean(home), true, nil
		}
		return path.Join(home, strings.TrimPrefix(p, "~/")), wantsDir, nil
	}
	clean := path.Clean(p)
	return clean, wantsDir && clean != "/", nil
}

// ErrSyncDeleteTarget: a sync that deletes was pointed at the server's
// root, or at a folder that is or holds the user's home.
var ErrSyncDeleteTarget = errors.New("sftp: refusing to sync with delete into the root folder or a folder that is or contains the user's home; choose a dedicated folder")

// checkSyncDelete refuses a dir whose cleaning out would take the root or
// the user's home with it, however dir names them. Case is ignored, as
// some servers do.
func (c *Client) checkSyncDelete(ctx context.Context, dir string) error {
	home, err := withCtx(ctx, c.Home)
	if err != nil {
		return err
	}
	realDir, err := c.followRemote(ctx, dir)
	if err != nil {
		return err
	}
	realHome, err := c.followRemote(ctx, home)
	if err != nil {
		return err
	}
	for _, d := range []string{dir, realDir} {
		for _, h := range []string{home, realHome} {
			if RemoteWithin(strings.ToLower(d), strings.ToLower(h)) {
				return fmt.Errorf("%w: %s", ErrSyncDeleteTarget, dir)
			}
		}
	}
	return nil
}

// followRemote is the absolute path p with the links in it followed, by
// the server and then one by one: some servers' realpath leaves them.
func (c *Client) followRemote(ctx context.Context, p string) (string, error) {
	if real, err := withCtx(ctx, func() (string, error) { return c.c.RealPath(p) }); err == nil && path.IsAbs(real) {
		p = real
	}
	cur, rest := "/", strings.Split(p, "/")
	for links := 0; len(rest) > 0; {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		next := path.Join(cur, rest[0])
		rest = rest[1:]
		fi, err := c.statCtx(ctx, next, false)
		if errors.Is(err, fs.ErrNotExist) {
			return path.Join(append([]string{next}, rest...)...), nil
		}
		if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
			cur = next // one that cannot be looked at is taken as named
			continue
		}
		if links++; links > 40 {
			return "", fmt.Errorf("%s: too many links", p)
		}
		to, err := withCtx(ctx, func() (string, error) { return c.c.ReadLink(next) })
		if err != nil {
			return "", err
		}
		if path.IsAbs(to) {
			cur = "/"
		}
		rest = append(strings.Split(to, "/"), rest...)
	}
	return cur, nil
}

type destSpec struct {
	side        string
	join        func(...string) string
	dir         func(string) string
	stat, lstat func(string) (fs.FileInfo, error)
	checkBase   func(string) error
	checkDir    func(fs.FileInfo) error
	rejectSym   bool
}

func (c *Client) remoteDest(ctx context.Context) destSpec {
	return destSpec{
		side: "remote", join: path.Join, dir: path.Dir, checkBase: RemoteName,
		stat:  func(p string) (fs.FileInfo, error) { return c.statCtx(ctx, p, true) },
		lstat: func(p string) (fs.FileInfo, error) { return c.statCtx(ctx, p, false) },
		checkDir: func(fi fs.FileInfo) error {
			if UnsafeDestinationMode(fi.Mode()) {
				return ErrUnsafeDestination
			}
			return nil
		},
	}
}

func checkParentDir(parent string, d destSpec) error {
	pfi, err := d.stat(parent)
	if err != nil {
		return fmt.Errorf("sftp: %s parent directory %s: %w", d.side, parent, err)
	}
	if !pfi.IsDir() {
		return fmt.Errorf("sftp: %s parent %s is not a directory", d.side, parent)
	}
	if d.checkDir != nil {
		return d.checkDir(pfi)
	}
	return nil
}

// resolveDest applies scp destination rules and checks parent/directory safety.
func resolveDest(srcIsDir, wantsDir bool, cleanDst, base string, d destSpec) (string, bool, error) {
	dfi, err := d.stat(cleanDst)
	switch {
	case err == nil && dfi.IsDir():
		if d.checkDir != nil {
			if err := d.checkDir(dfi); err != nil {
				return "", false, err
			}
		}
		if err := d.checkBase(base); err != nil {
			return "", false, fmt.Errorf("sftp: %w", err)
		}
		target := d.join(cleanDst, base)
		if tfi, terr := d.lstat(target); terr == nil {
			isSym := tfi.Mode()&fs.ModeSymlink != 0
			switch {
			case isSym && (srcIsDir || d.rejectSym):
				return "", false, ErrUnsafePath
			case !srcIsDir && !isSym && tfi.IsDir():
				return "", false, ErrDstIsDir
			case srcIsDir && !tfi.IsDir():
				return "", false, fmt.Errorf("sftp: %s path %s exists and is not a directory", d.side, target)
			case srcIsDir && d.checkDir != nil:
				if err := d.checkDir(tfi); err != nil {
					return "", false, err
				}
			}
		} else if !errors.Is(terr, fs.ErrNotExist) {
			return "", false, terr
		}
		return target, true, nil
	case err == nil:
		if srcIsDir {
			return "", false, fmt.Errorf("sftp: %s path %s exists and is not a directory", d.side, cleanDst)
		}
		if d.checkDir != nil {
			return cleanDst, false, checkParentDir(d.dir(cleanDst), d)
		}
		return cleanDst, false, nil
	case errors.Is(err, fs.ErrNotExist):
		if !srcIsDir && wantsDir {
			return "", false, fmt.Errorf("sftp: %s directory %s: %w", d.side, cleanDst, fs.ErrNotExist)
		}
		return cleanDst, false, checkParentDir(d.dir(cleanDst), d)
	default:
		return "", false, err
	}
}

// ensureRemoteDir creates remoteDir if missing and refuses non-directories,
// world-writable non-sticky directories, and (with rejectSymlink) symlinks.
func (c *Client) ensureRemoteDir(ctx context.Context, remoteDir string, rejectSymlink bool) (bool, error) {
	fi, err := c.statCtx(ctx, remoteDir, !rejectSymlink)
	switch {
	case err == nil && rejectSymlink && fi.Mode()&fs.ModeSymlink != 0:
		return false, ErrUnsafePath
	case err == nil && !fi.IsDir():
		return false, fmt.Errorf("sftp: remote path %s exists and is not a directory", remoteDir)
	case err == nil && UnsafeDestinationMode(fi.Mode()):
		return false, ErrUnsafeDestination
	case err == nil:
		return false, nil
	case errors.Is(err, fs.ErrNotExist):
		return true, doCtx(ctx, func() error { return c.c.Mkdir(remoteDir) })
	default:
		return false, err
	}
}

// uploadUndo is what an upload that ended early has to undo.
type uploadUndo struct {
	tmp, file string
	// made says the server answered that tmp was created.
	made bool
	// aside is where the old file was moved to, or was about to be.
	aside string
}

// run removes the copy, and puts the old file back unless the new one is
// in its place.
func (u uploadUndo) run(c *Client) error {
	if u.aside != "" {
		_, ferr := c.c.Lstat(u.file)
		_, terr := c.c.Lstat(u.tmp)
		switch {
		case errors.Is(ferr, fs.ErrNotExist):
			if err := c.c.Rename(u.aside, u.file); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		case ferr != nil:
			return ferr
		case errors.Is(terr, fs.ErrNotExist):
			_ = c.c.Remove(u.aside)
		}
	}
	err := c.c.Remove(u.tmp)
	if u.made && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// replaceRemoteFile moves tmp onto remoteFile without following a symlink.
// Without posix-rename@openssh.com, the old file is moved to aside, its
// backupName, so ListUnfinished/Restore can recover it if interrupted;
// aside is empty where that is not needed. The caller undoes a failure
// (uploadUndo).
func (c *Client) replaceRemoteFile(ctx context.Context, tmp, remoteFile, aside string) error {
	if c.posixRename() {
		return doCtx(ctx, func() error { return c.c.PosixRename(tmp, remoteFile) })
	}
	if aside == "" {
		return doCtx(ctx, func() error { return c.c.Rename(tmp, remoteFile) })
	}
	_ = doCtx(ctx, func() error { return c.c.Remove(aside) })
	if err := doCtx(ctx, func() error { return c.c.Rename(remoteFile, aside) }); err != nil {
		return err
	}
	now := time.Now()
	_ = doCtx(ctx, func() error { return c.c.Chtimes(aside, now, now) })
	if err := doCtx(ctx, func() error { return c.c.Rename(tmp, remoteFile) }); err != nil {
		return err
	}
	_ = doCtx(ctx, func() error { return c.c.Remove(aside) })
	return ctx.Err()
}

func (c *Client) uploadSingleFile(ctx context.Context, localFile, remoteFile string, fi fs.FileInfo, uploadMode *fs.FileMode) (int64, error) {
	exists := false
	if existing, err := c.statCtx(ctx, remoteFile, false); err == nil {
		if existing.Mode()&fs.ModeSymlink == 0 && existing.IsDir() {
			return 0, fmt.Errorf("sftp: %s: %w", remoteFile, ErrDstIsDir)
		}
		exists = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	src, err := os.Open(localFile)
	if err != nil {
		return 0, err
	}
	defer src.Close()

	mode := fi.Mode().Perm()
	if uploadMode != nil {
		mode = (*uploadMode).Perm()
	}
	tmp := tempName(remoteFile)
	undo := uploadUndo{tmp: tmp, file: remoteFile}
	dst, err := c.c.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		if ctx.Err() != nil || channelLost(err) {
			c.tidy(ctx, undo.run) // unanswered: it may be there all the same
		}
		return 0, ctxOrErr(ctx, err)
	}
	undo.made = true
	done := false
	defer func() {
		if !done {
			c.tidy(ctx, undo.run)
		}
	}()

	// Best-effort restrict to 0600 before streaming on SFTP; a failed final
	// chmod is fatal only with explicit UploadMode. On scpfs, scp -t runs on
	// Close with C0644 so chmod runs after Close.
	if !c.scp {
		_ = doCtx(ctx, func() error { return dst.Chmod(0o600) })
	}
	n, err := dst.ReadFromWithConcurrency(ctxIO{ctx: ctx, r: src}, 0)
	if !c.scp && err == nil {
		if cerr := doCtx(ctx, func() error { return dst.Chmod(mode) }); cerr != nil && uploadMode != nil {
			_ = dst.Close()
			return 0, ctxOrErr(ctx, fmt.Errorf("sftp: chmod %s to %04o: %w", remoteFile, mode, cerr))
		}
	}
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, ctxOrErr(ctx, err)
	}
	if c.scp {
		if cerr := doCtx(ctx, func() error { return c.c.Chmod(tmp, mode) }); cerr != nil && uploadMode != nil {
			return 0, ctxOrErr(ctx, fmt.Errorf("sftp: chmod %s to %04o: %w", remoteFile, mode, cerr))
		}
	}
	if mod := fi.ModTime().Truncate(time.Second); !missingTime(mod) {
		_ = doCtx(ctx, func() error { return c.c.Chtimes(tmp, mod, mod) })
	}
	if exists && !c.posixRename() {
		undo.aside = backupName(remoteFile)
	}
	if err := c.replaceRemoteFile(ctx, tmp, remoteFile, undo.aside); err != nil {
		return 0, ctxOrErr(ctx, err)
	}
	done = true
	return n, nil
}

func (c *Client) downloadSingleFile(ctx context.Context, root localDestination, remoteFile, localFile string, rfi fs.FileInfo) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if existing, err := root.stat(localFile); err == nil {
		if existing.Mode()&fs.ModeSymlink != 0 {
			return 0, ErrUnsafePath
		}
		if existing.IsDir() {
			return 0, fmt.Errorf("sftp: %s: %w", localFile, ErrDstIsDir)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	src, err := c.c.Open(remoteFile)
	if err != nil {
		return 0, ctxOrErr(ctx, err)
	}
	defer src.Close()
	if rfi == nil {
		if rfi, err = withCtx(ctx, src.Stat); err != nil {
			return 0, ctxOrErr(ctx, err)
		}
	}
	tmpName := newPartName(localFile, false)
	tmp, err := root.create(tmpName, false)
	if err != nil {
		return 0, err
	}
	n, err := src.WriteTo(ctxIO{ctx: ctx, w: tmp})
	if err == nil {
		if osf, ok := tmp.(*os.File); ok {
			_ = osf.Chmod(LocalMode(rfi.Mode()))
			if !missingTime(rfi.ModTime()) {
				_ = setFileTimes(osf, rfi.ModTime())
			}
		}
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.rename(tmpName, localFile)
	}
	if err != nil {
		_ = root.remove(tmpName)
		return 0, ctxOrErr(ctx, err)
	}
	return n, nil
}

type localFileEntry struct {
	rel, absPath string
	fi           fs.FileInfo
	st           Stamp
}

type localScanResult struct {
	dirs    []string
	files   []localFileEntry
	skipped int
	// kept are the entries that are here but do not go up (a linked
	// folder, a dangling link, a device). Those the filter leaves out are
	// not among them: it judges the remote side too.
	kept map[string]bool
}

// keeps says rel is, or is inside, an entry that is here but did not go
// up: its remote namesake is not extra.
func (s localScanResult) keeps(rel string) bool {
	for ; rel != "."; rel = path.Dir(rel) {
		if s.kept[rel] {
			return true
		}
	}
	return false
}

func scanLocalDir(ctx context.Context, cleanLocal string, filter *uploadfilter.Filter, guard localGuard, initialCount int) (localScanResult, error) {
	res := localScanResult{kept: map[string]bool{}}
	leave := func(rel string) error {
		res.skipped++
		res.kept[rel] = true
		return nil
	}
	count := initialCount
	// WalkDir does not enter a root that is a link unless a separator ends
	// it. An empty scan would have a sync delete all there is.
	root := cleanLocal
	if !os.IsPathSeparator(root[len(root)-1]) {
		root += string(filepath.Separator)
	}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || ctx.Err() != nil {
			return ctxOrErr(ctx, werr)
		}
		rel, err := filepath.Rel(cleanLocal, p)
		if err != nil {
			return err
		}
		if rel == "." {
			if !d.IsDir() {
				return fmt.Errorf("sftp: %s is not a directory", cleanLocal)
			}
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if skip, err := filter.Skip(relSlash, d.IsDir()); err != nil || skip {
			if skip {
				res.skipped++
				if d.IsDir() {
					return fs.SkipDir
				}
			}
			return err
		}
		depth := strings.Count(relSlash, "/")
		if d.IsDir() {
			depth++
		}
		if depth >= PlanMaxDepth {
			return fmt.Errorf("sftp: %s: %w (over %d)", p, ErrPlanTooDeep, PlanMaxDepth)
		}
		if count++; count > PlanMaxEntries {
			return fmt.Errorf("sftp: %s: %w (over %d)", p, ErrPlanTooLarge, PlanMaxEntries)
		}
		if d.IsDir() && d.Type()&fs.ModeSymlink == 0 {
			if fi, err := d.Info(); err != nil {
				return err
			} else if guard.is(fi) {
				_ = leave(relSlash)
				return fs.SkipDir
			}
			res.dirs = append(res.dirs, relSlash)
			return nil
		}
		var fi fs.FileInfo
		if d.Type()&fs.ModeSymlink != 0 {
			if fi, err = os.Stat(p); err != nil || fi.IsDir() || !fi.Mode().IsRegular() {
				return leave(relSlash)
			}
			if err := guard.check(p); errors.Is(err, ErrProtectedPath) {
				return leave(relSlash)
			} else if err != nil {
				return err
			}
		} else if fi, err = d.Info(); err != nil {
			return err
		} else if !fi.Mode().IsRegular() {
			return leave(relSlash)
		}
		res.files = append(res.files, localFileEntry{rel: relSlash, absPath: p, fi: fi, st: stamp(fi)})
		return nil
	})
	return res, err
}

func (c *Client) uploadScanned(ctx context.Context, dst string, scan localScanResult, opts TransferOptions, countAllDirs bool, skip func(localFileEntry) bool) (files, dirs, skipped int, bytes int64, err error) {
	// Re-verify every subdirectory right before uploading into it so neither a
	// swapped symlink nor a world-writable non-sticky directory is trusted.
	for _, rel := range scan.dirs {
		created, err := c.ensureRemoteDir(ctx, path.Join(dst, rel), true)
		if err != nil {
			return 0, 0, 0, 0, err
		}
		if countAllDirs || created {
			dirs++
		}
	}
	for _, lf := range scan.files {
		if skip != nil && skip(lf) {
			skipped++
			continue
		}
		n, err := c.uploadSingleFile(ctx, lf.absPath, path.Join(dst, lf.rel), lf.fi, opts.UploadMode)
		if err != nil {
			return 0, 0, 0, 0, err
		}
		files++
		bytes += n
	}
	return files, dirs, skipped, bytes, nil
}

// UploadPath copies a local file or directory to remotePath following scp
// destination rules.
func (c *Client) UploadPath(ctx context.Context, localPath, remotePath string, opts TransferOptions) (TransferSummary, error) {
	if err := ctx.Err(); err != nil {
		return TransferSummary{}, err
	}
	cleanLocal := filepath.Clean(localPath)
	lfi, err := os.Stat(cleanLocal)
	if err != nil {
		return TransferSummary{}, err
	}
	if !lfi.IsDir() && !lfi.Mode().IsRegular() {
		return TransferSummary{}, errNotRegular
	}
	guard, err := guardLocal(opts.Protected)
	if err != nil {
		return TransferSummary{}, err
	}
	if err := guard.check(cleanLocal); err != nil {
		return TransferSummary{}, err
	}
	base := filepath.Base(cleanLocal)
	if base == "." || base == ".." {
		if abs, aerr := filepath.Abs(cleanLocal); aerr == nil {
			base = filepath.Base(abs)
		}
	}
	remoteResolved, wantsDir, err := c.resolveRemotePath(ctx, remotePath)
	if err != nil {
		return TransferSummary{}, err
	}
	dst, nested, err := resolveDest(lfi.IsDir(), wantsDir, remoteResolved, base, c.remoteDest(ctx))
	if err != nil {
		return TransferSummary{}, err
	}

	summary := TransferSummary{LocalPath: cleanLocal, RemotePath: dst}
	if !lfi.IsDir() {
		n, err := c.uploadSingleFile(ctx, cleanLocal, dst, lfi, opts.UploadMode)
		if err != nil {
			return TransferSummary{}, err
		}
		summary.Files, summary.Bytes = 1, n
		return summary, nil
	}
	scan, err := scanLocalDir(ctx, cleanLocal, uploadfilter.New(cleanLocal, opts.Filter), guard, 1)
	if err != nil {
		return TransferSummary{}, err
	}
	if _, err := c.ensureRemoteDir(ctx, dst, nested); err != nil {
		return TransferSummary{}, err
	}
	files, dirs, _, bytes, err := c.uploadScanned(ctx, dst, scan, opts, true, nil)
	if err != nil {
		return TransferSummary{}, err
	}
	summary.Files, summary.Dirs, summary.Bytes, summary.Skipped = files, dirs+1, bytes, scan.skipped
	return summary, nil
}

// DownloadPath copies a remote file or directory to localPath following scp
// destination rules, reusing planRemote for paged traversal and safety bounds.
func (c *Client) DownloadPath(ctx context.Context, remotePath, localPath string, opts TransferOptions) (TransferSummary, error) {
	if err := ctx.Err(); err != nil {
		return TransferSummary{}, err
	}
	remoteResolved, _, err := c.resolveRemotePath(ctx, remotePath)
	if err != nil {
		return TransferSummary{}, err
	}
	rfi, err := c.statCtx(ctx, remoteResolved, true)
	if err != nil {
		return TransferSummary{}, err
	}
	if !rfi.IsDir() && !rfi.Mode().IsRegular() {
		return TransferSummary{}, errNotRegular
	}
	base := path.Base(remoteResolved)
	wantsDir := len(localPath) > 0 && os.IsPathSeparator(localPath[len(localPath)-1])
	dst, nested, err := resolveDest(rfi.IsDir(), wantsDir, filepath.Clean(localPath), base, destSpec{
		side: "local", join: filepath.Join, dir: filepath.Dir,
		stat: os.Stat, lstat: os.Lstat, checkBase: SafeName, rejectSym: true,
	})
	if err != nil {
		return TransferSummary{}, err
	}
	guard, err := guardLocal(opts.Protected)
	if err != nil {
		return TransferSummary{}, err
	}
	if err := guard.check(dst); err != nil {
		return TransferSummary{}, err
	}
	root, err := destinationRoot(dst)
	if err != nil {
		return TransferSummary{}, err
	}
	defer root.root.Close()

	summary := TransferSummary{LocalPath: dst, RemotePath: remoteResolved}
	if !rfi.IsDir() {
		n, err := c.downloadSingleFile(ctx, root, remoteResolved, dst, rfi)
		if err != nil {
			return TransferSummary{}, err
		}
		summary.Files, summary.Bytes = 1, n
		return summary, nil
	}
	rootChecks := 0
	items, skips, err := c.planRemote(ctx, []string{remoteResolved}, planTarget{
		name: func(n string) error {
			if !nested && rootChecks < 2 {
				rootChecks++
				return nil
			}
			return SafeName(n)
		},
		dst: func(rel string) (string, error) {
			if rel == base {
				return dst, nil
			}
			return LocalPath(dst, strings.TrimPrefix(rel, base+"/"))
		},
		target: func(string) (Stamp, error) { return Stamp{}, nil },
	})
	if err != nil {
		return TransferSummary{}, err
	}
	for _, it := range items {
		if err := guard.check(it.Dst); err != nil {
			return TransferSummary{}, err
		}
	}
	summary.Skipped = len(skips)
	for _, it := range items {
		if it.IsDir {
			fi, err := root.stat(it.Dst)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				err = root.mkdirAll(it.Dst)
			case err == nil && fi.Mode()&fs.ModeSymlink != 0:
				err = ErrUnsafePath
			case err == nil && !fi.IsDir():
				err = fmt.Errorf("sftp: local path %s exists and is not a directory", it.Dst)
			}
			if err != nil {
				return TransferSummary{}, err
			}
			summary.Dirs++
			continue
		}
		if it.Source.kind&^fs.ModeSymlink != 0 {
			summary.Skipped++
			continue
		}
		n, err := c.downloadSingleFile(ctx, root, it.Src, it.Dst, nil)
		if err != nil {
			return TransferSummary{}, err
		}
		summary.Files++
		summary.Bytes += n
	}
	return summary, nil
}

type remoteSyncEntry struct {
	isDir, isSymlink bool
	st               Stamp
}

// walkRemoteSync lists remoteDir for SyncDir without following symlinks,
// pruning entries matched by filter and enforcing depth, count and loop limits.
func (c *Client) walkRemoteSync(ctx context.Context, rootDir string, filter *uploadfilter.Filter) (map[string]remoteSyncEntry, error) {
	out, seen, count := map[string]remoteSyncEntry{}, map[string]bool{}, 0
	pager, _ := c.openPager(ctx)
	defer func() {
		if pager != nil {
			pager.Close()
		}
	}()
	var walk func(rdir, prefix string, depth int) error
	walk = func(rdir, prefix string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth >= PlanMaxDepth {
			return fmt.Errorf("sftp: %s: %w (over %d)", rdir, ErrPlanTooDeep, PlanMaxDepth)
		}
		key := rdir
		if real, err := withCtx(ctx, func() (string, error) { return c.c.RealPath(rdir) }); err == nil {
			key = real
		}
		if seen[key] {
			return fmt.Errorf("sftp: %s: %w (%s)", rdir, ErrPlanLoop, key)
		}
		seen[key] = true
		var entries []fs.FileInfo
		add := func(batch []fs.FileInfo) error {
			for _, e := range batch {
				if n := e.Name(); n != "" && n != "." && n != ".." && !strings.ContainsAny(n, "/\x00") {
					entries = append(entries, e)
				}
			}
			if count+len(entries) > PlanMaxEntries {
				return fmt.Errorf("sftp: %s: %w (over %d)", rdir, ErrPlanTooLarge, PlanMaxEntries)
			}
			return ctx.Err()
		}
		var err error
		if pager != nil {
			if err = pager.each(rdir, add); errors.Is(err, errPagerBroken) && ctx.Err() == nil {
				pager.Close()
				pager, entries = nil, nil
			}
		}
		if pager == nil {
			if fis, rerr := c.readDir(ctx, rdir); rerr != nil {
				err = rerr
			} else {
				err = add(fis)
			}
		}
		if err = ctxOrErr(ctx, err); err != nil {
			return err
		}
		count += len(entries)
		for _, fi := range entries {
			if RemoteName(fi.Name()) != nil {
				continue
			}
			rel := fi.Name()
			if prefix != "" {
				rel = prefix + "/" + rel
			}
			isSym := fi.Mode()&fs.ModeSymlink != 0
			isDir := !isSym && fi.IsDir()
			if skip, err := filter.Skip(rel, isDir); err != nil || skip {
				if err != nil {
					return err
				}
				continue
			}
			out[rel] = remoteSyncEntry{isDir: isDir, isSymlink: isSym, st: stamp(fi)}
			if isDir {
				if err := walk(strings.TrimSuffix(rdir, "/")+"/"+fi.Name(), rel, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return out, walk(rootDir, "", 0)
}

// SyncDir mirrors localDir into remoteDir (one-way, local to remote).
// Files are compared using CompareStamps (1-second SFTP v3 tolerance).
// When deleteExtra is true, extra and type-conflicting remote entries are
// removed first while preserving entries ignored by opts.Filter and those
// that are in localDir but do not go up (linked folders, dangling links);
// ErrSyncDeleteTarget refuses the server's root and the user's home.
func (c *Client) SyncDir(ctx context.Context, localDir, remoteDir string, deleteExtra bool, opts TransferOptions) (SyncSummary, error) {
	if err := ctx.Err(); err != nil {
		return SyncSummary{}, err
	}
	cleanLocal := filepath.Clean(localDir)
	if lfi, err := os.Stat(cleanLocal); err != nil {
		return SyncSummary{}, err
	} else if !lfi.IsDir() {
		return SyncSummary{}, fmt.Errorf("sftp: %s is not a directory", cleanLocal)
	}
	guard, err := guardLocal(opts.Protected)
	if err != nil {
		return SyncSummary{}, err
	}
	if err := guard.check(cleanLocal); err != nil {
		return SyncSummary{}, err
	}
	remoteResolved, _, err := c.resolveRemotePath(ctx, remoteDir)
	if err != nil {
		return SyncSummary{}, err
	}
	if deleteExtra {
		if err := c.checkSyncDelete(ctx, remoteResolved); err != nil {
			return SyncSummary{}, err
		}
	}
	filter := uploadfilter.New(cleanLocal, opts.Filter)
	scan, err := scanLocalDir(ctx, cleanLocal, filter, guard, 0)
	if err != nil {
		return SyncSummary{}, err
	}
	if err := checkParentDir(path.Dir(remoteResolved), c.remoteDest(ctx)); err != nil {
		return SyncSummary{}, err
	}
	summary := SyncSummary{LocalDir: cleanLocal, RemoteDir: remoteResolved}
	createdRemote, err := c.ensureRemoteDir(ctx, remoteResolved, false)
	if err != nil {
		return SyncSummary{}, err
	}
	if createdRemote {
		summary.Dirs++
	}

	localDirs, localFiles := make(map[string]struct{}, len(scan.dirs)), make(map[string]struct{}, len(scan.files))
	for _, rel := range scan.dirs {
		localDirs[rel] = struct{}{}
	}
	for _, lf := range scan.files {
		localFiles[lf.rel] = struct{}{}
	}

	var remoteEntries map[string]remoteSyncEntry
	if !createdRemote {
		if remoteEntries, err = c.walkRemoteSync(ctx, remoteResolved, filter); err != nil {
			return SyncSummary{}, err
		}
	}
	if deleteExtra {
		if err := c.syncDeleteExtra(ctx, remoteResolved, filter, scan, localDirs, localFiles, remoteEntries, &summary); err != nil {
			return SyncSummary{}, err
		}
	} else {
		for rel, re := range remoteEntries {
			if _, ok := localDirs[rel]; ok && !re.isDir {
				return SyncSummary{}, fmt.Errorf("sftp: remote path %s exists and is not a directory", path.Join(remoteResolved, rel))
			}
			if _, ok := localFiles[rel]; ok && re.isDir {
				return SyncSummary{}, fmt.Errorf("sftp: remote path %s is a directory", path.Join(remoteResolved, rel))
			}
		}
	}

	uploaded, dirs, skipped, bytes, err := c.uploadScanned(ctx, remoteResolved, scan, opts, false, func(lf localFileEntry) bool {
		re, ok := remoteEntries[lf.rel]
		return ok && !re.isDir && !re.isSymlink && CompareStamps(lf.st, re.st) == DiffSame
	})
	if err != nil {
		return SyncSummary{}, err
	}
	summary.Uploaded, summary.Skipped, summary.Bytes = uploaded, skipped, bytes
	summary.Dirs += dirs
	return summary, nil
}

func (c *Client) syncDeleteExtra(
	ctx context.Context, remoteResolved string, filter *uploadfilter.Filter,
	scan localScanResult, localDirs, localFiles map[string]struct{},
	remoteEntries map[string]remoteSyncEntry, summary *SyncSummary,
) error {
	var toDelete []string
	for rel, re := range remoteEntries {
		if scan.keeps(rel) {
			continue
		}
		_, isDir := localDirs[rel]
		_, isFile := localFiles[rel]
		if (!isDir && !isFile) || (isDir && !re.isDir) || (isFile && re.isDir) {
			toDelete = append(toDelete, rel)
		}
	}
	slices.SortFunc(toDelete, func(a, b string) int {
		if da, db := strings.Count(a, "/"), strings.Count(b, "/"); da != db {
			return db - da
		}
		if ea, eb := remoteEntries[a].isDir, remoteEntries[b].isDir; ea != eb {
			if !ea {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	preservedDirs := map[string]bool{}
	for _, rel := range toDelete {
		if err := ctx.Err(); err != nil {
			return err
		}
		re, full := remoteEntries[rel], path.Join(remoteResolved, rel)
		if re.isDir && !re.isSymlink {
			if err := doCtx(ctx, func() error { return c.c.RemoveDirectory(full) }); err != nil {
				if c.dirHoldsOnlyPreserved(ctx, full, rel, filter, preservedDirs) {
					preservedDirs[rel] = true
					if _, conflict := localFiles[rel]; conflict {
						return fmt.Errorf("sftp: remote directory %s is not empty (contains ignored or unsafely named entries) and conflicts with local file", full)
					}
					continue
				}
				return err
			}
		} else if err := doCtx(ctx, func() error { return c.c.Remove(full) }); err != nil {
			return err
		}
		delete(remoteEntries, rel)
		summary.Deleted++
	}
	return nil
}

func (c *Client) dirHoldsOnlyPreserved(ctx context.Context, full, rel string, filter *uploadfilter.Filter, preserved map[string]bool) bool {
	rem, err := c.readDir(ctx, full)
	if err != nil || len(rem) == 0 {
		return false
	}
	hasEntry := false
	for _, e := range rem {
		name := e.Name()
		if name == "" || name == "." || name == ".." {
			continue
		}
		hasEntry = true
		childRel := rel + "/" + name
		if preserved[childRel] || RemoteName(name) != nil { // walkRemoteSync leaves such a name
			continue
		}
		if skip, serr := filter.Skip(childRel, e.Mode()&fs.ModeSymlink == 0 && e.IsDir()); serr != nil || !skip {
			return false
		}
	}
	return hasEntry
}
