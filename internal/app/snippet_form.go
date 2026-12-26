package app

import (
	"errors"
	"slices"
	"strings"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type snippetForm struct {
	meta         assets.Snippet
	content, err string
	// adding shows the field naming a new group in place of the choice.
	adding   bool
	newGroup string
}

func (a *App) openSnippet(m locales.Messages, n assets.Snippet, duplicate bool) {
	if n.ID != "" && !a.unlocked() {
		a.withSecrets(func() { a.openSnippet(m, n, duplicate) })
		return
	}

	f := &snippetForm{meta: n}
	if n.ID != "" {
		body, err := a.snippetContent(n.ID)
		if err != nil && !errors.Is(err, keychain.ErrNotFound) {
			a.snippets.err = m.SnippetReadFailed(snippetErrorText(m, err))
			return
		}
		f.content = body
	}
	if duplicate {
		f.meta.ID = ""
		f.meta.SendEnter = false
	}
	a.snippets.form = f
	a.snippets.showing = true
}
func (a *App) saveSnippetForm(m locales.Messages) bool {
	if a.snippets.form != nil && !a.unlocked() {
		draft := a.snippets.form
		a.withSecrets(func() {
			if a.snippets.form == draft {
				a.saveSnippetForm(m)
			}
		})
		return false
	}

	f := a.snippets.form
	if f == nil {
		return false
	}
	n, err := a.saveSnippet(f.meta, f.content)
	if err != nil {
		f.err = m.SnippetSaveFailed(snippetErrorText(m, err))
		return false
	}
	if a.snippets.grouped {
		a.snippets.group = n.Group
	}
	a.snippets.selected = n.ID
	a.snippets.form = nil
	a.snippets.showing = false
	a.snippets.err = ""
	return true
}
func (a *App) confirmSnippetDelete(m locales.Messages) {
	if err := a.deleteSnippet(a.snippets.deleteID); err != nil {
		if errors.Is(err, keychain.ErrLocked) && !a.unlocked() {
			id := a.snippets.deleteID
			a.withSecrets(func() {
				if a.snippets.deleteID == id {
					a.confirmSnippetDelete(m)
				}
			})
			return
		}
		a.snippets.err = m.SnippetDeleteFailed(snippetErrorText(m, err))
		return
	}
	if a.snippets.selected == a.snippets.deleteID {
		a.snippets.selected = ""
	}
	if a.snippets.grouped && a.snippets.group != "" {
		found := false
		for _, g := range a.snippetGroups() {
			if g == a.snippets.group {
				found = true
			}
		}
		if !found {
			a.snippets.grouped, a.snippets.group = false, ""
		}
	}
	a.snippets.err = ""
}

// snippetGroupField chooses the group, the default one for a new entry, or
// names a new group in place.
func (a *App) snippetGroupField(m locales.Messages, f *snippetForm) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space(2)), s.Align(s.Center)).Children(func() {
		show(func() bool { return f.adding }, func() {
			in := formTextInput(&f.newGroup).Placeholder(m.SnippetGroupName()).OnSubmit(func() { a.addSnippetGroup(m, f) }).Label(m.SnippetGroupName()).AutoFocus().Style(s.Grow(1), s.Shrink(1))
			a.snippets.hold.apply(&f.newGroup, in)
			ui.OnCleanup(func() { a.snippets.hold.release(&f.newGroup) })
			IconButton{Icon: icons.Check, Label: m.SnippetAddGroup()}.Show(func() { a.addSnippetGroup(m, f) })
			IconButton{Icon: icons.Close, Label: m.SnippetCancelGroup()}.Show(func() {
				f.adding, f.newGroup, f.err = false, "", ""
			})
		}, func() {
			var g string
			linked(&g, func() string {
				g := snippetGroupTitle(m, f.meta.Group)
				return g
			})
			options := func() []string {
				options := []string{m.SnippetDefaultGroup()}
				for _, name := range append(a.snippetGroups(), f.meta.Group) {
					if name != "" && !slices.Contains(options, name) {
						options = append(options, name)
					}
				}
				return options
			}
			formCombobox(&g, options, s.Grow(1), s.Shrink(1), s.MinWidth(0)).Label(m.FieldGroup()).OnChange(func() {
				f.meta.Group = snippetGroupName(g)
			})
			IconButton{Icon: icons.NewFolder, Label: m.NewGroup()}.Show(func() {
				f.adding, f.newGroup = true, ""
			})
		})
	})
}

// addSnippetGroup chooses the group named in the form, an existing one when
// the name differs only in case. The group exists once an entry is saved in it.
func (a *App) addSnippetGroup(m locales.Messages, f *snippetForm) bool {
	g := snippetGroupName(f.newGroup)
	if strings.TrimSpace(f.newGroup) == "" {
		f.err = m.RequiredField(m.FieldGroup())
		return false
	}
	if err := assets.ValidateSnippetGroup(g); err != nil {
		f.err = snippetErrorText(m, err)
		return false
	}
	for _, name := range a.snippetGroups() {
		if strings.EqualFold(name, g) {
			g = name
		}
	}
	f.meta.Group = g
	f.adding, f.newGroup, f.err = false, "", ""
	return true
}

