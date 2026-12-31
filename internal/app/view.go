package app

import (
	"slices"
	"time"

	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// View builds the main window.
func (a *App) View() { a.frameView(a.main) }

// frameView builds workspace window w (see windows.go): the main one, or
// another without the sidebar and the settings. It runs once: what shows
// follows the app's fields through changes (see live.go), and what needs
// doing as they change is frameWork's.
func (a *App) frameView(w *winState) {
	c := ui.Current()
	a.mu.Lock()
	if w == a.main {
		a.svc, a.live = &window{c: c}, true
	} else {
		if a.wsSvc == nil {
			a.wsSvc = map[int]*window{}
		}
		a.wsSvc[w.id] = &window{c: c}
	}
	a.mu.Unlock()
	// Native callbacks run between events and use the real clock; the Tester
	// uses its own clock so clipboard snapshots and toast Undo expire together.
	if a.p.Post == nil {
		a.clip.now = func() time.Time { return c.Now() }
	}
	a.in(w, func() {
		// First, so that it runs before what shows the fields it settles.
		n := 0
		ui.WatchFunc(func() int {
			changes.Track()
			c.WindowActive().Get()
			n++
			return n
		}, func(_, _ int) { a.frameWork(w) }, nil)
		a.themeWindow()
		a.observe(c.Root())
		a.paintRoot()
		type look struct {
			mode  int
			dark  bool
			local string
			theme theme.Mode
		}
		on(func() look {
			v := look{dark: c.Theme().Dark, theme: a.settings.Theme, local: c.Locale()}
			switch locked := a.ready() && a.lock.locked; {
			case !slices.Contains(a.wins, w):
				v.mode = viewNone
			case !a.ready() || locked:
				v.mode = viewUnlock
				if w != a.main {
					v.mode = viewLockedBody
				} else if locked {
					v.mode = viewLock
				}
			}
			return v
		}, func(v look) {
			switch v.mode {
			case viewLockedBody:
				a.lockedBody()
			case viewUnlock:
				a.unlockView()
			case viewLock:
				a.lockView()
			case viewWorkspace:
				a.workspaceView(w)
			}
		})
	})
}

// What a workspace window shows: its workspace, or what stands in for it
// while the app is locked, or its secrets are.
const (
	viewWorkspace = iota
	viewNone
	viewLockedBody
	viewUnlock
	viewLock
)

// observe has the input in el, the window's root or an overlay over it,
// make its window the focused one, and what follows the app's fields read
// them once its handlers have run.
func (a *App) observe(el ui.Element) {
	c, w := ui.Current(), a.winState
	el.ObserveInput(func(ev ui.InputEvent) {
		a.noteInput(ev)
		if slices.Contains(a.wins, w) {
			a.focusWin, a.winState = w, w
		}
		c.Post(changes.Changed)
	})
}

// themeWindow gives the window the app's theme, following the system's
// appearance or not as the settings say.
func (a *App) themeWindow() {
	c := ui.Current()
	type key struct {
		theme theme.Mode
		font  string
		prefs ui.Preferences
	}
	ui.Watch(val(func() key { return key{a.settings.Theme, a.fonts.ui, c.Preferences()} }), func(k, _ key) {
		of := func(dark bool) *ui.Theme {
			base := ui.LightTheme()
			tok := theme.For(k.theme, dark)
			if tok.Dark {
				base = ui.DarkTheme()
			}
			base = base.WithPreferences(k.prefs)
			base.Font = k.font
			return tok.Apply(*base)
		}
		if light, dark := of(false), of(true); light.Dark != dark.Dark {
			c.SetTheme(nil)
			c.SetThemes(light, dark)
		} else {
			c.SetTheme(light)
		}
	})
}

// smallWindow makes the view of a window other than the workspaces', the
// tray panel's or an editor's, with body: again as the theme or the
// language changes.
func (a *App) smallWindow(body func(tok theme.Tokens, m locales.Messages)) {
	c := ui.Current()
	a.in(a.main, func() {
		always(func() { a.applyZoom(false) })
		a.themeWindow()
		c.Root().ObserveInput(func(ev ui.InputEvent) {
			a.noteInput(ev)
			c.Post(changes.Changed)
		})
		type look struct {
			dark  bool
			local string
			theme theme.Mode
		}
		on(func() look { return look{c.Theme().Dark, c.Locale(), a.settings.Theme} }, func(look) {
			body(currentTokens(), locales.In(c.Locale()))
		})
	})
}

// frameWork does what the app's fields ask for as they change, before
// what shows them reads them.
func (a *App) frameWork(w *winState) {
	c := ui.Current()
	// What was posted runs in the window last focused, as between events.
	a.settle()
	a.drain()
	if !slices.Contains(a.wins, w) {
		return
	}
	defer a.settle()
	if ui.Untrack(c.WindowActive().Get) {
		a.focusWin = w
	}
	a.winState = w
	defer a.noteHeld()
	defer a.markShown(w)
	a.closeEmpty(w)
	a.applyZoom(w == a.main)
	m := locales.In(c.Locale())
	// What toasts would tell, which may name hosts, waits for the unlock.
	locked := a.ready() && a.lockGate()
	if !locked && w == a.sheetWin() {
		for _, t := range a.toasts {
			c.AddToast(t(m))
		}
		a.toasts = nil
	}
	w.tabKeys.digits = [10]bool{}
	if !a.ready() || locked {
		w.leaveDesktopScreen()
		return
	}
	if w == a.main {
		a.commitAgentSocket()
		if wait := a.advanceHostBatch(c.Now()); wait > 0 {
			a.wake(wait)
		}
	}
	a.commitMetricsMount()
	a.syncMetrics()
	a.wakeUndo()
	a.followCwd()
	a.watchTmux()
	a.watchLogs(m)
	a.localName = m.LocalTerminal()
	a.nameTools(m)
	a.bc.synced = a.syncSet()
	a.fontToasts(m)
	// A sheet has its own focus outside the workspace. Leave its keys
	// alone, while a workspace with no focused control keeps its shortcuts.
	a.settleShortcuts(!c.FocusInOverlay())
	a.watchCommands()
	a.ensureBackground()
	a.clearContent = a.hasBackground() || c.Vibrancy().Get() && a.settings.ContentMaterial == settings.MaterialTranslucent
	a.settleWorkspace()
	if w == a.sheetWin() {
		a.checkFailures(m)
	}
	if !a.sidebarHidden() {
		a.sbWidth = min(max(a.sbWidth, sidebarMin), sidebarMax)
		a.saveSidebarWidth()
	}
	a.observeLayout()
}

// paintRoot paints the window's own surface: the user's background image,
// else the material behind it or the sidebar's solid fill.
func (a *App) paintRoot() {
	c := ui.Current()
	root := c.Root()
	root.Style(s.Dynamic(val(func() s.Attr {
		tok := theme.LightTokens()
		if c.Theme().Dark {
			tok = theme.DarkTokens()
		}
		switch {
		case !a.ready() || a.lock.locked, a.hasBackground():
			return s.Background(tok.Canvas)
		case c.Vibrancy().Get():
			return s.Background(s.Transparent)
		}
		return s.Background(tok.Sidebar)
	})))
	run := here()
	root.Draw(func(p *ui.Painter, r ui.Rect) {
		run(func() {
			if a.zoom.desktop > 0 {
				a.zoom.device = p.Scale() / c.Zoom()
			}
			if a.ready() && !a.lock.locked && a.hasBackground() {
				a.paintBackground(p, r, currentTokens())
			}
		})
	})
	type image struct {
		bmp    *ui.Bitmap
		fit    string
		locked bool
	}
	ui.Watch(val(func() image {
		return image{a.background.bmp, a.effectiveBackground().Fit, !a.ready() || a.lock.locked}
	}), func(_, _ image) { root.Repaint() })
}

// workspaceView is a window's title bar, sidebar and content, and the
// app's sheets while it is the window they show in.
func (a *App) workspaceView(w *winState) {
	c := ui.Current()
	m, tok := locales.In(c.Locale()), currentTokens()
	a.shortcuts()
	// The window: one title bar across the top, on the window's material
	// (or its solid fill) as the sidebar under it, which holds the hosts,
	// or the settings' pages while they show, beside the canvas of the
	// content. In the workspace the content's bottom band is the status
	// bar, and a rail of IconButtons runs down its right edge, with the
	// panel it opens beside the panes.
	// Each part shows the material as the appearance settings say: the
	// sidebar and the title bar (clear), and the content (clearContent),
	// through a lighter fill of its own.
	clear := func() bool { return c.Vibrancy().Get() && a.settings.ChromeMaterial != settings.MaterialOpaque }
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.TextColor(tok.Text)).Children(func() {
		on(a.screenDesktop, func(cn *conn) {
			if cn != nil {
				a.desktopScreenView(cn, tok, m)
				return
			}
			on(clear, func(clear bool) { a.titleBar(m, tok, clear) })
			show(func() bool { return a.showSecretsStatus() && a.page != pageSettings }, func() { a.secretsBanner(m, tok) })
			// The sidebar and the content, split at a line the user drags to
			// size the sidebar; hidden, the content takes the whole width.
			sidebar := func() {
				if w != a.main {
					return
				}
				on(clear, func(clear bool) {
					ui.Themed(tok.SidebarTheme(*windowTheme(), clear)).Key("sidebar").Style(s.Width(s.Fill), s.Height(s.Fill), s.Dynamic(val(func() s.Attr {
						if a.hasBackground() || !clear {
							return s.Background(a.chromeFill(tok.Sidebar))
						}
						return s.Background(s.Transparent)
					}))).Children(func() {
						show(func() bool { return a.page == pageSettings }, func() { a.settingsNav(m, tok) }, func() { a.sidebarView(m, tok) })
					})
				})
			}
			content := func() {
				fill := func(fn func() s.Color) s.Attr { return s.Background(val(fn)) }
				inWorkspace := func() bool { return a.page == pageWorkspace }
				ui.Column().Key("main").Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), fill(func() s.Color { return a.contentFill(tok.Canvas, canvasAlpha) })).Children(func() {
					ui.Row().Key("body").Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
						ui.Column().Key("content").Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Height(s.Fill), fill(func() s.Color { return a.contentRegionFill(tok.Canvas) })).Children(func() {
							show(inWorkspace, func() { a.terminalPage(m, tok) }, func() { a.settingsPage(m, tok) })
						})
						show(inWorkspace, func() { a.railView(m, tok) })
					})
					show(inWorkspace, func() { a.statusBar(m, tok) })
				})
			}
			ui.Split(bind(&a.sbWidth), part(sidebar), part(content)).Collapsed(val(a.sidebarHidden)).
				Limits(ui.SplitLimits{FirstMin: sidebarMin, FirstMax: sidebarMax}).
				Style(s.Grow(1), s.Shrink(1), s.MinHeight(0), s.Width(s.Fill))
		})
	})
	a.closeAskView(m, w)
	a.desktopPasteView(m)
	show(func() bool { return w == a.sheetWin() }, func() { a.sheetViews(m, tok) })
}

