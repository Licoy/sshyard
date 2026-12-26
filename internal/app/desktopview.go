package app

import (
	"github.com/Licoy/sshyard/internal/assets"
	"image"
	"math"
	"runtime"
	"strconv"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/rdp"
	"github.com/Licoy/sshyard/internal/rdpinput"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// wheelUnits are the RDP wheel units a DIP scrolled is worth: a notch is
// 120, and about 40 DIPs.
const wheelUnits = 3

// desktopStateColor is the dot of a remote desktop's state.
func desktopStateColor(tok theme.Tokens, st rdp.State) style.Color {
	switch st {
	case rdp.Connected:
		return tok.Success
	case rdp.Connecting, rdp.Reconnecting, rdp.Idle:
		return tok.Warning
	case rdp.Failed:
		return tok.Danger
	}
	return tok.TextMuted
}

// desktopPane draws remote desktop pane n: its header, then the desktop.
func (a *App) desktopPane(t *layout.Tab, n *layout.Node, cn *conn, tok theme.Tokens, m locales.Messages) {
	anew(func() *desktop { return cn.rd }, func(d *desktop) {
		st := func() rdp.Status { return d.s.Status() }
		focused := func() bool { return t.Focus == n.ID }
		multi := func() bool { return len(t.Panes()) > 1 }
		ui.Column().Key("headbar").Style(style.NoShrink(true), style.Width(style.Fill)).Children(func() {
			title := func() string { return a.pv(cn.host.Label()) }
			leadMin := func() float32 { return paneHeadIcon + 8 + titleRoom(title()) + 7 + 8 }
			head := a.paneHead(cn, m, func() {
				anew(func() style.Color { return desktopStateColor(tok, st().State) }, func(v style.Color) {
					dot(v)
				})
				anewValue(func() assets.Host { return a.liveHost(cn.host) }, func(v assets.Host) {
					hostAvatar(tok, v, paneHeadIcon)
				})
				tt := ui.Text(val(title)).Style(style.FontWeight(600), style.FontSize(theme.Footnote), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
				tt.Style(style.Dynamic(val(func() style.Attr {
					if !focused() && multi() {
						return style.Of(style.TextColor(tok.TextMuted))
					}
					return style.Of()
				})))
				show(func() bool { return isTemp(cn.host.ID) }, func() {
					tempBadge(m, tok)
				})
				ui.Text(val(func() string { return a.pv(cn.host.Target()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Shrink(1))
				show(func() bool { return st().State == rdp.Connected && st().Width > 0 }, func() {
					ui.Text(val(func() string { return strconv.Itoa(st().Width) + "×" + strconv.Itoa(st().Height) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.NoShrink(true))
				})
			}, leadMin, func() []barAction { return a.desktopActions(t, n, cn, m) }, nil)
			head.OnClick(func() {
				t.Focus = n.ID
				a.focusReq = cn.id
			})
			ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
		})
		a.desktopBody(t, n, cn, tok, m)
	})
}

// desktopActions are the actions of a remote desktop's header.
func (a *App) desktopActions(t *layout.Tab, n *layout.Node, cn *conn, m locales.Messages) []barAction {
	on := func(do func()) func() {
		return func() {
			t.Focus = n.ID
			do()
		}
	}
	st := cn.rd.s.Status()
	var acts []barAction
	if isTemp(cn.host.ID) {
		acts = append(acts, barAction{Key: "saveas", Button: IconButton{Icon: icons.Save, Label: m.SaveAsHost(), Size: Tiny},
			Do: on(func() { a.SaveTempAs(cn.id) })})
	}
	w := a.winState
	acts = append(acts,
		barAction{Key: "fullscreen", Button: IconButton{Icon: icons.ExpandAll, Label: m.RdpScreenEnter(), Size: Tiny,
			Disabled: st.State != rdp.Connected || !w.screen.available()},
			Do: func() {
				a.post(func() {
					if !a.appLocked() && cn.rd.s.Status().State == rdp.Connected {
						w.enterDesktopScreen(cn.id)
					}
				})
			}},
		barAction{Key: "cad", Button: IconButton{Icon: icons.SendKeys, Label: m.RdpSendCtrlAltDel(), Size: Tiny, Disabled: st.State != rdp.Connected},
			Do: on(func() {
				cn.rd.s.CtrlAltDel()
				a.focusReq = cn.id
			})},
		barAction{Key: "reconnect", Button: IconButton{Icon: icons.Reconnect, Label: m.Reconnect(), Size: Tiny, Disabled: !a.canReconnectDesktop(cn)},
			Do: on(func() { a.reconnectDesktopPane(cn) })},
		barAction{Key: "splitright", Button: IconButton{Icon: icons.SplitRight, Label: m.SplitRight(), Size: Tiny},
			Do: on(func() { a.SplitFocused(layout.Right) })},
		barAction{Key: "splitdown", Button: IconButton{Icon: icons.SplitDown, Label: m.SplitDown(), Size: Tiny},
			Do: on(func() { a.SplitFocused(layout.Bottom) })},
	)
	return acts
}

// canReconnectDesktop reports whether remote desktop cn can connect again
// (or unlock to start) now.
func (a *App) canReconnectDesktop(cn *conn) bool {
	if cn == nil || cn.rd == nil {
		return false
	}
	st := cn.rd.s.Status()
	if st.State == rdp.Idle && cn.waitingSecrets {
		return !a.unlock.busy
	}
	switch st.State {
	case rdp.Failed, rdp.Disconnected, rdp.Reconnecting:
		return true
	}
	return false
}

// reconnectDesktopPane connects remote desktop cn again, unlocking the
// secrets first when it waits for them.
func (a *App) reconnectDesktopPane(cn *conn) bool {
	if !a.canReconnectDesktop(cn) {
		return false
	}
	a.focusReq = cn.id
	cn.handled, cn.restoredQuiet = nil, false
	if cn.waitingSecrets || a.connectionNeedsSecrets(cn.host) {
		a.withSecrets(func() {
			if a.conns[cn.id] == cn {
				cn.waitingSecrets = false
				a.reconnectDesktop(cn)
			}
		})
		return true
	}
	a.reconnectDesktop(cn)
	return true
}

// desktopBody is the desktop itself: the remote screen, scaled to fit the
// pane where it is larger, taking the pointer and the keys while it has
// the focus; and what it is doing while it is not connected.
func (a *App) desktopBody(t *layout.Tab, n *layout.Node, cn *conn, tok theme.Tokens, m locales.Messages) {
	d := cn.rd
	if d == nil {
		return
	}
	a.showing(cn)
	live := func() bool { return d.s.Status().State == rdp.Connected }
	body := ui.Box().Key("desk").Focusable().FocusRing(false).
		Label(val(func() string { return m.RemoteDesktop() + " " + cn.host.Label() })).
		Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Width(style.Fill), style.Overflow(style.Clip), style.Cursor(val(func() style.CursorShape {
			if live() && d.over && d.inView() && d.ownPointer() {
				return style.CursorNone
			}
			return style.CursorDefault
		})))
	over := hoverOf(body)
	win := &window{c: ui.Current()}
	always(func() {
		d.refresh()
		if a.focusReq == cn.id && a.page == pageWorkspace {
			body.Focus()
			a.focusReq = 0
		}
		has := body.Focused()
		d.focusChanged(has, live(), win)
		if has && t.Focus != n.ID {
			t.Focus = n.ID
			changes.Changed()
		}
		if d.over != over() {
			d.over = over()
			changes.Changed()
		}
		body.Repaint()
	}, func() { body.Focused(); over() })
	onInput(body, func() ui.Rect { return ui.Rect{} }, func(ev inputEvent) bool {
		if ev.Kind == inputPointerDown {
			t.Focus = n.ID
			if !body.Focused() {
				a.focusReq = cn.id
			}
		}
		if a.altTabKey(ev) {
			return true
		}
		if !live() {
			if ev.Kind == inputKeyDown && ev.Key == ui.KeyEnter && ev.Mods == 0 {
				return a.reconnectDesktopPane(cn)
			}
			return false
		}
		return a.desktopInput(d, ev, win)
	})
	run := here()
	body.Draw(func(p *ui.Painter, r ui.Rect) { run(func() { d.paint(p, r, tok, live(), a.screen.id == cn.id) }) })
	body.Children(func() {
		show(func() bool { return !live() }, func() {
			anewValue(d.s.Status, func(v rdp.Status) {
				a.desktopStatus(cn, v, tok, m)
			})
		})
	})
}

// desktopStatus is the card over a remote desktop that is not connected:
// connecting, waiting for the secrets, or why it ended, with a way to
// connect again.
func (a *App) desktopStatus(cn *conn, st rdp.Status, tok theme.Tokens, m locales.Messages) {
	anew(func() *desktop { return cn.rd }, func(d *desktop) {
		waiting := func() bool { return st.State == rdp.Idle && cn.waitingSecrets }
		busy := func() bool {
			return !waiting() && (st.State == rdp.Connecting || st.State == rdp.Reconnecting || st.State == rdp.Idle)
		}
		col := tok.Warning
		if st.State == rdp.Failed {
			col = tok.Danger
		}
		text := func() string {
			text := a.desktopStatusText(m, cn.host, st)
			if waiting() {
				text = m.SecretsLockedTitle()
				if a.unlocked() {
					text = m.Connect()
				}
			}
			return text
		}
		// Over the last frame, while there is one: a notice at the bottom;
		// over none, a card in the middle.
		show(func() bool { return d.bm != nil }, func() {
			ui.Column().Key("desk-overlay").Style(style.Width(style.Fill), style.Height(style.Fill), style.Justify(style.End)).Children(func() {
				ui.Row().Key("banner").Style(style.Margin(0, 8, 8, 8), style.Padding(6, 8, 6, 12), style.MinHeight(36), style.Gap(8), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Background(tok.Inset), style.BorderWidth(1), style.BorderColor(col.Alpha(0.4))).Children(func() {
					show(busy, func() {
						ui.Spinner()
					}, func() {
						ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(col))
					})
					ui.Text(val(func() string { return a.pv(text()) })).Style(style.FontSize(theme.Footnote), style.Grow(1), style.Shrink(1))
					anew(waiting, func(v bool) {
						a.desktopStatusButtons(cn, v, m)
					})
				})
			})
		}, func() {
			ui.Column().Key("desk-card").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				card := ui.Column().Key("card").Style(style.Width(360), style.Shrink(1), style.Margin(theme.Space(4)), style.Padding(theme.Space(5)), style.Gap(theme.Space(3)), style.Align(style.Center), style.Radius(theme.RadiusCard), style.Background(tok.Inset), style.BorderWidth(1), style.BorderColor(tok.Line))
				theme.Shadow(tok.Card).On(card)
				card.Children(func() {
					anewValue(func() assets.Host { return a.liveHost(cn.host) }, func(v assets.Host) {
						hostAvatar(tok, v, 44)
					})
					ui.Text(val(func() string { return a.pv(cn.host.Label()) })).Style(style.FontSize(theme.Title3), style.FontWeight(600), style.SingleLine(true))
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						show(busy, func() {
							ui.Spinner()
						}, func() {
							if st.State == rdp.Failed {
								ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(col))
							}
						})
						ui.Text(val(func() string { return a.pv(text()) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.TextAlign(style.Center), style.Shrink(1))
					})
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						anew(waiting, func(v bool) {
							a.desktopStatusButtons(cn, v, m)
						})
					})
				})
			})
		})
	})
}

