package app

import (
	"strconv"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) effectiveBackground() settings.Background {
	if a.background.preview != nil {
		return *a.background.preview
	}
	return a.settings.Background
}

// Preview changes also rebuild idle editor windows; repeated frames do not.
func (a *App) setBackgroundPreview(next *settings.Background) {
	old := a.background.preview
	if old == nil && next == nil || old != nil && next != nil && *old == *next {
		return
	}
	if next == nil {
		a.background.preview = nil
	} else {
		copy := *next
		a.background.preview = &copy
	}
	a.invalidate()
}

func (a *App) backgroundSection(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	a.settingsSection(tok, icons.Image, m.BackgroundSection(), func(g *settingsGroup) {
		label := func() string {
			label := m.BackgroundChoose()
			if s.Background.Image != "" {
				label = m.BackgroundReplace()
			}
			return label
		}
		note := func() string {
			note := m.BackgroundNote()
			if a.background.busy {
				note = m.BackgroundBusy()
			}
			return note
		}
		g.liveRow(m.BackgroundSection(), note, func() {
			liveIconButton(func() IconButton { return IconButton{Icon: icons.Image, Label: label(), Disabled: a.background.busy} }, func() {
				a.pickBackground(m)
			})
			show(func() bool { return s.Background.Image != "" || a.background.err != nil }, func() {
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Delete, Label: m.BackgroundRemove(), Danger: true, Disabled: a.background.busy}
				}, func() {
					a.removeBackground(m)
					// Removal saves immediately; keep this frame's other settings current.
					s.Background = a.settings.Background
				})
			})
		})
		show(func() bool { return a.background.err != nil }, func() {
			ui.Text(val(func() string { return a.background.err.Error() })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger), style.Padding(theme.Space(3)), style.Width(style.Fill))
		})
		show(func() bool { return a.hasBackground() }, func() {
			var bg settings.Background
			linked(&bg, func() settings.Background {
				bg := a.effectiveBackground()
				return bg
			})
			on(func() string { return bg.Fit }, func(how string) {
				fit := ui.Cover
				if how == "contain" {
					fit = ui.Contain
				}
				ui.Image(picture(func() *ui.Bitmap { return a.background.bmp })).Fit(fit).Label(m.BackgroundPreview()).Style(style.Height(theme.Space(24)), style.Width(style.Fill), style.Radius(theme.RadiusControl))
			})
			g.row(m.BackgroundFit(), "", func() {
				var idx int
				linked(&idx, func() int {
					if bg.Fit == "contain" {
						return 1
					}
					return 0
				})
				formSegmented(&idx, val(func() bool { return a.background.busy }), m.BackgroundCover(), m.BackgroundContain()).Label(m.BackgroundFit()).OnChange(func() {
					bg.Fit = []string{"cover", "contain"}[idx]
					s.Background, *changed = bg, true
					a.setBackgroundPreview(nil)
				})
			})
			// What a slider sets shows at once, and is saved as it is let go.
			tried := func() { a.setBackgroundPreview(&bg) }
			chrome := a.backgroundOpacity(m.BackgroundChromeOpacity(), &bg.ChromeOpacity, tok, tried)
			content := a.backgroundOpacity(m.BackgroundContentOpacity(), &bg.ContentOpacity, tok, tried)
			held := func() bool { return chrome() || content() }
			when(func() bool { return a.background.preview != nil && !held() }, func() {
				s.Background, *changed = *a.background.preview, true
				a.setBackgroundPreview(nil)
			})
		})
	})
}

// backgroundOpacity is an opacity's slider, on its own line so that long
// translations fit narrow windows; held tells whether it is dragged.
func (a *App) backgroundOpacity(label string, value *int, tok theme.Tokens, changed func()) (held func() bool) {
	ui.Column().Style(style.Padding(theme.Space(3), theme.Space(3.5)), style.Gap(theme.Space(2)), style.Width(style.Fill)).Children(func() {
		ui.Row().Style(style.Gap(theme.Space(2)), style.Width(style.Fill)).Children(func() {
			ui.Text(label).Style(style.FontSize(theme.Body), style.Grow(1), style.Shrink(1))
			ui.Text(val(func() string { return strconv.Itoa(*value) + "%" })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
		})
		var v float64
		linked(&v, func() float64 { return float64(*value) })
		busy := val(func() bool { return a.background.busy })
		slider := edit(&v, func(sig *ui.Signal[float64]) ui.Element { return ui.Slider(sig, 0, 100) }).Label(label).Style(style.Width(style.Fill), style.Dynamic(func() style.Attr {
			if !busy() {
				return style.Cursor(style.CursorPointer)
			}
			return style.Of()
		})).Disabled(busy)
		held = pressOf(slider)
		slider.OnChange(func() {
			*value = int(v + .5)
			changed()
		})
	})
	return held
}
