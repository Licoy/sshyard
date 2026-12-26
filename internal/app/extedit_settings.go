package app

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The Files page's external editing settings, and the sheet listing the
// editors remote files open in.

// fileEditors are FileEditor's choices, in the order its control shows.
var fileEditors = []string{settings.FileEditorBuiltin, settings.FileEditorSystem, settings.FileEditorExternal}

// prefExternal is the Files page's section on editing files in other
// apps: what a text file opens in, the editors, and what a save does.
func (a *App) prefExternal(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	a.settingsSection(tok, icons.ExternalEdit, m.ExternalEdits(), func(g *settingsGroup) {
		g.row(m.FileEditor(), m.FileEditorNote(), func() {
			var at int
			linked(&at, func() int {
				at := max(slices.Index(fileEditors, s.FileEditor), 0)
				return at
			})
			formSegmented(&at, false, m.FileEditorBuiltin(), m.FileEditorSystem(), m.FileEditorExternal()).Label(m.FileEditor()).OnChange(func() {
				if at >= 0 && at < len(fileEditors) {
					s.FileEditor, *changed = fileEditors[at], true
				}
			})
		})
		g.row(m.ExternalEditors(), m.ExternalEditorsNote(), func() {
			sum := func() string {
				sum := m.ExternalEditorsNone()
				if len(s.ExternalEditors) > 0 {
					names := make([]string, len(s.ExternalEditors))
					for i, ed := range s.ExternalEditors {
						names[i] = editorLabel(ed)
					}
					sum = strings.Join(names, m.ExtNameSeparator())
				}
				return sum
			}
			ui.Text(val(sum)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true), style.MaxWidth(200)).Tooltip(val(sum))
			pill(m.ExternalEditorsManage(), false, false, false, func() {
				a.openEditors()
			})
		})
		g.row(m.ExternalUpload(), m.ExternalUploadNote(), func() {
			var at int
			linked(&at, func() int {
				at := 0
				if s.ExternalUpload == settings.ExternalUploadAsk {
					at = 1
				}
				return at
			})
			formSegmented(&at, false, m.ExternalUploadAuto(), m.ExternalUploadAsk()).Label(m.ExternalUpload()).OnChange(func() {
				s.ExternalUpload, *changed = settings.ExternalUploadAuto, true
				if at == 1 {
					s.ExternalUpload = settings.ExternalUploadAsk
				}
			})
		})
		g.row(m.ExternalNotify(), m.ExternalNotifyNote(), func() {
			var on bool
			linked(&on, func() bool {
				on := s.ExternalNotify
				return on
			})
			formSwitch(&on).Label(m.ExternalNotify()).OnChange(func() {
				s.ExternalNotify, *changed = on, true
			})
		})
	})
	a.editorsSheet(m, tok)
}

// prefFilesMore are the Files page's rows on what the panes list and
// what an upload's files get.
func (a *App) prefFilesMore(g *settingsGroup, m locales.Messages, s *settings.Settings, changed *bool) {
	g.row(m.ShowHiddenLocal(), m.ShowHiddenLocalNote(), func() {
		var on bool
		linked(&on, func() bool {
			on := !s.HideHiddenLocal
			return on
		})
		formSwitch(&on).Label(m.ShowHiddenLocal()).OnChange(func() {
			s.HideHiddenLocal, *changed = !on, true
		})
	})
	g.row(m.ShowHiddenRemote(), m.ShowHiddenRemoteNote(), func() {
		var on bool
		linked(&on, func() bool {
			on := !s.HideHiddenRemote
			return on
		})
		formSwitch(&on).Label(m.ShowHiddenRemote()).OnChange(func() {
			s.HideHiddenRemote, *changed = !on, true
		})
	})
	g.row(m.UploadFileMode(), m.UploadFileModeNote(), func() {
		in := formTextInput(&a.upMode).Placeholder(m.UploadFileModeKeep())
		// Enter, or the caret leaving the field: a half-typed mode is
		// not applied to the uploads queued meanwhile.
		settled(in, func() {
			mode, ok := uploadModeText(a.upMode)
			if !ok {
				a.upMode = s.UploadFileMode
				a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.UploadFileModeInvalid(), Type: "error"} })
				return
			}
			a.upMode = mode
			if mode != s.UploadFileMode {
				s.UploadFileMode, *changed = mode, true
			}
		}, func() bool { return a.upMode != s.UploadFileMode }, func() { a.upMode = s.UploadFileMode })
		in.Label(m.UploadFileMode()).Style(style.Width(96))
	})
	g.row(m.IgnoreSystemFiles(), m.IgnoreSystemFilesNote(), func() {
		var on bool
		linked(&on, func() bool {
			on := !s.UploadSystemFiles
			return on
		})
		formSwitch(&on).Label(m.IgnoreSystemFiles()).OnChange(func() {
			s.UploadSystemFiles, *changed = !on, true
		})
	})
	g.row(m.UploadGitignore(), m.UploadGitignoreNote(), func() {
		var on bool
		linked(&on, func() bool {
			on := s.UseGitignore
			return on
		})
		formSwitch(&on).Label(m.UploadGitignore()).OnChange(func() {
			s.UseGitignore, *changed = on, true
		})
	})
	g.row(m.UnsafeUploadDir(), m.UnsafeUploadDirNote(), func() {
		policies := []string{settings.UnsafeUploadAsk, settings.UnsafeUploadAllow, settings.UnsafeUploadDeny}
		var at int
		linked(&at, func() int {
			at := max(slices.Index(policies, s.EffectiveUnsafeUploadDir()), 0)
			return at
		})
		formSegmented(&at, false, m.UnsafeUploadAsk(), m.UnsafeUploadAllow(), m.UnsafeUploadDeny()).Label(m.UnsafeUploadDir()).OnChange(func() {
			if at >= 0 && at < len(policies) {
				s.UnsafeUploadDir, *changed = policies[at], true
			}
		})
	})
}