// desktopStatusButtons are what a remote desktop not connected offers:
// unlocking the secrets it waits for, connecting again, editing its host.
func (a *App) desktopStatusButtons(cn *conn, waiting bool, m locales.Messages) {
	if waiting {
		label := func() string {
			label := m.SecretsRetry()
			if a.unlocked() {
				label = m.Connect()
			}
			return label
		}
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.Key, Label: label(), Size: Small, Disabled: a.unlock.busy}
		}, func() {
			a.reconnectDesktopPane(cn)
		})
		return
	}
	show(func() bool { return a.canReconnectDesktop(cn) }, func() {
		IconButton{Icon: icons.Reconnect, Label: m.Reconnect(), Size: Small}.Show(func() {
			a.reconnectDesktopPane(cn)
		})
	})
	show(func() bool {
		h, ok := a.host(cn.host.ID)
		return ok && !isTemp(h.ID)
	}, func() {
		h := func() assets.Host { v, _ := a.host(cn.host.ID); return v }
		IconButton{Icon: icons.Edit, Label: m.EditHost(), Size: Small}.Show(func() {
			h := h()
			a.openEditor(&h)
		})
	})
}

// refresh brings the bitmap the desktop is drawn from up to date, and the
// pointer's.
func (d *desktop) refresh() {
	next := 1 - d.cur
	img, ver, _ := d.s.CopyFrame(d.frames[next], d.vers[next])
	if img != nil && ver != d.shown {
		d.frames[next], d.vers[next] = img, ver
		if d.bm == nil {
			d.bm = ui.NewBitmap(img)
		} else {
			d.bm.Update(img)
		}
		d.cur, d.shown = next, ver
	}
	if p := d.s.Pointer(); p.Version != d.ptr.Version {
		d.ptr = p
		d.ptrBm = nil
		if p.Image != nil && !p.Hidden && !p.Default {
			d.ptrBm = ui.NewBitmap(p.Image)
		}
	}
}

