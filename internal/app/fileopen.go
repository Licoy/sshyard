package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"github.com/Licoy/sshyard/internal/fileicons"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// appFiles are the extensions of files made for other apps (documents,
// media, archives, programs, fonts, databases): a double click asks how to
// open one instead of reading it into the editor.
var appFiles = map[string]bool{}

func init() {
	for _, ext := range strings.Fields(`
		pdf doc docx xls xlsx ppt pptx odt ods odp rtf pages numbers key epub
		mp3 wav flac aac ogg oga m4a wma aif aiff opus mid midi
		mp4 m4v mov avi mkv webm wmv flv mpg mpeg 3gp
		zip tar gz tgz bz2 tbz2 xz txz zst 7z rar lz lzma cab iso dmg img
		exe msi dll so dylib bin o a lib class jar war apk ipa deb rpm pkg app
		ttf otf woff woff2 eot
		db sqlite sqlite3 mdb accdb
		ico icns tif tiff psd ai sketch fig heic heif avif raw cr2 nef
		pyc wasm`) {
		appFiles[ext] = true
	}
}

// appFile says whether the file name is one made for another app.
func appFile(name string) bool {
	return appFiles[strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))]
}

// sideBase is the name of the entry at p, a path of a side.
func sideBase(remote bool, p string) string {
	if remote {
		return path.Base(p)
	}
	return filepath.Base(p)
}

// openEntry opens an entry of a side, as a double click or Enter does: a
// folder lists, an image shows, a file made for another app asks how to
// open it, and another file opens in a tab of the editor window of its host
// (or where the settings say). A file an external editor's patterns name
// opens in that editor, whatever it holds.
func (a *App) openEntry(cn *conn, remote bool, e sftpsvc.Entry) {
	sd := cn.fs.side(remote)
	p := sidePath(remote, sd.dir, e.Name)
	switch {
	case e.IsDir:
		a.goTo(cn, remote, p)
	case isImage(e):
		a.openPreview(cn, remote, e.Name)
	default:
		how, named := a.textEditor(e.Name)
		if appFile(e.Name) && !named {
			a.askOpenWith(cn, &withAsk{remote: remote, path: p, size: e.Size})
			return
		}
		w := &withAsk{remote: remote, path: p, size: e.Size, how: how}
		if named || remote && how != nil {
			w.probe = !named
			a.openExternal(cn, w, *how)
		} else {
			a.editIn(cn, w, false)
		}
	}
}

// openAsk confirms opening a large file in the editor.
type openAsk struct {
	remote bool
	path   string
	size   int64
	run    func()
}

// openTimeout is how long opening or saving waits for the connection.
const openTimeout = 30 * time.Second

// editorHardReadLimit is the most the editor reads, confirmed or not.
const editorHardReadLimit int64 = 256 << 20

// editFile opens a file of a side in the editor: the tab already showing
// it, else after asking about a large one. A file that is not
// text asks how to open it instead, unless asText.
func (a *App) editFile(cn *conn, remote bool, p string, size int64, asText bool) {
	a.editIn(cn, &withAsk{remote: remote, path: p, size: size}, asText)
}

func (a *App) editIn(cn *conn, w *withAsk, asText bool) {
	if w.how == nil {
		if ecn, ed := a.editorTab(cn, w.remote, w.path); ed != nil {
			a.showTab(ecn, ed)
			return
		}
	}
	if w.remote && cn.fs.remote.client == nil {
		return
	}
	if !a.confirmOpen(cn, w, func() { a.readForEditor(cn, w, true, asText) }) {
		a.readForEditor(cn, w, false, asText)
	}
}

func (a *App) confirmOpen(cn *conn, w *withAsk, run func()) bool {
	if w.size <= int64(a.settings.OpenConfirmMB)<<20 {
		return false
	}
	cn.fs.open, cn.fs.openOpen = &openAsk{remote: w.remote, path: w.path, size: w.size, run: run}, true
	return true
}

