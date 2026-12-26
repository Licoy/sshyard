package app

import (
	"slices"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// tabHeight and tabWidth size a tab, which stands on the title bar's
// foot; tabs narrow alike when there are many, as a browser's, down to
// tabMinWidth, or as the settings choose (tabWidths) to tabCompactWidth,
// or all of them tabIconWidth wide. tabInset is the track's padding at its sides, room for the
// active tab's flare, which curves as wide: the content's gutter. Beside
// the sidebar the track has none at its start: the first tab stands on the
// sidebar's separator, its side going on up the line. tabGap is the room
// between two; tabRadius rounds a tab's top.
const (
	tabHeight       = 36
	tabWidth        = 200
	tabMinWidth     = 132
	tabCompactWidth = 80
	tabIconWidth    = 44
	tabInset        = paneGap
	tabGap          = 2
	tabRadius       = theme.RadiusControl
)

// tabWidths are the width of a tab where there is room for all, and the
// one it narrows to where there is not, for the setting mode
// (settings.TabWidth).
func tabWidths(mode string) (width, narrowest float32) {
	switch mode {
	case settings.TabWidthCompact:
		return tabWidth, tabCompactWidth
	case settings.TabWidthIcon:
		return tabIconWidth, tabIconWidth
	}
	return tabWidth, tabMinWidth
}

// tabMoreWidth is the room the button listing the tabs that do not fit
// takes after the track, and tabAddWidth the new tab's: a 28 DIP
// IconButton and its gap.
const (
	tabMoreWidth = 28 + tabGap
	tabAddWidth  = 28 + tabGap
)

// tabsShown is the first tab and how many the title bar shows in room
// DIPs (0 before it was measured: all) for tabs that narrow to narrowest,
// keeping the active one among them and, as far as it can, the first it
// showed before.
func tabsShown(n, active, start int, room, narrowest float32) (int, int) {
	fit := func(room float32) int {
		return max(int((room-2*tabInset+tabGap)/(narrowest+tabGap)), 1)
	}
	if room <= 0 || fit(room) >= n {
		return 0, n
	}
	k := fit(room - tabMoreWidth)
	if active >= 0 && active < start {
		start = active
	}
	if active >= start+k {
		start = active - k + 1
	}
	return min(max(start, 0), n-k), k
}

// tabWheelStep is how many tabs a scroll of d DIPs moves the title bar's
// by, toward the last for a positive d, and what of it is left for the
// next: a notch of a mouse wheel moves one, a touchpad's small moves
// (precise) one for each half of narrowest, the tabs' least width, they
// add up to. rest is what the last left.
func tabWheelStep(rest, d float32, precise bool, narrowest float32) (int, float32) {
	if !precise {
		switch {
		case d > 0:
			return 1, 0
		case d < 0:
			return -1, 0
		}
		return 0, 0
	}
	if rest*d < 0 {
		rest = 0 // turned back
	}
	rest += d
	room := narrowest / 2
	n := int(rest / room)
	return n, rest - float32(n)*room
}

// tabs stand on the title bar's foot as a browser's: the active one in
// the content's fill, its top rounded and its foot flared into the
// content it joins; the others flat, muted and apart by short lines, lit
// on hover in a rounded box clear of the foot. Each shows the host as the sidebar does, its close button
// while it is active or under the pointer, and at once as the pointer
// comes, a tip of where its panes are. The tabs that do not fit go in the
// popover of a button after them, and the button for a new tab follows;
// the wheel, or a touchpad either way, moves along them, and the active
// one comes back into view once another is chosen.
func (a *App) tabs(m locales.Messages, tok theme.Tokens) {
	w := a.winState
	area := ui.Row().Key("tabarea").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(style.Fill), style.Gap(tabGap), style.Align(style.End), style.Overflow(style.ClipX))
	size := area.Size()
	a.tabFit = len(a.ws.Tabs)
	type strip struct {
		room                    float32
		n, active, start, width int
		wheeled                 bool
	}
	narrow := func() float32 { _, n := tabWidths(a.settings.TabWidth); return n }
	ui.Watch(val(func() strip {
		return strip{size.Get().Width - tabAddWidth, len(a.ws.Tabs), a.activeTabID(), a.tabStart, int(narrow()), a.tabWheeled}
	}), func(v, _ strip) {
		a.in(w, func() {
			start, fit, kept, wheeled := a.tabStart, a.tabFit, a.tabKept, a.tabWheeled
			if v.active != 0 && v.active != a.tabKept {
				a.tabKept, a.tabWheeled = v.active, false
			}
			keep := slices.IndexFunc(a.ws.Tabs, func(t *layout.Tab) bool { return t.ID == v.active })
			if a.tabWheeled {
				keep = -1 // scrolled away from the active one
			}
			a.tabRoom = v.room
			a.tabStart, a.tabFit = tabsShown(v.n, keep, a.tabStart, v.room, narrow())
			if start != a.tabStart || fit != a.tabFit || kept != a.tabKept || wheeled != a.tabWheeled {
				changes.Changed()
			}
		})
	})
	area.OnScroll(func(ev ui.ScrollEvent) (took bool) {
		a.in(w, func() {
			n := len(a.ws.Tabs)
			if a.tabFit >= n || ev.Mods&ui.Ctrl != 0 {
				return
			}
			d := ev.DY
			if ev.DX*ev.DX > ev.DY*ev.DY {
				d = ev.DX
			}
			step, rest := tabWheelStep(a.tabWheel, d, ev.Precise, narrow())
			a.tabWheel = rest
			if to := min(max(a.tabStart+step, 0), n-a.tabFit); to != a.tabStart {
				a.tabStart, a.tabWheeled = to, true
				changes.Changed()
			}
			took = true
		})
		return took
	})
	// A tab, or a pane's header, dropped on the bar off the tabs goes
	// after the last.
	last := func(s dragSession) *layout.Tab {
		if n := len(a.ws.Tabs); n > 0 && s.press.canReorder() && a.tabTakes(s, a.ws.Tabs[n-1]) {
			return a.ws.Tabs[n-1]
		}
		return nil
	}
	toEnd := ui.NewSignal(false)
	area.OnDragOver(func(s dragSession, over bool) {
		a.in(w, func() { toEnd.Set(over && last(s) != nil) })
	}).OnDragMove(func(s dragSession, at ui.Point) {
		a.in(w, func() {
			s.press.move(at, bandHeight())
			toEnd.Set(last(s) != nil)
		})
	}).OnDrop(func(s dragSession, _ ui.Point) {
		a.in(w, func() {
			if t := last(s); t != nil {
				a.dropOnTab(s, t.ID, true)
			}
		})
	})
	shown := func() []*layout.Tab {
		n := len(a.ws.Tabs)
		from := min(max(a.tabStart, 0), n)
		return slices.Clone(a.ws.Tabs[from:min(from+a.tabFit, n)])
	}
	hovered := ui.NewSignal(0) // the ID of the tab under the pointer
	area.Children(func() {
		show(func() bool { return len(a.ws.Tabs) > 0 }, func() {
			ui.Row().Key("tabs").Style(style.Shrink(1), style.MinWidth(0), style.Gap(tabGap), style.Align(style.End),
				style.Dynamic(val(func() style.Attr {
					lead := float32(tabInset)
					if !a.sidebarHidden() {
						lead = 0 // the first tab stands on the sidebar's separator
					}
					return style.Of(style.Height(tabHeight+tabTopPad(a.win)), style.Padding(0, tabInset, 0, lead))
				}))).Children(func() {
				each(shown, func(t *layout.Tab) int { return t.ID }, func(t *layout.Tab) { a.tab(m, tok, t, shown, hovered) })
				ui.Show(toEnd, func() {
					// Where it goes: after the last tab shown.
					ui.Box().PassThrough(true).Style(style.Position(style.Absolute), style.Right(tabInset-2), style.Width(2), style.Height(tabHeight-12), style.Top(val(func() style.Length { return style.Px(tabTopPad(a.win) + 6) })), style.Radius(1), style.Background(tok.Accent))
				})
			})
		})
		// The buttons after the tabs, level with their text.
		barLine("tabbtns").Style(style.Gap(tabGap)).Children(func() {
			show(func() bool { return a.tabFit < len(a.ws.Tabs) }, func() {
				ui.OnCleanup(func() { w.tabsOpen = false })
				a.moreTabs(m, tok, shown)
			})
			// With no tab, the welcome page leads to a new one.
			show(func() bool { return len(a.ws.Tabs) > 0 }, func() { a.newTabButton(m) })
		})
	})
}

