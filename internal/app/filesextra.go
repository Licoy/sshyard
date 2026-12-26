package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/fileicons"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
	_ "golang.org/x/image/bmp"  // decodePreview
	_ "golang.org/x/image/webp" // decodePreview, readBackground
)

// isImage reports whether e is a file the preview shows.
func isImage(e sftpsvc.Entry) bool {
	if e.IsDir {
		return false
	}
	switch strings.ToLower(path.Ext(e.Name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	}
	return false
}

// fileWork is a compression, extraction or quick delete under way on a side, one at
// a time per files pane.
type fileWork struct {
	deletion *quickDeleteProgress

	remote, extract bool
	name            string
	cancel          context.CancelFunc
	canceling       bool

	started            time.Time
	processing, docker bool
	progress           sftpsvc.ArchiveProgress
}

type archiveResult struct {
	name                 string
	extract, unconfirmed bool
	elapsed              time.Duration
	err                  error
}

func (w *fileWork) requestCancel() {
	if !w.canceling {
		w.canceling = true
		w.cancel()
	}
}

func (fs *filesState) updateArchive(run *fileWork, p sftpsvc.ArchiveProgress) {
	if fs.working != run {
		return
	}
	// Even once canceled: the command may have been sent by then.
	run.processing = true
	if !run.canceling {
		run.progress = p
	}
}

func (fs *filesState) finishArchive(run *fileWork, err error, now time.Time) bool {
	if fs.working != run {
		return false
	}
	fs.working = nil
	// Closing the SSH session does not prove the remote process ended.
	fs.archiveResult = &archiveResult{name: run.name, extract: run.extract, elapsed: now.Sub(run.started), err: err,
		unconfirmed: run.remote && !run.docker && run.processing && errors.Is(err, context.Canceled)}
	return true
}

// workingView shows the compression or extraction under way, with a way
// to cancel it, then how it ended until dismissed.
func (a *App) workingView(cn *conn, tok theme.Tokens, m locales.Messages) {
	c := ui.Current()
	type banner struct {
		ic                      *icons.Icon
		col                     style.Color
		title, detail, current  string
		elapsed                 time.Duration
		working, busy, wrapping bool
	}
	of := func(w *fileWork, r *archiveResult) (b banner) {
		if w != nil {
			b = banner{ic: icons.Compress, col: tok.Accent, title: m.Compressing(shownName(w.name)), elapsed: c.Now().Sub(w.started), working: true}
			if w.extract {
				b.title, b.ic = m.Extracting(shownName(w.name)), icons.Extract
			}
			switch {
			case w.canceling:
				b.detail = m.DockerArchiveCanceling()
			case !w.processing:
				b.detail = m.ArchivePreparing()
			case w.remote:
				b.detail = m.ArchiveWaiting()
			default:
				b.detail = m.ArchiveProcessed(strconv.Itoa(w.progress.Files), humanSize(w.progress.Bytes))
				if w.progress.Name != "" {
					b.current = m.ArchiveCurrent(shownName(w.progress.Name))
				}
			}
			return b
		}
		name := shownName(r.name)
		b.elapsed, b.wrapping = r.elapsed, r.unconfirmed
		switch {
		case r.unconfirmed:
			b.title, b.col, b.ic = m.ArchiveStopUnknown(name), tok.Warning, icons.Warning
		case errors.Is(r.err, context.Canceled):
			b.title, b.col, b.ic = m.ArchiveCanceled(name), tok.TextMuted, icons.Close
		case r.err != nil:
			b.title, b.col, b.ic = m.ArchiveCompressFailed(name), tok.Danger, icons.Warning
			if r.extract {
				b.title = m.ArchiveExtractFailed(name)
			}
			// The side shows why (filesErr), masked in privacy mode.
		default:
			b.title, b.col, b.ic = m.ArchiveCompressed(name), tok.Success, icons.Check
			if r.extract {
				b.title = m.ArchiveExtracted(name)
			}
		}
		return b
	}
	type work struct {
		w *fileWork
		r *archiveResult
	}
	on(func() work {
		if cn.fs == nil {
			return work{}
		}
		return work{cn.fs.working, cn.fs.archiveResult}
	}, func(v work) {
		if v.w == nil && v.r == nil {
			return
		}
		get := computed(func() banner { return of(v.w, v.r) })
		b := of(v.w, v.r)
		ic, col := b.ic, b.col
		if v.w != nil {
			tick(func() time.Duration { return time.Second })
		}
		ui.Row().Style(style.Width(style.Fill), style.Padding(theme.Space(2)), style.Gap(theme.Space(2)), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Background(col.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(col.Alpha(0.22))).Children(func() {
			ui.Icon(ic.SVG).Style(style.Width(theme.Space(4)), style.Height(theme.Space(4)), style.NoShrink(true), style.TextColor(col))
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(theme.Space(1))).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
					ui.Text(b.title).Style(style.FontSize(theme.Footnote), style.FontWeight(600), style.Grow(1), style.Shrink(1), style.MinWidth(0), style.SingleLine(!b.wrapping))
					ui.Text(val(func() string {
						if e := get().elapsed; e >= time.Second {
							return m.ArchiveElapsed(shortDuration(e.Truncate(time.Second)))
						}
						return m.ArchiveElapsed("0:00")
					})).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.NoShrink(true))
				})
				show(func() bool { return get().detail != "" }, func() {
					ui.Text(val(func() string { return get().detail })).Style(style.FontSize(theme.Footnote), style.TextColor(col))
				})
				show(func() bool { return get().current != "" }, func() {
					ui.Text(val(func() string { return get().current })).Style(style.FontSize(theme.Caption), style.SingleLine(true), style.TextColor(tok.TextMuted))
				})
			})
			if v.w != nil {
				ui.Spinner().Style(style.Width(theme.Space(4)), style.Height(theme.Space(4)))
				pill(m.Cancel(), false, false, func() bool { return v.w.canceling }, v.w.requestCancel)
			} else {
				IconButton{Icon: icons.Close, Label: m.Close(), Size: Small}.Show(func() { cn.fs.archiveResult = nil })
			}
		})
	})
}