// ownPointer reports whether the desktop draws the pointer itself: a
// shape of the server's, or none.
func (d *desktop) ownPointer() bool { return d.ptr.Hidden || d.ptrBm != nil }

// size is the desktop's size in its pixels, 0 when there is none yet.
func (d *desktop) size() (int, int) {
	if f := d.frames[d.cur]; f != nil && d.bm != nil {
		return f.Rect.Dx(), f.Rect.Dy()
	}
	return 0, 0
}

// inView reports whether the pointer is over the desktop's picture.
func (d *desktop) inView() bool {
	w, h := d.size()
	return w > 0 && d.at.X >= 0 && d.at.Y >= 0 && d.at.X < w && d.at.Y < h
}

// paint draws the desktop in r, asking the server for a desktop of r's
// size in the window's pixels when it fits the pane.
func (d *desktop) paint(p *ui.Painter, r ui.Rect, tok theme.Tokens, live, full bool) {
	scale := p.Scale()
	if scale <= 0 {
		scale = 1
	}
	d.scale = scale
	d.ask(int(math.Round(float64(r.W*scale))), int(math.Round(float64(r.H*scale))), int(math.Round(float64(scale*100))))
	p.Fill(r, tok.Inset, 0)
	w, h := d.size()
	if w == 0 {
		d.view = ui.Rect{}
		return
	}
	// A fixed desktop also scales up in full screen, preserving its aspect ratio.
	dw, dh := float32(w)/scale, float32(h)/scale
	k := min(r.W/dw, r.H/dh)
	if !full {
		k = min(float32(1), k)
	}
	vw, vh := dw*k, dh*k
	// The view is kept in the body's own coordinates, as its input events
	// are; r is in the window's.
	d.view = ui.Rect{X: (r.W - vw) / 2, Y: (r.H - vh) / 2, W: vw, H: vh}
	view := ui.Rect{X: r.X + d.view.X, Y: r.Y + d.view.Y, W: vw, H: vh}
	p.Image(d.bm, view, ui.FillBox)
	if !live {
		p.Fill(view, style.RGBA(0, 0, 0, 0.35), 0)
		return
	}
	if d.over && d.ptrBm != nil && d.inView() {
		pw, ph := d.ptrBm.Size()
		per := vw / float32(w) // DIPs a desktop pixel
		x := view.X + float32(d.at.X-d.ptr.HotX)*per
		y := view.Y + float32(d.at.Y-d.ptr.HotY)*per
		p.Image(d.ptrBm, ui.Rect{X: x, Y: y, W: float32(pw) * per, H: float32(ph) * per}, ui.FillBox)
	}
}

