package app

import (
	"runtime"
	"slices"

	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
)

func (a *App) trayPreferences(m locales.Messages, g *settingsGroup, s *settings.Settings, changed *bool) {
	g.row(m.TrayClick(), m.TrayClickNote(), func() {
		var cur string
		linked(&cur, func() string {
			cur := m.TrayClickPanel()
			if s.TrayClick == settings.TrayClickWindow {
				cur = m.TrayClickWindow()
			}
			return cur
		})
		formSelect(&cur, []string{m.TrayClickPanel(), m.TrayClickWindow()}).Label(m.TrayClick()).Style(style.Width(180)).OnChange(func() {
			s.TrayClick = settings.TrayClickPanel
			if cur == m.TrayClickWindow() {
				s.TrayClick = settings.TrayClickWindow
			}
			*changed = true
		})
	})
	// The tray's native material support does not depend on main-window vibrancy.
	off := runtime.GOOS != "darwin"
	note := m.TrayMaterialNote()
	if off {
		note = m.MaterialUnsupported()
	}
	g.row(m.TrayMaterial(), note, func() {
		var idx int
		linked(&idx, func() int {
			idx := max(slices.Index(materials, s.TrayMaterial), 0)
			return idx
		})
		formSegmented(&idx, off, m.MaterialTranslucent(), m.MaterialOpaque()).Label(m.TrayMaterial()).OnChange(func() {
			if !off {
				s.TrayMaterial, *changed = materials[idx], true
			}
		})
	})
}
