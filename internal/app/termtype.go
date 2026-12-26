package app

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// termPresets are the terminal types the selects offer, the default
// first; Custom takes any other TERM.
var termPresets = []string{session.DefaultTerm, "xterm", "screen-256color", "tmux-256color", "linux", "vt220", "vt100"}

// termTypeRow is the setting's terminal type: a preset, or a custom TERM
// saved once Enter is pressed or the field is left, if TermOK takes it.
func (a *App) termTypeRow(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	cur := func() string { return cmp.Or(s.TerminalType, session.DefaultTerm) }
	when(func() bool { return !a.termCustom && !slices.Contains(termPresets, cur()) }, func() {
		a.termCustom, a.termText = true, cur()
	})
	var label string
	linked(&label, func() string {
		label := cur()
		if a.termCustom {
			label = m.TermTypeCustom()
		}
		return label
	})
	ui.Column().Style(style.Gap(4)).Children(func() {
		formSelect(&label, append(slices.Clone(termPresets), m.TermTypeCustom())).Label(m.TermType()).Style(style.Width(180)).OnChange(func() {
			if a.termCustom = label == m.TermTypeCustom(); a.termCustom {
				a.termText = cur()
			} else if label != cur() {
				s.TerminalType, *changed = label, true
			}
		})
		show(func() bool { return a.termCustom }, func() {
			text := func() string { return strings.TrimSpace(a.termText) }
			in := formTextInput(&a.termText).Placeholder(session.DefaultTerm)
			settled(in, func() {
				if !session.TermOK(text()) {
					return
				}
				a.termText = text()
				if text() != cur() {
					s.TerminalType, *changed = text(), true
				}
			}, func() bool { return false }, nil)
			in.Label(m.TermType()).Style(style.Width(180))
			show(func() bool { return text() != "" && !session.TermOK(text()) }, func() {
				ui.Text(m.TermTypeInvalid()).Style(style.FontSize(theme.Caption), style.TextColor(tok.Danger), style.Width(180))
			})
		})
	})
}

// termTypeField is the TERM the host's new terminals report: the
// setting's, a preset, or custom text the save checks.
func (a *App) termTypeField(m locales.Messages, tok theme.Tokens, f *hostForm) {
	sideField(m.TermType(), func() {
		ui.Column().Style(style.Gap(4), style.Width(style.Fill)).Children(func() {
			global := func() string { return cmp.Or(a.settings.TerminalType, session.DefaultTerm) }
			follow := func() string { return m.TermTypeFollow(global()) }
			var label string
			linked(&label, func() string {
				label := f.term
				switch {
				case f.termCustom:
					label = m.TermTypeCustom()
				case f.term == "":
					label = follow()
				}
				return label
			})
			options := func() []string { return append(append([]string{follow()}, termPresets...), m.TermTypeCustom()) }
			formSelect(&label, options()).Label(m.TermType()).Style(style.Width(style.Fill)).OnChange(func() {
				f.termCustom = label == m.TermTypeCustom()
				switch {
				case label == follow():
					f.term = ""
				case !f.termCustom:
					f.term = label
				}
			})
			show(func() bool { return f.termCustom }, func() {
				formTextInput(&f.term).Placeholder(val(global)).Label(m.TermType()).Style(style.Width(style.Fill))
			})
			ui.Text(m.TermTypeHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	})
}