// ask asks for a desktop of w×h pixels at scale percent when the host
// fits it to the pane, and starts the session once it knows the size.
func (d *desktop) ask(w, h, scale int) {
	if w < 1 || h < 1 {
		return
	}
	o := rdpOptions(d.h)
	fixed := o.Width > 0 && o.Height > 0
	if fixed {
		w, h = o.Width, o.Height
	}
	w = max(200, min(8192, w&^1))
	h = max(200, min(8192, h))
	scale = max(100, min(500, scale))
	want := [3]int{w, h, scale}
	if want == d.asked {
		return
	}
	first := d.asked[0] == 0
	d.asked = want
	if first || !d.begun {
		cfg := d.cfg
		if cfg != nil {
			d.s.SetConfig(cfg(w, h, scale))
		}
		if d.started && !d.begun {
			d.begun = true
			d.s.Start()
		}
		return
	}
	if !fixed {
		d.s.Resize(w, h, scale)
	}
}

// at maps a point of the pane's body to the desktop's pixels.
func (d *desktop) point(x, y float32) image.Point {
	w, h := d.size()
	if w == 0 || d.view.W <= 0 {
		return image.Point{}
	}
	px := int(math.Floor(float64((x - d.view.X) / d.view.W * float32(w))))
	py := int(math.Floor(float64((y - d.view.Y) / d.view.H * float32(h))))
	return image.Point{X: px, Y: py}
}

