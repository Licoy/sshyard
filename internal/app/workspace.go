package app

import (
	"github.com/Licoy/sshyard/internal/assets"
	"runtime"
	"strconv"
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/internal/vt"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// dragSession is a pane, terminal or files, dragged by its tab or its
// header; Tab is the tab's ID when it is dragged by its tab, which moves
// the tab when it is dropped on another, 0 by its header.
type dragSession struct {
	ID, Tab int
	press   *tabPress
}

// paneDrop is what a pane takes dropped: a dragSession or a dragHost.
type paneDrop interface{ paneDrop() }

func (dragSession) paneDrop() {}
func (dragHost) paneDrop()    {}

// dropTarget is where a drag over the panes would land.
type dropTarget struct {
	pane int // the node
	edge layout.Edge
}

// paneNode is the node of the pane showing a session, 0 for none.
func (a *App) paneNode(id int) int {
	if _, n := a.ws.Locate(id); n != nil {
		return n.ID
	}
	return 0
}

// edgeFor is where on a pane w×h a drop at x, y lands: the outer quarter
// of a side splits the pane there, the middle replaces it.
func edgeFor(x, y, w, h float32) layout.Edge {
	if w <= 0 || h <= 0 {
		return layout.Center
	}
	fx, fy := x/w, y/h
	type cand struct {
		d float32
		e layout.Edge
	}
	best := cand{1, layout.Center}
	for _, c := range []cand{{fx, layout.Left}, {1 - fx, layout.Right}, {fy, layout.Top}, {1 - fy, layout.Bottom}} {
		if c.d < 0.25 && c.d < best.d {
			best = c
		}
	}
	return best.e
}

// edgeRect is the part of a pane a drop at edge would take.
func edgeRect(r ui.Rect, e layout.Edge) ui.Rect {
	switch e {
	case layout.Left:
		r.W /= 2
	case layout.Right:
		r.X += r.W / 2
		r.W /= 2
	case layout.Top:
		r.H /= 2
	case layout.Bottom:
		r.Y += r.H / 2
		r.H /= 2
	}
	return r
}

func stateColor(tok theme.Tokens, st session.State) style.Color {
	switch st {
	case session.Connected:
		return tok.Success
	case session.Connecting, session.Reconnecting, session.Idle:
		return tok.Warning
	case session.Failed:
		return tok.Danger
	}
	return tok.TextMuted
}

// tabLabel names a tab by its focused pane: its host, or what its
// terminal reported as the settings choose (tabName).
func (a *App) tabLabel(t *layout.Tab) string {
	if t.Title != "" {
		return t.Title
	}
	cn := a.conns[t.Focused().ID]
	if cn == nil {
		return ""
	}
	name := a.connLabel(cn)
	if src := a.tabSource(cn); src != "" {
		name = tabName("", a.settings.TabTitle, name, src, a.termHomes(cn)...)
	}
	if n := len(t.Panes()); n > 1 {
		return name + " +" + strconv.Itoa(n-1)
	}
	return name
}

// kindIcon is the icon of a pane kind, the "-fill" one when on.
func kindIcon(k layout.Kind, on bool) *icons.Icon {
	switch {
	case k == layout.Files && on:
		return icons.FolderOn
	case k == layout.Files:
		return icons.Folder
	case k == layout.AI && on:
		return icons.RobotOn
	case k == layout.AI:
		return icons.Robot
	case k == layout.Broadcast && on:
		return icons.BroadcastOn
	case k == layout.Broadcast:
		return icons.Broadcast
	case k == layout.Logs && on:
		return icons.FileTextOn
	case k == layout.Logs:
		return icons.FileText
	case k == layout.Snippets:
		return icons.API
	case k == layout.History:
		return icons.History
	case k == layout.Monitor && on:
		return icons.MonitorOn
	case k == layout.Monitor:
		return icons.Monitor
	case k == layout.Usage && on:
		return icons.UsageOn
	case k == layout.Usage:
		return icons.Usage
	case k == layout.HostInfo && on:
		return icons.InfoOn
	case k == layout.HostInfo:
		return icons.Info
	case k == layout.Docker && on:
		return icons.DockerOn
	case k == layout.Docker:
		return icons.Docker
	case k == layout.Desktop && on:
		return icons.DesktopOn
	case k == layout.Desktop:
		return icons.Desktop
	case k == layout.Services && on:
		return icons.ServicesOn
	case k == layout.Services:
		return icons.Services
	case k == layout.Tmux && on:
		return icons.TmuxOn
	case k == layout.Tmux:
		return icons.Tmux
	case on:
		return icons.TerminalOn
	}
	return icons.Terminal
}

// OpenFilesBeside opens a files pane on the focused pane's host, to its
// right.
func (a *App) OpenFilesBeside() {
	t := a.ws.ActiveTab()
	cn := a.focused()
	if t == nil || cn == nil {
		return
	}
	a.OpenFiles(cn.host.ID, openAt{pane: t.Focus, edge: a.filesEdge()}, cn)
}

// filesEdge is where a files pane opened from a terminal goes, as the
// settings say.
func (a *App) filesEdge() layout.Edge {
	if a.settings.FilesEdge == settings.FilesBelow {
		return layout.Bottom
	}
	return layout.Right
}

// openFilesLabel names opening a files pane at edge of a pane.
func openFilesLabel(m locales.Messages, edge layout.Edge) string {
	if edge == layout.Bottom {
		return m.OpenFilesBelow()
	}
	return m.OpenFilesBeside()
}

// SplitFocused opens a terminal on the focused pane's host beside it.
func (a *App) SplitFocused(edge layout.Edge) {
	t := a.ws.ActiveTab()
	cn := a.focused()
	if t == nil || cn == nil {
		return
	}
	at := openAt{pane: t.Focus, edge: edge}
	if _, err := a.open(cn.host.ID, layout.Terminal, at, cn); err != nil {
		a.toast(func(m locales.Messages) ui.Toast {
			return ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"}
		})
	}
}

// CloseFocused closes the focused pane.
func (a *App) CloseFocused() {
	if cn := a.focusedPane(); cn != nil {
		a.CloseSession(cn.id)
	}
}

func (a *App) closeTab(t *layout.Tab) {
	a.closeItems(t.Items())
}

// tempBadge marks a tab or pane on a temporary host of quick connect.
func tempBadge(m locales.Messages, tok theme.Tokens) {
	ui.Box().Key("temp").Style(style.NoShrink(true), style.Padding(1, 6), style.Radius(theme.Capsule), style.Background(tok.Accent.Alpha(0.14))).Children(func() {
		ui.Text(m.Temporary()).Style(style.FontSize(theme.Caption), style.FontWeight(500), style.TextColor(tok.Accent), style.SingleLine(true))
	})
}

// scpBadge marks a files pane whose files move with scp and the server's
// shell: the server has no SFTP, or chosen when the host was set to scp.
func scpBadge(m locales.Messages, tok theme.Tokens, chosen bool) {
	note := m.ScpFallbackNote()
	if chosen {
		note = m.ScpChosenNote()
	}
	ui.Box().Key("scp").Style(style.NoShrink(true), style.Padding(1, 6), style.Radius(theme.Capsule), style.Background(tok.Warning.Alpha(0.14))).
		Label(note).Tooltip(note).Children(func() {
		ui.Text("SCP").Style(style.FontSize(theme.Caption), style.FontWeight(500), style.TextColor(tok.Warning), style.SingleLine(true))
	})
}

// toolbarTrail is the toolbar's right padding: a small gap before the
// window buttons where they sit on the right (Windows, Linux), and the
// toolbar's own margin where they do not (macOS, on the left).
func toolbarTrail(bar ui.TitleBar) float32 {
	if bar.Right > 0 {
		return bar.Right + 6
	}
	return 12
}

// paneHeadHeight is the height of a pane's header: its title's line and
// room round it; paneHeadIcon the size of its host's tile.
const (
	paneHeadHeight = 28
	paneHeadIcon   = 16
)

func (a *App) tabStrip(m locales.Messages, tok theme.Tokens) {
	// The title bar's part over the content: the tabs on its foot, the
	// app's own buttons at the end, clear of the window buttons. The
	// settings cover the sessions: no tabs while they show, and the
	// settings button, lit, closes them.
	bar := ui.Current().TitleBar()
	ui.Row().Key("toolbar").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(style.Fill), style.Gap(8), style.Align(style.Center), style.Dynamic(func() style.Attr { return style.Padding(0, toolbarTrail(bar.Get()), 0, 0) })).Children(func() {
		show(func() bool { return a.page == pageSettings }, func() {
			ui.Spacer()
		}, func() {
			a.tabs(m, tok)
		})
		barLine("appbtns").Style(style.Gap(theme.Space(1))).Children(func() {
			a.appButtons(m)
		})
	})
}