// activeTabID is the ID of the tab the window shows, 0 for none.
func (a *App) activeTabID() int {
	if a.page != pageWorkspace || a.ws.Active < 0 || a.ws.Active >= len(a.ws.Tabs) {
		return 0
	}
	return a.ws.Tabs[a.ws.Active].ID
}

// dropOnTab puts what s drags before the tab of id, or after it: the tab
// it is, or the pane of a header in a tab of its own.
func (a *App) dropOnTab(s dragSession, id int, after bool) {
	if s.Tab == 0 {
		a.paneToTab(s.ID, id, after)
	} else if a.ws.MoveTab(s.Tab, id, after) {
		a.saveLayout()
	}
	changes.Changed()
}

// chooseTab shows tab t, its focused pane taking the keyboard.
func (a *App) chooseTab(t *layout.Tab) {
	if i := slices.Index(a.ws.Tabs, t); i >= 0 {
		a.ws.Active, a.page, a.focusReq = i, pageWorkspace, t.Focused().ID
		changes.Changed()
	}
}

// newTabButton is the "+" after the tabs, whose drop-down opens a new
// tab: a new connection (quick connect, a new host, a local terminal) or
// one to a saved host. Its context menu opens the AI on the focused
// session's host.
func (a *App) newTabButton(m locales.Messages) {
	ui.Watch(val(func() bool { return a.menu.key == "newtab" }), func(open, _ bool) {
		if !open {
			a.newTabQuery = ""
		}
	})
	add := a.menuButton("newtab", func() IconButton { return IconButton{Icon: icons.Add, Label: m.NewTab()} }, func() []menuEntry {
		return a.newTabEntries(m)
	})
	a.contextMenu(add, func() []menuEntry {
		cn := a.focused()
		if cn == nil {
			return nil
		}
		link := 0
		if cn.kind == layout.Terminal {
			link = cn.id
		}
		noAI := !canAI(cn)
		beside := func(edge layout.Edge) func() {
			return func() {
				if t := a.ws.ActiveTab(); t != nil {
					a.OpenAI(cn.host.ID, openAt{pane: t.Focus, edge: edge}, link)
				}
			}
		}
		return []menuEntry{
			a.bound(actNewTab, menuEntry{Icon: icons.Add, Label: m.NewTab(), Do: func() { a.Connect(cn.host.ID, openAt{}) }}),
			{Icon: icons.Robot, Label: m.OpenAI(), Disabled: noAI, Do: func() { a.OpenAIFor(cn.host.ID) }},
			{Icon: icons.SplitRight, Label: m.OpenAIRight(), Disabled: noAI, Do: beside(layout.Right)},
			{Icon: icons.SplitDown, Label: m.OpenAIBelow(), Disabled: noAI, Do: beside(layout.Bottom)},
			menuSep,
			a.bound(actStopAllAI, menuEntry{Icon: icons.Stop, Label: m.StopAllAI(), Do: a.StopAllAI}),
		}
	})
}

// newTabEntries are the entries of the "+" after the tabs: a search of
// the saved hosts, a new connection, then the saved hosts, each with its
// tile. While searching, only the hosts found show, and Enter connects to
// the first.
func (a *App) newTabEntries(m locales.Messages) []menuEntry {
	fixed := []menuEntry{
		a.bound(actQuickConnect, menuEntry{Icon: icons.Quick, Label: m.QuickConnectMenu(), Do: a.OpenQuickConnect}),
		{Icon: icons.Host, Label: m.NewHost(), Do: func() { a.openEditor(nil) }},
		a.localEntry(m),
	}
	hosts := a.store.List()
	if len(hosts) == 0 {
		return fixed
	}
	query := strings.TrimSpace(a.newTabQuery)
	if query != "" {
		hosts = a.store.Search(query)
	}
	entries := []menuEntry{{Search: &a.newTabQuery, Label: m.SearchHosts(), Do: func() {
		if query != "" && len(hosts) > 0 {
			a.Connect(hosts[0].ID, openAt{})
		}
	}}}
	if query == "" {
		entries = append(entries, fixed...)
	}
	if len(hosts) == 0 {
		return append(entries, menuEntry{Label: m.PaletteNoResults(), Disabled: true})
	}
	entries = append(entries, menuSep)
	for _, h := range hosts {
		entries = append(entries, menuEntry{
			Lead:  func() { hostAvatar(currentTokens(), h, 16) },
			Label: a.hostLabel(h.ID),
			Do:    func() { a.Connect(h.ID, openAt{}) },
		})
	}
	return entries
}

