package app

import (
	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"time"
)

const statusBarHeight = 30

// statusBar is the band along the bottom of the content: on the left the
// focused session (its state, time connected, directory, which opens its
// host's path favorites) and
// what runs (sessions, forwards, an update); on the right the transfers
// going on, which nothing on the left pushes out, and IconButtons to
// a local terminal, the theme, privacy, the command palette and the
// shortcuts. The settings
// are in the title bar.
func (a *App) statusBar(m locales.Messages, tok theme.Tokens) {
	anew(func() style.Color { return a.chromeFill(tok.Glass) }, func(v style.Color) {
		a.backgroundSeparator(tok.GlassEdge, a.chromeFill(tok.Glass)).Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill))
	})
	ui.Row().Key("statusbar").Style(style.Height(statusBarHeight), style.NoShrink(true), style.Width(style.Fill), style.Padding(0, 6, 0, 12), style.Gap(theme.Space(3)), style.Align(style.Center), style.Dynamic(val(func() style.Attr { return style.Background(a.chromeFill(tok.Glass)) }))).Children(func() {
		show(func() bool { return a.sidebarHidden() }, func() {
			IconButton{Icon: icons.ShowSidebar, Label: m.ShowSidebar(), Size: Small}.Show(func() {
				a.setSidebarHidden(false)
			})
		})
		ui.Row().Key("info").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(theme.Space(3)), style.Align(style.Center), style.Overflow(style.Clip)).Children(func() {
			a.statusSession(m, tok)
			a.statusCounts(m, tok)
		})
		a.statusTransfers(m, tok)
		a.statusActions(m, tok)
	})
}

// statusItem is an icon and a caption, labeled for assistive technology.
func statusItem(key string, ic *icons.Icon, text, label string, col style.Color) ui.Element {
	el := ui.Row().Key(key).Style(style.Gap(4), style.NoShrink(true), style.Align(style.Center)).Label(label).Tooltip(label)
	el.Children(func() {
		ui.Icon(ic.SVG).Style(style.Width(12), style.Height(12), style.TextColor(col))
		ui.Text(text).Style(style.FontSize(theme.Caption), style.TextColor(col), style.SingleLine(true))
	})
	return el
}