func (a *App) snippetSheets(m locales.Messages) {
	show(func() bool {
		f := a.snippets.form
		return f != nil
	}, func() {
		anew(func() *snippetForm { return a.snippets.form }, func(f *snippetForm) {
			tok := currentTokens()
			modal(&a.snippets.showing, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(s.Width(440), s.Gap(theme.Space(3))).Children(func() {
					title := func() string {
						title := m.SnippetNew()
						if f.meta.ID != "" {
							title = m.SnippetEdit()
						}
						return title
					}
					anew(title, func(v string) {
						sheetTitle(v)
					})
					ui.Form(func() {
						ui.Field(m.FieldName(), func() {
							in := formTextInput(&f.meta.Name).Label(m.FieldName()).AutoFocus()
							when(func() bool { return !f.adding }, func() {
								a.snippets.hold.apply(f, in)
							})
						})
						ui.Field(m.FieldGroup(), func() {
							a.snippetGroupField(m, f)
						})
						ui.Field(m.SnippetContent(), func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space(1.5))).Children(func() {
								formTextArea(&f.content).Label(m.SnippetContent()).Style(s.Width(s.Fill), s.Height(theme.Space(40)), s.Dynamic(val(func() s.Attr { return s.Font(a.termFamily()) })))
								ui.Text(val(func() string { return snippetVarsNote(m, f.content) })).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted))
							})
						})
						ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space(2)), s.Align(s.Center)).Children(func() {
							formSwitch(&f.meta.SendEnter).Label(m.SnippetImmediate())
							ui.Text(m.SnippetImmediate()).Style(s.FontSize(theme.Body), s.Grow(1), s.Shrink(1))
						})
					})
					show(func() bool { return f.err != "" }, func() {
						ui.Text(val(func() string { return f.err })).Style(s.FontSize(theme.Footnote), s.TextColor(tok.Danger))
					})
					ui.Row().Style(s.Gap(theme.Space(2))).Children(func() {
						ui.Spacer()
						pill(m.Cancel(), false, false, false, func() {
							a.snippets.showing = false
						})
						pill(m.Save(), true, false, false, func() {
							a.saveSnippetForm(m)
						})
					})
				})
			})
			when(func() bool { return !a.snippets.showing }, func() {
				a.snippets.form = nil
			})
		})
	})
	a.snippetVarsSheet(m)
	show(func() bool { return a.snippets.deleting }, func() {
		n := func() assets.Snippet { v, _ := a.store.Snippet(a.snippets.deleteID); return v }
		confirm(&a.snippets.deleting, func() string { return m.SnippetDelete() }, func() string { return m.SnippetDeleteConfirm(n().Name) }, m.Cancel(), m.Delete(), func() {
			a.confirmSnippetDelete(m)
		})
	})
}

// snippetErrorText never exposes backend text, paths, commands or bodies.
func snippetErrorText(m locales.Messages, err error) string {
	var store *snippetStoreError
	if errors.As(err, &store) {
		stage := m.SnippetStageWrite()
		switch store.stage {
		case "read":
			stage = m.SnippetStageRead()
		case "metadata":
			stage = m.SnippetStageMetadata()
		case "rollback":
			stage = m.SnippetStageRollback()
		}
		return m.SnippetFailureDetail(stage, snippetErrorText(m, store.err))
	}
	var v *assets.SnippetVarError
	if errors.As(err, &v) {
		if v.Reason == "required" {
			return m.RequiredField(v.Name)
		}
		return m.SnippetVarInvalid(v.Name)
	}
	var field *assets.FieldError
	if errors.As(err, &field) {
		name := m.SnippetContent()
		if field.Field == "snippetName" {
			name = m.FieldName()
		}
		if field.Field == "snippetGroup" {
			name = m.FieldGroup()
		}
		switch field.Reason {
		case "required":
			return m.RequiredField(name)
		case "tooLong":
			return m.SnippetTooLong(name)
		default:
			return m.SnippetInvalid(name)
		}
	}
	switch {
	case errors.Is(err, keychain.ErrNotFound), errors.Is(err, assets.ErrNotFound):
		return m.SnippetMissing()
	case errors.Is(err, errSnippetNoTerminal):
		return m.SnippetNoTarget()
	case errors.Is(err, errSnippetDisconnected):
		return m.SnippetDisconnected()
	case errors.Is(err, errSnippetUnsafePaste):
		return m.SnippetUnsafe()
	case errors.Is(err, errSnippetSend):
		return m.SnippetSendFailed()
	case errors.Is(err, errSnippetBusy):
		return m.SnippetBusy()
	}
	var op *keychain.OpError
	var system *keychain.SystemError
	var linux *keychain.LinuxServiceError
	if errors.As(err, &op) || errors.As(err, &system) || errors.As(err, &linux) {
		return unlockErrorText(m, err)
	}
	for _, known := range []error{keychain.ErrLocked, keychain.ErrBusy, keychain.ErrMasterMissing, keychain.ErrMasterInvalid, keychain.ErrCorrupt, keychain.ErrVersion, keychain.ErrUnavailable} {
		if errors.Is(err, known) {
			return unlockErrorText(m, err)
		}
	}
	return m.SnippetStorageFailed()
}
