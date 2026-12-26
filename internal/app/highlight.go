package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/highlight"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The terminal colors the keywords of its output (internal/highlight) as
// the Terminal settings say: the built-in rules on and the user's own,
// which the rule sheet edits.

// highlighter is the Highlighter of settings.Highlight, nil while it is
// off.
func (a *App) highlighter() *highlight.Highlighter {
	h := a.settings.Highlight
	if !h.On {
		return nil
	}
	if a.hl == nil {
		a.hl = highlight.New(h.Rules, h.PresetsOn())
	}
	return a.hl
}

// presetName names a built-in rule.
func presetName(m locales.Messages, id string) string {
	switch id {
	case "errors":
		return m.HighlightErrors()
	case "warnings":
		return m.HighlightWarnings()
	case "info":
		return m.HighlightInfo()
	case "success":
		return m.HighlightSuccess()
	case "network":
		return m.HighlightNetwork()
	case "urls":
		return m.HighlightURLs()
	case "datetime":
		return m.HighlightDateTime()
	case "http":
		return m.HighlightHTTP()
	case "ids":
		return m.HighlightIDs()
	}
	return id
}

// hlColors are the terminal's colors a rule may show in: those that read
// on its background, as black, white and gray may not.
var hlColors = []uint8{1, 2, 3, 4, 5, 6, 9, 10, 11, 12, 13, 14}

// hlColorName names a color of hlColors.
func hlColorName(m locales.Messages, i uint8) string {
	names := []string{m.ColorRed(), m.ColorGreen(), m.ColorYellow(), m.ColorBlue(), m.ColorMagenta(), m.ColorCyan()}
	n := int(i%8) - 1
	if n < 0 || n >= len(names) {
		return strconv.Itoa(int(i))
	}
	if i >= 8 {
		return m.ColorBright(names[n])
	}
	return names[n]
}

// hlSpans is text as h shows it in the terminal of palette pal.
func hlSpans(h *highlight.Highlighter, text string, pal theme.Terminal) []ui.Span {
	var out []ui.Span
	last := 0
	if !h.Empty() {
		for _, s := range h.Spans(text) {
			if s.From > last {
				out = append(out, ui.Span{Text: text[last:s.From]})
			}
			out = append(out, hlSpan(text[s.From:s.To], s.Style, pal))
			last = s.To
		}
	}
	if last < len(text) {
		out = append(out, ui.Span{Text: text[last:]})
	}
	return out
}

// hlSpan is text in style s, as the terminal draws it: bold brightens the
// first eight colors of the text.
func hlSpan(text string, s highlight.Style, pal theme.Terminal) ui.Span {
	look := []style.Attr{style.Underline(s.Underline)}
	switch i := s.Color % 16; {
	case s.Background:
		look = append(look, style.Background(pal.ANSI[i]))
	case s.Bold && i < 8:
		look = append(look, style.TextColor(pal.ANSI[i+8]))
	default:
		look = append(look, style.TextColor(pal.ANSI[i]))
	}
	if s.Bold {
		look = append(look, style.FontWeight(700))
	}
	return ui.Span{Text: text, Style: style.Of(look...)}
}

// hlSample is the output the settings preview the highlighting on.
var hlSample = []string{
	"2026-11-05 09:30:01 INFO  listening on https://0.0.0.0:8443",
	"2026-11-05 09:30:02 WARN  retrying 10.0.0.12:5432 after timeout",
	"2026-11-05 09:30:03 ERROR connection refused (status=503)",
	`"GET /api/items HTTP/1.1" 200 id=3f2b8c1e-9d4a-4b6f-8e2a-1c5d7f9b0a3e OK`,
}

// hlPreview draws lines in the terminal's font and colors, as h shows
// them.
func (a *App) hlPreview(tok theme.Tokens, key string, h *highlight.Highlighter, lines []string) {
	pal := func() theme.Terminal { return a.termPalette(tok) }
	ui.Column().Key(key).Style(style.Width(style.Fill), style.Padding(12, 14), style.Gap(2), style.Radius(theme.RadiusControl), style.BorderWidth(1), style.BorderColor(tok.Line), style.Dynamic(val(func() style.Attr {
		return style.Of(style.Background(pal().Background), style.TextColor(pal().Foreground))
	}))).Children(func() {
		for _, l := range lines {
			ui.Spans(val(func() []ui.Span { return hlSpans(h, l, pal()) })).Style(style.FontSize(theme.Footnote), style.Dynamic(val(func() style.Attr { return style.Font(a.termFamily()) })))
		}
	})
}