func (a *App) statusSession(m locales.Messages, tok theme.Tokens) {
	c := ui.Current()
	anew(func() *conn { return a.focused() }, func(cn *conn) {
		if cn == nil {
			ui.Text(m.StatusNoSession()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
			return
		}
		h := func() assets.Host { return a.liveHost(cn.host) }
		st := func() session.Status {
			var st session.Status
			if cn.s != nil {
				st = cn.s.Status()
			}
			return st
		}
		ui.Row().Key("who").Style(style.Gap(6), style.Shrink(1), style.MinWidth(0), style.Align(style.Center)).Children(func() {
			show(func() bool {
				_, _, ok := a.paneStatus(m, cn, c.Now())
				return ok
			}, func() {
				state := func() session.State { v, _, _ := a.paneStatus(m, cn, c.Now()); return v }
				text := func() string { _, v, _ := a.paneStatus(m, cn, c.Now()); return v }
				anew(func() style.Color { return stateColor(tok, state()) }, func(v style.Color) {
					dot(v).Label(val(func() string { return a.pv(text()) }))
				})
			})
			ui.Text(val(func() string { return a.pv(h().Label()) })).Style(style.FontSize(theme.Caption), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
			ui.Text(val(func() string { return a.pv(h().Target()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Shrink(1))
		})
		show(func() bool { return !(cn.s == nil || st().State != session.Connected) }, func() {
			show(func() bool {
				tc := a.monitorConn(cn)
				return tc != nil && !tc.up.IsZero()
			}, func() {
				anew(func() *conn { return a.monitorConn(cn) }, func(tc *conn) {
					since := func() time.Duration { return c.Now().Sub(tc.up) }
					{
						type made struct {
							a string
							b string
						}
						anew(func() made { return made{fmtDur(m, since()), m.SysConnectedFor() + " " + fmtDur(m, since())} }, func(v made) {
							statusItem("up", icons.Uptime, v.a, v.b, tok.TextMuted)
						})
					}
					tickDur(since)
				})
			})
			a.statusPath(m, tok, cn)
		})
	})
}

func (a *App) statusCounts(m locales.Messages, tok theme.Tokens) {
	n := func() int {
		n := 0
		for _, o := range a.conns {
			if o.fw == nil && !isTool(o.kind) {
				n++
			}
		}
		return n
	}
	show(func() bool { return n() > 0 }, func() {
		s := func() string { return m.StatusSessions(n()) }
		{
			type made struct {
				a string
				b string
			}
			anew(func() made { return made{s(), s()} }, func(v made) {
				statusItem("sessions", icons.Terminal, v.a, v.b, tok.TextMuted)
			})
		}
	})
	show(func() bool {
		f := len(a.fwds)
		return f > 0
	}, func() {
		f := func() int { return len(a.fwds) }
		s := func() string { return m.StatusForwards(f()) }
		{
			type made struct {
				a string
				b string
			}
			anew(func() made { return made{s(), s()} }, func(v made) {
				statusItem("forwards", icons.Forward, v.a, v.b, tok.TextMuted)
			})
		}
	})
	show(func() bool {
		v := a.upd.Available()
		return v != ""
	}, func() {
		v := func() string { return a.upd.Available() }
		tip := func() string { return m.UpdateAvailable(v()) }
		b := ui.ButtonBase().Key("update").Label(val(tip)).Tooltip(val(tip)).Style(style.NoShrink(true), style.Padding(1, 8), style.Radius(theme.Capsule), style.Background(tok.Accent.Alpha(0.14)), style.Cursor(style.CursorPointer))
		bOver := hoverOf(b)
		b.Style(style.Dynamic(val(func() style.Attr {
			if bOver() {
				return style.Of(style.Background(tok.Accent.Alpha(0.24)))
			}
			return style.Of()
		})))
		b.Children(func() {
			ui.Text(m.StatusUpdate()).Style(style.FontSize(theme.Caption), style.FontWeight(600), style.TextColor(tok.Accent), style.SingleLine(true))
		})
		b.OnClick(func() {
			a.upd.Check()
		})
	})
}

// themeIcon is the icon of an appearance mode.
func themeIcon(md theme.Mode) *icons.Icon {
	switch md {
	case theme.Light:
		return icons.Light
	case theme.Dark:
		return icons.Dark
	}
	return icons.LocalDisk
}

func (a *App) statusActions(m locales.Messages, tok theme.Tokens) {
	c := ui.Current()
	ui.Row().Key("actions").Style(style.NoShrink(true), style.Gap(theme.Space(1)), style.Align(style.Center)).Children(func() {
		a.outputEncodingChip(m)
		IconButton{Icon: icons.LocalShell, Label: m.LocalTerminal(), Size: Small}.Show(func() {
			a.openLocal(m, "", true)
		})
		a.menuButton("theme", func() IconButton { return IconButton{Icon: themeIcon(a.settings.Theme), Label: m.Theme(), Size: Small} }, func() []menuEntry {
			var entries []menuEntry
			for i, md := range theme.Modes {
				entries = append(entries, menuEntry{
					Icon:    themeIcon(md),
					Label:   []string{m.ThemeAuto(), m.ThemeLight(), m.ThemeDark()}[i],
					Checked: a.settings.Theme == md,
					Do: func() {
						if a.settings.Theme == md {
							return
						}
						s := a.settings
						s.Theme = md
						if err := a.ApplySettings(s); err != nil {
							c.AddToast(ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"})
						}
					},
				})
			}
			return entries
		})
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.Privacy, On: icons.PrivacyOn, Label: m.PrivacyMode(), Size: Small, Active: a.settings.Privacy, Toggle: true}
		}, func() {
			if err := a.TogglePrivacy(); err != nil {
				c.AddToast(ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"})
			}
		})
		IconButton{Icon: icons.Command, Label: m.CommandPalette(), Size: Small}.Show(func() {
			a.openPalette()
		})
		short := func() bool { return a.page == pageSettings && a.prefNow() == prefShortcuts }
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.Shortcuts, Label: m.ShortcutsSection(), Size: Small, Active: short()}
		}, func() {
			a.openSettings(prefShortcuts)
		})
	})
}