// startWork runs job, a compression or an extraction on a side, off the
// UI thread; job reports its progress. Once it is done, the side's folder
// dir lists again, with made (what it made there) chosen; a failure shows
// on the side.
func (a *App) startWork(cn *conn, w fileWork, dir, made string, job func(context.Context, func(sftpsvc.ArchiveProgress)) error) {
	fs := cn.fs
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel
	w.started = time.Now()
	w.docker = w.remote && cn.dockerTarget != nil
	run := &w
	fs.working = run
	fs.archiveResult = nil
	a.filesErr(cn, w.remote, nil)
	go func() {
		err := job(ctx, func(p sftpsvc.ArchiveProgress) {
			a.post(func() { fs.updateArchive(run, p) })
		})
		ended := time.Now()
		cancel()
		a.post(func() {
			if !fs.finishArchive(run, err, ended) {
				return
			}
			if err != nil && !errors.Is(err, context.Canceled) {
				a.filesErr(cn, w.remote, err)
			}
			if sd := fs.side(w.remote); sd.dir == dir {
				if err == nil {
					sd.reveal = made
				}
				a.listAgain(cn, w.remote)
			}
		})
	}()
}

// errOutput keeps the start of what a command writes to its errors.
type errOutput struct{ b bytes.Buffer }

func (o *errOutput) Write(p []byte) (int, error) {
	if room := 4096 - o.b.Len(); room > 0 {
		o.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// runRemote runs the shell command cmd on the server, ended when ctx is.
// A failure is the last line the command wrote to its errors, if any.
func runRemote(ctx context.Context, client *ssh.Client, cmd string) error {
	if client == nil {
		return errNotConnected
	}
	sess, err := client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	var out errOutput
	sess.Stderr = &out
	stop := context.AfterFunc(ctx, func() {
		sess.Signal(ssh.SIGTERM)
		sess.Close()
	})
	defer stop()
	err = sess.Run(cmd)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		lines := strings.Split(strings.TrimSpace(out.b.String()), "\n")
		if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
			return errors.New(shownName(last))
		}
	}
	return err
}

