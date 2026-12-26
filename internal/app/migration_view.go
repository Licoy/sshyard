package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/migration"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) migrationSection(m locales.Messages, tok theme.Tokens) {
	ui.Text(m.MigrationReadOnly()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
	a.settingsSection(tok, icons.Import, m.MigrationGeneral(), func(g *settingsGroup) {
		g.row("OpenSSH", m.MigrationFormat("~/.ssh/config"), func() {
			IconButton{Icon: icons.Import, Label: m.ImportSSHConfig()}.Show(func() {
				a.OpenImport(m, "")
			})
			show(func() bool { return a.p.PickFile != nil }, func() {
				IconButton{Icon: icons.OpenFile, Label: m.ImportChooseFile()}.Show(func() {
					a.pickImportFile(m)
				})
			})
		})
		g.row(m.MigrationText(), m.MigrationFormat("host=… port=… user=… password=… title=…"), func() {
			IconButton{Icon: icons.Edit, Label: m.MigrationTextInput()}.Show(func() {
				a.openTextMigration()
			})
			show(func() bool { return a.p.PickFiles != nil }, func() {
				IconButton{Icon: icons.OpenFile, Label: m.MigrationTextChooseFile()}.Show(func() {
					a.readMigration(m, migration.Text, false)
				})
			})
		})
		g.row(m.MigrationCSV(), m.MigrationFormat("host,port,user,password,title"), func() {
			show(func() bool { return a.p.PickFiles != nil }, func() {
				IconButton{Icon: icons.OpenFile, Label: m.MigrationCSVChooseFile()}.Show(func() {
					a.readMigration(m, migration.CSV, false)
				})
			})
		})
	})
	sources := migration.Sources()
	groups := []struct {
		title      string
		start, end int
	}{{m.MigrationCommon(), 0, 4}, {m.MigrationCrossPlatform(), 4, 9}, {m.MigrationOther(), 9, 12}}
	formats := []string{".xts / .xsh", ".ini / VanDyke/Config/Sessions/", ".mxtsessions / .ini", ".reg / ~/.putty/sessions/", "user.sessions / .json", ".json", ".yaml / .yml", ".json / .csv", ".json / .age", ".remmina", ".xml / .csv", ".ini"}
	for _, group := range groups {
		a.settingsSection(tok, icons.Import, group.title, func(g *settingsGroup) {
			for i := group.start; i < group.end; i++ {
				source := sources[i]
				g.row(string(source), m.MigrationFormat(formats[i]), func() {
					if source == migration.ServerBox {
						show(func() bool { return a.p.PickFile != nil }, func() {
							liveIconButton(func() IconButton {
								return IconButton{
									Icon:     icons.OpenFile,
									Label:    m.MigrationChooseServerBoxBackup(),
									Disabled: a.serverBoxReading.Load(),
								}
							}, func() {
								a.readMigration(m, source, false)
							})
						})
						return
					}
					show(func() bool { return a.p.PickFiles != nil }, func() {
						IconButton{Icon: icons.OpenFile, Label: m.MigrationChooseSourceFiles(string(source))}.Show(func() {
							a.readMigration(m, source, false)
						})
					})
					show(func() bool {
						return (source == migration.Xshell || source == migration.SecureCRT || source == migration.PuTTY || source == migration.Remmina) && a.p.PickFolder != nil
					}, func() {
						IconButton{Icon: icons.Folder, Label: m.MigrationChooseSourceFolder(string(source))}.Show(func() {
							a.readMigration(m, source, true)
						})
					})
				})
			}
		})
	}
}
func (a *App) migrationView(m locales.Messages) {
	c := ui.Current()
	anew(func() *migrationForm { return a.migration }, func(f *migrationForm) {
		if f == nil {
			return
		}
		tok := currentTokens()
		width := func() float32 { return c.Size().Get().Width }
		height := func() float32 { return c.Size().Get().Height }
		source := func() string {
			source := string(f.source)
			switch f.source {
			case migration.Text:
				source = m.MigrationText()
			case migration.CSV:
				source = m.MigrationCSV()
			}
			return source
		}
		previewing := func() bool { return !f.reading && !f.saving && !f.composing && !f.needsPassword && f.done == nil }
		readFailed := func() bool {
			return previewing() && !f.editable() && len(f.rows) == 0 && len(f.issues) == 0 && f.err != ""
		}
		k := computed(func() migrationCheck {
			var k migrationCheck
			if f.editable() && previewing() {
				k = a.checkMigration(m, f)
			}
			return k
		})
		stickyModal(&a.migrationOpen, func(panel ui.Element) {
			sheet(panel, tok)
			// The rows scroll between the controls and the buttons when the
			// window is too short for them. A text import's table takes most of
			// the window.
			table := func() bool { return f.editable() && previewing() }
			room := func(most float32) float32 { return min(most, max(float32(220), width()-theme.Space(24))) }
			col := ui.Column().Style(style.Gap(theme.Space(3)), style.Shrink(1), style.MinHeight(0), style.Dynamic(val(func() style.Attr {
				if table() {
					return style.Of(style.Width(room(1320)), style.Height(max(float32(200), height()-theme.Space(24))))
				}
				return style.Width(room(720))
			})))
			col.Children(func() {
				anew(func() int {
					switch {
					case f.composing:
						return 1
					case f.done != nil:
						return 2
					default:
						return 3
					}
				}, func(v int) {
					switch v {
					case 1: // f.composing
						sheetTitle(m.MigrationText())
					case 2: // f.done != nil
						sheetTitle(m.MigrationResultTitle())
					case 3: //
						anew(func() string { return m.MigrationPreview(source()) }, func(v string) {
							sheetTitle(v)
						})
					}
				})
				anew(func() int {
					switch {
					case f.needsPassword:
						return 1
					case f.reading:
						return 2
					case f.saving:
						return 3
					case f.composing:
						return 4
					case f.done != nil:
						return 5
					case readFailed():
						return 6
					default:
						return 7
					}
				}, func(v int) {
					switch v {
					case 1: // f.needsPassword
						a.migrationPasswordPrompt(m, tok, f)
					case 2: // f.reading
						ui.Text(m.MigrationReading()).Style(style.FontSize(theme.Body))
					case 3: // f.saving
						ui.Text(m.MigrationSaving()).Style(style.FontSize(theme.Body))
					case 4: // f.composing
						a.migrationComposer(m, tok, f, func() float32 { return max(float32(100), height()-theme.Space(80)) })
					case 5: // f.done != nil
						anew(func() migrationOutcome { return *f.done }, func(v migrationOutcome) {
							migrationOutcomeView(m, tok, v)
						})
					case 6: // readFailed()
					case 7: //
						a.migrationPreview(m, tok, f, k, func() float32 { return max(float32(100), height()-theme.Space(105)) })
					}
				})
				show(func() bool {
					n := len(k().problems)
					return n > 0
				}, func() {
					n := func() int { return len(k().problems) }
					ui.Text(val(func() string { return m.MigrationFixRows(strconv.Itoa(n())) })).Style(style.TextColor(tok.Danger), style.FontSize(theme.Footnote))
				})
				show(func() bool { return f.err != "" && !f.needsPassword }, func() {
					ui.Text(val(func() string { return f.err })).Style(style.TextColor(tok.Danger), style.FontSize(theme.Footnote))
				})
				ui.Row().Style(style.Gap(theme.Space(2)), style.Width(style.Fill)).Children(func() {
					ui.Spacer()
					anew(func() int {
						switch {
						case f.done != nil:
							return 1
						case f.composing:
							return 2
						case f.needsPassword:
							return 3
						default:
							return 4
						}
					}, func(v int) {
						switch v {
						case 1: // f.done != nil
							pill(m.Close(), true, false, false, func() {
								a.closeMigration()
							})
						case 2: // f.composing
							pill(m.Cancel(), false, false, false, func() {
								a.closeMigration()
							})
							pill(m.MigrationTextPreview(), true, false, func() bool { return strings.TrimSpace(f.text) == "" }, func() {
								a.readTextMigration(m)
							})
						case 3: // f.needsPassword
							pill(m.Cancel(), false, false, false, func() {
								a.closeMigration()
							})
							label := func() string {
								label := m.MigrationUnlock()
								if f.reading {
									label = m.MigrationReading()
								}
								return label
							}
							disabled := func() bool { return f.reading || (f.source == migration.ServerBox && a.serverBoxReading.Load()) }
							pill(label, true, false, disabled, func() {
								a.submitMigrationPassword(m)
							})
						case 4: //
							pill(m.Cancel(), false, false, func() bool { return f.saving }, func() {
								a.closeMigration()
							})
							show(func() bool { return !readFailed() }, func() {
								pill(func() string { return m.ImportButton(strconv.Itoa(f.count())) }, true, false, func() bool { return f.reading || f.saving || f.count() == 0 || k().blocking > 0 }, func() {
									a.startMigrationSave(m)
								})
							})
						}
					})
				})
			})
		})
		when(func() bool { return !a.migrationOpen }, func() {
			if f.saving {
				a.migrationOpen = true
			} else {
				a.closeMigration()
			}
		})
	})
}

