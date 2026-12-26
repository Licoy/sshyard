package app

import (
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// WindowControls are the window's buttons, for a window whose view draws
// them itself (Linux, Windows, where the system's are hidden): main hands
// them over once the window is made. On macOS the traffic lights stay and
// there are none.
type WindowControls struct {
	Minimize, Maximize, Unmaximize, Close func()
}

// SetWindow gives the title bar the window's buttons.
func (a *App) SetWindow(w WindowControls) { a.post(func() { a.main.win = &w }) }

// SetMaximized says whether the window is maximized, for the button that
// maximizes or restores it.
func (a *App) SetMaximized(on bool) { a.post(func() { a.main.maximized = on }) }

// titleBar is the window's one band across the top, which drags it: over
// the sidebar room for the traffic lights (macOS); over the content the
// tabs, joining it, and at the end the app's own buttons, then the
// window's buttons where the app draws them. Every control in it centers
// on the band's middle, the traffic lights' line (barLine).
func (a *App) titleBar(m locales.Messages, tok theme.Tokens, clear bool) {
	bar := ui.Current().TitleBar()
	row := ui.Row().Key("titlebar").Style(s.Height(func() s.Length { return s.Px(bandHeight()) }), s.NoShrink(true), s.Width(s.Fill), s.Align(s.Center),
		s.Background(val(func() s.Color {
			if a.hasBackground() || !clear {
				return a.chromeFill(tok.Sidebar)
			}
			return s.Transparent
		}))).
		DragWindow()
	// Moving the window should leave keyboard input with the current pane,
	// while clicking the bar on Settings lets focused fields blur and commit.
	c, run := ui.Current(), here()
	row.KeepFocus().ObserveInput(func(ev ui.InputEvent) {
		run(func() {
			if ev.Kind == ui.InputPointerDown && a.page == pageSettings {
				c.Blur()
			}
		})
	})
	// Its foot, which the active tab covers, joining the content.
	row.Draw(func(p *ui.Painter, r ui.Rect) {
		y := r.Y + r.H - 0.5
		p.Line(r.X, y, r.X+r.W, y, 1, tok.Line)
	})
	row.Children(func() {
		// Level with the sidebar, and its separator, below, so that the
		// tabs start where the content does.
		ui.Row().Key("tblead").Style(s.NoShrink(true), s.Height(s.Fill), s.Align(s.Center),
			s.Dynamic(val(func() s.Attr {
				left := bar.Get().Left
				pad := s.Padding(0, theme.Space(2), 0, left+theme.Space(2))
				if a.sidebarHidden() {
					return pad
				}
				return s.Of(pad, s.Width(max(a.sbWidth+1, left)))
			}))).Children(func() {
			show(func() bool { return a.page == pageSettings }, func() { a.settingsBack(m, tok) }, func() {
				ui.Row().Key("titlebrand").Style(s.NoShrink(true), s.Gap(theme.Space(1)), s.Align(s.Center)).Children(func() {
					ui.Image(a.logo).Style(s.Width(16), s.Height(16), s.NoShrink(true), s.Radius(theme.RadiusSmall))
					ui.Text(m.AppName()).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted), s.SingleLine(true))
				})
			})
		})
		a.tabStrip(m, tok)
		a.windowButtons(m, tok)
	})
}

func (a *App) settingsBack(m locales.Messages, tok theme.Tokens) {
	ui.ButtonBase().Key("settings:back").Label(m.Back()).OnClick(a.closeSettings).
		Style(s.NoShrink(true), s.Height(theme.Space(6)), s.Padding(0, theme.Space(2)), s.Gap(theme.Space(1)), s.Radius(theme.RadiusControl), s.Background(tok.Fill), s.BorderWidth(1), s.BorderColor(tok.Line), s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(tok.Hover)), s.Pressed(s.Background(tok.Press))).
		Children(func() {
			ui.Icon(icons.Back.SVG).Style(s.Width(Tiny), s.Height(Tiny), s.TextColor(tok.TextMuted))
			ui.Text(m.Back()).Style(s.FontSize(theme.Footnote), s.SingleLine(true), s.Shrink(1))
		})
}