// compressAsk is the dialog naming the archive of entries of a side.
type compressAsk struct {
	remote bool
	dir    string
	names  []string
	name   string
	format int // the index of an sftpsvc.ArchiveFormat
	err    string
}

// askCompress asks for the name of an archive of es, entries of a side.
func (a *App) askCompress(cn *conn, remote bool, es []sftpsvc.Entry, m locales.Messages) {
	fs := cn.fs
	if len(es) == 0 || fs.working != nil {
		return
	}
	// The server has tar, not always zip; this computer opens a zip.
	f := sftpsvc.Zip
	if remote {
		f = sftpsvc.TarGz
	}
	name := m.ArchiveDefaultName()
	if len(es) == 1 {
		name = es[0].Name
	}
	names := make([]string, len(es))
	for i, e := range es {
		names[i] = e.Name
	}
	fs.compress = &compressAsk{remote: remote, dir: fs.side(remote).dir, names: names, name: name + f.Ext(), format: int(f)}
	fs.compressOpen = true
}

func (a *App) compressView(cn *conn, tok theme.Tokens, m locales.Messages) {
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		anew(func() *compressAsk { return fs.compress }, func(ask *compressAsk) {
			if ask == nil {
				return
			}
			modal(&fs.compressOpen, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Gap(14), style.Width(380)).Children(func() {
					ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
						softTile(icons.Compress, tok.Accent, 30)
						ui.Text(m.CompressTitle()).Style(style.FontSize(theme.Title3), style.FontWeight(600), style.Shrink(1))
					})
					submit := func() {
						if err := a.compress(cn, ask, m); err != nil {
							ask.err = err.Error()
						} else {
							fs.compressOpen = false
						}
					}
					in := formTextInput(&ask.name).Placeholder(m.ArchiveName()).OnSubmit(submit).AutoFocus().Label(m.ArchiveName()).Style(style.Width(style.Fill))
					a.compressHold.apply(ask, in)
					was := sftpsvc.ArchiveFormat(ask.format)
					formSegmented(&ask.format, false, "zip", "tar.gz").Label(m.ArchiveFormat()).OnChange(func() {
						if base, ok := strings.CutSuffix(ask.name, was.Ext()); ok {
							ask.name = base + sftpsvc.ArchiveFormat(ask.format).Ext()
						}
						was = sftpsvc.ArchiveFormat(ask.format)
					})
					show(func() bool { return ask.err != "" }, func() {
						ui.Text(val(func() string { return m.ErrGeneric(securityText(m, ask.err)) })).Style(style.TextColor(tok.Danger), style.FontSize(theme.Footnote))
					})
					ui.Row().Style(style.Gap(8), style.Margin(4, 0, 0, 0)).Children(func() {
						ui.Spacer()
						pill(m.Cancel(), false, false, false, func() {
							fs.compressOpen = false
						})
						pill(m.CompressTitle(), true, false, false, submit)
					})
				})
			})
			when(func() bool { return !fs.compressOpen }, func() {
				fs.compress = nil
			})
		})
	})
}

