package app

import (
	"slices"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TrayAction identifies an action handed back to the desktop window owner.
type TrayAction string

const (
	TrayOpenMain      TrayAction = "open-main"
	TraySettings      TrayAction = "settings"
	TrayQuickConnect  TrayAction = "quick-connect"
	TrayLocalTerminal TrayAction = "local-terminal"
	TrayNewHost       TrayAction = "new-host"
	TrayNewWindow     TrayAction = "new-window"
	TrayLock          TrayAction = "lock"
	TrayQuit          TrayAction = "quit"
)

// TrayPanel owns ephemeral UI state, independently of the main sidebar.
type TrayPanel struct {
	app              *App
	dispatch         func(TrayAction)
	search, selected string
	shown            hostsView // the hosts it shows
	sections         map[string]*bool
	ResizeHandle     func()
	SetMaterial      func(s.Color)
}

func (a *App) NewTrayPanel(dispatch func(TrayAction)) *TrayPanel {
	return &TrayPanel{app: a, dispatch: dispatch, sections: map[string]*bool{}}
}

// View reads host metadata only; opening the panel never unlocks secrets.
func (p *TrayPanel) View() {
	a, c := p.app, ui.Current()
	// Store edits can happen in another window; schedule only while this view lives.
	tick(func() time.Duration { return 500 * time.Millisecond })
	a.smallWindow(func(tok theme.Tokens, m locales.Messages) {
		fill := func() s.Color {
			if c.Vibrancy().Get() && a.settings.TrayMaterial != settings.MaterialOpaque {
				return s.Transparent
			}
			return tok.Sidebar
		}
		c.Root().Style(s.Dynamic(val(func() s.Attr { return s.Background(fill()) })))
		if p.SetMaterial != nil {
			ui.Watch(val(fill), func(fill, _ s.Color) { p.SetMaterial(fill) })
		}
		locked := func() bool { return a.lockGate() }
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0), s.TextColor(tok.Text), s.Dynamic(val(func() s.Attr { return s.Background(fill()) }))).Children(func() {
			p.header(m, tok)
			show(locked, func() {
				ui.Text(m.AppLockedTitle()).Style(s.FontSize(theme.Body), s.TextColor(tok.TextMuted), s.Padding(theme.Space(3), theme.Space(4)))
				ui.Spacer()
			}, func() {
				show(a.ready, func() {
					p.searchField(m, tok)
					ui.Box().Key("hostviewport").Style(s.Width(s.Fill), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
						p.hosts(m, tok)
					})
				}, func() {
					ui.Text(m.SecretsUnlockFailed()).Style(s.FontSize(theme.Body), s.TextColor(tok.TextMuted), s.Padding(theme.Space(3), theme.Space(4)))
					ui.Spacer()
				})
			})
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(tok.Line))
			ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(theme.Space(2)), s.Gap(theme.Space(1))).Children(func() {
				show(locked, func() {
					p.actionRow("open", icons.Lock, m.AppLockShowMain(), TrayOpenMain, tok)
				}, func() {
					p.actionRow("open", icons.OpenInTab, m.TrayOpenPanel(), TrayOpenMain, tok)
					p.actionRow("settings", icons.Settings, m.Settings(), TraySettings, tok)
				})
			})
			if p.ResizeHandle != nil {
				p.ResizeHandle()
			}
		})
	})
}

