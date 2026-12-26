package app

import (
	"slices"
	"strings"

	"github.com/Licoy/sshyard/internal/aibrands"
	"github.com/Licoy/sshyard/internal/live"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func brandImage(icon *aibrands.Icon, size float32) {
	bitmap := icon.Light
	if currentTokens().Dark {
		bitmap = icon.Dark
	}
	ui.Image(bitmap()).Label(val(func() string { return icon.Name })).Style(s.Width(size), s.Height(size), s.NoShrink(true))
}

// providerFormatControl is a select, not a segmented control: the four
// format names overflow the sheet's width side by side.
func providerFormatControl(m locales.Messages, selected *int, changed func()) ui.Element {
	labels := []string{m.AiFormatChat(), m.AiFormatResponses(), m.AiFormatAnthropic(), m.AiFormatTypeSafe()}
	var cur string
	linked(&cur, func() string { return labels[*selected] })
	return brandSelect(&cur, labels, func(label string) *aibrands.Icon {
		for i, l := range labels {
			if l == label {
				return aibrands.Provider(settings.AIProvider{Format: providerFormats[i]})
			}
		}
		return nil
	}).Label(m.AiFormat()).OnChange(func() {
		if i := slices.Index(labels, cur); i >= 0 {
			*selected = i
			changed()
		}
	})
}

// brandSelect keeps the native select's pointer, keyboard and accessibility behavior.
func brandSelect(selected *string, options []string, brand func(string) *aibrands.Icon) ui.Element {
	tok := currentTokens()
	return formSelectContent(selected, func() []string { return options }, func(label string) {
		if icon := brand(label); icon != nil {
			brandImage(icon, 16)
		}
		ui.Text(label).Style(s.FontSize(theme.Body), s.TextColor(tok.Text), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
	})
}

func brandAutocomplete(value *string, models func() []string, provider settings.AIProvider) *ui.TextInputElement {
	tok := currentTokens()
	sig, sync := live.Edit(&changes, value)
	cb := ui.ComboboxBase(sig)
	cb.Input.OnChange(sync)
	cb.Input.Style(s.Padding(theme.Space(1.5), theme.Space(3.5)), s.Radius(theme.RadiusControl), s.Background(tok.Fill), s.BorderWidth(1), s.BorderColor(tok.Line), s.TextColor(tok.Text))
	cb.Popup(func(panel ui.Element) {
		panel.Style(s.Padding(theme.Space(1)), s.Radius(theme.RadiusCard), s.Background(tok.Inset), s.BorderWidth(1), s.BorderColor(tok.Line))
		gutterScroll(ui.ScrollView().Style(s.MaxHeight(240))).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				each(func() []string {
					if !cb.Filtering() {
						return models()
					}
					q := strings.ToLower(strings.TrimSpace(*value))
					return slices.DeleteFunc(slices.Clone(models()), func(m string) bool { return !strings.Contains(strings.ToLower(m), q) })
				}, func(m string) string { return m }, func(model string) {
					formPointer(cb.Item(model)).Style(s.Padding(theme.Space(1.5), theme.Space(2)), s.Gap(theme.Space(1.5)), s.Radius(theme.RadiusSmall), s.Checked(s.Background(tok.Press))).Children(func() {
						brandImage(aibrands.Model(model, provider), 16)
						ui.Text(model).Style(s.FontSize(theme.Body), s.TextColor(tok.Text), s.SingleLine(true))
					})
				})
			})
		})
	})
	return cb.Input
}