// compress starts making the archive ask names, or says why it cannot.
func (a *App) compress(cn *conn, ask *compressAsk, m locales.Messages) error {
	fs := cn.fs
	name := strings.TrimSpace(ask.name)
	if err := sftpsvc.SafeName(name); err != nil {
		return err
	}
	if fs.working != nil {
		return nil
	}
	sd := fs.side(ask.remote)
	exists := errors.New(m.ErrNameExists(name))
	if slices.ContainsFunc(sd.listed, func(e sftpsvc.Entry) bool { return e.Name == name }) && sd.dir == ask.dir {
		return exists
	}
	dir, names, f := ask.dir, ask.names, sftpsvc.ArchiveFormat(ask.format)
	dst := sidePath(ask.remote, dir, name)
	w := fileWork{remote: ask.remote, name: name}
	if !ask.remote {
		a.startWork(cn, w, dir, name, func(ctx context.Context, report func(sftpsvc.ArchiveProgress)) error {
			if sftpsvc.LocalExists(dst) {
				return exists
			}
			report(sftpsvc.ArchiveProgress{})
			return sftpsvc.CompressLocalWithProgress(ctx, dir, names, dst, f, report)
		})
		return nil
	}
	sc, client := fs.remote.client, cn.s.Client()
	if sc == nil || client == nil {
		return errNotConnected
	}
	a.startWork(cn, w, dir, name, func(ctx context.Context, report func(sftpsvc.ArchiveProgress)) error {
		if sc.Exists(dst) {
			return exists
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		cmd := sftpsvc.CompressCommand(dir, names, dst, f)
		report(sftpsvc.ArchiveProgress{})
		if cn.dockerTarget != nil {
			return sc.ContainerArchive(ctx, cmd, dst)
		}
		err := runRemote(ctx, client, cmd)
		if err != nil {
			sc.Remove(dst) // what the command made of it
		}
		return err
	})
	return nil
}

// extract extracts the archive name of a side into a new folder next to
// it, named as the archive without its extension.
func (a *App) extract(cn *conn, remote bool, name string) {
	fs := cn.fs
	if fs.working != nil {
		return
	}
	sd := fs.side(remote)
	dir := sd.dir
	archive := sidePath(remote, dir, name)
	taken := make(map[string]bool, len(sd.listed))
	for _, e := range sd.listed {
		taken[e.Name] = true
	}
	dst := sftpsvc.UniqueName(sidePath(remote, dir, sftpsvc.ArchiveBase(name)), remote, func(p string) bool {
		if remote {
			return taken[path.Base(p)]
		}
		return taken[filepath.Base(p)]
	})
	made := path.Base(filepath.ToSlash(dst))
	w := fileWork{remote: remote, extract: true, name: name}
	if !remote {
		a.startWork(cn, w, dir, made, func(ctx context.Context, report func(sftpsvc.ArchiveProgress)) error {
			if err := os.Mkdir(dst, 0o755); err != nil {
				return err
			}
			report(sftpsvc.ArchiveProgress{})
			err := sftpsvc.ExtractLocalWithProgress(ctx, archive, dst, report)
			if err != nil {
				os.RemoveAll(dst)
			}
			return err
		})
		return
	}
	sc, client := fs.remote.client, cn.s.Client()
	if sc == nil || client == nil {
		a.filesErr(cn, true, errNotConnected)
		return
	}
	a.startWork(cn, w, dir, made, func(ctx context.Context, report func(sftpsvc.ArchiveProgress)) error {
		cmd, err := sftpsvc.ExtractCommand(archive, dst)
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err := sc.Mkdir(dir, made); err != nil {
			return err
		}
		if ctx.Err() != nil {
			sc.Remove(dst)
			return ctx.Err()
		}
		report(sftpsvc.ArchiveProgress{})
		if cn.dockerTarget != nil {
			return sc.ContainerArchive(ctx, cmd, dst)
		}
		if err = runRemote(ctx, client, cmd); err != nil {
			sc.Remove(dst)
		}
		return err
	})
}

// infoAsk is the information shown about entries of a side: the size of
// the folders among them is counted as it shows.
type infoAsk struct {
	remote   bool
	dir      string
	es       []sftpsvc.Entry
	size     int64
	files    int
	counting bool
	cancel   context.CancelFunc
}

// openInfo shows the information of es, entries of a side.
func (a *App) openInfo(cn *conn, remote bool, es []sftpsvc.Entry) {
	fs := cn.fs
	if len(es) == 0 {
		return
	}
	if fs.info != nil && fs.info.cancel != nil {
		fs.info.cancel()
	}
	sd := fs.side(remote)
	info := &infoAsk{remote: remote, dir: sd.dir, es: es}
	fs.info, fs.infoOpen = info, true
	var dirs []string
	for _, e := range es {
		if e.IsDir {
			dirs = append(dirs, sidePath(remote, sd.dir, e.Name))
		} else {
			info.size += e.Size
			info.files++
		}
	}
	if len(dirs) == 0 {
		return
	}
	sc := fs.remote.client
	if remote && sc == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	info.counting, info.cancel = true, cancel
	go func() {
		defer cancel()
		var size int64
		var files int
		for _, d := range dirs {
			var s int64
			var n int
			var err error
			if remote {
				s, n, err = sc.DirSize(ctx, d)
			} else {
				s, n, err = sftpsvc.LocalDirSize(ctx, d)
			}
			if err != nil {
				return
			}
			size, files = size+s, files+n
		}
		a.post(func() {
			info.size, info.files, info.counting = info.size+size, info.files+files, false
		})
	}()
}

func (a *App) infoView(cn *conn, tok theme.Tokens, m locales.Messages) {
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		anew(func() *infoAsk { return fs.info }, func(info *infoAsk) {
			if info == nil {
				return
			}
			es := func() []sftpsvc.Entry { return info.es }
			one := func() bool { return len(info.es) == 1 }
			title := func() string {
				title := m.ItemsCount(len(es()))
				if one() {
					title = shownName(es()[0].Name)
				}
				return title
			}
			modal(&fs.infoOpen, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Gap(14), style.Width(400)).Children(func() {
					ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
						show(one, func() {
							anew(func() *fileicons.Icon { return entryIcon(es()[0]) }, func(v *fileicons.Icon) {
								fileImage(v, 30)
							})
						}, func() {
							softTile(icons.Info, tok.Accent, 30)
						})
						ui.Text(val(title)).Style(style.FontSize(theme.Title3), style.FontWeight(600), style.Shrink(1), style.MinWidth(0), style.SingleLine(true))
					})
					ui.Column().Style(style.Gap(8), style.Width(style.Fill)).Children(func() {
						row := func(label, value string) {
							ui.Row().Style(style.Gap(12), style.Align(style.Start), style.Width(style.Fill)).Children(func() {
								ui.Text(label).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.Width(96), style.NoShrink(true))
								ui.Text(value).Style(style.FontSize(theme.Footnote), style.Grow(1), style.Shrink(1), style.MinWidth(0)).Selectable()
							})
						}
						show(one, func() {
							e := func() sftpsvc.Entry { return es()[0] }
							kind := func() string {
								kind := m.KindFile()
								switch {
								case e().IsDir:
									kind = m.KindFolder()
								case e().Mode&os.ModeSymlink != 0:
									kind = m.KindLink()
								}
								return kind
							}
							anew(kind, func(v string) {
								row(m.InfoKind(), v)
							})
						})
						anew(func() string { return shownName(info.dir) }, func(v string) {
							row(m.InfoWhere(), v)
						})
						size := func() string {
							var size string
							switch {
							case info.counting:
								size = m.InfoCounting()
							case one() && !es()[0].IsDir:
								size = m.InfoBytes(humanSize(info.size), strconv.FormatInt(info.size, 10))
							default:
								size = m.InfoFolderSize(humanSize(info.size), info.files)
							}
							return size
						}
						anew(size, func(v string) {
							row(m.ColSize(), v)
						})
						show(one, func() {
							e := func() sftpsvc.Entry { return es()[0] }
							anew(func() string { return e().ModTime.Format("2006-01-02 15:04:05") }, func(v string) {
								row(m.ColModified(), v)
							})
							anew(func() string { return e().Mode.String() + " (" + strconv.FormatUint(uint64(e().Mode.Perm()), 8) + ")" }, func(v string) {
								row(m.InfoPermissions(), v)
							})
						})
					})
					ui.Row().Style(style.Gap(8), style.Margin(4, 0, 0, 0)).Children(func() {
						ui.Spacer()
						pill(m.Close(), true, false, false, func() {
							fs.infoOpen = false
						})
					})
				})
			})
			when(func() bool { return !fs.infoOpen }, func() {
				if info.cancel != nil {
					info.cancel()
				}
				fs.info = nil
			})
		})
	})
}

