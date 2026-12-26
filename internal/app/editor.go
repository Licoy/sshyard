package app

import (
	"cmp"
	"context"
	"errors"
	"github.com/Licoy/sshyard/internal/keymap"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// edWin is an editor window: the files of a host's server, or of this
// computer, open in tabs beside a tree of their folders. Its conn has the
// window's own (pooled) connection to the host, and a files state for
// what the folders do there: the questions, the transfers, the sheets.
type edWin struct {
	local bool
	tabs  []*editState
	at    int // the tab shown, -1 for none
	// reveal scrolls the tab shown into view, once.
	reveal bool
	tree   fileTree
	// treeW is the width of the folders; treeSeen and treeAt where it was
	// last and since when, to save it once it rests.
	treeW    float32
	treeSeen float32
	treeAt   time.Time
	// win is the window once it is open, title and edited what it was
	// last told.
	win    Window
	title  string
	edited bool
	// dirty is whether a tab has unsaved changes, for the window's close,
	// which asks on no frame.
	dirty atomic.Bool
	// closeOpen asks what to do with the unsaved tabs as the window
	// closes; closing closes it once the saves asked for there are done.
	closeOpen bool
	closing   bool
	// shut is a tab closing with unsaved changes, shutOpen its question.
	shut     *editState
	shutOpen bool
	// toasts show in the window at its next frame.
	toasts []func(m locales.Messages) ui.Toast
}

// editState is a file open in a tab of an editor window: where it is, its
// text (or picture, for an image), and the version of the file it was
// read or last saved as.
type editState struct {
	path, name string
	st         *editor.State // nil for an image
	img        *imageTab
	ver        sftpsvc.Version
	saving     bool
	loading    bool
	err        string
	// lang is the name of the syntax the text is colored as, "" for
	// plain text.
	lang string
	// conflictOpen asks what to do with a file changed since it was read.
	conflictOpen bool
	// closeSaved closes the tab once the save asked for as it closed is
	// done.
	closeSaved bool
	// focused is set once the text took the focus since the tab showed.
	focused bool
}

// modified is whether the tab has unsaved changes.
func (ed *editState) modified() bool { return ed.st != nil && ed.st.Buffer.Modified() }

// imageTab is the picture of an image open in a tab, read once started.
type imageTab struct {
	bmp     *ui.Bitmap
	big     bool // too large to show
	started bool
	cancel  context.CancelFunc
	loads   int // the reads started, the last of which shows
}

// editorReadLimit is how much reading a file again for the editor
// reads: explicitly confirmed files may be large, but every in-memory
// read has a ceiling.
func editorReadLimit(size int64) int64 {
	if size > sftpsvc.DefaultReadLimit {
		return editorHardReadLimit
	}
	return sftpsvc.DefaultReadLimit
}

// editorWin is the editor window on the host's server, or on this
// computer (remote false), whatever host the files came from.
func (a *App) editorWin(from *conn, remote bool) *conn {
	for _, c := range a.conns {
		if ew := c.ed; ew != nil && ew.local == !remote && (!remote || sameServer(c, from)) {
			return c
		}
	}
	return nil
}

// editorTab is the tab showing the file p, of the host's server or of
// this computer, and its window.
func (a *App) editorTab(from *conn, remote bool, p string) (*conn, *editState) {
	if cn := a.editorWin(from, remote); cn != nil {
		for _, ed := range cn.ed.tabs {
			if ed.path == p {
				return cn, ed
			}
		}
	}
	return nil, nil
}

// showTab shows the tab ed of an editor window, with its file in the
// folders, and brings the window to the front.
func (a *App) showTab(cn *conn, ed *editState) {
	ew := cn.ed
	if i := slices.Index(ew.tabs, ed); i >= 0 {
		ew.at, ew.reveal, ed.focused = i, true, false
	}
	a.treeReveal(cn, ed.path)
	if w := ew.win; w != nil {
		go w.Focus()
	}
	a.invalidate()
}

// editorFor is the editor window for files of the pane from (a files pane
// or an editor window) on its host's server (remote), or on this computer:
// the one open, else a new one, showing the folder dir.
func (a *App) editorFor(from *conn, remote bool, dir string) (*conn, error) {
	if cn := a.editorWin(from, remote); cn != nil {
		return cn, nil
	}
	if a.p.OpenWindow == nil {
		return nil, errors.New("no window for the editor")
	}
	var cn *conn
	if remote {
		c, err := a.makeConn(from.host.ID, layout.Editor, 0)
		if err != nil {
			return nil, err
		}
		cn = c
		cn.dockerTarget = from.dockerTarget
		cn.fs.remote.dir = dir
	} else {
		a.nextConn++
		cn = &conn{id: a.nextConn, kind: layout.Editor, host: a.localHost(localID), fs: a.newFiles()}
		a.conns[cn.id] = cn
	}
	cn.ed = &edWin{local: !remote, at: -1, treeW: a.settings.EditorTreeWidth}
	cn.ed.tree.reset(dir)
	if remote {
		a.startConn(cn)
	}
	a.openEditorWindow(cn)
	return cn, nil
}

// openFileEditor opens the file read, data, in a tab of the editor window
// of its host (or of this computer), which opens if there is none.
func (a *App) openFileEditor(from *conn, remote bool, p string, data []byte, ver sftpsvc.Version) {
	name := sideBase(remote, p)
	if cn, ed := a.editorTab(from, remote, p); ed != nil {
		a.showTab(cn, ed)
		return
	}
	cn, err := a.editorFor(from, remote, sideDir(remote, p))
	if err != nil {
		a.openFailed(from, name, err)
		return
	}
	buf := editor.NewBuffer(string(data))
	lang := editor.LanguageFor(name)
	buf.SetLanguage(lang)
	ed := &editState{path: p, name: name, ver: ver, st: &editor.State{Buffer: buf}}
	if lang != nil {
		ed.lang = lang.Name
	}
	cn.ed.tabs = append(cn.ed.tabs, ed)
	a.showTab(cn, ed)
}

// openImageTab shows the image p, of size bytes, of an editor window's
// folders in a tab.
func (a *App) openImageTab(cn *conn, p string, size int64) {
	ew := cn.ed
	for _, ed := range ew.tabs {
		if ed.path == p {
			a.showTab(cn, ed)
			return
		}
	}
	ed := &editState{path: p, name: sideBase(!ew.local, p), img: &imageTab{}, ver: sftpsvc.Version{Size: size}}
	ew.tabs = append(ew.tabs, ed)
	a.showTab(cn, ed)
}

// loadImage reads and decodes the picture of an image tab off the UI
// thread.
func (a *App) loadImage(cn *conn, ed *editState) {
	im := ed.img
	if im.cancel != nil {
		im.cancel()
	}
	im.bmp, im.big, im.started, im.cancel, ed.err, ed.loading = nil, false, true, nil, "", false
	if ed.ver.Size > previewLimit {
		im.big = true
		return
	}
	local, sc := cn.ed.local, cn.fs.remote.client
	if !local && sc == nil {
		im.started = false // once connected
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ed.loading, im.cancel = true, cancel
	im.loads++
	p, load := ed.path, im.loads
	go func() {
		defer cancel()
		var data []byte
		var err error
		if local {
			data, err = readLocalLimit(p, previewLimit)
		} else {
			data, _, err = sc.ReadFileContext(ctx, p, previewLimit)
		}
		var bmp *ui.Bitmap
		if err == nil {
			bmp, err = decodePreview(data)
		}
		a.post(func() {
			if im.loads != load {
				return // read again since
			}
			ed.loading = false
			switch {
			case errors.Is(err, sftpsvc.ErrReadLimit):
				im.big = true
			case err != nil:
				ed.err = err.Error()
			default:
				im.bmp = bmp
			}
		})
	}()
}

// closeFileTab closes the tab ed, asking first about its unsaved changes.
func (a *App) closeFileTab(cn *conn, ed *editState) {
	if ed.modified() {
		cn.ed.shut, cn.ed.shutOpen = ed, true
		return
	}
	a.dropTab(cn, ed)
}

// dropTab closes the tab ed, whatever it holds: the tab after it shows
// in its place, or the one before it.
func (a *App) dropTab(cn *conn, ed *editState) {
	ew := cn.ed
	i := slices.Index(ew.tabs, ed)
	if i < 0 {
		return
	}
	if ed.img != nil && ed.img.cancel != nil {
		ed.img.cancel()
	}
	ew.tabs = slices.Delete(ew.tabs, i, i+1)
	if ew.at > i || ew.at == len(ew.tabs) {
		ew.at--
	}
	if ew.at >= 0 {
		ew.tabs[ew.at].focused = false
	}
}

// stepTab shows the tab d after the one shown (d -1 before), around the
// ends.
func (a *App) stepTab(cn *conn, d int) {
	ew := cn.ed
	if n := len(ew.tabs); n > 1 {
		a.showTab(cn, ew.tabs[(ew.at+d+n)%n])
	}
}

// openEditorWindow opens the window of an editor, off the frame.
func (a *App) openEditorWindow(cn *conn) {
	ew := cn.ed
	spec := WindowSpec{
		Title:    ew.title,
		Width:    1000,
		Height:   680,
		StateKey: "editor",
		View: func() {
			a.editorWindowView(cn)
		},
		Closing: func() bool { return a.editorClosing(cn) },
		Closed:  func() { a.post(func() { a.editorClosed(cn) }) },
	}
	go func() {
		w := a.p.OpenWindow(spec)
		a.post(func() {
			if a.conns[cn.id] != cn {
				go w.Close() // closed while it opened
				return
			}
			ew.win = w
		})
	}()
}

// editorClosing says whether the editor's window may close, as the user
// closes it: with unsaved changes it stays and asks what to do with them.
func (a *App) editorClosing(cn *conn) bool {
	// A reset of the app lock deletes the drafts with everything else.
	if a.lock.resetting || a.quitting.Load() {
		return true
	}
	if cn.ed.dirty.Load() {
		a.post(func() { cn.ed.closeOpen = true })
		return false
	}
	return a.extQuitApproved || !a.askExternalClose([]layout.Item{cn.item()}, func() { a.closeSession(cn.id) })
}

// editorClosed closes the editor whose window is gone.
func (a *App) editorClosed(cn *conn) {
	if cn.ed != nil {
		cn.ed.win = nil
	}
	a.closeSession(cn.id)
}

// closeEditorWindow closes the window of an editor being closed, and
// forgets it.
func (a *App) closeEditorWindow(cn *conn) {
	a.mu.Lock()
	delete(a.winSvc, cn.id)
	a.mu.Unlock()
	// Its menus are the main window's.
	if mw := a.main; strings.HasPrefix(mw.menu.key, ctxMenuKey) {
		mw.menu, mw.ctx = dropMenu{}, ctxMenu{}
	}
	for _, ed := range cn.ed.tabs {
		if ed.img != nil && ed.img.cancel != nil {
			ed.img.cancel()
		}
	}
	if w := cn.ed.win; w != nil {
		cn.ed.win = nil
		go w.Close()
	}
}

// editorToast shows a toast in the editor's window at its next frame.
func (a *App) editorToast(cn *conn, t func(m locales.Messages) ui.Toast) {
	cn.ed.toasts = append(cn.ed.toasts, t)
	a.invalidate()
}

// saveTab writes a tab's text to its file, unless the file changed since
// (then asks), or anyway when force.
func (a *App) saveTab(cn *conn, ed *editState, force bool) {
	if ed == nil || ed.st == nil || ed.saving || ed.loading {
		return
	}
	ew := cn.ed
	text := ed.st.Buffer.String()
	was := ed.ver
	if force {
		was = sftpsvc.Version{}
	}
	ed.saving, ed.err = true, ""
	local, p := ew.local, ed.path
	var get func(context.Context) (*sftpsvc.Client, error)
	if !local {
		get = cn.fs.transfers.Client
	}
	go func() {
		var ver sftpsvc.Version
		var err error
		if local {
			ver, err = sftpsvc.WriteLocalFile(p, []byte(text), was)
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
			defer cancel()
			var c *sftpsvc.Client
			if c, err = get(ctx); err == nil {
				ver, err = c.WriteFile(p, []byte(text), was)
			}
		}
		a.post(func() {
			ed.saving = false
			switch {
			case errors.Is(err, sftpsvc.ErrChanged):
				ed.conflictOpen, ed.closeSaved, ew.closing = true, false, false
				if i := slices.Index(ew.tabs, ed); i >= 0 {
					ew.at = i
				}
			case err != nil:
				ed.err, ed.closeSaved, ew.closing = err.Error(), false, false
			default:
				ed.ver = ver
				if ed.st.Buffer.String() == text {
					ed.st.Buffer.MarkSaved()
				}
				if ew.closing {
					a.closeWhenSaved(cn)
					return
				}
				if ed.closeSaved {
					ed.closeSaved = false
					if !ed.modified() {
						a.dropTab(cn, ed)
						return
					}
				}
				a.editorToast(cn, func(m locales.Messages) ui.Toast {
					return ui.Toast{Title: m.EditorSaved(shownName(ed.name)), Type: "success"}
				})
			}
		})
	}()
}

// closeWhenSaved closes a window closing once its tabs are saved, or
// stops closing it if one could not be.
func (a *App) closeWhenSaved(cn *conn) {
	ew := cn.ed
	saving := false
	for _, ed := range ew.tabs {
		saving = saving || ed.saving
		if !ed.saving && ed.modified() {
			ew.closing = false // changed again since: stays
			return
		}
	}
	if !saving {
		a.CloseSession(cn.id)
	}
}

// reloadTab reads a tab's file again, over what was edited.
func (a *App) reloadTab(cn *conn, ed *editState) {
	if ed.saving || ed.loading {
		return
	}
	if ed.img != nil {
		a.loadImage(cn, ed)
		return
	}
	ed.loading, ed.err = true, ""
	local, p := cn.ed.local, ed.path
	var get func(context.Context) (*sftpsvc.Client, error)
	if !local {
		get = cn.fs.transfers.Client
	}
	limit := editorReadLimit(ed.ver.Size)
	go func() {
		var data []byte
		var ver sftpsvc.Version
		var err error
		if local {
			data, ver, err = sftpsvc.ReadLocalFile(p, limit)
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
			defer cancel()
			var c *sftpsvc.Client
			if c, err = get(ctx); err == nil {
				data, ver, err = c.ReadFileContext(ctx, p, limit)
			}
		}
		a.post(func() {
			ed.loading = false
			if err != nil {
				ed.err = err.Error()
				return
			}
			ed.ver = ver
			ed.st.Buffer.Set(string(data))
			ed.st.Buffer.MarkSaved()
		})
	}()
}

// tab is the tab shown, nil for none.
func (ew *edWin) tab() *editState {
	if ew.at < 0 || ew.at >= len(ew.tabs) {
		return nil
	}
	return ew.tabs[ew.at]
}

// unsaved are the tabs with unsaved changes.
func (ew *edWin) unsaved() []*editState {
	var out []*editState
	for _, t := range ew.tabs {
		if t.modified() {
			out = append(out, t)
		}
	}
	return out
}

// editorWindowView is an editor window: the tabs of the files open, the
// folders beside the file shown, its text with a status line, and the
// questions and sheets of both.
func (a *App) editorWindowView(cn *conn) {
	c := ui.Current()
	a.mu.Lock()
	if a.winSvc == nil {
		a.winSvc = map[int]*window{}
	}
	a.winSvc[cn.id] = &window{c: c}
	a.mu.Unlock()
	// Its menus are the main window's.
	a.in(a.main, func() { always(func() { a.editorWork(cn) }) })
	a.smallWindow(func(tok theme.Tokens, m locales.Messages) {
		root := c.Root().Style(style.Background(tok.Canvas))
		run := here()
		root.Draw(func(p *ui.Painter, r ui.Rect) {
			run(func() {
				if a.hasBackground() {
					a.paintBackground(p, r, tok)
				}
			})
		})
		type image struct {
			bmp *ui.Bitmap
			fit string
		}
		ui.Watch(val(func() image { return image{a.background.bmp, a.effectiveBackground().Fit} }), func(_, _ image) { root.Repaint() })
		const closed, locked, open = 0, 1, 2
		on(func() int {
			switch {
			case a.conns[cn.id] != cn || cn.ed == nil:
				return closed // the window goes too
			case a.lockGate():
				return locked
			}
			return open
		}, func(what int) {
			switch what {
			case locked:
				a.lockedWindowView(cn)
			case open:
				a.editorBody(cn, tok, m)
			}
		})
	})
}

// editorWork does what an editor window's fields ask for as they change,
// before what shows them reads them.
func (a *App) editorWork(cn *conn) {
	c, ew := ui.Current(), cn.ed
	a.drain()
	if a.conns[cn.id] != cn || cn.ed == nil {
		return
	}
	a.winState = a.main
	defer a.settle()
	if a.lockGate() {
		return
	}
	if !ew.local {
		a.ensureSFTP(cn)
	}
	a.ensureBackground()
	m := locales.In(c.Locale())
	for _, t := range ew.toasts {
		c.AddToast(t(m))
	}
	ew.toasts = nil
	a.refreshForTransfers(cn)

	ed, unsaved := ew.tab(), len(ew.unsaved())
	ew.dirty.Store(unsaved > 0)
	title := m.Local()
	if !ew.local {
		title = a.pv(cn.host.Label())
		if name := cn.containerName(); name != "" {
			title = m.EditorContainerPlace(title, a.pv(shownName(name)))
		}
	}
	if ed != nil {
		title = m.EditorWindowTitle(shownName(ed.name), title)
	}
	if w := ew.win; w != nil && (title != ew.title || (unsaved > 0) != ew.edited) {
		ew.title, ew.edited = title, unsaved > 0
		edited := ew.edited
		go func() {
			w.SetTitle(title)
			w.SetEdited(edited)
		}()
	}
	if ed != nil && ed.img != nil && !ed.img.started {
		a.loadImage(cn, ed)
	}
	if !a.settings.EditorTreeHidden {
		a.saveTreeWidth(ew)
	}
	if ew.closeOpen && unsaved == 0 {
		ew.closeOpen = false // saved meanwhile: it may close
		a.CloseSession(cn.id)
	}
}

// editorBody is what an editor window shows while the app is not locked.
func (a *App) editorBody(cn *conn, tok theme.Tokens, m locales.Messages) {
	ew := cn.ed
	run := here()
	key := func(mods ui.Modifiers, key ui.Key, fn func()) {
		ui.Shortcut(mods, key, func() {
			run(fn)
			changes.Changed()
		})
	}
	on(func() keymap.Combo { return a.keyOf(actSaveFile) }, func(k keymap.Combo) {
		if k.Key != 0 {
			key(k.Mods, k.Key, func() { a.saveTab(cn, ew.tab(), false) })
		}
	})
	key(saveMods, ui.KeyW, func() {
		if ed := ew.tab(); ed != nil {
			a.closeFileTab(cn, ed)
		} else {
			a.CloseSession(cn.id)
		}
	})
	key(ui.Ctrl, ui.KeyTab, func() { a.stepTab(cn, 1) })
	key(ui.Ctrl|ui.Shift, ui.KeyTab, func() { a.stepTab(cn, -1) })

	fill := func(fn func() style.Color) style.Attr { return style.Background(val(fn)) }
	chrome := func() style.Color { return a.editorChromeFill(tok.Sidebar) }
	canvas := func() style.Color { return a.editorWindowFill(tok.Canvas) }
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.TextColor(tok.Text)).Children(func() {
		a.editorTabs(cn, tok, m)
		on(chrome, func(fill style.Color) {
			a.backgroundSeparator(tok.Line, fill).Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill))
		})
		pane := func() {
			on(ew.tab, func(ed *editState) { a.editorPane(cn, ed, tok, m) })
		}
		show(func() bool { return a.settings.EditorTreeHidden }, func() {
			ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), fill(canvas)).Children(pane)
		}, func() {
			ui.Split(bind(&ew.treeW), part(func() {
				ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), fill(chrome)).Children(func() {
					a.treeView(cn, tok, m)
				})
			}), part(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), fill(canvas)).Children(pane)
			})).Limits(ui.SplitLimits{FirstMin: 140, FirstMax: 600}).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
		})
	})

	on(func() *editState {
		for _, t := range ew.tabs {
			if t.conflictOpen {
				return t
			}
		}
		return nil
	}, func(ed *editState) {
		if ed == nil {
			return
		}
		title, msg := m.EditorConflictTitle(), m.EditorConflictMessage(shownName(ed.name))
		if ew.local {
			title, msg = m.EditorDiskConflictTitle(), m.EditorDiskConflictMessage(shownName(ed.name))
		}
		ask(&ed.conflictOpen, func() string { return title }, func() string { return msg }, ui.AlertButton{Label: m.Cancel()}, ui.AlertButton{Label: m.EditorReload(), OnClick: func() {
			a.reloadTab(cn, ed)
		}}, ui.AlertButton{Label: m.Overwrite(), OnClick: func() {
			a.saveTab(cn, ed, true)
		}})
	})
	on(func() *editState { return ew.shut }, func(s *editState) {
		if s == nil {
			return
		}
		ask(&ew.shutOpen, func() string { return m.EditorUnsavedTitle(shownName(s.name)) }, func() string { return m.EditorUnsavedMessage() }, ui.AlertButton{Label: m.Cancel()}, ui.AlertButton{Label: m.DontSave(), OnClick: func() {
			a.dropTab(cn, s)
		}}, ui.AlertButton{Label: m.EditorSave(), OnClick: func() {
			s.closeSaved = true
			a.saveTab(cn, s, false)
		}})
		when(func() bool { return !ew.shutOpen }, func() { ew.shut = nil })
	})
	// What is asked of one tab names it.
	on(func() *editState {
		if list := ew.unsaved(); len(list) == 1 {
			return list[0]
		}
		return nil
	}, func(one *editState) {
		title, save := func() string { return m.EditorUnsavedManyTitle(len(ew.unsaved())) }, m.SaveAll()
		if one != nil {
			title, save = func() string { return m.EditorUnsavedTitle(shownName(one.name)) }, m.EditorSave()
		}
		ask(&ew.closeOpen, title, func() string { return m.EditorUnsavedMessage() }, ui.AlertButton{Label: m.Cancel()}, ui.AlertButton{Label: m.DontSave(), OnClick: func() {
			a.CloseSession(cn.id)
		}}, ui.AlertButton{Label: save, OnClick: func() {
			ew.closing = true
			for _, t := range ew.unsaved() {
				a.saveTab(cn, t, false)
			}
		}})
	})
	a.askView(cn, m)
	a.deleteView(cn, m)
	a.unsafeDstView(cn, m)
	a.conflictView(cn, m)
	a.openAskView(cn, m)
	a.withView(cn, tok, m)
	a.transfersSheet(cn, tok, m)
	a.extViews(cn, tok, m)
}