func (a *App) terminalPage(m locales.Messages, tok theme.Tokens) {
	on(a.ws.ActiveTab, func(t *layout.Tab) {
		if t == nil {
			a.welcomePage(m, tok)
			return
		}
		show(func() bool { return a.findable() != nil }, func() {
			ui.FindBar(bind(&a.finding), bind(&a.query), val(func() int {
				if cn := a.findable(); cn != nil {
					return len(cn.tv.matches)
				}
				return 0
			}), bind(&a.match))
		})
		ui.Box().Key("panes").Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(paneGap/2)).Children(func() {
			on(func() *layout.Node { return t.Root }, func(n *layout.Node) { a.nodeView(t, n, tok, m) })
		})
		a.syncPasteDialog(m)
	})
}

// findable is the focused pane when the find bar finds in it: a terminal.
func (a *App) findable() *conn {
	if cn := a.focused(); cn != nil && cn.kind == layout.Terminal {
		return cn
	}
	return nil
}

// settleWorkspace keeps the workspace's own state in step with what the
// window shows: the welcome page's dots, the focus off tool panes, and
// what the find bar found.
func (a *App) settleWorkspace() {
	if a.page != pageWorkspace {
		return
	}
	t := a.ws.ActiveTab()
	if t == nil {
		a.finding = false
		return
	}
	a.field.leave()
	a.settleFocus(t)
	cn := a.findable()
	if cn == nil {
		a.finding = false
		return
	}
	now := ui.Current().Now()
	if !a.finding {
		cn.tv.updateFind("", false, now)
		return
	}
	if wait := cn.tv.updateFind(a.query, true, now); wait > 0 {
		a.wake(wait)
	}
	a.match = max(min(a.match, len(cn.tv.matches)-1), 0)
	if a.found != a.query || cn.tv.current != a.match {
		a.found = a.query
		cn.tv.showMatch(a.match)
	}
}