// previewLimit is the largest image the preview reads, previewPixels
// the most pixels it decodes.
const (
	previewLimit  = 32 << 20
	previewPixels = 64 << 20
)

// previewState is the image preview of a side: the images of its folder,
// the one shown and its picture once read.
type previewState struct {
	remote  bool
	dir     string
	images  []sftpsvc.Entry
	at      int
	bmp     *ui.Bitmap
	err     string
	big     bool // too large to show
	loading bool
	cancel  context.CancelFunc
	loads   int // the reads started, the last of which shows
}

// openPreview shows the image name of a side, among the other images of
// its folder.
func (a *App) openPreview(cn *conn, remote bool, name string) {
	fs := cn.fs
	sd := fs.side(remote)
	var images []sftpsvc.Entry
	at := 0
	for _, e := range sd.entries {
		if isImage(e) {
			if e.Name == name {
				at = len(images)
			}
			images = append(images, e)
		}
	}
	if len(images) == 0 {
		return
	}
	fs.closePreview()
	fs.preview = &previewState{remote: remote, dir: sd.dir, images: images, at: at}
	fs.previewOpen = true
	a.loadPreview(cn)
}

// closePreview stops reading the image shown.
func (fs *filesState) closePreview() {
	if p := fs.preview; p != nil && p.cancel != nil {
		p.cancel()
	}
	fs.preview = nil
}