type migrationPasswordFocusKey struct {
	form    *migrationForm
	attempt int
}

func (a *App) migrationPasswordPrompt(m locales.Messages, tok theme.Tokens, f *migrationForm) {
	ui.Text(m.MigrationPasswordNote()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
	disabled := func() bool { return f.reading || (f.source == migration.ServerBox && a.serverBoxReading.Load()) }
	in := formTextInput(&f.passwordInput).Password(true).Placeholder(m.BackupPassword()).OnSubmit(func() {
		a.submitMigrationPassword(m)
	}).Label(m.BackupPassword()).AutoFocus().Style(style.Width(style.Fill)).Disabled(val(disabled))
	when(func() bool { return !f.reading }, func() {
		a.migrationHold.apply(migrationPasswordFocusKey{form: f, attempt: f.passwordAttempt}, in)
	})
	show(func() bool { return f.err != "" }, func() {
		errText := ui.Text(val(func() string { return f.err })).Style(style.FontSize(theme.Caption), style.TextColor(tok.Danger))
		in.Invalid(true).ErrorMessage(errText)
	})
}
func (a *App) migrationPreview(m locales.Messages, tok theme.Tokens, f *migrationForm, k func() migrationCheck, height func() float32) {
	show(func() bool { return !f.editable() }, func() {
		ui.Text(m.MigrationReadOnly()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
	})
	show(func() bool { return f.encoding != "" }, func() {
		ui.Row().Style(style.Gap(theme.Space(2)), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
			ui.Text(val(func() string { return m.MigrationEncodingNote(string(f.encoding)) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.Grow(1), style.Shrink(1))
			var choice string
			linked(&choice, func() string {
				choice := string(f.encoding)
				return choice
			})
			var options []string
			for _, e := range migration.Encodings() {
				options = append(options, string(e))
			}
			formSelect(&choice, options).Label(m.MigrationEncoding()).OnChange(func() {
				a.rereadMigration(m, migration.Encoding(choice))
			})
		})
	})
	ui.Row().Style(style.Gap(theme.Space(2)), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
		in := formTextInput(&f.search).Placeholder(m.SearchHosts()).Label(m.SearchHosts()).AutoFocus().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0))
		a.migrationHold.apply(f, in)
		pill(m.MigrationSelectAll(), false, false, false, func() {
			f.selectVisible(true)
		})
		pill(m.MigrationSelectNone(), false, false, false, func() {
			f.selectVisible(false)
		})
	})
	show(func() bool { return f.editable() }, func() {
		choices := func() []authChoice { return a.hostAuthChoices(m) }
		groups := func() []string { return a.migrationGroups(f) }
		{
			type made struct {
				a []authChoice
				b []string
			}
			anewValue(func() made { return made{choices(), groups()} }, func(v made) {
				a.migrationBatchView(m, tok, f, v.a, v.b)
			})
		}
		rows(func() []migration.Issue { return f.issues }, func(_ int, issue migration.Issue) {
			warnLine(tok, migrationIssue(m, issue))
		})
		{
			type made struct {
				a []authChoice
				b []string
			}
			anewValue(func() made { return made{choices(), groups()} }, func(v made) {
				a.migrationTable(m, tok, f, k, v.a, v.b)
			})
		}
	}, func() {
		ui.Row().Style(style.Gap(theme.Space(2)), style.Width(style.Fill)).Children(func() {
			formTextInput(&f.group).Placeholder(m.FieldGroup()).Label(m.FieldGroup()).Style(style.Grow(1), style.Shrink(1))
			pill(m.MigrationApplyGroup(), false, false, false, func() {
				for _, r := range f.rows {
					if r.selected {
						r.group = f.group
					}
				}
			})
		})
		formCheckbox(&f.saveSecrets, m.MigrationSaveSecrets())
		secretsNote := func() string {
			secretsNote := m.MigrationSecretsNote()
			if f.source == migration.ServerBox {
				secretsNote = m.MigrationServerBoxSecretsNote()
			}
			return secretsNote
		}
		ui.Text(val(secretsNote)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		sheetScroll(ui.ScrollView().Key("migration:rows").Style(style.MaxHeight(func() style.Length { return style.Px(height()) }), style.Shrink(1), style.MinHeight(0))).Children(func() {
			ui.Column().Style(style.Gap(theme.Space(2)), style.Width(style.Fill)).Children(func() {
				rows(func() []migration.Issue { return f.issues }, func(_ int, issue migration.Issue) {
					warnLine(tok, migrationIssue(m, issue))
				})
				rows(func() []*migrationRow { return f.rows }, func(i int, r *migrationRow) {
					show(func() bool { return f.visible(r) }, func() {
						a.migrationRowView(m, tok, f, r, i)
					})
				})
			})
		})
	})
}

// migrationConflictView offers the choices for a row whose target a saved
// host (or an earlier row) has.
func migrationConflictView(m locales.Messages, tok theme.Tokens, r *migrationRow) {
	ui.Text(m.MigrationConflict()).Style(style.FontSize(theme.Caption), style.TextColor(tok.Warning))
	labels := importActions(m)
	var action string
	linked(&action, func() string {
		action := labels[int(r.action)]
		return action
	})
	formSelect(&action, labels).Label(m.ImportConflictAction()).Style(style.Width(style.Fill)).OnChange(func() {
		if i := slices.Index(labels, action); i >= 0 {
			r.action = migrationAction(i)
		}
	})
}
func (a *App) migrationRowView(m locales.Messages, tok theme.Tokens, f *migrationForm, r *migrationRow, i int) {
	key := "migration:row:" + strconv.Itoa(i)
	ui.Column().Key(key).Style(style.Padding(theme.Space(2)), style.Gap(theme.Space(2)), style.Width(style.Fill), style.Radius(theme.RadiusControl), style.BorderWidth(1), style.BorderColor(tok.Line)).Children(func() {
		ui.Row().Style(style.Gap(theme.Space(2)), style.Width(style.Fill)).Children(func() {
			formCheckbox(&r.selected, "").Label(val(func() string { return m.ImportPick(r.name) }))
			formTextInput(&r.name).Label(m.FieldName()).Style(style.Grow(1), style.Shrink(1))
		})
		ui.Text(val(func() string { return r.entry.User + "@" + r.entry.Address + ":" + strconv.Itoa(r.entry.Port) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Shrink(1))
		formTextInput(&r.group).Placeholder(m.FieldGroup()).Label(m.FieldGroup()).Style(style.Width(style.Fill))
		conflicts := func() map[*migrationRow]bool { v, _ := f.choices(); return v }
		show(func() bool { return conflicts()[r] }, func() {
			migrationConflictView(m, tok, r)
		})
		rows(func() []migration.Issue { return r.entry.Issues }, func(_ int, issue migration.Issue) {
			anew(func() string { return migrationRowIssue(m, f.source, issue) }, func(v string) {
				warnLine(tok, v)
			})
		})
		show(func() bool { return len(r.entry.Jumps) > 0 }, func() {
			ui.Text(val(func() string { return m.MigrationJumpCount(strconv.Itoa(len(r.entry.Jumps))) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
		})
		hasMissing := func() bool { return r.hasMissingCredential() }
		hasHint := func() bool { return r.entry.KeyPathHint != "" }
		hasKey := func() bool { return len(r.entry.PrivateKey) > 0 || r.entry.KeyPath != "" }
		show(func() bool {
			return f.saveSecrets && (len(r.entry.Password) > 0 || hasKey() || hasHint() || hasMissing())
		}, func() {
			formCheckbox(&r.saveSecret, m.MigrationSaveRowSecrets())
		})
		show(func() bool { return hasHint() || (f.saveSecrets && (hasKey() || hasMissing())) }, func() {
			ui.Row().Style(style.Gap(theme.Space(2)), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
				anew(func() int {
					switch {
					case r.entry.KeyPath != "":
						return 1
					case hasHint():
						return 2
					case r.entry.KeyName != "":
						return 3
					default:
						return 4
					}
				}, func(v int) {
					switch v {
					case 1: // r.entry.KeyPath != ""
						ui.Text(val(func() string { return r.entry.KeyPath })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Grow(1), style.Shrink(1), style.MinWidth(0))
					case 2: // hasHint()
						ui.Text(val(func() string {
							return m.MigrationServerBoxKeyPathHint() + " · " + sanitizeMigrationText(r.entry.KeyPathHint)
						})).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Grow(1), style.Shrink(1), style.MinWidth(0))
					case 3: // r.entry.KeyName != ""
						ui.Text(val(func() string { return sanitizeMigrationText(r.entry.KeyName) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Grow(1), style.Shrink(1), style.MinWidth(0))
					case 4: //
						ui.Spacer()
					}
				})
				show(func() bool { return f.saveSecrets && a.p.PickFile != nil }, func() {
					IconButton{Icon: icons.OpenFile, Label: m.MigrationRelocateKey()}.Show(func() {
						a.pickMigrationKey(m, f, func(path string) {
							if f.err == m.MigrationKeyError() {
								f.err = ""
							}
							f.relocateRowKey(r, path)
						})
					})
				})
			})
		})
		show(func() bool { return f.saveSecrets && hasKey() }, func() {
			formTextInput(&r.pass).Password(true).Placeholder(m.FieldPassphrase()).Label(m.FieldPassphrase()).Style(style.Width(style.Fill))
		})
	})
}

func migrationRowIssue(m locales.Messages, source migration.Source, issue migration.Issue) string {
	if source == migration.ServerBox && issue.Code == "missing-credential" {
		text := m.MigrationKeyError()
		label := issue.Field
		if label == "" {
			label = issue.Name
		}
		label = sanitizeMigrationText(label)
		if len([]rune(label)) > 100 {
			label = string([]rune(label)[:100]) + "…"
		}
		if label != "" {
			text += " · " + label
		}
		return text
	}
	return migrationIssue(m, issue)
}

func sanitizeMigrationText(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' {
			return -1
		}
		return r
	}, s)
}