// welcomePage is what a window with no tab shows: the ways to start.
func (a *App) welcomePage(m locales.Messages, tok theme.Tokens) {
	c, f := ui.Current(), &a.field
	still := func() bool { return c.Preferences().ReduceMotion }
	page := ui.Column().Key("welcome").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(12))
	// A background image of the user's own shows without the dots.
	dots := func() bool { return !a.hasBackground() }
	var content, controls []ui.Element
	page.Draw(func(p *ui.Painter, r ui.Rect) {
		if !dots() {
			return
		}
		f.pane, f.content, f.controls = page.Bounds(), ui.Rect{}, f.controls[:0]
		for _, el := range content {
			f.hold(el, false)
		}
		for _, el := range controls {
			f.hold(el, true)
		}
		f.draw(p, r, tok, still())
	})
	ui.Watch(val(dots), func(_, _ bool) { page.Repaint() })
	// The page only watches the pointer: the presses on the buttons stay
	// theirs.
	seen := func(ev inputEvent) bool {
		if dots() && f.handle(ev, still()) {
			page.Repaint()
		}
		return false
	}
	onMoves(onPresses(page, seen), seen)
	page.Children(func() {
		content = append(content, ui.Image(a.logo).Style(style.Width(64), style.Height(64), style.NoShrink(true), style.Radius(theme.RadiusSheet)).Label(m.AppName()),
			ui.Text(m.WelcomeTitle()).Style(style.FontWeight(600), style.FontSize(theme.Title1), style.Margin(4, 0, 4, 0)),
			ui.Text(m.WelcomeHint()).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted)))
		ui.Row().Key("start").Style(style.Width(style.Fill), style.Wrap(true), style.Justify(style.Center), style.Gap(theme.Space(2)), style.Margin(theme.Space(2), 0, theme.Space(2), 0)).Children(func() {
			controls = append(controls,
				pill(m.QuickMigration(), true, false, false, func() { a.openSettings(prefMigration) }),
				pill(m.QuickConnect(), false, false, false, a.OpenQuickConnect),
				pill(m.NewHost(), false, false, false, func() { a.openEditor(nil) }))
		})
	})
}

func (a *App) ratio(n *layout.Node) *float32 {
	p, ok := a.pct[n.ID]
	if !ok {
		v := n.Ratio * 100
		if v <= 0 || v >= 100 {
			v = 50
		}
		p = &v
		a.pct[n.ID] = p
	}
	return p
}

func (a *App) nodeView(t *layout.Tab, n *layout.Node, tok theme.Tokens, m locales.Messages) {
	if n == nil {
		return
	}
	type shape struct {
		leaf bool
		axis layout.Axis
		a, b *layout.Node
	}
	on(func() shape { return shape{n.Leaf(), n.Axis, n.A, n.B} }, func(v shape) {
		if v.leaf {
			a.paneView(t, n, tok, m)
			return
		}
		// evenRow drops the ratio kept here for the split.
		p := bindTo(func() float32 { return *a.ratio(n) }, func(v float32) { *a.ratio(n) = v })
		w := a.winState
		ui.Watch(p.Get, func(v, _ float32) {
			if share := v / 100; n.Ratio != share {
				n.Ratio = share
				a.in(w, changes.Changed)
			}
		})
		first := part(func() { a.nodeView(t, v.a, tok, m) })
		second := part(func() { a.nodeView(t, v.b, tok, m) })
		split := ui.SplitVerticalPercent
		if v.axis == layout.Row {
			split = ui.SplitPercent
		}
		divider := split(p, first, second)
		divider.Style(style.Width(style.Fill), style.Height(style.Fill))
		if v.axis == layout.Row {
			// Only the user's edits fire OnChange. The panes still have
			// their old bounds here, but the signal has the new percentage.
			divider.OnChange(func() {
				room := divider.LayoutBounds().W - 1
				left := room * (p.Peek() / 100)
				a.keepRailColumn(v.a, left-paneGap)
				a.keepRailColumn(v.b, room-left-paneGap)
			})
		}
	})
}

// onTokens are the tokens for what is drawn on bg: tok, unless the other
// appearance's text reads better on it (a dark terminal scheme in light
// mode, or a light one in dark mode).
func onTokens(tok theme.Tokens, bg style.Color) theme.Tokens {
	other := theme.LightTokens()
	if !tok.Dark {
		other = theme.DarkTokens()
	}
	if theme.Contrast(other.Text, bg) > theme.Contrast(tok.Text, bg) {
		return other
	}
	return tok
}

// paneGap is the gutter between two panes, and from the edges of the
// content: half of it round each pane and half round all.
const paneGap = 4

func (a *App) paneView(t *layout.Tab, n *layout.Node, tok theme.Tokens, m locales.Messages) {
	on(func() *conn { return a.conns[n.Item.ID] }, func(cn *conn) {
		if cn != nil {
			a.connPane(t, n, cn, tok, m)
		}
	})
}