// tabTopPad extends a tab's hit area to the top of the band when there is no
// native title bar and no app-drawn window controls (e.g. macOS fullscreen,
// where DragWindow is inert), eliminating the 4px top dead zone without
// altering visual alignment or windowed DragWindow regions.
func tabTopPad(win *WindowControls) float32 {
	if ui.Current().TitleBar().Get().Height == 0 && win == nil {
		return max(bandHeight()-tabHeight, 0)
	}
	return 0
}

// tab is the tab t, among those shown, whose ID hovered holds while the
// pointer is on it.
func (a *App) tab(m locales.Messages, tok theme.Tokens, t *layout.Tab, shown func() []*layout.Tab, hovered *ui.Signal[int]) {
	c, w := ui.Current(), a.winState
	conn := func() *conn { return a.conns[t.Focused().ID] }
	active := val(func() bool { return a.activeTabID() == t.ID })
	hov := func() bool { return hovered.Get() == t.ID }
	mode := val(func() string { return string(a.settings.TabWidth) })
	// Its contents center on the band's middle, with the traffic lights
	// and the buttons, over room at its foot, which joins the content.
	room := func() (top, foot float32) { return tabTopPad(a.win), max(bandHeight()-tabHeight, 0) }
	fill := val(func() style.Color { return a.contentFill(tok.Canvas, canvasAlpha) })

	press, armed := &tabPress{}, ui.NewSignal(false)
	chip := ui.Row().Style(style.Shrink(1), style.Align(style.Center), style.Radius(tabRadius, tabRadius, 0, 0),
		style.Cursor(func() style.CursorShape {
			if armed.Get() {
				return style.CursorGrabbing
			}
			return style.CursorPointer
		}),
		style.Dynamic(val(func() style.Attr {
			top, foot := room()
			width, narrowest := tabWidths(a.settings.TabWidth)
			look := style.Of(style.Height(tabHeight+top), style.Width(width), style.MinWidth(narrowest))
			switch a.settings.TabWidth {
			case settings.TabWidthCompact:
				return style.Of(look, style.Gap(6), style.Padding(top, 6, foot, 8))
			case settings.TabWidthIcon:
				return style.Of(look, style.Justify(style.Center), style.Padding(top, 0, foot, 0))
			}
			return style.Of(look, style.Gap(8), style.Padding(top, 6, foot, 10))
		}))).Label(val(func() string { return a.tabLabel(t) }))

	chip.OnPointer(func(ev ui.PointerEvent) {
		a.in(w, func() {
			a.middleClose(t, chip, ev)
			if press.input(ev, c.Now(), bandHeight()) {
				a.chooseTab(t)
			}
			if ev.Kind == ui.PointerPress && ev.Button == 0 {
				at := press.downAt
				c.After(tabDragHold, func() {
					if press.downAt == at {
						if _, now := press.arm(c.Now()); now {
							armed.Set(true)
						}
					}
				})
			}
			if !press.down {
				armed.Set(false)
			}
		})
	})
	if cn := conn(); cn != nil {
		s := dragSession{ID: cn.id, Tab: t.ID, press: press}
		chip.DragStartDistance(tabReorderSlop).Drag(s).OnDragging(func(on bool) {
			a.in(w, func() {
				if press.drag(on) {
					a.chooseTab(t)
				}
				if !on {
					armed.Set(false)
				}
			})
		})
		a.tearTab(chip, s)
	}
	over, after := a.tabDrops(chip, t)
	chip.OnHover(func(in bool) {
		if in {
			hovered.Set(t.ID)
		} else if hovered.Peek() == t.ID {
			hovered.Set(0)
		}
	})
	chip.Draw(func(p *ui.Painter, r ui.Rect) {
		a.in(w, func() {
			top, foot := room()
			vis := ui.Rect{X: r.X, Y: r.Y + top, W: r.W, H: r.H - top}
			box := ui.Rect{X: vis.X, Y: vis.Y + 3, W: vis.W, H: vis.H - foot - 6}
			tint, tinted := tok.TintNamed(t.Color)
			tabs := shown()
			j := slices.Index(tabs, t)
			switch {
			case active():
				tabFill(p, vis, fill())
				tabEdge(p, vis, fill(), tok.Line, j == 0 && !a.sidebarHidden())
				tabAccentBar(p, vis, tok.Accent)
				// The user's color goes on under the accent bar.
				tabTintBar(p, vis, vis.Y+tabBarHeight+2, tint, tinted)
			case hovered.Peek() == t.ID && !over.Peek():
				// Lit as a capsule round its contents, not joining the content.
				lit := tok.Hover
				if press.down {
					lit = tok.Press
				}
				p.Fill(box, lit, tabRadius)
				tabTintBar(p, vis, box.Y, tint, tinted)
			default:
				if tinted {
					// A tab of the user's color, faintly washed in it.
					wash := float32(0.08)
					if tok.Dark {
						wash = 0.14
					}
					p.Fill(box, tint.Alpha(wash), tabRadius)
					tabTintBar(p, vis, box.Y, tint, tinted)
				}
				if next := j + 1; j >= 0 && next < len(tabs) && tabs[next].ID != a.activeTabID() && tabs[next].ID != hovered.Peek() {
					x, mid := vis.X+vis.W+tabGap/2, vis.Y+(vis.H-foot)/2
					p.Line(x, mid-7, x, mid+7, 1, tok.Line)
				}
			}
			if armed.Peek() {
				p.Fill(box, tok.Accent.Alpha(0.14), tabRadius)
				p.Border(box, tok.Accent, 1, tabRadius)
			}
			if over.Peek() {
				x := vis.X
				if after.Peek() {
					x += vis.W - 2
				}
				p.Fill(ui.Rect{X: x, Y: vis.Y + 6, W: 2, H: vis.H - foot - 12}, tok.Accent, 1)
			}
		})
	})
	ui.Effect(func() {
		changes.Track()
		hovered.Get()
		armed.Get()
		over.Get()
		after.Get()
		chip.Repaint()
	})
	icon := func() {
		type look struct {
			cn         *layout.Kind
			id         int
			tool, host bool
			lit        bool
		}
		on(func() look {
			cn := conn()
			if cn == nil {
				return look{}
			}
			return look{id: cn.id, tool: isTool(cn.kind), host: true, lit: isTool(cn.kind) && (active() || hov())}
		}, func(l look) {
			cn := conn()
			switch {
			case cn == nil:
			case l.tool:
				// Accent only on the active tab, so a tool tab is not taken
				// for it.
				col := tok.TextMuted
				if l.lit {
					col = tok.Accent
				}
				softTile(kindIcon(cn.kind, false), col, 20)
			default:
				hostAvatar(tok, a.liveHost(cn.host), 20)
			}
		})
	}
	chip.Children(func() {
		on(mode, func(mode string) {
			if mode == "" {
				icon()
			} else {
				ui.Box().Style(style.Width(20), style.Height(20), style.NoShrink(true)).Children(func() {
					icon()
					a.tabBadges(m, tok, conn, t, active)
				})
			}
			if mode == string(settings.TabWidthIcon) {
				return // its menu, the middle button and the keyboard close it
			}
			ui.Text(val(func() string { return a.tabLabel(t) })).Style(style.SingleLine(true), style.Grow(1), style.Shrink(1), style.MinWidth(0), style.FontSize(theme.Body),
				style.Dynamic(func() style.Attr {
					switch {
					case active():
						return style.Of(style.FontWeight(600), style.TextColor(tok.Text))
					case hov():
						return style.TextColor(tok.Text)
					}
					return style.TextColor(tok.TextMuted)
				}))
			if mode == "" {
				show(func() bool { cn := conn(); return cn != nil && isTemp(cn.host.ID) }, func() { tempBadge(m, tok) })
				a.tabDot(m, tok, conn, t)
				a.tabAIMarks(t, tok, m)
				a.tabSyncMark(t, tok, m)
			}
			closer := func() {
				IconButton{Icon: icons.Close, Label: m.CloseTab(), Size: Small}.Show(func() { a.closeTab(t); changes.Changed() }).
					Style(style.Invisible(func() bool { return !active() && !hov() }))
			}
			if mode == "" {
				closer()
			} else {
				ui.Show(hov, part(closer)) // else the name takes its room
			}
		})
	})
	a.contextMenu(chip, func() []menuEntry { return a.tabEntries(m, slices.Index(a.ws.Tabs, t)) })
	ui.Show(func() bool { return hov() && !armed.Get() && !over.Get() }, part(func() { a.tabTip(m, tok, chip, t) }))
}