func (p *TrayPanel) header(m locales.Messages, tok theme.Tokens) {
	c := ui.Current()
	ui.Row().Key("header").Style(s.Width(s.Fill), s.MinWidth(0), s.NoShrink(true), s.Padding(theme.Space(2), theme.Space(4)), s.Gap(theme.Space(.5)), s.Align(s.Center)).Children(func() {
		ui.Image(p.app.logo).Style(s.Width(theme.Space(5)), s.Height(theme.Space(5)), s.Radius(theme.RadiusSmall), s.NoShrink(true))
		ui.Text(m.AppName()).Style(s.FontSize(theme.Body), s.FontWeight(600), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		ui.Spacer()
		ui.Row().Key("actions").Style(s.NoShrink(true), s.Gap(theme.Space(.5)), s.Align(s.Center)).Children(func() {
			p.headerAction("quick", icons.Quick, m.QuickConnect(), TrayQuickConnect)
			p.headerAction("local", icons.LocalShell, m.LocalTerminal(), TrayLocalTerminal)
			p.headerAction("new", icons.Add, m.NewHost(), TrayNewHost)
			IconButton{Icon: icons.GitHub, Label: m.GitHubRepo(), Size: Small, InstantTooltip: true}.Show(func() {
				c.OpenURL(repoURL)
			})
			p.headerAction("settings", icons.Settings, m.Settings(), TraySettings)
		})
	})
}

func (p *TrayPanel) headerAction(key string, icon *icons.Icon, label string, action TrayAction) {
	disabled := func() bool { return trayDisabled(p.app, action) }
	liveIconButton(func() IconButton {
		return IconButton{Icon: icon, Label: label, Size: Small, Disabled: disabled(), InstantTooltip: true}
	}, func() {
		p.app.post(func() { p.dispatch(action) })
	})
}

func (p *TrayPanel) searchField(m locales.Messages, tok theme.Tokens) {
	// FillWidth is 100% of the parent's content box; keep outer insets in
	// the wrapper's padding so they cannot add to the search row's width.
	ui.Box().Key("searchinset").Style(s.Width(s.Fill), s.MinWidth(0), s.NoShrink(true)).Style(s.Padding(0, theme.Space(2), theme.Space(2))).Children(func() {
		ui.Row().Key("search").Style(s.Width(s.Fill), s.MinWidth(0), s.NoShrink(true), s.Height(theme.Space(8)), s.Padding(theme.Space(1), theme.Space(2)), s.Gap(theme.Space(2)), s.Align(s.Center), s.Radius(theme.RadiusControl), s.Background(tok.Fill)).Children(func() {
			ui.Icon(icons.Search.SVG).Style(s.Width(theme.Space(4)), s.Height(theme.Space(4)), s.NoShrink(true), s.TextColor(tok.TextMuted))
			clear := func() { p.search = "" }
			in := ui.TextInputBase(bind(&p.search)).Placeholder(m.SearchHosts()).AutoFocus().Label(m.SearchHosts()).Style(s.Grow(1), s.Shrink(1), s.MinWidth(0))
			in.OnKey(func(k ui.KeyEvent) bool {
				if k.Mods != 0 || k.Key != ui.KeyEscape || p.search == "" {
					return false
				}
				clear()
				return true
			})
			show(func() bool { return p.search != "" }, func() {
				IconButton{Icon: icons.ClearText, Label: m.ClearSearch(), Size: Small, InstantTooltip: true}.Show(func() {
					clear()
					in.Focus()
				})
			})
		})
	})
}

func (p *TrayPanel) section(key string) *bool {
	if b, ok := p.sections[key]; ok {
		return b
	}
	b := true
	p.sections[key] = &b
	return &b
}

func (p *TrayPanel) hosts(m locales.Messages, tok theme.Tokens) {
	favs := func() []assets.Host { v, _, _ := p.shown.get(p.app.store, p.search); return v }
	groups := func() []string { _, v, _ := p.shown.get(p.app.store, p.search); return v }
	byGroup := func() map[string][]assets.Host { _, _, v := p.shown.get(p.app.store, p.search); return v }
	// A group holding only subgroups shows as their sections.
	listed := func(g string) bool {
		return !(len(byGroup()[g]) == 0 && slices.ContainsFunc(groups(), func(sub string) bool { return assets.GroupParent(sub) == g }))
	}
	first := func(g string) bool {
		at := slices.IndexFunc(groups(), listed)
		return at >= 0 && groups()[at] == g
	}
	ui.Sidebar(bind(&p.selected), func() {
		show(func() bool { return len(favs()) > 0 }, func() {
			ui.SidebarSection(m.Favorites(), bind(p.section("fav")), func() {
				sharedRows(favs, func(_ int, h assets.Host) {
					p.host(h, "fav:", tok)
				})
			})
		})
		rows(groups, func(_ int, g string) {
			show(func() bool { return listed(g) }, func() {
				sectionGap(ui.SidebarSection(val(func() string { return p.app.pv(g) }), bind(p.section("g:"+g)), func() {
					sharedRows(func() []assets.Host { return byGroup()[g] }, func(_ int, h assets.Host) {
						p.host(h, "", tok)
					})
					show(func() bool { return len(byGroup()[g]) == 0 }, func() {
						ui.Text(m.EmptyGroup()).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted), s.Padding(theme.Space(2)))
					})
				}), func() bool { return len(favs()) > 0 || !first(g) })
			})
		})
		show(func() bool {
			hs := byGroup()[""]
			return len(hs) > 0
		}, func() {
			hs := func() []assets.Host { return byGroup()[""] }
			sectionGap(ui.SidebarSection(m.Ungrouped(), bind(p.section("none")), func() {
				sharedRows(hs, func(_ int, h assets.Host) {
					p.host(h, "", tok)
				})
			}), func() bool { return len(favs()) > 0 || len(groups()) > 0 })
		})
		show(func() bool {
			n := 0
			for _, hs := range byGroup() {
				n += len(hs)
			}
			return n == 0
		}, func() {
			ui.Text(val(func() string {
				if p.search != "" {
					return m.PaletteNoResults()
				}
				return m.NoHosts()
			})).Style(s.FontSize(theme.Body), s.TextColor(tok.TextMuted), s.Padding(theme.Space(3), theme.Space(2)))
		})
	}).Key("hosts").Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0), s.Shrink(1), s.Padding(theme.Space(2.5), theme.Space(2)), s.Background(s.Transparent))
}

