package app

import (
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/rdp"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

// desktopScreen belongs to one workspace window. The split tree stays
// intact while the desktop alone is drawn. Only undo a native full-screen
// transition requested by the desktop itself.
type desktopScreen struct {
	set               func(bool)
	full, owned       bool
	id, previousFocus int
}

// MainFullScreen follows the main window's native full-screen state.
func (a *App) MainFullScreen(on bool, set func(bool)) {
	a.post(func() { a.main.fullScreenChanged(on, set) })
}

func (w *winState) fullScreenChanged(on bool, set func(bool)) {
	s := &w.screen
	s.full, s.set = on, set
	if !on {
		s.owned = false
		w.leaveDesktopScreen()
	} else if s.owned && s.id == 0 {
		// The user left the desktop during entry. AppKit cannot
		// toggle back until it has finished entering.
		set(false)
	}
}

func (s *desktopScreen) available() bool {
	return s.set != nil && !s.owned && s.id == 0
}

func (w *winState) enterDesktopScreen(id int) {
	s := &w.screen
	t, n := w.ws.Locate(id)
	if !s.available() || w.page != pageWorkspace || t == nil || t != w.ws.ActiveTab() || n.Item.Kind != layout.Desktop {
		return
	}
	s.id, s.previousFocus = id, t.Focus
	t.Focus, w.focusReq = n.ID, id
	if !s.full {
		s.owned = true
		s.set(true)
	}
}

func (w *winState) leaveDesktopScreen() {
	s := &w.screen
	if s.id == 0 {
		return
	}
	// A switch to another tab or pane keeps its new keyboard target.
	if t, n := w.ws.Locate(s.id); t != nil && t.Focus == n.ID {
		if t.Pane(s.previousFocus) != nil {
			t.Focus = s.previousFocus
		}
		if t == w.ws.ActiveTab() {
			w.focusReq = t.Focused().ID
		}
	}
	s.id, s.previousFocus = 0, 0
	if s.owned && s.full {
		s.set(false)
	}
}

// screenDesktop ends the temporary view when the user navigates away
// or the connection drops, leaving the normal reconnect controls visible.
func (a *App) screenDesktop() *conn {
	if a.screen.id == 0 {
		return nil
	}
	cn := a.focusedPane()
	if a.page == pageWorkspace && cn != nil && cn.id == a.screen.id && cn.rd != nil && keepDesktopScreen(cn.rd.s.Status()) {
		return cn
	}
	a.leaveDesktopScreen()
	return nil
}

// A resize can renegotiate capabilities or reconnect without an error.
func keepDesktopScreen(st rdp.Status) bool {
	return st.State == rdp.Connected || (st.State == rdp.Connecting || st.State == rdp.Reconnecting) && st.Err == nil
}

func (a *App) desktopScreenView(c *ui.Context, cn *conn, tok theme.Tokens, m locales.Messages) {
	t := a.ws.ActiveTab()
	// Keep the controls outside the remote picture so no remote button
	// is obscured. Escape and the rest of the input still go to desktopBody.
	ui.Row(c.Key("desktop-controls")).Height(bandHeight(c)).FillWidth().Shrink(0).
		Padding(0, toolbarTrail(c.TitleBar()), 0, c.TitleBar().Left+theme.Space(2)).
		Background(tok.Inset).AlignItems(ui.Center).Gap(theme.Space(2)).Children(func() {
		ui.Text(c, a.pv(cn.host.Label())).FontSize(theme.Body).SingleLine().Grow(1).Shrink(1).MinWidth(0)
		if (IconButton{Icon: icons.SendKeys, Label: m.RdpSendCtrlAltDel(), Disabled: cn.rd.s.Status().State != rdp.Connected}).Clicked(c, "cad") {
			cn.rd.s.CtrlAltDel()
			a.focusReq = cn.id
		}
		if (IconButton{Icon: icons.CollapseAll, Label: m.RdpScreenExit(), Prominent: true}).Clicked(c, "desktop-exit") {
			a.post(a.winState.leaveDesktopScreen)
		}
		a.windowButtons(c, m, tok)
	})
	a.desktopBody(c, t, t.Pane(t.Focus), cn, tok, m)
}