// tabBadges are the marks of tab t on the corners of its icon, where the
// tabs are too narrow for them beside its name: how its connection is, or
// that a command finished, at the bottom right, an AI with full access at
// the top right and one running at the bottom left, and that what is typed
// goes to its terminals at the top left. Its tip says them in words.
func (a *App) tabBadges(m locales.Messages, tok theme.Tokens, conn func() *conn, t *layout.Tab, active func() bool) {
	// The ring sets them off from the icon.
	ring := func() style.Color {
		if active() {
			return tok.Canvas
		}
		return tok.Sidebar
	}
	badge := func(cond func() bool, ic *icons.Icon, label string, col style.Color, at style.Attr) {
		show(cond, func() {
			ui.Box().Style(style.Position(style.Absolute), style.Width(12), style.Height(12), style.Radius(theme.Capsule), style.Background(ring), style.Align(style.Center), style.Justify(style.Center), at).PassThrough(true).Label(label).Children(func() {
				ui.Icon(ic.SVG).Style(style.Width(11), style.Height(11), style.TextColor(col))
			})
		})
	}
	badge(func() bool { return a.tabSynced(t) }, icons.KeyboardOn, m.BroadcastLiveOn(), tok.Accent, style.Of(style.Top(-4), style.Left(-6)))
	badge(func() bool { _, full := a.tabAI(t); return full }, icons.Warning, m.AiTabWarning(), tok.Danger, style.Of(style.Top(-4), style.Right(-6)))
	badge(func() bool { running, _ := a.tabAI(t); return running }, icons.Robot, m.AiRunning(), tok.Accent, style.Of(style.Bottom(-4), style.Left(-6)))
	a.tabDot(m, tok, conn, t, style.Position(style.Absolute), style.Bottom(-3), style.Right(-4), style.Width(10), style.Height(10), style.Radius(theme.Capsule), style.BorderWidth(1.5), style.BorderColor(ring))
}

// tabDrops makes the tab t, whose chip it is, take another tab dropped on
// it, which goes before t or after it as the pointer is over t's first half
// or its second, or a pane's header, whose pane goes there in a tab of its
// own. over tells whether one is dragged over it, after which half.
func (a *App) tabDrops(chip ui.Element, t *layout.Tab) (over, after *ui.Signal[bool]) {
	w := a.winState
	over, after = ui.NewSignal(false), ui.NewSignal(false)
	takes := func(s dragSession) bool { return s.press.canReorder() && a.tabTakes(s, t) }
	chip.OnDragOver(func(s dragSession, on bool) {
		a.in(w, func() { over.Set(on && takes(s)) })
	}).OnDragMove(func(s dragSession, at ui.Point) {
		a.in(w, func() {
			s.press.move(at, bandHeight())
			b := chip.Bounds()
			over.Set(takes(s))
			after.Set(at.X >= b.X+b.W/2)
		})
	}).OnDrop(func(s dragSession, at ui.Point) {
		a.in(w, func() {
			over.Set(false)
			if b := chip.Bounds(); s.Tab != t.ID && takes(s) {
				a.dropOnTab(s, t.ID, at.X >= b.X+b.W/2)
			}
		})
	})
	return over, after
}

// tabFill fills the rounded-top body of an active tab inside r when the chip
// hit box extends above its visual top edge (topPad > 0).
func tabFill(p *ui.Painter, r ui.Rect, fill style.Color) {
	body := tabBody(r)
	p.FillPath(&body, fill)
}