// loadPreview reads and decodes the preview's image off the UI thread.
func (a *App) loadPreview(cn *conn) {
	p := cn.fs.preview
	if p.cancel != nil {
		p.cancel()
	}
	e := p.images[p.at]
	p.bmp, p.err, p.big, p.loading, p.cancel = nil, "", false, false, nil
	if e.Size > previewLimit {
		p.big = true
		return
	}
	sc := cn.fs.remote.client
	if p.remote && sc == nil {
		p.err = errNotConnected.Error()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.loading, p.cancel = true, cancel
	p.loads++
	full, load := sidePath(p.remote, p.dir, e.Name), p.loads
	go func() {
		defer cancel()
		var data []byte
		var err error
		if p.remote {
			data, _, err = sc.ReadFileContext(ctx, full, previewLimit)
		} else {
			data, err = readLocalLimit(full, previewLimit)
		}
		var bmp *ui.Bitmap
		if err == nil {
			bmp, err = decodePreview(data)
		}
		a.post(func() {
			if cn.fs.preview != p || p.loads != load {
				return // closed, or another image shows
			}
			p.loading = false
			switch {
			case errors.Is(err, sftpsvc.ErrReadLimit):
				p.big = true
			case err != nil:
				p.err = err.Error()
			default:
				p.bmp = bmp
			}
		})
	}()
}

// readLocalLimit reads the local file p, of at most limit bytes.
func readLocalLimit(p string, limit int64) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = sftpsvc.ErrReadLimit
	}
	return data, err
}

// errTooManyPixels is an image larger than the preview decodes.
var errTooManyPixels = errors.New("image too large")

// decodePreview decodes an image for the preview, refusing one of more
// than previewPixels pixels before decoding it.
func decodePreview(data []byte) (*ui.Bitmap, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > previewPixels {
		return nil, errTooManyPixels
	}
	return ui.DecodeBitmap(data)
}

