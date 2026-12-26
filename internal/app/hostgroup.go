package app

import (
	"slices"
	"strings"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// hostGroupField chooses an existing group or names one in the host draft.
func (a *App) hostGroupField(m locales.Messages, f *hostForm) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space(2)), s.Align(s.Center)).Children(func() {
		show(func() bool { return f.addingGroup }, func() {
			in := formTextInput(&f.newGroup).Placeholder(m.GroupPlaceholder()).OnSubmit(func() { a.addHostGroup(m, f) }).Label(m.NewGroup()).AutoFocus().Style(s.Grow(1), s.Shrink(1))
			a.editorHold.apply(&f.newGroup, in)
			ui.OnCleanup(func() { a.editorHold.release(&f.newGroup) })
			IconButton{Icon: icons.Check, Label: m.SnippetAddGroup()}.Show(func() { a.addHostGroup(m, f) })
			IconButton{Icon: icons.Close, Label: m.SnippetCancelGroup()}.Show(func() {
				f.addingGroup, f.newGroup, f.err = false, "", ""
			})
		}, func() {
			var group string
			linked(&group, func() string {
				group := f.group
				if group == "" {
					group = m.NoGroup()
				}
				return group
			})
			options := func() []string {
				options := append([]string{m.NoGroup()}, a.store.Groups()...)
				if f.group != "" && !slices.Contains(options, f.group) {
					options = append(options, f.group)
				}
				return options
			}
			formCombobox(&group, options, s.Grow(1), s.Shrink(1), s.MinWidth(0)).Label(m.FieldGroup()).OnChange(func() {
				f.group = group
				if group == m.NoGroup() {
					f.group = ""
				}
			})
			IconButton{Icon: icons.NewFolder, Label: m.NewGroup()}.Show(func() {
				f.addingGroup, f.newGroup = true, ""
			})
		})
	})
}

// addHostGroup only updates the draft; saving the host creates its group.
func (a *App) addHostGroup(m locales.Messages, f *hostForm) bool {
	group := strings.TrimSpace(f.newGroup)
	if group == "" {
		f.err = m.RequiredField(m.FieldGroup())
		return false
	}
	for _, name := range a.store.Groups() {
		if strings.EqualFold(name, group) {
			group = name
			break
		}
	}
	f.group = group
	f.addingGroup, f.newGroup, f.err = false, "", ""
	return true
}