// tabBody is the outline of a tab's rounded-top body in r.
func tabBody(r ui.Rect) ui.Path {
	const R = tabRadius
	l, rt, top, b := r.X, r.X+r.W, r.Y, r.Y+r.H
	var body ui.Path
	body.MoveTo(l, b).LineTo(l, top+R).QuadTo(l, top, l+R, top).
		LineTo(rt-R, top).QuadTo(rt, top, rt, top+R).LineTo(rt, b).Close()
	return body
}

// tabBarHeight is the thickness of the accent bar across the active
// tab's top.
const tabBarHeight = 2

// tabAccentBar draws the accent bar across the top of the active tab in
// r, its ends following the tab's rounded corners, so the active tab
// stands out from the rest at a glance.
func tabAccentBar(p *ui.Painter, r ui.Rect, accent style.Color) {
	body := tabBody(r)
	p.ClipPath(&body, func() {
		p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: tabBarHeight}, accent, 0)
	})
}

// tabTakes reports whether the chip of tab t takes drag s: another tab,
// or the header of a pane of this window, unless it is alone in t.
func (a *App) tabTakes(s dragSession, t *layout.Tab) bool {
	if s.Tab != 0 {
		return s.Tab != t.ID
	}
	st, p := a.ws.Locate(s.ID)
	return st != nil && !(st == t && st.Root == p)
}

// tabEdge draws the active tab in r into the content below it: its flare,
// in the content's fill, curving out on to the title bar's foot either
// side, and its hairline round the sides and the top, where it stands on
// the title bar. A flush tab, the first beside the sidebar, has no flare
// on its left: its side runs straight down the sidebar's separator, just
// left of it, into the line below.
func tabEdge(p *ui.Painter, r ui.Rect, fill, line style.Color, flush bool) {
	const R, F = tabRadius, tabInset
	l, rt, top, b := r.X, r.X+r.W, r.Y, r.Y+r.H
	var flare ui.Path
	if !flush {
		flare.MoveTo(l-F, b).QuadTo(l, b, l, b-F).LineTo(l, b).Close()
	}
	flare.MoveTo(rt+F, b).QuadTo(rt, b, rt, b-F).LineTo(rt, b).Close()
	p.FillPath(&flare, fill)
	var edge ui.Path
	if flush {
		edge.MoveTo(l-0.5, b).LineTo(l-0.5, top+R).QuadTo(l-0.5, top+0.5, l+R, top+0.5)
	} else {
		edge.MoveTo(l-F, b-0.5).QuadTo(l+0.5, b-0.5, l+0.5, b-F).LineTo(l+0.5, top+R).QuadTo(l+0.5, top+0.5, l+R, top+0.5)
	}
	edge.LineTo(rt-R, top+0.5).QuadTo(rt-0.5, top+0.5, rt-0.5, top+R).LineTo(rt-0.5, b-F).QuadTo(rt-0.5, b-0.5, rt+F, b-0.5)
	p.StrokePath(&edge, 1, line)
}

// tabTintBar draws the bar of a tab of the user's color (SetTabColor)
// across the top of the tab in r, at y, clear of its rounded corners.
func tabTintBar(p *ui.Painter, r ui.Rect, y float32, tint style.Color, tinted bool) {
	if tinted {
		p.Fill(ui.Rect{X: r.X + 10, Y: y, W: max(r.W-20, 0), H: 3}, tint, 1.5)
	}
}

// middleClose closes tab t, whose element is el, as its close button does,
// when ev lets the middle button go over it.
func (a *App) middleClose(t *layout.Tab, el ui.Element, ev ui.PointerEvent) {
	if b := el.Bounds(); ev.Button == 2 && ev.Kind == ui.PointerRelease && ev.X >= 0 && ev.Y >= 0 && ev.X < b.W && ev.Y < b.H && slices.Contains(a.ws.Tabs, t) {
		a.closeTab(t)
		changes.Changed()
	}
}

// paneMarks says in words what the marks of a tab narrower than the
// default (tabBadges) are for its pane cn, and that its host is temporary.
func (a *App) paneMarks(m locales.Messages, cn *conn) []string {
	var marks []string
	if isTemp(cn.host.ID) {
		marks = append(marks, m.Temporary())
	}
	running, full := a.connAI(cn)
	if full {
		marks = append(marks, m.AiTabWarning())
	}
	if running {
		marks = append(marks, m.AiRunning())
	}
	if a.bc.synced[cn.id] {
		marks = append(marks, m.BroadcastLiveOn())
	}
	return marks
}

// tabTip is a tab's tip, shown at once under it: the host of each of its
// panes, where it logs in and how its connection is; for a tab narrower
// than the default also the name the user gave it and its marks.
func (a *App) tabTip(m locales.Messages, tok theme.Tokens, chip ui.Element, t *layout.Tab) {
	c := ui.Current()
	line := func(text func() string) {
		show(func() bool { return text() != "" }, func() {
			ui.Text(val(text)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
		})
	}
	ui.AttachTo(chip, ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: 6}, func(tip ui.Element) {
		tip.PassThrough(true).Style(style.MaxWidth(360), style.Padding(8, 10), style.Gap(6), style.Radius(theme.RadiusControl), style.Background(tok.Inset), style.BorderWidth(1), style.BorderColor(tok.GlassEdge), tok.Lift.Attr())
		narrow := a.settings.TabWidth != ""
		if narrow && t.Title != "" {
			ui.Text(t.Title).Style(style.FontSize(theme.Body), style.FontWeight(600), style.SingleLine(true))
		}
		each(func() []*conn {
			var out []*conn
			for _, p := range t.Panes() {
				if cn := a.conns[p.Item.ID]; cn != nil {
					out = append(out, cn)
				}
			}
			return out
		}, func(cn *conn) int { return cn.id }, func(cn *conn) {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				a.paneTile(tok, cn, 22)
				ui.Column().Style(style.Gap(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
					ui.Text(val(func() string {
						if cn.kind == layout.Files {
							return m.FilesPane(a.connLabel(cn))
						}
						return a.connLabel(cn)
					})).Style(style.FontSize(theme.Footnote), style.FontWeight(600), style.SingleLine(true))
					// In full what the tab's title shows in short.
					line(func() string { return a.tabSource(cn) })
					line(func() string {
						parts := a.paneLines(m, cn, c.Now())
						if a.paneCommandDone(cn) {
							parts = append(parts, a.paneCommandDoneText(m, cn))
						}
						return strings.Join(parts, " · ")
					})
					if narrow {
						line(func() string { return strings.Join(a.paneMarks(m, cn), " · ") })
					}
				})
			})
		})
	})
}