// sheetViews are the app's sheets, each shown while its state asks.
func (a *App) sheetViews(m locales.Messages, tok theme.Tokens) {
	a.editorView(m)
	a.groupView(m)
	a.multiSelectView(m)
	a.hostBatchView(m)
	a.tabRenameView(m)
	a.snippetSheets(m)
	a.credView(m)
	a.proxyView(m)
	a.targetView(m)
	a.remoteListView(m)
	a.backupView(m)
	a.defaultPasswordView(m)
	a.fwdView(m)
	a.fwdDeleteView(m)
	a.highlightView(m)
	a.installView(m)
	a.quickView(m)
	a.paletteView(m)
	if a.p.DebUpdates != nil {
		a.debUpdateView(m, tok)
	}
	a.importView(m)
	a.migrationView(m)
	a.promptsView(m)
	a.oscAskView(m)
	a.xferAskView(m)
	a.xferDropView(m)
	a.aiSheets(m)
	a.aiAttachmentPreviewView(m, tok)
	a.costView(m)
	a.unlockModal(m, tok)
	a.masterPasswordView(m)
	a.lockFormView(m)
}

// sidebarMin and sidebarMax bound the width the sidebar is dragged to.
const sidebarMin, sidebarMax = 160, 480

// sidebarHidden reports whether the hosts' sidebar is hidden: the
// settings' pages always show theirs.
func (a *App) sidebarHidden() bool {
	return a.winState != a.main || a.settings.SidebarHidden && a.page != pageSettings
}

// setSidebarHidden hides the hosts' sidebar, or shows it again.
func (a *App) setSidebarHidden(on bool) {
	st := a.settings
	st.SidebarHidden = on
	a.ApplySettings(st)
}

// saveSidebarWidth saves the sidebar's width once it rests where it was
// dragged to.
func (a *App) saveSidebarWidth() {
	c := ui.Current()
	if a.sbWidth == a.settings.SidebarWidth {
		return
	}
	if a.sbWidth != a.sbSeen {
		a.sbSeen, a.sbAt = a.sbWidth, c.Now()
	}
	if wait := splitRest - c.Now().Sub(a.sbAt); wait > 0 {
		a.wake(wait)
		return
	}
	st := a.settings
	st.SidebarWidth = a.sbWidth
	a.ApplySettings(st)
}