// readForEditor reads a file for the editor, within the size opening
// asks from (or the editor's ceiling once a larger one was confirmed).
func (a *App) readForEditor(cn *conn, w *withAsk, sizeConfirmed, asText bool) {
	remote, p := w.remote, w.path
	limit := min(int64(a.settings.OpenConfirmMB)<<20, editorHardReadLimit)
	if sizeConfirmed {
		limit = editorHardReadLimit
	}
	get := cn.fs.transfers.Client
	go func() {
		var data []byte
		var ver sftpsvc.Version
		var err error
		if remote {
			ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
			defer cancel()
			var c *sftpsvc.Client
			if c, err = get(ctx); err == nil {
				data, ver, err = c.ReadFileContext(ctx, p, limit)
			}
		} else {
			data, ver, err = sftpsvc.ReadLocalFile(p, limit)
		}
		a.post(func() {
			if cn.id != 0 && a.conns[cn.id] != cn {
				return
			}
			switch {
			case err != nil:
				a.openFailed(cn, sideBase(remote, p), err)
			case w.how != nil && sftpsvc.LooksText(data):
				// Another app reads encodings the editor does not.
				a.openExternal(cn, &withAsk{remote: remote, path: p, size: ver.Size, data: data, ver: ver}, *w.how)
			case !asText && !sftpsvc.IsText(data):
				a.askOpenWith(cn, &withAsk{remote: remote, path: p, size: ver.Size, data: data, ver: ver})
			default:
				a.openFileEditor(cn, remote, p, data, ver)
			}
		})
	}()
}

// openFailed says, in the window of cn, that the file name did not open.
func (a *App) openFailed(cn *conn, name string, err error) {
	a.toastIn(cn, func(m locales.Messages) ui.Toast {
		return ui.Toast{Title: m.OpenFailed(shownName(name), externalErrorText(m, err)), Type: "error"}
	})
}

// openAskView confirms opening a large file in the editor.
func (a *App) openAskView(cn *conn, m locales.Messages) {
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		anew(func() *openAsk { return fs.open }, func(ask *openAsk) {
			if ask == nil {
				return
			}
			// The name may be the server's: shown as in the skip notice, so that
			// it cannot break the line or reorder what the question says.
			name := func() string { return shownName(sideBase(ask.remote, ask.path)) }
			msg := func() string {
				msg := m.OpenLargeMessage(name(), humanSize(ask.size))
				if !ask.remote {
					msg = m.OpenLargeLocalMessage(name(), humanSize(ask.size))
				}
				return msg
			}
			confirm(&fs.openOpen, func() string { return m.OpenLargeTitle() }, msg, m.Cancel(), m.OpenAnyway(), func() {
				ask.run()
			})
			when(func() bool { return !fs.openOpen && fs.open == ask }, func() {
				fs.open = nil
			})
		})
	})
}

// withAsk asks how to open a file the app does not show: in its default
// app, in an app chosen, as text, or downloaded (a remote one). data is
// the file, when it was read for the editor and is not text.
type withAsk struct {
	remote bool
	path   string
	size   int64
	data   []byte
	ver    sftpsvc.Version
	how    *extHow
	probe  bool
}

func (a *App) askOpenWith(cn *conn, w *withAsk) {
	cn.fs.with, cn.fs.withOpen = w, true
}

// openWith opens a file of a side in another app, its default one or
// one chosen; a remote file a program could be made to look like a
// document asks first.
func (a *App) openWith(cn *conn, remote bool, p string, size int64, choose bool, m locales.Messages) {
	a.editExternally(cn, remote, p, size, extHow{system: !choose, choose: choose, title: m.ChooseAppTitle(shownName(sideBase(remote, p)))})
}