// paneLines are where the host of pane cn logs in and how its connection
// is, for the tabs' tip and list.
func (a *App) paneLines(m locales.Messages, cn *conn, now time.Time) []string {
	var parts []string
	if target := a.liveHost(cn.host).Target(); target != "" {
		parts = append(parts, a.pv(target))
	}
	if _, text, ok := a.paneStatus(m, cn, now); ok {
		parts = append(parts, a.pv(text))
	}
	return parts
}

// moreTabWidth is the width of the popover listing the tabs that do not
// fit; moreTabsHeight the most it grows to before it scrolls.
const (
	moreTabWidth   = 300
	moreTabsHeight = 420
)

// moreTabsCommandDone counts tabs hidden outside start .. start+k that have
// an unread finished command.
func (a *App) moreTabsCommandDone(start, k int) int {
	n := 0
	for i, t := range a.ws.Tabs {
		if (i < start || i >= start+k) && a.tabCommandDone(t) {
			n++
		}
	}
	return n
}

// moreTabsLabel builds the accessible label/tooltip for the overflow button
// and reports how many hidden tabs have an unread finished command.
func (a *App) moreTabsLabel(m locales.Messages, start, k int) (string, int) {
	hidden := len(a.ws.Tabs) - k
	doneHidden := a.moreTabsCommandDone(start, k)
	label := m.MoreTabs(hidden)
	if doneHidden > 0 {
		label += " · " + m.TabCommandDoneTabs(doneHidden)
	}
	return label, doneHidden
}

// moreTabs is the button after the tabs, whose popover lists those that
// do not fit, all but those shown: each as its tip shows it, the active
// one lit; choosing one shows it.
func (a *App) moreTabs(m locales.Messages, tok theme.Tokens, shown func() []*layout.Tab) {
	var b ui.Element
	label := func() (string, int) { return a.moreTabsLabel(m, a.tabStart, a.tabFit) }
	open := bind(&a.winState.tabsOpen)
	ui.Box().Style(style.NoShrink(true)).Children(func() {
		b = liveIconButton(func() IconButton {
			text, _ := label()
			return IconButton{Icon: icons.Collapse, Label: text, Active: a.tabsOpen}
		}, func() { open.Set(!open.Peek()) })
		show(func() bool { _, done := label(); return done > 0 }, func() {
			dot(tok.Accent).Style(style.Position(style.Absolute), style.Top(2), style.Right(2), style.BorderWidth(1.5), style.BorderColor(tok.Sidebar), style.Width(8), style.Height(8), style.Radius(4)).PassThrough(true)
		})
	})
	ui.PopoverBase(b, open, part2(func(panel ui.Element) {
		panel.Style(style.Width(moreTabWidth), style.Padding(5), style.Radius(theme.RadiusCard), style.Background(tok.Inset), style.BorderWidth(1), style.BorderColor(tok.GlassEdge), tok.Lift.Attr())
		gutterScroll(ui.ScrollView().Style(style.MaxHeight(moreTabsHeight), style.Width(style.Fill))).Children(func() {
			ui.Column().Style(style.Gap(2), style.Width(style.Fill)).Children(func() {
				each(func() []*layout.Tab {
					in := shown()
					return slices.DeleteFunc(slices.Clone(a.ws.Tabs), func(t *layout.Tab) bool { return slices.Contains(in, t) })
				}, func(t *layout.Tab) int { return t.ID }, func(t *layout.Tab) { a.moreTab(m, tok, t, open) })
			})
		})
	}), ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: 6})
}

// moreTab is the row of tab t in the popover of moreTabs, which open
// shows: its host, where it logs in and how it is connected, and its close
// button under the pointer.
func (a *App) moreTab(m locales.Messages, tok theme.Tokens, t *layout.Tab, open *ui.Signal[bool]) {
	c, w := ui.Current(), a.winState
	conn := func() *conn { return a.conns[t.Focused().ID] }
	label := val(func() string { return a.tabLabel(t) })
	hov := ui.NewSignal(false)
	row := ui.Row().Label(label).OnHover(hov.Set).OnClick(func() {
		a.in(w, func() { a.chooseTab(t) })
		open.Set(false)
	}).Style(style.Width(style.Fill), style.Padding(6, 6, 6, 8), style.Gap(10), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Cursor(style.CursorPointer),
		style.Dynamic(val(func() style.Attr {
			if a.activeTabID() == t.ID {
				return style.Background(tok.Press)
			}
			return style.Of(style.Hover(style.Background(tok.Hover)), style.Pressed(style.Background(tok.Press)))
		})))
	row.OnPointer(func(ev ui.PointerEvent) { a.in(w, func() { a.middleClose(t, row, ev) }) })
	row.Children(func() {
		show(func() bool { return conn() != nil }, func() { a.paneTile(tok, conn(), 26) })
		sub := func() string {
			cn := conn()
			var parts []string
			if cn != nil {
				parts = a.paneLines(m, cn, c.Now())
			}
			if kind, _ := a.tabDotState(m, cn, t, c.Now()); kind == tabDotCommandDone {
				if a.paneCommandDone(cn) {
					parts = append(parts, a.paneCommandDoneText(m, cn))
				} else {
					parts = append(parts, m.TabCommandDone())
				}
			}
			return strings.Join(parts, " · ")
		}
		ui.Column().Style(style.Gap(1), style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
			ui.Text(label).Style(style.FontSize(theme.Footnote), style.FontWeight(600), style.SingleLine(true))
			show(func() bool { return sub() != "" }, func() {
				ui.Text(val(sub)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
			})
		})
		a.tabDot(m, tok, conn, t)
		IconButton{Icon: icons.Close, Label: m.CloseTab(), Size: Small}.Show(func() {
			a.in(w, func() { a.closeTab(t) })
			changes.Changed()
		}).Style(style.Invisible(func() bool { return !hov.Get() }))
	})
}

// tabDotKind classifies what a tab's status dot displays.
type tabDotKind int

const (
	tabDotNone tabDotKind = iota
	tabDotState
	tabDotCommandDone
)