// appButtons gives the tabs more room in compact mode by moving the
// workspace actions into the settings menu. Settings always closes directly.
func (a *App) appButtons(m locales.Messages) {
	type mode struct{ compact, settings bool }
	now := func() mode { return mode{a.settings.CompactTitleBar, a.page == pageSettings} }
	// The menu's anchor can disappear on a shortcut or a change in another window.
	ui.Watch(val(now), func(v, _ mode) {
		if (a.menu.key == "feedback" && v.compact) || (a.menu.key == "settings-menu" && (!v.compact || v.settings)) {
			a.menu = dropMenu{}
			changes.Changed()
		}
	})
	on(now, func(v mode) {
		if !v.compact {
			a.titleBarLinks(m)
		}
		switch {
		case v.settings:
			IconButton{Icon: icons.Close, Label: m.CloseSettings(), Danger: true, Prominent: true}.Show(a.closeSettings)
		case v.compact:
			a.menuButton("settings-menu", func() IconButton {
				return IconButton{Icon: icons.Settings, Label: m.SettingsMenu(), Dot: a.upd.Available() != ""}
			}, func() []menuEntry { return a.titleBarEntries(m, a.upd.Available()) })
		default:
			iconButton(icons.Settings, m.Settings(), func() { a.openSettings(a.prefNow()) })
		}
	})
}

func (a *App) titleBarLinks(m locales.Messages) {
	c := ui.Current()
	liveIconButton(func() IconButton {
		v := a.upd.Available()
		if v == "" {
			return IconButton{Icon: icons.Update, Label: m.CheckForUpdates()}
		}
		return IconButton{Icon: icons.Update, Label: m.UpdateAvailable(v), Active: true}
	}, func() { a.upd.Check() })
	iconButton(icons.GitHub, m.GitHubRepo(), func() { c.OpenURL(repoURL) })
	a.menuButton("feedback", func() IconButton { return IconButton{Icon: icons.Feedback, Label: m.Feedback()} }, func() []menuEntry {
		return feedbackEntries(m, m.FeedbackQQGroup())
	})
}

func (a *App) titleBarEntries(m locales.Messages, version string) []menuEntry {
	c := ui.Current()
	return append([]menuEntry{
		{Icon: icons.Settings, Label: m.Settings(), Do: func() { a.openSettings(a.prefNow()) }},
		menuSep,
		{Icon: icons.Update, Label: m.CheckForUpdates(), InlineNote: version, Do: a.upd.Check},
		{Icon: icons.GitHub, Label: m.GitHubRepo(), Do: func() { c.OpenURL(repoURL) }},
		menuSep,
	}, feedbackEntries(m, m.FeedbackQQCommunity())...)
}

func feedbackEntries(m locales.Messages, qqLabel string) []menuEntry {
	c := ui.Current()
	return []menuEntry{
		{Icon: icons.GitHub, Label: m.FeedbackGitHub(), Do: func() { c.OpenURL(issuesURL) }},
		{Icon: icons.QQ, Label: qqLabel, Do: func() { c.OpenURL(qqGroupURL) }},
	}
}

// barLine is a row of the title bar's controls, centered on the band's
// middle, where the traffic lights are and a tab's title is.
func barLine(key string) ui.Element {
	return ui.Row().Key(key).Style(s.Height(s.Fill), s.NoShrink(true), s.Align(s.Center))
}

// windowButtons minimize, maximize or restore, and close the window, where
// the app draws them (WindowControls).
func (a *App) windowButtons(m locales.Messages, tok theme.Tokens) {
	// The window the view belongs to: a.winState moves between windows.
	ws := a.winState
	show(func() bool { return ws.win != nil }, func() {
		barLine("winbtns").Style(s.Gap(theme.Space(1)), s.Padding(0, 10, 0, 0)).Children(func() {
			ui.Box().Style(s.Width(1), s.Height(20), s.NoShrink(true), s.Margin(0, 6, 0, 0), s.Background(tok.Line))
			iconButton(icons.WinMinimize, m.WindowMinimize(), func() { ws.win.Minimize() })
			liveIconButton(func() IconButton {
				if ws.maximized {
					return IconButton{Icon: icons.WinRestore, Label: m.WindowRestore()}
				}
				return IconButton{Icon: icons.WinMaximize, Label: m.WindowMaximize()}
			}, func() {
				if ws.maximized {
					ws.win.Unmaximize()
				} else {
					ws.win.Maximize()
				}
			})
			IconButton{Icon: icons.Close, Label: m.WindowClose(), Danger: true}.Show(func() { ws.win.Close() })
		})
	})
}