// saveTreeWidth saves the width of an editor window's folders once it
// rests where it was dragged to, for the windows that open next.
func (a *App) saveTreeWidth(ew *edWin) {
	c := ui.Current()
	if ew.treeW == a.settings.EditorTreeWidth {
		return
	}
	if ew.treeW != ew.treeSeen {
		ew.treeSeen, ew.treeAt = ew.treeW, c.Now()
	}
	if wait := splitRest - c.Now().Sub(ew.treeAt); wait > 0 {
		a.wake(wait)
		return
	}
	st := a.settings
	st.EditorTreeWidth = ew.treeW
	a.ApplySettings(st)
}

// editorTabs is the bar of an editor window: the button showing its
// folders, then a tab for each file open.
func (a *App) editorTabs(cn *conn, tok theme.Tokens, m locales.Messages) {
	ew := cn.ed
	ui.Row().Style(style.Height(38), style.NoShrink(true), style.Width(style.Fill), style.Padding(0, theme.Space(2)), style.Gap(theme.Space(2)), style.Align(style.Center), style.Background(val(func() style.Color { return a.editorChromeFill(tok.Sidebar) }))).Children(func() {
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.Folders, On: icons.FoldersOn, Label: m.EditorShowFolders(), Toggle: true, Active: !a.settings.EditorTreeHidden, Size: Small}
		}, func() {
			st := a.settings
			st.EditorTreeHidden = !st.EditorTreeHidden
			a.ApplySettings(st)
		})
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(style.Fill)).Scrollbars(false).Children(func() {
			ui.Row().Style(style.Gap(theme.Space(1)), style.Height(style.Fill), style.Align(style.Center)).Children(func() {
				// A tab is made anew as its file is renamed.
				type tab struct {
					ed   *editState
					name string
				}
				each(func() []*editState { return slices.Clone(ew.tabs) }, func(ed *editState) tab { return tab{ed, ed.name} }, func(ed *editState) {
					a.editorTabChip(cn, ed, tok, m)
				})
			})
		})
	})
}