// connPane is the pane n of tab t showing cn.
func (a *App) connPane(t *layout.Tab, n *layout.Node, cn *conn, tok theme.Tokens, m locales.Messages) {
	c := ui.Current()
	multi := func() bool { return len(t.Panes()) > 1 }
	focused := func() bool { return t.Focus == n.ID }
	bg := func() style.Color {
		if cn.kind != layout.Terminal {
			return tok.Inset
		}
		return a.termPalette(tok).Background
	}
	// Each pane is a card on the canvas: a hairline edge, a soft shadow,
	// and the same gutter all round, paneGap between two panes and from
	// the edges of the content. (The gutter is the padding of a box the
	// card fills: a margin on a card that fills would push it out on the
	// right and at the bottom.)
	var pane ui.Element
	ui.Box().Key("pw:"+strconv.Itoa(n.ID)).Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(paneGap/2)).Children(func() {
		pane = ui.Column().Key("pane:"+strconv.Itoa(n.ID)).Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Radius(theme.RadiusCard), style.Overflow(style.Clip),
			style.Background(val(func() style.Color {
				if a.hasBackground() {
					return style.Transparent // paneBackground's
				}
				return a.contentFill(bg(), paneAlpha)
			})),
			theme.Shadow(tok.Card).Attr(),
			style.Dynamic(val(func() style.Attr {
				edge := func(w float32, col style.Color) style.Attr {
					return style.Of(style.BorderWidth(w), style.BorderColor(col))
				}
				switch {
				case a.clipAsk != nil && a.clipAsk.open && a.clipAsk.pane == cn.id:
					// The ask names a pane by number. Outline that pane in the accent
					// color, wider than the focus hairline, until the question is gone.
					return edge(2, tok.Accent)
				case a.bc.synced[cn.id]:
					// What is typed goes to it too.
					return edge(2, tok.Accent.Alpha(0.7))
				case multi() && focused():
					return edge(1, tok.Accent.Alpha(0.7))
				}
				return edge(1, tok.Line)
			})))
		a.paneBackground(pane, tok, bg)
		size := pane.Size()
		w := a.winState
		ui.Watch(size.Get, func(_, _ ui.Size) {
			if b := pane.Bounds(); w.paneBounds[cn.id] != b {
				w.paneBounds[cn.id] = b
				changes.Changed()
			}
		})
		pane.Children(func() {
			switch {
			case cn.kind == layout.AI:
				a.aiPane(t, n, cn, tok, m)
				return
			case isTool(cn.kind):
				a.toolPaneView(cn, tok, m)
				return
			case cn.kind == layout.Desktop:
				a.desktopPane(t, n, cn, tok, m)
				return
			}
			// The header is drawn on the pane's color: on a terminal scheme
			// of the other appearance it takes that appearance's tokens, so
			// its text and buttons keep their contrast.
			on(func() bool { return onTokens(tok, bg()).Dark }, func(bool) {
				head := onTokens(tok, bg())
				ui.Themed(head.Apply(*c.Theme())).Key("headbar").Style(style.Background(style.Transparent), style.NoShrink(true), style.Width(style.Fill)).Children(func() {
					a.sessionHead(t, n, cn, head, m, multi, focused)
				})
			})
			state := func() session.State {
				if cn.s == nil {
					return session.Connected
				}
				return cn.s.Status().State
			}
			if cn.kind == layout.Files {
				a.filesBody(t, n, cn, func() float32 { return size.Get().Width }, tok, m)
			} else {
				a.termElement(t, n, cn, tok, m)
				a.xferBanner(cn, tok, m)
				show(func() bool {
					return cn.s != nil && state() == session.Connected && a.metricsWanted(a.liveHost(cn.host))
				}, func() {
					a.metricsBar(cn, tok, m)
				})
			}
			show(func() bool { return state() != session.Connected }, func() { a.banner(cn, tok, m) })
		})
	})
	a.paneDrops(n, cn, pane, tok)
}