// clamp keeps pt on the desktop.
func (d *desktop) clamp(pt image.Point) image.Point {
	w, h := d.size()
	return image.Point{X: max(0, min(w-1, pt.X)), Y: max(0, min(h-1, pt.Y))}
}

// setShown tells the server whether the desktop is seen, so that it
// sends nothing while it is not.
func (d *desktop) setShown(shown bool) {
	if d.hidden == !shown {
		return
	}
	if !shown {
		d.focusChanged(false, false, nil)
	}
	d.hidden = !shown
	d.s.SetVisible(shown)
}

// focusChanged follows the desktop gaining and losing the keyboard: what
// is held is let go when it leaves, and the local clipboard is offered
// when it comes back.
func (d *desktop) focusChanged(has, live bool, svc *window) {
	if has == d.focused {
		return
	}
	d.focused = has
	if !has {
		d.releaseAll()
		return
	}
	if live {
		d.offerClipboard(svc)
	}
}

// releaseAll lets go of every key and button held down on the desktop.
func (d *desktop) releaseAll() {
	d.s.ReleaseAll()
	clear(d.held)
	d.composing, d.winDown, d.winPending = false, false, false
	d.pasteKey, d.keyed = ui.KeyUnknown, false
}

// pointerButton is the RDP button of a pointer event's.
func pointerButton(b int) (rdp.Button, bool) {
	switch b {
	case 0:
		return rdp.ButtonLeft, true
	case 1:
		return rdp.ButtonRight, true
	case 2:
		return rdp.ButtonMiddle, true
	case 3:
		return rdp.ButtonX1, true
	case 4:
		return rdp.ButtonX2, true
	}
	return 0, false
}

// desktopInput sends an event of the desktop's to the server; it reports
// whether it took it. Keys go by their place on the keyboard, as RDP
// sends them, but for the app's own shortcuts and the text an input
// method composes.
func (a *App) desktopInput(d *desktop, ev inputEvent, svc *window) bool {
	switch ev.Kind {
	case inputPointerMove:
		d.at = d.point(ev.X, ev.Y)
		if len(d.held) > 0 || d.inView() {
			pt := d.clamp(d.at)
			d.s.MouseMove(pt.X, pt.Y)
		}
		return true
	case inputPointerDown:
		b, ok := pointerButton(ev.Button)
		if !ok {
			return false
		}
		d.at = d.point(ev.X, ev.Y)
		if !d.inView() {
			return true
		}
		d.held[b] = true
		d.s.MouseButton(d.at.X, d.at.Y, b, true)
		return true
	case inputPointerUp:
		b, ok := pointerButton(ev.Button)
		if !ok || !d.held[b] {
			return ok
		}
		delete(d.held, b)
		pt := d.clamp(d.point(ev.X, ev.Y))
		d.s.MouseButton(pt.X, pt.Y, b, false)
		return true
	case inputScroll:
		if ev.Mods&ui.Ctrl != 0 && runtime.GOOS == "darwin" {
			return false
		}
		d.at = d.point(ev.X, ev.Y)
		pt := d.clamp(d.at)
		d.wheelX += ev.DX * wheelUnits
		d.wheelY -= ev.DY * wheelUnits
		dx, dy := int(d.wheelX), int(d.wheelY)
		d.wheelX -= float32(dx)
		d.wheelY -= float32(dy)
		if dx != 0 || dy != 0 {
			d.s.Wheel(pt.X, pt.Y, dx, dy)
		}
		return true
	case inputKeyDown:
		if isAppShortcut(a.settings.Shortcuts, ev.Key, ev.Mods) {
			return false
		}
		if d.composing {
			return false
		}
		if ev.Repeat && d.pasteKey != ui.KeyUnknown && ev.Key == d.pasteKey {
			return true
		}
		if desktopPasteKey(ev) && a.pasteDesktop(d, svc) {
			d.pasteKey, d.keyed = ev.Key, true
			return true
		}
		d.keyed = d.key(keyCode(ev), true)
		return d.keyed
	case inputKeyUp:
		d.keyed = false
		if d.pasteKey != ui.KeyUnknown && ev.Key == d.pasteKey {
			d.pasteKey = ui.KeyUnknown
			return true
		}
		if d.composing {
			return false
		}
		return d.key(keyCode(ev), false)
	case inputCompose:
		d.composing = ev.Text != ""
		if d.composing {
			d.composed = true
		}
		return false
	case inputText:
		// A key sent as a key typed its text on the remote side; what an
		// input method commits, or text with no key (an emoji picker,
		// dictation), goes as text.
		if d.keyed && !d.composed && !d.composing {
			d.keyed = false
			return true
		}
		d.keyed, d.composed, d.composing = false, false, false
		for _, r := range ev.Text {
			d.s.Unicode(r, true)
			d.s.Unicode(r, false)
		}
		return true
	case inputCommand:
		return a.desktopCommand(d, ev.Text, svc)
	}
	return false
}