// editorTabChip is the tab of a file open in an editor window: its icon
// and name, whether it is edited or busy, and its close button, shown
// while it is the tab shown or under the pointer.
func (a *App) editorTabChip(cn *conn, ed *editState, tok theme.Tokens, m locales.Messages) {
	ew := cn.ed
	on := func() bool { return ew.tab() == ed }
	chip := ui.Row().Style(style.Height(28), style.MaxWidth(240), style.NoShrink(true), style.Gap(theme.Space(2)), style.Padding(0, theme.Space(1), 0, theme.Space(3)), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Cursor(style.CursorPointer)).
		Tooltip(val(func() string { return shownName(a.editorWhere(cn, ed.path)) }))
	hovered := hoverOf(chip)
	chip.Style(style.Dynamic(val(func() style.Attr {
		switch {
		case on():
			return style.Of(style.Background(tok.Inset), style.BorderWidth(1), style.BorderColor(tok.Line))
		case hovered():
			return style.Background(tok.Hover)
		}
		return style.Of()
	}))).OnClick(func() {
		if !on() {
			a.showTab(cn, ed)
		}
	}).Children(func() {
		fileImage(entryIcon(sftpsvc.Entry{Name: ed.name}), 14)
		ui.Text(shownName(ed.name)).Style(style.FontSize(theme.Footnote), style.SingleLine(true), style.Shrink(1), style.MinWidth(0), style.Dynamic(val(func() style.Attr {
			if on() {
				return style.FontWeight(600)
			}
			return style.TextColor(tok.TextMuted)
		})))
		const busy, conflict, failed, edited = 1, 2, 3, 4
		anew(func() int {
			switch {
			case ed.saving || ed.loading:
				return busy
			case ed.conflictOpen:
				return conflict
			case ed.err != "":
				return failed
			case ed.modified():
				return edited
			}
			return 0
		}, func(what int) {
			warn := func(label func() string) {
				ui.Icon(icons.Warning.SVG).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(tok.Warning)).Label(val(label))
			}
			switch what {
			case busy:
				ui.Spinner().Style(style.Width(12), style.Height(12))
			case conflict:
				warn(func() string {
					if ew.local {
						return m.EditorDiskConflictTitle()
					}
					return m.EditorConflictTitle()
				})
			case failed:
				warn(func() string { return m.ErrGeneric(securityText(m, ed.err)) })
			case edited:
				dot(tok.Accent).Label(m.EditorModified())
			}
		})
		IconButton{Icon: icons.Close, Label: m.EditorCloseTab(shownName(ed.name)), Size: Tiny}.Show(func() {
			a.closeFileTab(cn, ed)
		}).Style(style.Invisible(val(func() bool { return !on() && !hovered() })))
	})
	when(func() bool { return on() && ew.reveal }, func() {
		chip.ScrollIntoView(ui.ScrollIntoViewOptions{})
		ew.reveal = false
	})
}