// tabDotState chooses whether tab t shows a connection-state dot, a
// command-completion accent dot, or no dot at all. Any non-Connected state
// (error, reconnecting, disconnected, etc.) takes priority over command-done.
func (a *App) tabDotState(m locales.Messages, cn *conn, t *layout.Tab, now time.Time) (tabDotKind, session.State) {
	st, _, hasStatus := a.paneStatus(m, cn, now)
	if hasStatus && st != session.Connected {
		return tabDotState, st
	}
	if a.tabCommandDone(t) {
		return tabDotCommandDone, session.Connected
	}
	if hasStatus {
		return tabDotState, st
	}
	return tabDotNone, session.Idle
}

// tabDot shows tab t's status dot, while it has one, with consistent
// priority across the tab bar and overflow popover, attrs over its look.
func (a *App) tabDot(m locales.Messages, tok theme.Tokens, conn func() *conn, t *layout.Tab, attrs ...style.Attr) {
	c := ui.Current()
	type look struct {
		kind tabDotKind
		st   session.State
	}
	on(func() look {
		kind, st := a.tabDotState(m, conn(), t, c.Now())
		return look{kind, st}
	}, func(l look) {
		switch l.kind {
		case tabDotCommandDone:
			tip := m.TabCommandDone()
			dot(tok.Accent).Label(tip).Tooltip(tip).Style(attrs...)
		case tabDotState:
			dot(stateColor(tok, l.st)).Style(attrs...)
		}
	})
}

// tabSynced reports whether what is typed goes to a terminal of tab t.
func (a *App) tabSynced(t *layout.Tab) bool {
	return slices.ContainsFunc(t.Panes(), func(p *layout.Node) bool { return a.bc.synced[p.Item.ID] })
}

// tabSyncMark marks tab t while what is typed goes to its terminals.
func (a *App) tabSyncMark(t *layout.Tab, tok theme.Tokens, m locales.Messages) {
	show(func() bool { return a.tabSynced(t) }, func() {
		ui.Icon(icons.KeyboardOn.SVG).Label(m.BroadcastLiveOn()).Tooltip(m.BroadcastLiveOn()).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.Accent))
	})
}

// paneTile is pane cn's tile in a list of panes: a terminal's host, the
// kind of another in its host's color, or in the accent for a tool pane.
func (a *App) paneTile(tok theme.Tokens, cn *conn, size float32) ui.Element {
	switch {
	case cn.kind == layout.Terminal:
		return hostAvatar(tok, a.liveHost(cn.host), size)
	case isTool(cn.kind):
		return softTile(kindIcon(cn.kind, false), tok.Accent, size)
	}
	return softTile(kindIcon(cn.kind, false), hostTint(tok, a.liveHost(cn.host)), size)
}

// tabHost is the host of a tab: its focused pane's.
func (a *App) tabHost(t *layout.Tab) string {
	if cn := a.conns[t.Focused().ID]; cn != nil {
		return cn.host.ID
	}
	return ""
}

// tabEntries are the context menu of the i-th tab: closing it, or the tabs
// round it, others, on its host or on others.
func (a *App) tabEntries(m locales.Messages, i int) []menuEntry {
	n := len(a.ws.Tabs)
	if i >= n {
		return nil
	}
	host := a.tabHost(a.ws.Tabs[i])
	same, others := 0, 0
	for _, t := range a.ws.Tabs {
		if a.tabHost(t) == host {
			same++
		} else {
			others++
		}
	}
	closing := func(close func(j int, t *layout.Tab) bool) func() {
		return func() { a.closeTabs(close) }
	}
	t := a.ws.Tabs[i]
	cur := a.winState
	_, saved := a.store.Get(host)
	_, _, canSplitRight := a.splitTabTarget(t, layout.Right)
	_, _, canSplitDown := a.splitTabTarget(t, layout.Bottom)
	return append(append([]menuEntry{
		{Icon: icons.Rename, Label: m.RenameTabEllipsis(), Do: func() { a.openTabRename(t) }},
		{Icon: icons.Appearance, Label: m.TabColor(), Sub: a.tabColorEntries(m, t)},
		menuSep,
		{Icon: icons.Duplicate, Label: m.DuplicateSession(), Disabled: host == "", Do: func() { a.duplicateTab(m, t) }},
		{Icon: icons.Copy, Label: m.CopyHostIP(), Disabled: a.tabAddress(t) == "", Do: func() { a.copyTabAddress(t) }},
		{Icon: icons.Locate, Label: m.RevealHostInSidebar(), Disabled: !saved || a.winState != a.main, Do: func() { a.locateHost(host) }},
		menuSep,
		{Icon: icons.SplitRight, Label: m.SplitIntoCurrentTabRight(), Disabled: !canSplitRight, Do: func() {
			a.post(func() { a.splitTabIntoCurrent(cur, t.ID, layout.Right) })
		}},
		{Icon: icons.SplitDown, Label: m.SplitIntoCurrentTabDown(), Disabled: !canSplitDown, Do: func() {
			a.post(func() { a.splitTabIntoCurrent(cur, t.ID, layout.Bottom) })
		}},
	}, a.windowEntries(m, t.ID, 0)...), []menuEntry{
		menuSep,
		{Icon: icons.Close, Label: m.CloseTab(), Do: closing(func(j int, _ *layout.Tab) bool { return j == i })},
		{Label: m.CloseOtherTabs(), Disabled: n < 2, Do: closing(func(j int, _ *layout.Tab) bool { return j != i })},
		{Label: m.CloseTabsLeft(), Disabled: i == 0, Do: closing(func(j int, _ *layout.Tab) bool { return j < i })},
		{Label: m.CloseTabsRight(), Disabled: i == n-1, Do: closing(func(j int, _ *layout.Tab) bool { return j > i })},
		menuSep,
		{Icon: icons.Host, Label: m.CloseHostTabs(), Disabled: same == 0, Do: closing(func(_ int, t *layout.Tab) bool { return a.tabHost(t) == host })},
		{Label: m.CloseOtherHostTabs(), Disabled: others == 0, Do: closing(func(_ int, t *layout.Tab) bool { return a.tabHost(t) != host })},
		menuSep,
		{Icon: icons.Clear, Label: m.CloseAllTabs(), Danger: true, Do: closing(func(int, *layout.Tab) bool { return true })},
	}...)
}

