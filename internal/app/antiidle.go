package app

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// idleSendFor is the anti-idle input of h's terminals: the host's own
// choice (assets.Host.AntiIdle), else the setting's; none for a host
// that is neither SSH nor Telnet, or a local terminal.
func idleSendFor(s settings.Settings, h assets.Host) session.IdleSend {
	if isLocal(h.ID) || !h.SSH() && h.Protocol != assets.ProtoTelnet {
		return session.IdleSend{}
	}
	on := s.AntiIdle
	switch h.AntiIdle {
	case assets.AntiIdleOn:
		on = true
	case assets.AntiIdleOff:
		on = false
	}
	if !on {
		return session.IdleSend{}
	}
	secs := cmp.Or(h.AntiIdleSeconds, s.AntiIdleSeconds)
	if !settings.IdleSecondsOK(secs) {
		secs = settings.AntiIdleDefault
	}
	p, err := settings.ParseIdleSend(cmp.Or(h.AntiIdleSend, s.AntiIdleSend))
	if err != nil {
		p = []byte{'\r'}
	}
	return session.IdleSend{Every: time.Duration(secs) * time.Second, Payload: p, Anytime: s.AntiIdleAnytime}
}

// idleSettingsChanged reports a change of the anti-idle settings.
func idleSettingsChanged(old, s settings.Settings) bool {
	return old.AntiIdle != s.AntiIdle || old.AntiIdleSeconds != s.AntiIdleSeconds ||
		old.AntiIdleSend != s.AntiIdleSend || old.AntiIdleAnytime != s.AntiIdleAnytime
}

// applyIdleSend gives terminal c the anti-idle input of its host as it
// is saved now.
func (a *App) applyIdleSend(c *conn) {
	if c == nil || c.kind != layout.Terminal || c.s == nil {
		return
	}
	c.s.SetIdleSend(idleSendFor(a.settings, a.liveHost(c.host)))
}

// syncIdleSend gives every terminal its anti-idle input, after the
// settings changed.
func (a *App) syncIdleSend() {
	for _, c := range a.conns {
		a.applyIdleSend(c)
	}
}

// idlePresets are the anti-idle inputs offered by name, in the order of
// idleSendLabels; anything else is custom.
var idlePresets = []string{settings.IdleSendEnter, settings.IdleSendSpaceEnter, settings.IdleSendNUL}

// isIdlePreset reports anti-idle input offered by name.
func isIdlePreset(send string) bool { return slices.Contains(idlePresets, send) }

// idleSendLabels name idlePresets, then a custom input.
func idleSendLabels(m locales.Messages) []string {
	return []string{m.AntiIdleSendEnter(), m.AntiIdleSendSpaceEnter(), m.AntiIdleSendNul(), m.AntiIdleSendCustom()}
}

// hostAntiIdleModes are the host editor's anti-idle choices, in order.
var hostAntiIdleModes = []assets.AntiIdleMode{assets.AntiIdleFollow, assets.AntiIdleOn, assets.AntiIdleOff}

// hasAntiIdle reports a protocol whose terminals take anti-idle input.
func hasAntiIdle(p assets.Protocol) bool { return p == assets.ProtoSSH || p == assets.ProtoTelnet }

// antiIdleRows are the anti-idle rows of the connection settings: the
// switch, then while it is on the interval, the input and when it goes.
func (a *App) antiIdleRows(m locales.Messages, g *settingsGroup, s *settings.Settings, changed *bool) {
	g.row(m.AntiIdle(), m.AntiIdleNote(), func() {
		linked(&a.idleOn, func() bool { return s.AntiIdle })
		formSwitch(&a.idleOn).Label(m.AntiIdle()).OnChange(func() {
			s.AntiIdle, *changed = a.idleOn, true
		})
	})
	show(func() bool { return s.AntiIdle }, func() {
		g.row(m.AntiIdleSeconds(), "", func() {
			formNumberInput(&a.idleChoice, settings.AntiIdleMin, settings.AntiIdleMax, 30, m.AntiIdleSeconds(), false, func() {
				s.AntiIdleSeconds, *changed = int(a.idleChoice), true
			})
		})
		labels := idleSendLabels(m)
		custom := len(idlePresets)
		i := func() int {
			i := custom
			if j := slices.Index(idlePresets, s.AntiIdleSend); j >= 0 && !a.idleSendCustom {
				i = j
			}
			return i
		}
		note := func() string {
			note := ""
			if i() == custom {
				note = m.AntiIdleSendHint()
				if _, err := settings.ParseIdleSend(a.idleSendText); err != nil || a.idleSendText == "" {
					note = m.AntiIdleSendInvalid()
				}
			}
			return note
		}
		g.liveRow(m.AntiIdleSend(), note, func() {
			show(func() bool { return i() == custom }, func() {
				formTextInput(&a.idleSendText).Placeholder(`\r`).Label(m.AntiIdleSend()).Style(style.Width(140)).OnChange(func() {
					if _, err := settings.ParseIdleSend(a.idleSendText); err == nil && a.idleSendText != "" {
						s.AntiIdleSend, *changed = a.idleSendText, true
					}
				})
			})
			var sel string
			linked(&sel, func() string {
				sel := labels[i()]
				return sel
			})
			formSelect(&sel, labels).Label(m.AntiIdleSend()).Style(style.Width(160)).OnChange(func() {
				switch j := slices.Index(labels, sel); {
				case j == custom:
					a.idleSendCustom = true
					if isIdlePreset(a.idleSendText) {
						a.idleSendText = cmp.Or(s.AntiIdleSend, `\r`)
					}
				case j >= 0:
					a.idleSendCustom = false
					s.AntiIdleSend, *changed = idlePresets[j], true
				}
			})
		})
		g.row(m.AntiIdleWhen(), m.AntiIdleWhenNote(), func() {
			var when int
			linked(&when, func() int {
				when := 0
				if s.AntiIdleAnytime {
					when = 1
				}
				return when
			})
			formSegmented(&when, false, m.AntiIdlePromptOnly(), m.AntiIdleAnytime()).Label(m.AntiIdleWhen()).OnChange(func() {
				s.AntiIdleAnytime, *changed = when == 1, true
			})
		})
	})
}