func (p *TrayPanel) host(h assets.Host, prefix string, tok theme.Tokens) {
	label := func() string { return p.app.hostRowLabel(h, prefix != "") }
	row := ui.ButtonBase().Key(prefix+h.ID).Style(s.Width(s.Fill), s.Justify(s.Start), s.Align(s.Center), s.Padding(theme.Space(2), theme.Space(2)), s.Gap(theme.Space(2)), s.Radius(theme.RadiusControl), s.Cursor(s.CursorPointer)).Label(val(label))
	rowOver := hoverOf(row)
	row.Style(s.Dynamic(val(func() s.Attr {
		if rowOver() || row.FocusVisible() {
			return s.Of(s.Background(tok.Hover))
		}
		return s.Of()
	})))
	rowDown := pressOf(row)
	row.Style(s.Dynamic(val(func() s.Attr {
		if rowDown() {
			return s.Of(s.Background(tok.Press))
		}
		return s.Of()
	})))
	row.Children(func() {
		hostAvatar(tok, h, theme.Space(6))
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
			ui.Text(val(label)).Style(s.FontSize(theme.Body), s.SingleLine(true))
			ui.Text(val(func() string { return p.app.pv(h.Target()) })).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted), s.SingleLine(true))
		})
	})
	row.OnClick(func() {
		p.connect(h.ID)
	})
}

func (p *TrayPanel) actionRow(key string, icon *icons.Icon, label string, action TrayAction, tok theme.Tokens) {
	disabled := func() bool { return trayDisabled(p.app, action) }
	row := ui.ButtonBase().Key(key).Disabled(val(disabled)).Style(s.Width(s.Fill), s.Justify(s.Start), s.Padding(theme.Space(2)), s.Gap(theme.Space(2)), s.Radius(theme.RadiusControl), s.Cursor(s.CursorPointer)).Label(label)
	rowOver := hoverOf(row)
	row.Style(s.Dynamic(val(func() s.Attr {
		if rowOver() || row.FocusVisible() {
			return s.Of(s.Background(tok.Hover))
		}
		return s.Of()
	})))
	row.Children(func() {
		ui.Icon(icon.SVG).Style(s.Width(theme.Space(4)), s.Height(theme.Space(4)), s.TextColor(tok.TextMuted))
		ui.Text(label).Style(s.FontSize(theme.Body), s.SingleLine(true))
	})
	row.OnClick(func() {
		if !disabled() {
			p.app.post(func() { p.dispatch(action) })
		}
	})
}

func (p *TrayPanel) connect(hostID string) {
	p.app.post(func() {
		p.dispatch(TrayOpenMain)
		if err := p.app.ConnectFromTray(hostID); err != nil {
			p.app.trayError(err)
		}
	})
}

// trayDisabled reports whether action cannot run now: only the main
// window opens while the app is locked.
func trayDisabled(a *App, action TrayAction) bool {
	if a.appLocked() {
		return action != TrayOpenMain
	}
	return !a.ready() && (action == TrayQuickConnect || action == TrayLocalTerminal || action == TrayNewHost)
}

// ConnectFromTray always resolves a saved host afresh and follows normal secret gates.
func (a *App) ConnectFromTray(hostID string) error {
	if !a.ready() {
		return keychain.ErrLocked
	}
	if a.checkIdle(); a.appLocked() {
		return nil
	}
	if _, ok := a.store.Get(hostID); !ok {
		return assets.ErrNotFound
	}
	_, err := a.Connect(hostID, openAt{})
	return err
}

// RunTrayAction runs after the desktop owner has shown the main window,
// which it works in; a new window shows no other.
func (a *App) RunTrayAction(action TrayAction) {
	a.focusWin = a.main
	a.settle()
	// The main window shows the lock screen; nothing runs behind it.
	if a.checkIdle(); a.appLocked() {
		a.invalidate()
		return
	}
	if action == TrayLock {
		a.runAction(actLock)
		a.invalidate()
		return
	}
	if !a.ready() && (action == TrayQuickConnect || action == TrayLocalTerminal || action == TrayNewHost || action == TrayNewWindow) {
		a.trayError(keychain.ErrLocked)
		return
	}
	switch action {
	case TrayOpenMain:
		a.closeSettings()
	case TraySettings:
		a.openSettings(a.prefNow())
	case TrayQuickConnect:
		a.OpenQuickConnect()
	case TrayLocalTerminal:
		if _, err := a.OpenLocalTerminal(); err != nil {
			a.trayError(err)
		}
	case TrayNewHost:
		a.openEditor(nil)
	case TrayNewWindow:
		a.NewWindow()
	}
	a.invalidate()
}

func (a *App) trayError(err error) {
	a.toast(func(m locales.Messages) ui.Toast {
		return ui.Toast{Title: m.ErrGeneric(secretStoreErrorText(m, err)), Type: "error"}
	})
}