// desktopCommand runs an edit command of the menus on the desktop as its
// keys do on the server's: ⌘C on macOS copies there with Ctrl+C.
func (a *App) desktopCommand(d *desktop, cmd string, svc *window) bool {
	var key ui.KeyCode
	switch cmd {
	case "copy":
		key = ui.CodeKeyC
	case "cut":
		key = ui.CodeKeyX
	case "paste", "pasteAndMatchStyle":
		key = ui.CodeKeyV
	case "selectAll":
		key = ui.CodeKeyA
	case "undo":
		key = ui.CodeKeyZ
	case "redo":
		key = ui.CodeKeyY
	default:
		return false
	}
	// The Command key held for it is not the Windows key here.
	d.winPending = false
	if d.winDown {
		d.winDown = false
		d.sendCode(ui.CodeSuperLeft, false)
	}
	if key == ui.CodeKeyV && a.pasteDesktop(d, svc) {
		return true
	}
	d.sendCode(ui.CodeControlLeft, true)
	d.sendCode(key, true)
	d.sendCode(key, false)
	d.sendCode(ui.CodeControlLeft, false)
	return true
}

// key sends a key pressed or released; it reports whether it took it.
// On macOS the Command key reaches the server as the Windows key only
// once another key is pressed with it, or alone: the menus' edit
// commands take it with C, V and the others.
func (d *desktop) key(code ui.KeyCode, down bool) bool {
	if runtime.GOOS == "darwin" && (code == ui.CodeSuperLeft || code == ui.CodeSuperRight) {
		switch {
		case down:
			d.winPending = true
		case d.winDown:
			d.winDown = false
			d.sendCode(code, false)
		case d.winPending:
			d.winPending = false
			d.sendCode(code, true)
			d.sendCode(code, false)
		}
		return true
	}
	if down && d.winPending {
		d.winPending, d.winDown = false, true
		d.sendCode(ui.CodeSuperLeft, true)
	}
	return d.sendCode(code, down)
}

// namedCodes are the physical keys of the keys that type no text, for a
// key event that names no physical key: its text, if any, goes as text.
var namedCodes = map[ui.Key]ui.KeyCode{
	ui.KeyEnter: ui.CodeEnter, ui.KeyEscape: ui.CodeEscape, ui.KeyBackspace: ui.CodeBackspace,
	ui.KeyTab: ui.CodeTab, ui.KeyDelete: ui.CodeDelete, ui.KeyHome: ui.CodeHome, ui.KeyEnd: ui.CodeEnd,
	ui.KeyPageUp: ui.CodePageUp, ui.KeyPageDown: ui.CodePageDown, ui.KeyLeft: ui.CodeArrowLeft,
	ui.KeyRight: ui.CodeArrowRight, ui.KeyUp: ui.CodeArrowUp, ui.KeyDown: ui.CodeArrowDown,
}

// keyCode is the physical key of key event ev.
func keyCode(ev inputEvent) ui.KeyCode {
	if ev.Code != 0 {
		return ev.Code
	}
	return namedCodes[ev.Key]
}

// sendCode sends the scancode of code; false for a key RDP has none for.
func (d *desktop) sendCode(code ui.KeyCode, down bool) bool {
	sc, ext, ok := rdpinput.Scancode(code)
	if !ok {
		return false
	}
	d.s.Key(sc, ext, down)
	return true
}