// splitTabTarget reports whether single-pane tab t can merge into the active
// tab of the current window on edge, returning its item ID and target node.
func (a *App) splitTabTarget(t *layout.Tab, edge layout.Edge) (int, *layout.Node, bool) {
	if a.page != pageWorkspace || t == nil {
		return 0, nil, false
	}
	active := a.ws.ActiveTab()
	if active == nil || active == t || len(t.Panes()) != 1 {
		return 0, nil, false
	}
	src := t.Focused().ID
	dst := active.Pane(active.Focus)
	if src == 0 || dst == nil || !a.fits(src, dst, edge) {
		return 0, nil, false
	}
	return src, dst, true
}

// splitTabIntoCurrent merges single-pane tab tabID into window w's active tab
// on edge and focuses the moved pane.
func (a *App) splitTabIntoCurrent(w *winState, tabID int, edge layout.Edge) bool {
	if !slices.Contains(a.wins, w) {
		return false
	}
	defer a.enter(w)()
	idx := slices.IndexFunc(a.ws.Tabs, func(t *layout.Tab) bool { return t.ID == tabID })
	if idx < 0 {
		return false
	}
	src, dst, ok := a.splitTabTarget(a.ws.Tabs[idx], edge)
	if !ok || !a.ws.Move(src, dst.ID, edge) {
		return false
	}
	a.focusReq = src
	a.page = pageWorkspace
	a.saveLayout()
	a.invalidate()
	return true
}

// tabColorEntries are the entries of tab t's color submenu: none, then
// each of the theme's tints, the one it has checked.
func (a *App) tabColorEntries(m locales.Messages, t *layout.Tab) []menuEntry {
	out := []menuEntry{{Label: m.TabColorNone(), Checked: t.Color == "", Do: func() { a.SetTabColor(t.ID, "") }}}
	names := colorNames(m)
	for i, key := range theme.TintNames {
		out = append(out, menuEntry{Swatch: key, Label: names[i], Checked: t.Color == key, Do: func() { a.SetTabColor(t.ID, key) }})
	}
	return out
}

// SetTabColor gives the tab of id the tint of name (theme.TintNames), or
// none for "" or a name it does not know.
func (a *App) SetTabColor(id int, name string) {
	if !slices.Contains(theme.TintNames, name) {
		name = ""
	}
	for _, t := range a.allTabs() {
		if t.ID == id {
			t.Color = name
		}
	}
}

// duplicateTab opens a new session on tab t's host in a new tab: a files
// pane for a files pane, a terminal for any other.
func (a *App) duplicateTab(m locales.Messages, t *layout.Tab) {
	ws := a.ws
	cn := a.conns[t.Focused().ID]
	if cn == nil || cn.host.ID == "" || !slices.Contains(ws.Tabs, t) {
		return
	}
	kind := layout.Terminal
	if cn.kind == layout.Files {
		kind = layout.Files
	}
	n := len(ws.Tabs)
	if _, err := a.open(cn.host.ID, kind, openAt{}, cn); err != nil {
		a.toastError(m.ErrGeneric(err.Error()))
		return
	}
	// Only move a newly appended tab. Opening a serial port can reuse a pane.
	if a.settings.DuplicateTabRight && len(ws.Tabs) > n && ws.MoveTab(ws.Tabs[n].ID, t.ID, true) {
		a.saveLayout()
	}
}

// tabAddress is the address of tab t's host, "" for a local terminal or a
// serial device.
func (a *App) tabAddress(t *layout.Tab) string {
	cn := a.conns[t.Focused().ID]
	if cn == nil || cn.host.ID == "" || isLocal(cn.host.ID) {
		return ""
	}
	h := a.liveHost(cn.host)
	if h.Protocol == assets.ProtoSerial {
		return ""
	}
	return h.Address
}

// copyTabAddress copies the address of tab t's host.
func (a *App) copyTabAddress(t *layout.Tab) {
	if addr := a.tabAddress(t); addr != "" {
		a.svc.WriteClipboard(addr)
		a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.Copied(), Type: "success"} })
	}
}

// closeTabs closes the tabs that close says to, by their place and tab.
func (a *App) closeTabs(close func(i int, t *layout.Tab) bool) {
	var items []layout.Item
	for i, t := range a.ws.Tabs {
		if close(i, t) {
			items = append(items, t.Items()...)
		}
	}
	a.closeItems(items)
}

// tabRenameForm is the tab rename sheet: the tab, by its ID, and the name
// typed.
type tabRenameForm struct {
	tab  int
	name string
}

func (a *App) openTabRename(t *layout.Tab) {
	a.tabRename, a.renaming = &tabRenameForm{tab: t.ID, name: t.Title}, true
}

// RenameTab names the tab of id for as long as it is open; "" gives it
// back its host's name.
func (a *App) RenameTab(id int, name string) {
	for _, t := range a.allTabs() {
		if t.ID == id {
			t.Title = strings.TrimSpace(name)
		}
	}
}

// saveTabRename names the sheet's tab and closes the sheet.
func (a *App) saveTabRename() {
	if f := a.tabRename; f != nil {
		a.RenameTab(f.tab, f.name)
	}
	a.renaming = false
}

func (a *App) tabRenameView(m locales.Messages) {
	ui.Watch(val(func() bool { return a.renaming }), func(open, was bool) {
		if was && !open {
			a.tabRename = nil
		}
	})
	modal(&a.renaming, func(panel ui.Element) {
		f := a.tabRename
		if f == nil {
			return
		}
		sheet(panel, currentTokens())
		shut := func() { a.renaming = false; changes.Changed() }
		save := func() { a.saveTabRename(); changes.Changed() }
		ui.Column().Style(style.Gap(18), style.Width(380)).Children(func() {
			ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
				tile(icons.Rename, theme.Brand, 36)
				sheetTitle(m.RenameTab())
			})
			ui.Form(func() {
				ui.Field(m.TabName(), func() {
					in := formTextInput(&f.name).Placeholder(m.TabNamePlaceholder()).OnSubmit(save)
					a.tabRenameHold.apply(f, in.Element)
				})
			})
			ui.Row().Style(style.Gap(8)).Children(func() {
				ui.Spacer()
				pill(m.Cancel(), false, false, false, shut)
				pill(m.Save(), true, false, false, save)
			})
		})
	})
}