// highlightSection is the Terminal settings' keyword highlighting: on or
// off, how far it goes, the built-in rules and the user's own.
func (a *App) highlightSection(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	h := &s.Highlight
	a.settingsSection(tok, icons.Highlight, m.HighlightSection(), func(g *settingsGroup) {
		toggle := func(key, label, note string, v *bool) {
			g.row(label, note, func() {
				var on bool
				linked(&on, func() bool {
					on := *v
					return on
				})
				formSwitch(&on).Label(label).OnChange(func() {
					*v, *changed = on, true
				})
			})
		}
		toggle("hl:on", m.HighlightOn(), m.HighlightOnNote(), &h.On)
		show(func() bool { return h.On }, func() {
			toggle("hl:override", m.HighlightOverride(), m.HighlightOverrideNote(), &h.Override)
			toggle("hl:full", m.HighlightFullScreen(), m.HighlightFullScreenNote(), &h.FullScreen)
			g.divider()
			ui.Column().Style(style.Width(style.Fill), style.Padding(10, 14, 12, 14), style.Gap(6)).Children(func() {
				ui.Text(m.HighlightPreview()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
				anew(func() *highlight.Highlighter { return a.highlighter() }, func(v *highlight.Highlighter) {
					a.hlPreview(tok, "hl:preview", v, hlSample)
				})
			})
		})
	})
	show(func() bool { return h.On }, func() {
		a.settingsSection(tok, icons.Logs, m.HighlightPresets(), func(g *settingsGroup) {
			for _, p := range highlight.Presets {
				name := presetName(m, p.ID)
				g.row(name, p.Sample, func() {
					var on bool
					linked(&on, func() bool {
						on := !slices.Contains(h.PresetsOff, p.ID)
						return on
					})
					formSwitch(&on).Label(name).OnChange(func() {
						// A new slice: the one held is the settings' in force.
						off := slices.DeleteFunc(slices.Clone(h.PresetsOff), func(id string) bool { return id == p.ID })
						if !on {
							off = append(off, p.ID)
						}
						h.PresetsOff, *changed = off, true
					})
				})
			}
		})
		pal := func() theme.Terminal { return a.termPalette(tok) }
		a.settingsSection(tok, icons.Edit, m.HighlightRules(), func(g *settingsGroup) {
			show(func() bool { return len(h.Rules) == 0 }, func() {
				g.row(m.HighlightNoRules(), "", func() {})
			})
			rows(func() []highlight.Rule { return h.Rules }, func(i int, r highlight.Rule) {
				swatch := func() {
					ui.Box().Style(style.Width(12), style.Height(12), style.NoShrink(true), style.Radius(theme.Capsule), style.Dynamic(val(func() style.Attr { return style.Background(pal().ANSI[r.Color%16]) })))
				}
				g.row(r.Pattern, hlRuleNote(m, r), func() {
					on := !r.Off
					formSwitch(&on).Label(m.HighlightUse()).OnChange(func() {
						rules := slices.Clone(h.Rules)
						rules[i].Off = !on
						h.Rules, *changed = rules, true
					})
					IconButton{Icon: icons.Edit, Label: m.HighlightEdit(), Size: Small}.Show(func() {
						a.openHighlightRule(i)
					})
					IconButton{Icon: icons.Delete, Label: m.HighlightDelete(), Danger: true, Size: Small}.Show(func() {
						h.Rules, *changed = slices.Delete(slices.Clone(h.Rules), i, i+1), true
					})
				}, swatch)
			})
			g.row("", "", func() {
				pill(m.HighlightAdd(), false, false, func() bool { return len(h.Rules) >= highlight.MaxRules }, func() {
					a.openHighlightRule(-1)
				})
			})
		})
	})
}

// hlRuleNote says how a rule matches.
func hlRuleNote(m locales.Messages, r highlight.Rule) string {
	var parts []string
	if r.Regex {
		parts = append(parts, m.HighlightRegex())
	}
	if r.CaseSensitive {
		parts = append(parts, m.HighlightCase())
	}
	if r.WholeWord {
		parts = append(parts, m.HighlightWord())
	}
	return strings.Join(parts, " · ")
}

// hlRuleForm is the rule sheet's draft: of rule index of the settings, or
// a new one for -1.
type hlRuleForm struct {
	index  int
	rule   highlight.Rule
	sample string
	err    string
}

// openHighlightRule opens the rule sheet on rule i, or on a new rule.
func (a *App) openHighlightRule(i int) {
	f := &hlRuleForm{index: -1, rule: highlight.Rule{Style: highlight.Style{Color: hlColors[0]}}}
	if rules := a.settings.Highlight.Rules; i >= 0 && i < len(rules) {
		f.index, f.rule = i, rules[i]
	}
	a.hlForm, a.hlEditing = f, true
}

// saveHighlightRule saves the rule sheet's rule, or says why it cannot.
func (a *App) saveHighlightRule(m locales.Messages) {
	f := a.hlForm
	if f == nil {
		return
	}
	r := f.rule
	if strings.TrimSpace(r.Pattern) == "" {
		f.err = m.HighlightEmpty()
		return
	}
	if _, err := r.Compile(); err != nil {
		f.err = m.HighlightBadRegex(err.Error())
		return
	}
	s := a.Settings()
	rules := slices.Clone(s.Highlight.Rules)
	if f.index >= 0 && f.index < len(rules) {
		rules[f.index] = r
	} else {
		rules = append(rules, r)
	}
	s.Highlight.Rules = rules
	if err := a.ApplySettings(s); err != nil {
		f.err = m.ErrGeneric(err.Error())
		return
	}
	a.hlEditing = false
}

// highlightView is the rule sheet: the pattern and how it matches, the
// style of its matches, and a sample to try it on.
func (a *App) highlightView(m locales.Messages) {
	anew(func() *hlRuleForm { return a.hlForm }, func(f *hlRuleForm) {
		if f == nil {
			return
		}
		tok := currentTokens()
		r := &f.rule
		stickyModal(&a.hlEditing, func(panel ui.Element) {
			sheet(panel, tok)
			ui.Column().Style(style.Gap(16), style.Width(440)).Children(func() {
				title := func() string {
					title := m.HighlightAdd()
					if f.index >= 0 {
						title = m.HighlightEdit()
					}
					return title
				}
				ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
					tile(icons.Highlight, theme.Brand, 36)
					anew(title, func(v string) {
						sheetTitle(v)
					})
				})
				ui.Form(func() {
					ui.Field(m.HighlightPattern(), func() {
						in := formTextInput(&r.Pattern).Placeholder(m.HighlightPatternPlaceholder()).OnSubmit(func() {
							a.saveHighlightRule(m)
						}).AutoFocus()
						a.hlHold.apply(f, in)
						in.OnChange(func() {
							f.err = ""
						})
					})
				})
				flag := func(key, label string, v *bool) {
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
						ui.Text(label).Style(style.FontSize(theme.Body), style.Grow(1))
						formSwitch(v).Label(label).OnChange(func() {
							f.err = ""
						})
					})
				}
				ui.Column().Style(style.Gap(8), style.Width(style.Fill)).Children(func() {
					flag("hl:f:regex", m.HighlightRegex(), &r.Regex)
					flag("hl:f:case", m.HighlightCase(), &r.CaseSensitive)
					flag("hl:f:word", m.HighlightWord(), &r.WholeWord)
				})
				pal := func() theme.Terminal { return a.termPalette(tok) }
				ui.Column().Style(style.Gap(8), style.Width(style.Fill)).Children(func() {
					ui.Text(m.HighlightColor()).Style(style.FontSize(theme.Body))
					ui.Row().Key("hl:f:colors").Style(style.Wrap(true), style.Gap(6), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
						for _, i := range hlColors {
							name := hlColorName(m, i)
							on := func() bool { return r.Color == i }
							sw := ui.ButtonBase().Key("hl:f:color:"+strconv.Itoa(int(i))).Label(name).Tooltip(name).Style(style.Width(22), style.Height(22), style.Radius(theme.Capsule), style.Cursor(style.CursorPointer), style.Dynamic(val(func() style.Attr { return style.Background(pal().ANSI[i]) }))).Checked(val(on))
							swOver := hoverOf(sw)
							sw.Style(style.Dynamic(val(func() style.Attr {
								if on() {
									return style.Of(style.BorderWidth(2), style.BorderColor(tok.Text.Alpha(0.75)))
								} else if swOver() {
									return style.Of(style.BorderWidth(2), style.BorderColor(tok.Text.Alpha(0.25)))
								}
								return style.Of()
							})))
							sw.OnClick(func() {
								r.Color = i
							})
						}
					})
					flag("hl:f:bg", m.HighlightBackground(), &r.Background)
					flag("hl:f:bold", m.HighlightBold(), &r.Bold)
					flag("hl:f:underline", m.HighlightUnderline(), &r.Underline)
				})
				ui.Column().Style(style.Gap(6), style.Width(style.Fill)).Children(func() {
					formTextInput(&f.sample).Placeholder(m.HighlightSample()).Label(m.HighlightSample()).Style(style.Width(style.Fill))
					sample := func() string {
						sample := f.sample
						if sample == "" {
							sample = r.Pattern
						}
						return sample
					}
					try := func() highlight.Rule {
						try := *r
						try.Off = false
						return try
					}
					{
						type made struct {
							a *highlight.Highlighter
							b []string
						}
						anewValue(func() made { return made{highlight.New([]highlight.Rule{try()}, nil), []string{sample()}} }, func(v made) {
							a.hlPreview(tok, "hl:f:preview", v.a, v.b)
						})
					}
				})
				show(func() bool { return f.err != "" }, func() {
					ui.Text(val(func() string { return f.err })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
				})
				ui.Row().Style(style.Gap(8)).Children(func() {
					ui.Spacer()
					pill(m.Cancel(), false, false, false, func() {
						a.hlEditing = false
					})
					pill(m.Save(), true, false, false, func() {
						a.saveHighlightRule(m)
					})
				})
			})
		})
		when(func() bool { return !a.hlEditing }, func() {
			a.hlForm = nil
		})
	})
}