// sessionHead is the header of a terminal or files pane and the line
// under it, in the tokens tok that read on the pane's color.
func (a *App) sessionHead(t *layout.Tab, n *layout.Node, cn *conn, tok theme.Tokens, m locales.Messages, multi, focused func() bool) {
	title := func() string {
		if cn.kind == layout.Files {
			return m.FilesPane(a.pv(cn.host.Label()))
		}
		return a.pv(cn.host.Label())
	}
	mark := func(cond func() bool, ic *icons.Icon, tip string) {
		show(cond, func() {
			ui.Row().Style(style.NoShrink(true), style.Align(style.Center)).Label(tip).Tooltip(tip).Children(func() {
				ui.Icon(ic.SVG).Style(style.Width(Tiny), style.Height(Tiny), style.TextColor(tok.Accent))
			})
		})
	}
	head := a.paneHead(cn, m, func() {
		// How its session is first; then a terminal shows its host
		// as the sidebar does, the others what they are, in its
		// color.
		if cn.s != nil {
			on(func() session.State { return cn.s.Status().State }, func(st session.State) { dot(stateColor(tok, st)) })
		}
		if cn.kind == layout.Terminal {
			rows(func() []assets.Host { return []assets.Host{a.liveHost(cn.host)} }, func(_ int, h assets.Host) { hostAvatar(tok, h, paneHeadIcon) })
		} else {
			type look struct {
				on   bool
				tint style.Color
			}
			on(func() look { return look{focused(), hostTint(tok, a.liveHost(cn.host))} }, func(v look) {
				softTile(kindIcon(cn.kind, v.on), v.tint, paneHeadIcon)
			})
		}
		ui.Text(val(title)).Style(style.FontWeight(600), style.FontSize(theme.Footnote), style.SingleLine(true), style.Shrink(1), style.MinWidth(0),
			style.TextColor(val(func() style.Color {
				if !focused() && multi() {
					return tok.TextMuted
				}
				return tok.Text
			})))
		// The program takes the mouse: say so, and how to select.
		mark(func() bool { return cn.kind == layout.Terminal && cn.s != nil && cn.s.Term.Modes().MouseTracking }, icons.Mouse, m.MouseReporting())
		mark(func() bool { return a.bc.synced[cn.id] }, icons.KeyboardOn, m.BroadcastLiveOn())
		show(func() bool { return isTemp(cn.host.ID) }, func() { tempBadge(m, tok) })
		if cn.fs != nil {
			type scp struct{ on, chosen bool }
			on(func() scp {
				if cl := cn.fs.remote.client; cl != nil && cl.SCP() {
					return scp{true, cl.Protocol() == sftpsvc.SCPOnly}
				}
				return scp{}
			}, func(v scp) {
				if v.on {
					scpBadge(m, tok, v.chosen)
				}
			})
		}
		if cn.kind == layout.Terminal {
			on(func() string { return cn.host.ID }, func(id string) { a.paneForwards(m, tok, id) })
		}
		ui.Text(val(func() string { return a.pv(cn.host.Target()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Shrink(1))
	}, func() float32 {
		w := paneHeadIcon + 8 + titleRoom(title())
		if cn.s != nil {
			w += 7 + 8
		}
		return w
	}, func() []barAction { return a.paneActions(t, n, cn, focused(), m) }, nil)
	head.OnClick(func() {
		t.Focus = n.ID
		a.focusReq = cn.id
		changes.Changed()
	})
	ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
}

// paneActions are the actions of a session pane's header, as many as fit
// shown and the others in its More menu: a terminal finds and opens its
// host's files, a files pane shows this computer's, its transfers, follows
// the terminal and opens one; both split.
func (a *App) paneActions(t *layout.Tab, n *layout.Node, cn *conn, focused bool, m locales.Messages) []barAction {
	// Its action works on the pane it is in.
	on := func(do func()) func() {
		return func() {
			t.Focus = n.ID
			do()
		}
	}
	var acts []barAction
	if isTemp(cn.host.ID) {
		acts = append(acts, barAction{Key: "saveas", Button: IconButton{Icon: icons.Save, Label: m.SaveAsHost(), Size: Tiny},
			Do: on(func() { a.SaveTempAs(cn.id) })})
	}
	if cn.kind == layout.Terminal {
		finding := a.finding && focused
		acts = append(acts,
			barAction{Key: "find", Button: IconButton{Icon: icons.Search, Label: m.Find(), Size: Tiny, Active: finding},
				Do: on(func() { a.finding = !finding })},
			barAction{Key: "files", Button: IconButton{Icon: icons.Folder, Label: m.OpenFilesHere(), Size: Tiny, Disabled: !remoteOnly(cn)},
				Do: on(func() { a.OpenFiles(cn.host.ID, openAt{pane: n.ID, edge: a.filesEdge()}, cn) })})
	} else {
		acts = append(acts,
			barAction{Key: "dual", Button: IconButton{Icon: icons.LocalDisk, On: icons.LocalDiskOn, Label: m.ShowLocalFiles(), Toggle: true, Active: a.settings.FilesDual, Size: Tiny},
				Do: on(a.toggleDual)},
			a.transfersAction(cn, m))
		if len(cn.fs.edits) > 0 {
			acts = append(acts, a.extEditsAction(cn, m))
		}
		if f, ok := a.followAction(t, n, cn, m); ok {
			acts = append(acts, f)
		}
		acts = append(acts, barAction{Key: "term", Button: IconButton{Icon: icons.Terminal, Label: m.OpenTerminalBeside(), Size: Tiny},
			Do: on(func() { a.Connect(cn.host.ID, openAt{pane: n.ID, edge: layout.Right}) })})
	}
	return append(acts,
		barAction{Key: "splitright", Button: IconButton{Icon: icons.SplitRight, Label: m.SplitRight(), Size: Tiny},
			Do: on(func() { a.SplitFocused(layout.Right) })},
		barAction{Key: "splitdown", Button: IconButton{Icon: icons.SplitDown, Label: m.SplitDown(), Size: Tiny},
			Do: on(func() { a.SplitFocused(layout.Bottom) })})
}

func (a *App) paneDrops(n *layout.Node, cn *conn, pane ui.Element, tok theme.Tokens) {
	run := here()
	show := func(to *dropTarget) {
		run(func() {
			if was := a.dropPreview; to == nil && (was == nil || was.pane != n.ID) || to != nil && was != nil && *was == *to {
				return
			}
			a.dropPreview = to
			pane.Repaint()
		})
	}
	pane.DrawOver(func(p *ui.Painter, r ui.Rect) {
		run(func() {
			if to := a.dropPreview; to != nil && to.pane == n.ID {
				dropPreview(p, r, to.edge, tok)
			}
		})
	})
	edge := func(at ui.Point) layout.Edge {
		b := pane.Bounds()
		return edgeFor(at.X-b.X, at.Y-b.Y, b.W, b.H)
	}
	// Disallowed by tab gesture mode, onto itself, or a second files or
	// AI pane into a tab, which has one at most.
	takes := func(s dragSession, at layout.Edge) bool {
		return s.press.canSplit() && s.ID != cn.id && a.fits(s.ID, n, at)
	}
	// A tab let go before the preview had a frame to show splits nothing.
	shown := func(p *tabPress) bool {
		return p == nil || !p.previewed.IsZero() && ui.Current().Now().After(p.previewed)
	}
	pane.OnDragMove(func(s dragSession, at ui.Point) {
		run(func() {
			if e := edge(at); takes(s, e) {
				if s.press != nil && s.press.previewed.IsZero() {
					s.press.previewed = ui.Current().Now()
				}
				show(&dropTarget{pane: n.ID, edge: e})
			} else {
				show(nil)
			}
		})
	}).OnDragOver(func(_ dragSession, over bool) {
		if !over {
			show(nil)
		}
	}).OnDrop(func(s dragSession, at ui.Point) {
		run(func() {
			show(nil)
			if e := edge(at); takes(s, e) && shown(s.press) {
				a.ws.Move(s.ID, n.ID, e)
				a.focusReq = s.ID
				a.saveLayout()
				changes.Changed()
			}
		})
	})
	pane.OnDragMove(func(_ dragHost, at ui.Point) {
		show(&dropTarget{pane: n.ID, edge: edge(at)})
	}).OnDragOver(func(_ dragHost, over bool) {
		if !over {
			show(nil)
		}
	}).OnDrop(func(h dragHost, at ui.Point) {
		run(func() {
			show(nil)
			a.Connect(h.ID, openAt{pane: n.ID, edge: edge(at)})
			a.saveLayout()
			changes.Changed()
		})
	})
}

// dropPreview shows on a pane r the region a drop at edge would give
// the item: a translucent accent fill of it, inset as a pane is, with an
// accent outline.
func dropPreview(p *ui.Painter, r ui.Rect, edge layout.Edge, tok theme.Tokens) {
	er := edgeRect(r, edge)
	const inset = 4
	er = ui.Rect{X: er.X + inset, Y: er.Y + inset, W: er.W - 2*inset, H: er.H - 2*inset}
	rad := theme.RadiusCard - inset
	p.Fill(er, tok.Accent.Alpha(0.28), rad)
	p.Border(er, tok.Accent, 2, rad)
}

func (a *App) termElement(t *layout.Tab, n *layout.Node, cn *conn, tok theme.Tokens, m locales.Messages) {
	tv := cn.tv
	a.showing(cn)
	term := ui.Box().Key("term").Focusable().FocusRing(false).
		Label(val(func() string { return m.Terminal() + " " + cn.host.Label() })).
		Style(style.Grow(1), style.Width(style.Fill), style.Overflow(style.Clip), style.Cursor(val(func() style.CursorShape {
			switch {
			case tv.barHover || tv.barDrag:
				return style.CursorDefault // the scrollbar's, not a text's
			case tv.link.on:
				return style.CursorPointer
			case cn.s.Term.Modes().MouseTracking:
				return style.CursorDefault // the program's, not a text's
			}
			return style.CursorText
		})))
	run := here()
	var pal theme.Terminal
	// What the terminal is told as the app's state changes.
	n0 := 0
	ui.WatchFunc(func() int {
		changes.Track()
		term.Focused()
		term.Size().Get()
		n0++
		return n0
	}, func(_, _ int) {
		run(func() {
			pal = a.termPalette(tok)
			// Let the multiline paste dialog keep the keyboard until it closes.
			waiting := a.bc.pasteAsk && a.bc.pasteFrom == cn.id
			if a.focusReq == cn.id && a.page == pageWorkspace && !waiting {
				tv.blink.at = time.Time{}
				a.focusReq = 0
				term.Focus()
			}
			has := term.Focused()
			tv.local = isLocal(cn.host.ID)
			tv.focusChanged(has)
			tv.cursorBlink = a.settings.TerminalCursorBlink
			tv.lineNumbers, tv.timestamps = a.settings.TerminalLineNumbers, a.settings.TerminalTimestamps
			tv.scrollOnKey = a.settings.TerminalScrollOnKey
			tv.cursorStyle = vt.CursorBlock
			switch a.settings.TerminalCursorStyle {
			case settings.CursorBar:
				tv.cursorStyle = vt.CursorBar
			case settings.CursorUnderline:
				tv.cursorStyle = vt.CursorUnderline
			}
			tv.clear = a.clearContent
			tv.hl, tv.hlOverride, tv.hlFullScreen = a.highlighter(), a.settings.Highlight.Override, a.settings.Highlight.FullScreen
			a.suggestFrame(cn, has)
			term.Repaint()
		})
	}, nil)
	a.pathListView(cn, term, m)
	term.OnFocus(func(in bool) {
		if in && t.Focus != n.ID {
			t.Focus = n.ID
			changes.Changed()
		}
	})
	term.OnHover(func(in bool) {
		if !in && !tv.barDrag && tv.barHover {
			tv.barHover = false
			changes.Changed()
		}
	})
	// Files dropped on a local terminal type their paths at its prompt,
	// as macOS Terminal does; on a remote one they are sent with rz or
	// trz, as the user chooses.
	term.OnFileDrop(func(files []string) {
		run(func() {
			if len(files) == 0 {
				return
			}
			if isLocal(cn.host.ID) {
				// pasteNow writes to this terminal alone, never to those typed
				// into with it: the paths name this computer's files.
				if s := dropText(files, runtime.GOOS, a.shell(cn.host.ID).ID); s != "" {
					tv.pasteNow(s)
				}
				t.Focus = n.ID
				a.focusReq = cn.id
			} else if a.settings.AnyTerminalTransferEnabled() && cn.s.Status().State == session.Connected {
				a.dropOnRemote(cn, files)
				t.Focus = n.ID
			}
			changes.Changed()
		})
	})
	win := &window{c: ui.Current()}
	// A program reading the mouse takes the right click; else it opens the
	// menu.
	taken := false
	input := func(ev inputEvent) bool {
		// A left click gives the terminal the keyboard back. A right click
		// must not: focusing here inserts the find bar and the tab dot,
		// which would move the menu's place.
		if ev.Kind == inputPointerDown && ev.Button == 0 {
			t.Focus = n.ID
			if !term.Focused() {
				a.focusReq = cn.id
			}
		}
		if a.altTabKey(ev) {
			return true
		}
		tv.shortcuts = a.settings.Shortcuts
		tv.fanout = a.fanoutFrom(cn)
		tv.holdPaste = func(text string) bool { return a.holdPaste(cn, text) }
		tv.rightClick, tv.copyOnSelect = a.settings.TerminalRightClick, a.settings.CopyOnSelect
		tv.openLink = win.OpenURL
		tv.zoomFont = a.stepTermFont
		// While a transfer has the shell, Ctrl+C stops it and the other
		// keys go nowhere.
		took := a.xferKey(cn, ev) || a.disconnectedTermKey(cn, ev) || tv.input(ev, win)
		if ev.Kind == inputPointerDown && ev.Button == 1 {
			taken = took
		}
		return took
	}
	onInput(term, tv.caret, input)
	// The menu takes the secondary press, and with it its release, before
	// the terminal's handlers see them, so they are given to it from here,
	// ahead of the menu.
	right, run := false, here()
	term.ObserveInput(func(ev ui.InputEvent) {
		in := observedInput(ev)
		if a.menu.key == "" && in.Kind == inputPointerDown && menuPress(in) {
			in.Button, right = 1, true
			run(func() { input(in) })
			return
		}
		if in.Kind == inputPointerUp && right {
			in.Button, right = 1, false
			run(func() { input(in) })
			return
		}
		tv.shortcuts = a.settings.Shortcuts
		tv.appKey(in)
	})
	a.contextMenu(term, func() []menuEntry {
		return a.termEntries(t, n, cn, tv, win, m)
	}, func() bool {
		was := taken
		taken = false
		return !was
	})
	term.Draw(func(p *ui.Painter, r ui.Rect) { run(func() { tv.paint(p, r, &pal, term.Focused()) }) })
}

// termEntries are the context menu of a terminal pane n of tab t.
func (a *App) termEntries(t *layout.Tab, n *layout.Node, cn *conn, tv *termView, svc *window, m locales.Messages) []menuEntry {
	sel := tv.SelectedText()
	noFiles, noAI := !remoteOnly(cn), !canAI(cn)
	edge, other := a.filesEdge(), layout.Bottom
	if edge == layout.Bottom {
		other = layout.Right
	}
	focus := func(do func()) func() {
		return func() {
			t.Focus = n.ID
			do()
		}
	}
	entries := []menuEntry{
		a.bound(actTermCopy, menuEntry{Icon: icons.Copy, Label: m.Copy(), Disabled: sel == "", Do: func() { svc.WriteClipboard(sel) }}),
		a.bound(actTermPaste, menuEntry{Icon: icons.Paste, Label: m.Paste(), Do: focus(func() {
			tv.pasteClipboard(svc)
			a.focusReq = cn.id
		})}),
		a.bound(actFind, menuEntry{Icon: icons.Search, Label: m.Find(), Do: focus(func() { a.finding = true })}),
		a.bound(actClearScreen, menuEntry{Icon: icons.Clear, Label: m.ClearScreen(), Do: focus(func() { tv.clearScreen() })}),
	}
	if a.canReconnect(cn) {
		entries = append(entries, a.bound(actReconnect, menuEntry{Icon: icons.Reconnect, Label: m.Reconnect(), Do: focus(func() { a.reconnectPane(cn) })}))
	}
	if hasBreak(cn.host) {
		entries = append(entries, a.bound(actSendBreak, menuEntry{Icon: icons.SendBreak, Label: m.SendBreak(), Disabled: !canBreak(cn), Do: func() { a.sendBreak(cn) }}))
	}
	return append(append(entries, []menuEntry{
		menuSep,
		a.bound(actSplitRight, menuEntry{Icon: icons.SplitRight, Label: m.SplitRight(), Do: focus(func() { a.SplitFocused(layout.Right) })}),
		a.bound(actSplitDown, menuEntry{Icon: icons.SplitDown, Label: m.SplitDown(), Do: focus(func() { a.SplitFocused(layout.Bottom) })}),
		a.bound(actOpenFiles, menuEntry{Icon: icons.Folder, Label: openFilesLabel(m, edge), Disabled: noFiles, Do: focus(a.OpenFilesBeside)}),
		{Label: openFilesLabel(m, other), Disabled: noFiles, Do: focus(func() {
			a.OpenFiles(cn.host.ID, openAt{pane: n.ID, edge: other}, cn)
		})},
		a.bound(actOpenAI, menuEntry{Icon: icons.Robot, Label: m.OpenAIRight(), Disabled: noAI, Do: focus(func() {
			a.OpenAI(cn.host.ID, openAt{pane: n.ID, edge: layout.Right}, cn.id)
		})}),
		{Label: m.OpenAIBelow(), Disabled: noAI, Do: focus(func() {
			a.OpenAI(cn.host.ID, openAt{pane: n.ID, edge: layout.Bottom}, cn.id)
		})},
		{Icon: icons.Robot, Label: m.AskAI(), Disabled: sel == "" || noAI, Do: func() { a.AskAI(cn, sel) }},
		menuSep,
	}...), append(a.windowEntries(m, 0, cn.id), []menuEntry{
		menuSep,
		a.bound(actClosePane, menuEntry{Icon: icons.Close, Label: m.ClosePane(), Do: func() { a.closeSoon(cn.id) }}),
	}...)...)
}

// canReconnect reports whether pane cn can be reconnected (or unlocked to
// start) right now. A session that failed because its host key changed
// stays gated behind host-key review until the user reviews it.
func (a *App) canReconnect(cn *conn) bool {
	if cn == nil || cn.s == nil {
		return false
	}
	st := cn.s.Status()
	if st.State == session.Idle && cn.waitingSecrets {
		return !a.unlock.busy
	}
	switch st.State {
	case session.Failed:
		if session.Classify(st.Err) == session.KindHostChanged && !cn.restoredQuiet {
			return false
		}
		return true
	case session.Disconnected, session.Exited, session.Reconnecting:
		return true
	}
	return false
}

// reconnectPane reconnects pane cn, or unlocks secrets to start it when it
// was waiting on the encrypted store. It returns whether a reconnect or
// unlock was started.
func (a *App) reconnectPane(cn *conn) bool {
	if !a.canReconnect(cn) {
		return false
	}
	if cn.kind == layout.Terminal {
		a.focusReq = cn.id
	}
	st := cn.s.Status()
	if st.State == session.Idle && cn.waitingSecrets {
		a.withSecrets(func() {
			if a.conns[cn.id] == cn {
				cn.waitingSecrets = false
				cn.restorePending = false
				cn.restoredQuiet = false
				cn.s.Start()
			}
		})
		return true
	}
	cn.handled = nil
	cn.restoredQuiet = false
	if a.connectionNeedsSecrets(cn.host) {
		a.withSecrets(func() {
			if a.conns[cn.id] == cn {
				cn.s.Reconnect()
			}
		})
	} else {
		cn.s.Reconnect()
	}
	return true
}

// disconnectedTermKey handles Enter on a focused, reconnectable terminal
// pane so the user can reconnect without reaching for the mouse. It leaves
// modifiers, app shortcuts, IME composition and live sessions untouched.
func (a *App) disconnectedTermKey(cn *conn, ev inputEvent) bool {
	if cn == nil || cn.kind != layout.Terminal || cn.tv == nil || cn.tv.preedit != "" {
		return false
	}
	if ev.Kind != inputKeyDown || ev.Mods != 0 || ev.Key != ui.KeyEnter {
		return false
	}
	if isAppShortcut(a.settings.Shortcuts, ev.Key, ev.Mods) {
		return false
	}
	return a.reconnectPane(cn)
}

// bannerKeyCap draws a compact keycap tinted with a banner's accent color.
func bannerKeyCap(col style.Color, s string) {
	ui.Box().Style(style.MinWidth(20), style.Height(18), style.Padding(0, 5), style.Radius(theme.RadiusSmall), style.Background(col.Alpha(0.14)), style.BorderWidth(1), style.BorderColor(col.Alpha(0.28)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Text(s).Style(style.FontSize(theme.Caption), style.FontWeight(600), style.SingleLine(true))
	})
}

// banner tells how the session of cn is while it is not connected, with
// what to do about it.
func (a *App) banner(cn *conn, tok theme.Tokens, m locales.Messages) {
	type status struct {
		state      session.State
		err, hop   string
		retry      time.Time
		preConnect bool
		attempt    int
	}
	on(func() status {
		st := cn.s.Status()
		v := status{state: st.State, hop: st.Hop, retry: st.Retry, preConnect: st.PreConnect, attempt: st.Attempt}
		if st.Err != nil {
			v.err = st.Err.Error()
		}
		return v
	}, func(status) { a.statusBanner(cn, cn.s.Status(), tok, m) })
}

func (a *App) statusBanner(cn *conn, st session.Status, tok theme.Tokens, m locales.Messages) {
	c := ui.Current()
	waiting := func() bool { return st.State == session.Idle && cn.waitingSecrets }
	col := tok.Warning
	if st.State == session.Failed {
		col = tok.Danger
	}
	actionLabel := func() string {
		actionLabel := m.Reconnect()
		if waiting() {
			actionLabel = m.SecretsRetry()
			if a.unlocked() {
				actionLabel = m.Connect()
			}
		}
		return actionLabel
	}
	// A rounded notice floating inside the bottom of the pane card.
	ui.Row().Key("banner").Style(style.Margin(0, 8, 8, 8), style.Padding(6, 8, 6, 12), style.MinHeight(36), style.Gap(8), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Background(col.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(col.Alpha(0.22))).Children(func() {
		show(func() bool {
			return !waiting() && (st.State == session.Connecting || st.State == session.Reconnecting || st.State == session.Idle)
		}, func() {
			ui.Spinner()
		}, func() {
			ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(col))
		})
		text := func() string {
			text := a.pv(a.statusText(m, cn.host, st, c.Now()))
			if waiting() {
				text = m.SecretsLockedTitle()
				if a.unlocked() {
					text = m.Connect()
				}
			}
			return text
		}
		ui.Text(val(text)).Style(style.FontSize(theme.Footnote), style.Grow(1), style.Shrink(1))
		show(func() bool { return cn.kind == layout.Terminal && a.canReconnect(cn) }, func() {
			enterKey := shortcutText(runtime.GOOS, 0, ui.KeyEnter)
			tip := func() string {
				tip := actionLabel()
				if !waiting() {
					k := a.keyOf(actReconnect)
					tip = m.BannerReconnectHint(enterKey, shortcutText(runtime.GOOS, k.Mods, k.Key))
				}
				return tip
			}
			ui.Row().Key("banner-key").Style(style.NoShrink(true), style.Gap(theme.Space(1)), style.Align(style.Center)).Tooltip(val(tip)).Children(func() {
				bannerKeyCap(col, enterKey)
				ui.Text(val(actionLabel)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
			})
		})
		show(waiting, func() {
			liveIconButton(func() IconButton {
				return IconButton{Icon: icons.Key, Label: actionLabel(), Size: Small, Disabled: a.unlock.busy}
			}, func() {
				a.reconnectPane(cn)
			})
		})
		switch st.State {
		case session.Failed, session.Disconnected, session.Exited, session.Reconnecting:
			if cn.kind == layout.Terminal {
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Save, Label: m.LogSaveOutput(), Disabled: a.p.SaveFile == nil, Size: Small}
				}, func() {
					a.saveBuffer(cn, m)
				})
			}
			// The record of how the login went, for a report: it names no
			// password, key or answer (session.AuthTrace).
			if trace := session.AuthTrace(st.Err); trace != "" {
				IconButton{Icon: icons.Copy, Label: m.CopyAuthTrace(), Size: Small}.Show(func() {
					c.WriteClipboard("SSHYard " + runtime.GOOS + "/" + runtime.GOARCH + "\n" + trace)
					c.AddToast(ui.Toast{Title: m.Copied(), Type: "success"})
				})
			}
			if session.Classify(st.Err) == session.KindHostChanged {
				IconButton{Icon: icons.HostKey, Label: m.HostKeyReview(), Size: Small}.Show(func() {
					a.reviewHostKey(cn)
				})
			}
			show(func() bool { return a.canReconnect(cn) }, func() {
				IconButton{Icon: icons.Reconnect, Label: m.Reconnect(), Size: Small}.Show(func() {
					a.reconnectPane(cn)
				})
			})
		}
	})
	if st.State == session.Reconnecting {
		// The seconds left count down.
		tick(func() time.Duration {
			d := st.Retry.Sub(c.Now()) % time.Second
			if d <= 0 {
				d = time.Second
			}
			return d + 50*time.Millisecond
		})
	}
}