// withView is the sheet asking how to open a file the app does not show.
func (a *App) withView(cn *conn, tok theme.Tokens, m locales.Messages) {
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		anew(func() *withAsk { return fs.with }, func(w *withAsk) {
			if w == nil {
				return
			}
			name := func() string { return sideBase(w.remote, w.path) }
			modal(&fs.withOpen, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Gap(14), style.Width(380)).Children(func() {
					ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
						anew(func() *fileicons.Icon { return entryIcon(sftpsvc.Entry{Name: name()}) }, func(v *fileicons.Icon) {
							fileImage(v, 30)
						})
						ui.Text(val(func() string { return m.OpenWithTitle(shownName(name())) })).Style(style.FontSize(theme.Title3), style.FontWeight(600), style.Shrink(1), style.MinWidth(0), style.SingleLine(true))
					})
					ui.Text(m.OpenWithMessage()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
					show(func() bool { return w.remote }, func() {
						ui.Text(m.OpenWithCopyNote()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
						show(func() bool { return sftpsvc.Executable(name()) }, func() {
							col := tok.Warning
							ui.Row().Style(style.Width(style.Fill), style.Padding(6, 10), style.Gap(theme.Space(2)), style.Align(style.Start), style.Radius(theme.RadiusControl), style.Background(col.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(col.Alpha(0.22))).Children(func() {
								ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(col), style.Margin(2, 0, 0, 0))
								ui.Text(val(func() string { return m.OpenExecMessage(shownName(name())) })).Style(style.FontSize(theme.Footnote), style.Grow(1), style.Shrink(1))
							})
						})
					})
					ui.Column().Style(style.Gap(8), style.Width(style.Fill), style.Margin(4, 0, 0, 0)).Children(func() {
						choice := func(label string, primary, disabled bool, do func()) {
							pill(label, primary, false, disabled, func() {
								fs.withOpen = false
								do()
							}).Style(style.Width(style.Fill))
						}
						switch {
						case w.how == nil:
							choice(m.OpenWithDefault(), true, a.p.OpenPath == nil, func() {
								a.openOutside(cn, w, extHow{system: true})
							})
							choice(m.ChooseApp(), false, a.p.OpenWith == nil, func() {
								a.openOutside(cn, w, extHow{choose: true, title: m.ChooseAppTitle(shownName(name()))})
							})
						default:
							label := m.OpenWithDefault()
							if w.how.choose {
								label = m.ChooseApp()
							} else if w.how.editor != nil {
								label = m.OpenAnyway()
							}
							choice(label, true, false, func() { a.openOutside(cn, w, *w.how) })
						}
						choice(m.OpenAsText(), false, false, func() {
							if w.data != nil {
								a.openFileEditor(cn, w.remote, w.path, w.data, w.ver)
							} else {
								a.editFile(cn, w.remote, w.path, w.size, true)
							}
						})
						if w.remote {
							choice(m.DownloadTo(), false, a.p.PickFolder == nil, func() { a.downloadTo(cn, []string{w.path}, m) })
						}
						choice(m.Cancel(), false, false, func() {})
					})
				})
			})
			when(func() bool { return !fs.withOpen && fs.with == w }, func() {
				fs.with = nil
			})
		})
	})
}

// localCopies are the copies of remote files a files pane opened in
// other apps, in the pane's folder of the cache, made on first use and
// deleted with the pane.
type localCopies struct {
	mu  sync.Mutex
	dir string
	// next numbers the copies' folders in dir; never reused, a failed
	// copy's folder (removed) included.
	next int
}

// writeLocalCopy writes a copy (a variable for tests).
var writeLocalCopy = os.WriteFile

// copyPath makes a new folder in the pane's folder of the cache for a
// copy of the remote file name, and is the copy's path there.
func (a *App) copyPath(lc *localCopies, name string) (string, error) {
	lc.mu.Lock()
	defer lc.mu.Unlock()
	if lc.dir == "" {
		root, err := a.cacheDir()
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(root, 0o700); err != nil {
			return "", err
		}
		b := make([]byte, 6)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		// Named for this process, so that a later start knows when it is
		// gone (cleanCache).
		dir := filepath.Join(root, strconv.Itoa(os.Getpid())+"-"+hex.EncodeToString(b))
		if err := os.Mkdir(dir, 0o700); err != nil {
			return "", err
		}
		lc.dir = dir
	}
	sub := filepath.Join(lc.dir, strconv.Itoa(lc.next))
	local, err := sftpsvc.LocalPath(sub, name)
	if err != nil {
		return "", err
	}
	lc.next++
	if err := os.Mkdir(sub, 0o700); err != nil {
		return "", err
	}
	return local, nil
}

// close deletes the copies.
func (lc *localCopies) close() {
	lc.mu.Lock()
	defer lc.mu.Unlock()
	if lc.dir != "" {
		os.RemoveAll(lc.dir)
		lc.dir = ""
	}
}

// cacheDir is where files opened in other apps go.
func (a *App) cacheDir() (string, error) {
	if a.p.CacheDir != "" {
		return a.p.CacheDir, nil
	}
	d, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "sshyard", "open"), nil
}

// cleanCache deletes the copies of files opened in other apps that a
// process no longer running left (it quit without closing its panes):
// those of a running one, maybe another window of the app, stay, as
// does anything not named as a pane's folder.
func cleanCache(root string) {
	es, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range es {
		pid, rest, ok := strings.Cut(e.Name(), "-")
		n, err := strconv.Atoi(pid)
		if !e.IsDir() || !ok || err != nil || n <= 0 || len(rest) != 12 {
			// Named before pids were: gone once a day old.
			if fi, err := e.Info(); err == nil && e.IsDir() && len(e.Name()) == 12 && isHex(e.Name()) && time.Since(fi.ModTime()) > 24*time.Hour {
				os.RemoveAll(filepath.Join(root, e.Name()))
			}
			continue
		}
		if !isHex(rest) || n == os.Getpid() || processAlive(n) {
			continue
		}
		os.RemoveAll(filepath.Join(root, e.Name()))
	}
}

func isHex(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil
}