// previewStep shows the image d after the one shown (d -1 before),
// around the ends.
func (a *App) previewStep(cn *conn, d int) {
	p := cn.fs.preview
	if p == nil || len(p.images) < 2 {
		return
	}
	p.at = (p.at + d + len(p.images)) % len(p.images)
	a.loadPreview(cn)
}

func (a *App) previewView(cn *conn, tok theme.Tokens, m locales.Messages) {
	c := ui.Current()
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		anew(func() *previewState { return fs.preview }, func(p *previewState) {
			if p == nil {
				return
			}
			e := func() sftpsvc.Entry { return p.images[p.at] }
			ww := func() float32 { return c.Size().Get().Width }
			wh := func() float32 { return c.Size().Get().Height }
			w := style.Width(func() style.Length { return style.Px(min(max(ww()-160, 320), 1100)) })
			h := style.Height(func() style.Length { return style.Px(min(max(wh()-240, 200), 760)) })
			many := func() bool { return len(p.images) > 1 }
			modal(&fs.previewOpen, func(panel ui.Element) {
				sheet(panel, tok)
				panel.OverlayShortcut(0, ui.KeyLeft, func() { a.previewStep(cn, -1) }).OverlayShortcut(0, ui.KeyRight, func() { a.previewStep(cn, 1) })
				ui.Column().Style(style.Gap(12), w).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
						softTile(icons.Image, tok.Accent, 26)
						ui.Text(val(func() string { return shownName(e().Name) })).Style(style.FontSize(theme.Body), style.FontWeight(600), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
						show(many, func() {
							ui.Text(val(func() string { return m.PreviewOf(strconv.Itoa(p.at+1), strconv.Itoa(len(p.images))) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true), style.NoShrink(true))
						})
						ui.Spacer()
						show(many, func() {
							IconButton{Icon: icons.Previous, Label: m.PreviousImage()}.Show(func() {
								a.previewStep(cn, -1)
							})
							IconButton{Icon: icons.Next, Label: m.NextImage()}.Show(func() {
								a.previewStep(cn, 1)
							})
						})
						IconButton{Icon: icons.Close, Label: m.ClosePreview()}.Show(func() {
							fs.previewOpen = false
						})
					})
					ui.Box().Key("imgarea").Style(w, h, style.Radius(theme.RadiusControl), style.Background(tok.Canvas), style.BorderWidth(1), style.BorderColor(tok.Line), style.Align(style.Center), style.Justify(style.Center), style.Overflow(style.Clip)).Children(func() {
						anew(func() int {
							switch {
							case p.loading:
								return 1
							case p.big || p.err != "":
								return 2
							case p.bmp != nil:
								return 3
							}
							return 0
						}, func(v int) {
							switch v {
							case 1: // p.loading
								ui.Spinner()
							case 2: // p.big || p.err != ""
								msg := func() string {
									msg := m.ImageTooLarge(humanSize(e().Size))
									if !p.big {
										msg = m.ImageFailed(securityText(m, p.err))
									}
									return msg
								}
								ui.Column().Style(style.Gap(8), style.Align(style.Center), style.Padding(theme.Space(4))).Children(func() {
									ui.Icon(icons.Warning.SVG).Style(style.Width(22), style.Height(22), style.TextColor(tok.Warning))
									ui.Text(val(msg)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
								})
							case 3: // p.bmp != nil
								ui.Image(picture(func() *ui.Bitmap { return p.bmp })).Fit(ui.ScaleDown).Style(style.Width(style.Fill), style.Height(style.Fill)).Label(val(func() string { return shownName(e().Name) }))
							}
						})
					})
					show(func() bool { return p.bmp != nil }, func() {
						bw := func() int { v, _ := p.bmp.Size(); return v }
						bh := func() int { _, v := p.bmp.Size(); return v }
						ui.Text(val(func() string { return m.ImageDims(strconv.Itoa(bw()), strconv.Itoa(bh()), humanSize(e().Size)) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
					})
				})
			})
			when(func() bool { return !fs.previewOpen }, func() {
				fs.closePreview()
			})
		})
	})
}