// editorWhere is where the file p of an editor window is: on its host,
// or this computer's path.
func (a *App) editorWhere(cn *conn, p string) string {
	if cn.ed.local {
		return p
	}
	return a.pv(cn.host.Target()) + ":" + p
}

// editorPane is the file shown in an editor window: where it is, with
// its connection and buttons, its text or picture, and a status line.
func (a *App) editorPane(cn *conn, ed *editState, tok theme.Tokens, m locales.Messages) {
	c, ew := ui.Current(), cn.ed
	if ed == nil {
		ui.Column().Key("noedit").Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(theme.Space(4))).Children(func() {
			ui.Text(m.EditorNoFile()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
		})
		return
	}
	busy := func() bool { return ed.saving || ed.loading }
	modified := func() bool { return ed.modified() }
	ui.Row().Key("edbar").Style(style.Height(32), style.NoShrink(true), style.Width(style.Fill), style.Padding(0, theme.Space(2), 0, theme.Space(3)), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
		ui.Text(val(func() string { return shownName(a.editorWhere(cn, ed.path)) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
		ui.Spacer()
		show(func() bool { return !ew.local }, func() {
			st := func() session.Status { return cn.s.Status() }
			anew(func() style.Color { return stateColor(tok, st().State) }, func(v style.Color) {
				dot(v)
			})
			show(func() bool { return st().State != session.Connected }, func() {
				ui.Text(val(func() string { return a.pv(a.statusText(m, cn.host, st(), c.Now())) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Shrink(1))
			})
		})
		reload := func() string {
			reload := m.EditorReloadFromServer()
			if ew.local {
				reload = m.EditorReloadFromDisk()
			}
			return reload
		}
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.Refresh, Label: reload(), Size: Small, Disabled: busy()}
		}, func() {
			a.reloadTab(cn, ed)
		})
		show(func() bool { return ed.st != nil }, func() {
			liveIconButton(func() IconButton {
				return IconButton{Icon: icons.Save, Label: m.EditorSave(), Size: Small, Disabled: busy() || !modified()}
			}, func() {
				a.saveTab(cn, ed, false)
			})
		})
	})
	ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
	show(func() bool {
		im := ed.img
		return im != nil
	}, func() {
		anew(func() *imageTab { return ed.img }, func(im *imageTab) {
			ui.Box().Key("edimg:"+ed.path).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Align(style.Center), style.Justify(style.Center), style.Overflow(style.Clip), style.Padding(theme.Space(4))).Children(func() {
				anew(func() int {
					switch {
					case ed.loading:
						return 1
					case im.big || ed.err != "":
						return 2
					case im.bmp != nil:
						return 3
					}
					return 0
				}, func(v int) {
					switch v {
					case 1: // ed.loading
						ui.Spinner()
					case 2: // im.big || ed.err != ""
						msg := func() string {
							msg := m.ImageTooLarge(humanSize(ed.ver.Size))
							if !im.big {
								msg = m.ImageFailed(securityText(m, ed.err))
							}
							return msg
						}
						ui.Column().Style(style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
							ui.Icon(icons.Warning.SVG).Style(style.Width(22), style.Height(22), style.TextColor(tok.Warning))
							ui.Text(val(msg)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
						})
					case 3: // im.bmp != nil
						ui.Image(picture(func() *ui.Bitmap { return im.bmp })).Fit(ui.ScaleDown).Style(style.Width(style.Fill), style.Height(style.Fill)).Label(val(func() string { return shownName(ed.name) }))
					}
				})
			})
		})
	}, func() {
		on(a.hasBackground, func(clear bool) {
			ed.st.Theme = nil
			if clear {
				ed.st.Theme = editor.DefaultTheme(c.Theme())
				// Nonzero RGB with zero alpha avoids the editor's zero-value
				// default substitution while leaving only its default fill clear.
				bg := tok.Canvas
				bg.A = 0
				ed.st.Theme.Background = bg
			}
			v := editor.View(ed.st).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
			when(func() bool { return !ed.focused }, func() {
				v.Focus()
				ed.focused = true
			})
		})
	})
	ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
	ui.Row().Key("edstatus").Style(style.Height(28), style.NoShrink(true), style.Width(style.Fill), style.Padding(0, theme.Space(3)), style.Gap(theme.Space(2)), style.Align(style.Center), style.Background(tok.Fill)).Children(func() {
		show(func() bool { return ed.st != nil }, func() {
			a.syntaxSelect(ed, m)
		})
		ui.Spacer()
		anew(func() int {
			switch {
			case busy():
				return 1
			case ed.err != "" && ed.st != nil:
				return 2
			case modified():
				return 3
			}
			return 0
		}, func(v int) {
			switch v {
			case 1: // busy()
				ui.Spinner()
			case 2: // ed.err != "" && ed.st != nil
				ui.Text(val(func() string { return m.ErrGeneric(securityText(m, ed.err)) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.Danger), style.SingleLine(true), style.Shrink(1))
			case 3: // modified()
				ui.Text(m.EditorModified()).Style(style.FontSize(theme.Caption), style.TextColor(tok.Accent), style.SingleLine(true))
			}
		})
		anew(func() int {
			switch {
			case ed.st != nil:
				return 1
			case ed.img.bmp != nil:
				return 2
			}
			return 0
		}, func(v int) {
			switch v {
			case 1: // ed.st != nil
				ui.Text(val(func() string { return humanSize(int64(ed.st.Buffer.Len())) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
			case 2: // ed.img.bmp != nil
				bw := func() int { v, _ := ed.img.bmp.Size(); return v }
				bh := func() int { _, v := ed.img.bmp.Size(); return v }
				ui.Text(val(func() string { return m.ImageDims(strconv.Itoa(bw()), strconv.Itoa(bh()), humanSize(ed.ver.Size)) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
			}
		})
	})
}

// syntaxSelect chooses the syntax the editor colors its text as.
func (a *App) syntaxSelect(ed *editState, m locales.Messages) {
	plain := m.PlainText()
	opts := []string{plain}
	for _, l := range editor.Languages() {
		opts = append(opts, l.Name)
	}
	var choice string
	linked(&choice, func() string { return cmp.Or(ed.lang, plain) })
	formSelect(&choice, opts).OnChange(func() {
		lang := choice
		if lang == plain {
			lang = ""
		}
		if lang != ed.lang {
			ed.lang = lang
			ed.st.Buffer.SetLanguage(editor.LanguageNamed(lang))
		}
	}).Label(m.EditorSyntax()).Tooltip(m.EditorSyntax()).Style(style.FontSize(theme.Caption))
}

// toast shows a toast at the next frame, from the UI thread.
func (a *App) toast(t func(m locales.Messages) ui.Toast) {
	a.toasts = append(a.toasts, t)
	a.invalidate()
}

// toastIn shows a toast in the window of cn: its editor window's, else
// the main one.
func (a *App) toastIn(cn *conn, t func(m locales.Messages) ui.Toast) {
	if cn != nil && cn.ed != nil {
		a.editorToast(cn, t)
		return
	}
	a.toast(t)
}

// sideDir is the folder of the entry at p, a path of a side.
func sideDir(remote bool, p string) string {
	if remote {
		return sftpsvc.RemoteParent(p)
	}
	return filepath.Dir(p)
}