// uploadModeText is the mode typed, as UploadFileMode keeps it: "" to
// keep the files' own, else three octal digits. ok is false for what is
// not a mode.
func uploadModeText(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	mode, ok := settings.ParseUploadFileMode(s)
	if !ok {
		return "", false
	}
	return fmt.Sprintf("%03o", mode), true
}

// editorLabel names an editor: its name, else its program's.
func editorLabel(ed settings.ExternalEditor) string {
	if ed.Name != "" {
		return ed.Name
	}
	base := filepath.Base(strings.ReplaceAll(ed.Program, `\`, "/"))
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// editorsForm is the external editors' sheet: the editors as they will
// be saved, those found on this computer, and the one being added or
// changed (at, -1 for a new one; draft nil for none).
type editorsForm struct {
	list     []settings.ExternalEditor
	found    []settings.ExternalEditor
	scanning bool
	draft    *settings.ExternalEditor
	at       int
	err      string
	hold     focusHold
}

// scanEditors finds the editors on this computer; tests replace it.
var scanEditors = func() []settings.ExternalEditor { return detectEditors(runtime.GOOS) }

func (a *App) openEditors() {
	f := &editorsForm{list: slices.Clone(a.settings.ExternalEditors)}
	a.edForm, a.edFormOpen = f, true
	a.scanEditorsFor(f)
}

func (a *App) scanEditorsFor(f *editorsForm) {
	if f.scanning {
		return
	}
	f.scanning = true
	go func() {
		found := scanEditors()
		a.post(func() { f.found, f.scanning = found, false })
	}()
}

// has says an editor with the program p is in the list.
func (f *editorsForm) has(p string) bool {
	return slices.ContainsFunc(f.list, func(ed settings.ExternalEditor) bool { return ed.Program == p })
}

// keepDraft checks the editor being added or changed and puts it in the
// list; false (and err) when it cannot run.
func (f *editorsForm) keepDraft(m locales.Messages) bool {
	ed := *f.draft
	ed.Name, ed.Program = strings.TrimSpace(ed.Name), strings.TrimSpace(ed.Program)
	ed.Args, ed.Patterns = strings.TrimSpace(ed.Args), strings.TrimSpace(ed.Patterns)
	if err := validateEditor(ed, runtime.GOOS); err != nil {
		f.err = editorErrorText(m, err)
		return false
	}
	if ed.Name == "" {
		ed.Name = editorLabel(ed)
	}
	if f.at >= 0 && f.at < len(f.list) {
		f.list[f.at] = ed
	} else {
		f.list = append(f.list, ed)
	}
	f.draft, f.err = nil, ""
	return true
}

func (a *App) saveEditors(m locales.Messages) {
	f := a.edForm
	if f.draft != nil && strings.TrimSpace(f.draft.Program) != "" && !f.keepDraft(m) {
		return
	}
	s := a.settings
	s.ExternalEditors = slices.Clone(f.list)
	s.Normalize()
	if err := a.ApplySettings(s); err != nil {
		f.err = m.ExternalEditorsSaveFailed()
		return
	}
	a.edFormOpen = false
}

func (a *App) chooseEditorProgram(f *editorsForm, m locales.Messages) {
	pick, title := a.p.PickFile, m.ExternalEditorChooseTitle()
	go func() {
		p, err := pick(title)
		if err != nil || p == "" {
			return
		}
		a.post(func() {
			if f.draft != nil {
				f.draft.Program, f.err = p, ""
			}
		})
	}()
}

// editorsSheet lists the external editors in the order they match, with
// those found on this computer to add, and the fields of one to add or
// change.
func (a *App) editorsSheet(m locales.Messages, tok theme.Tokens) {
	anew(func() *editorsForm { return a.edForm }, func(f *editorsForm) {
		if f == nil {
			return
		}
		modal(&a.edFormOpen, func(panel ui.Element) {
			sheet(panel, tok)
			ui.Column().Style(style.Gap(theme.Space(3)), style.Width(520)).Children(func() {
				sheetTitle(m.ExternalEditors())
				ui.Text(m.ExternalEditorsSheetNote()).Style(style.FontSize(theme.Footnote), style.Width(style.Fill), style.TextColor(tok.TextMuted))
				ui.Text(m.ExternalEditorsYours()).Style(style.FontSize(theme.Footnote), style.FontWeight(600), style.TextColor(tok.TextMuted))
				card(tok).Style(style.Width(style.Fill), style.Padding(theme.Space(1)), style.Gap(theme.Space(0.5))).Children(func() {
					show(func() bool { return len(f.list) == 0 }, func() {
						ui.Text(m.ExternalEditorsEmpty()).Style(style.FontSize(theme.Footnote), style.Width(style.Fill), style.TextColor(tok.TextMuted), style.Padding(theme.Space(2)))
					})
					rows(func() []settings.ExternalEditor { return f.list }, func(i int, ed settings.ExternalEditor) {
						a.editorRow(m, tok, f, i, ed)
					})
				})
				show(func() bool { return f.draft != nil }, func() {
					a.editorDraft(m, tok, f)
				}, func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
						ui.Text(m.ExternalEditorsDetected()).Style(style.FontSize(theme.Footnote), style.FontWeight(600), style.TextColor(tok.TextMuted))
						ui.Spacer()
						liveIconButton(func() IconButton {
							return IconButton{Icon: icons.Refresh, Label: m.ExternalEditorsDetectAgain(), Disabled: f.scanning, Size: Small}
						}, func() {
							a.scanEditorsFor(f)
						})
					})
					card(tok).Style(style.Width(style.Fill), style.Padding(theme.Space(1)), style.Gap(theme.Space(0.5))).Children(func() {
						anew(func() int {
							switch {
							case f.scanning && len(f.found) == 0:
								return 1
							case len(f.found) == 0:
								return 2
							}
							return 0
						}, func(v int) {
							switch v {
							case 1: // f.scanning && len(f.found) == 0
								ui.Row().Style(style.Padding(theme.Space(2)), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
									ui.Spinner().Style(style.Width(14), style.Height(14))
									ui.Text(m.ExternalEditorsDetecting()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
								})
							case 2: // len(f.found) == 0
								ui.Text(m.ExternalEditorsNoneFound()).Style(style.FontSize(theme.Footnote), style.Width(style.Fill), style.TextColor(tok.TextMuted), style.Padding(theme.Space(2)))
							}
						})
						rows(func() []settings.ExternalEditor { return f.found }, func(i int, ed settings.ExternalEditor) {
							a.foundEditorRow(m, tok, f, i, ed)
						})
					})
					ui.Row().Style(style.Gap(theme.Space(2))).Children(func() {
						pill(m.ExternalEditorAddCustom(), false, false, false, func() {
							f.draft, f.at, f.err = &settings.ExternalEditor{}, -1, ""
						})
					})
				})
				show(func() bool { return f.err != "" }, func() {
					ui.Text(val(func() string { return f.err })).Style(style.FontSize(theme.Footnote), style.Width(style.Fill), style.TextColor(tok.Danger))
				})
				ui.Row().Style(style.Gap(theme.Space(2))).Children(func() {
					ui.Spacer()
					pill(m.Cancel(), false, false, false, func() {
						a.edFormOpen = false
					})
					pill(m.Save(), true, false, false, func() {
						a.saveEditors(m)
					})
				})
			})
		})
		when(func() bool { return !a.edFormOpen }, func() {
			a.edForm = nil
		})
	})
}

// editorDetail is the line under an editor: its program and the files
// it takes.
func editorDetail(m locales.Messages, ed settings.ExternalEditor) string {
	files := ed.Patterns
	if files == "" {
		files = m.ExternalEditorAllFiles()
	}
	return ed.Program + " · " + files
}

func (a *App) editorRow(m locales.Messages, tok theme.Tokens, f *editorsForm, i int, ed settings.ExternalEditor) {
	name := editorLabel(ed)
	ui.Row().Key("editor:"+strconv.Itoa(i)).Style(style.Width(style.Fill), style.Padding(theme.Space(2)), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
		softTile(icons.ExternalEdit, tok.TextMuted, 20)
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(theme.Space(0.5))).Children(func() {
			ui.Text(name).Style(style.FontSize(theme.Body), style.FontWeight(600), style.SingleLine(true))
			detail := editorDetail(m, ed)
			ui.Text(detail).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true)).Tooltip(detail)
		})
		busy := func() bool { return f.draft != nil }
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.MoveUp, Label: m.ExternalEditorMoveUp(name), Size: Small, Disabled: busy() || i == 0}
		}, func() {
			f.list[i-1], f.list[i] = f.list[i], f.list[i-1]
		})
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.MoveDown, Label: m.ExternalEditorMoveDown(name), Size: Small, Disabled: busy() || i == len(f.list)-1}
		}, func() {
			f.list[i+1], f.list[i] = f.list[i], f.list[i+1]
		})
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.Edit, Label: m.ExternalEditorEdit(name), Size: Small, Disabled: busy()}
		}, func() {
			d := ed
			f.draft, f.at, f.err = &d, i, ""
		})
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.Delete, Label: m.ExternalEditorRemove(name), Size: Small, Danger: true, Disabled: busy()}
		}, func() {
			f.list = slices.Delete(slices.Clone(f.list), i, i+1)
		})
	})
}

func (a *App) foundEditorRow(m locales.Messages, tok theme.Tokens, f *editorsForm, i int, ed settings.ExternalEditor) {
	added := func() bool { return f.has(ed.Program) }
	ui.Row().Key("found:"+strconv.Itoa(i)).Style(style.Width(style.Fill), style.Padding(theme.Space(2)), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
		softTile(icons.ExternalEdit, tok.TextMuted, 20)
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(theme.Space(0.5))).Children(func() {
			ui.Text(ed.Name).Style(style.FontSize(theme.Body), style.FontWeight(600), style.SingleLine(true))
			ui.Text(ed.Program).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true)).Tooltip(ed.Program)
		})
		show(added, func() {
			ui.Icon(icons.Check.SVG).Style(style.Width(16), style.Height(16), style.NoShrink(true), style.TextColor(tok.Accent))
		}, func() {
			IconButton{Icon: icons.Add, Label: m.ExternalEditorAddFound(ed.Name), Size: Small}.Show(func() {
				f.list = append(f.list, ed)
			})
		})
	})
}

// editorDraft are the fields of the editor being added or changed.
func (a *App) editorDraft(m locales.Messages, tok theme.Tokens, f *editorsForm) {
	anew(func() *settings.ExternalEditor { return f.draft }, func(d *settings.ExternalEditor) {
		ui.Field(m.ExternalEditorProgram(), func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(theme.Space(1.5)), style.Align(style.Center)).Children(func() {
				in := formTextInput(&d.Program).Label(m.ExternalEditorProgram()).Style(style.Grow(1)).AutoFocus()
				f.hold.apply(d, in)
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.OpenFile, Label: m.ExternalEditorChoose(), Disabled: a.p.PickFile == nil}
				}, func() {
					a.chooseEditorProgram(f, m)
				})
			})
		})
		ui.Field(m.ExternalEditorName(), func() {
			formTextInput(&d.Name).Placeholder(val(func() string { return editorLabel(*d) })).Label(m.ExternalEditorName()).Style(style.Width(style.Fill))
		})
		ui.Field(m.ExternalEditorArgs(), func() {
			formTextInput(&d.Args).Placeholder("{file}").Label(m.ExternalEditorArgs()).Style(style.Width(style.Fill))
		})
		ui.Text(m.ExternalEditorArgsNote("{file}")).Style(style.FontSize(theme.Caption), style.Width(style.Fill), style.TextColor(tok.TextMuted))
		ui.Field(m.ExternalEditorPatterns(), func() {
			formTextInput(&d.Patterns).Placeholder(m.ExternalEditorPatternsHint()).Label(m.ExternalEditorPatterns()).Style(style.Width(style.Fill))
		})
		ui.Row().Style(style.Gap(theme.Space(2))).Children(func() {
			pill(m.Cancel(), false, false, false, func() {
				f.draft, f.err = nil, ""
			})
			label := func() string {
				label := m.ExternalEditorAddDone()
				if f.at >= 0 {
					label = m.ExternalEditorApply()
				}
				return label
			}
			pill(label, false, false, func() bool { return strings.TrimSpace(d.Program) == "" }, func() {
				f.keepDraft(m)
			})
		})
	})
}
