package app

import (
	"slices"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// unlistedModel returns the provider whose saved pane override needs a
// decision. Check its current list so edits also reach already open panes.
// The list can be incomplete, and the configured default is always usable.
func (a *App) unlistedModel(c *conn) *settings.AIProvider {
	s := c.ai
	if s.agent != "builtin" || s.model == "" {
		return nil
	}
	p := a.paneProvider(c)
	if p == nil || len(p.Models) == 0 || s.model == p.Model {
		return nil
	}
	if s.customModel && s.provider == p.ID || slices.Contains(p.Models, s.model) {
		return nil
	}
	return p
}

// submittedModel resolves Enter to an actual menu entry. Prefer an exact
// ID, breaking ties in favor of the pane's provider. An unmatched query
// only becomes a custom ID through the explicit "Use" menu entry.
func submittedModel(groups [][]modelChoice, current *settings.AIProvider, query string) modelChoice {
	var first, exact modelChoice
	for _, group := range groups {
		if len(group) == 0 {
			continue
		}
		if first.p == nil || group[0].p == current {
			first = group[0]
		}
		for _, mc := range group {
			if mc.model == query && (exact.p == nil || mc.p == current) {
				exact = mc
			}
		}
	}
	if exact.p != nil {
		return exact
	}
	return first
}

func (a *App) modelBanner(cn *conn, p *settings.AIProvider) {
	c := ui.Current()
	tok, m := currentTokens(), locales.In(c.Locale())
	ui.Column().Key("modelbar").Style(style.Width(style.Fill), style.Padding(theme.Space(2)), style.Gap(theme.Space(2)), style.Radius(theme.RadiusControl), style.Background(tok.Warning.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(tok.Warning.Alpha(0.22))).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(theme.Space(2))).Children(func() {
			ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.Warning))
			ui.Text(val(func() string { return m.AiUnlistedModel(cn.ai.model, p.Model) })).Style(style.FontSize(theme.Footnote), style.Grow(1), style.Shrink(1))
		})
		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(theme.Space(2))).Children(func() {
			pill(m.AiUseDefaultModel(), true, false, false, func() {
				a.chooseModel(cn, p, p.Model)
			})
			pill(m.AiKeepCustomModel(), false, false, false, func() {
				a.chooseModel(cn, p, cn.ai.model)
			})
		})
	})
}