// loadAntiIdle fills the editor's anti-idle fields from h.
func (f *hostForm) loadAntiIdle(h assets.Host) {
	f.antiIdleIdx = max(slices.Index(hostAntiIdleModes, h.AntiIdle), 0)
	f.antiIdleSecs, f.antiIdleSend = "", h.AntiIdleSend
	if h.AntiIdleSeconds > 0 {
		f.antiIdleSecs = strconv.Itoa(h.AntiIdleSeconds)
	}
}

// applyAntiIdle puts the editor's anti-idle fields into h, or says what
// is wrong with them; a host whose terminals take none keeps none.
func (f *hostForm) applyAntiIdle(m locales.Messages, h *assets.Host) string {
	h.AntiIdle, h.AntiIdleSeconds, h.AntiIdleSend = assets.AntiIdleFollow, 0, ""
	if !hasAntiIdle(h.Protocol) {
		return ""
	}
	h.AntiIdle = hostAntiIdleModes[min(max(f.antiIdleIdx, 0), len(hostAntiIdleModes)-1)]
	if t := strings.TrimSpace(f.antiIdleSecs); t != "" {
		n, err := strconv.Atoi(t)
		if err != nil || !settings.IdleSecondsOK(n) {
			return m.AntiIdleSecondsInvalid(strconv.Itoa(settings.AntiIdleMin), strconv.Itoa(settings.AntiIdleMax))
		}
		h.AntiIdleSeconds = n
	}
	if f.antiIdleSend != "" {
		if _, err := settings.ParseIdleSend(f.antiIdleSend); err != nil {
			return m.AntiIdleSendInvalid()
		}
		h.AntiIdleSend = f.antiIdleSend
	}
	return ""
}

// antiIdleField is the host editor's anti-idle choice, with the interval
// and input that override the setting's while it is not off.
func (a *App) antiIdleField(m locales.Messages, tok theme.Tokens, f *hostForm) {
	sideField(m.AntiIdle(), func() {
		ui.Column().Style(style.Gap(6), style.Width(style.Fill)).Children(func() {
			formSegmented(&f.antiIdleIdx, false, m.AntiIdleFollow(), m.AntiIdleHostOn(), m.AntiIdleHostOff()).Label(m.AntiIdle())
			show(func() bool {
				return !(hostAntiIdleModes[min(max(f.antiIdleIdx, 0), len(hostAntiIdleModes)-1)] == assets.AntiIdleOff)
			}, func() {
				ui.Row().Style(style.Gap(8), style.Width(style.Fill)).Children(func() {
					ui.Column().Style(style.Gap(4), style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
						ui.Text(m.AntiIdleSeconds()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
						formTextInput(&f.antiIdleSecs).Placeholder(strconv.Itoa(a.settings.AntiIdleSeconds)).Label(m.AntiIdleSeconds()).Style(style.Width(style.Fill))
					})
					ui.Column().Style(style.Gap(4), style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
						ui.Text(m.AntiIdleSend()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
						formTextInput(&f.antiIdleSend).Placeholder(cmp.Or(a.settings.AntiIdleSend, `\r`)).Label(m.AntiIdleSend()).Style(style.Width(style.Fill))
					})
				})
				ui.Text(m.AntiIdleHostHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
				ui.Text(m.AntiIdleSendHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
			})
		})
	})
}

// antiIdleFact is the host details' line on anti-idle input: off, or
// how often, and when the focused terminal of the host last sent it.
func (a *App) antiIdleFact(m locales.Messages, tok theme.Tokens, h assets.Host) {
	if isLocal(h.ID) || !hasAntiIdle(h.Protocol) {
		return
	}
	v := func() string {
		v := m.AntiIdleStateOff()
		if is := idleSendFor(a.settings, h); is.Every > 0 {
			v = m.AntiIdleEvery(strconv.Itoa(int(is.Every / time.Second)))
			if cn := a.focused(); cn != nil && cn.kind == layout.Terminal && cn.s != nil && cn.host.ID == h.ID {
				if at, n := cn.s.IdleSent(); n > 0 {
					v = m.AntiIdleLastSent(v, at.Format("15:04"))
				}
			}
		}
		return v
	}
	ui.Column().Style(style.Gap(2), style.Width(style.Fill)).Children(func() {
		ui.Text(m.AntiIdle()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		ui.Text(val(v)).Style(style.FontSize(theme.Footnote))
	})
}
