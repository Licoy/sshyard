package app

import (
	"errors"
	"github.com/Licoy/sshyard/internal/migration"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A text import reads a host list of key=value lines, typed or pasted
// into the text area or read from a file, into a preview where every
// field of every row is edited, alone or for the selected rows at once,
// and checked as it is; the import saves the rows only once all are
// right, then shows what it did.

// migrationTextExample is the text area's placeholder: the format itself.
const migrationTextExample = "host=192.168.1.10 port=22 user=root password=secret title=web-01\n" +
	"ip=10.0.0.5 username=admin label=\"db 01\""

// migrationBatch edits the selected rows of a text import at once. A
// field left unchanged (group and login not set, user and port blank)
// keeps each row's own, as a blank password or key keeps each row's.
type migrationBatch struct {
	open             bool
	group, newGroup  string
	groupSet, adding bool
	user, port       string
	auth             assets.AuthMethod
	cred             string
	password, pass   string
	keyPath, err     string
}

// migrationCheck is a text import's rows as they stand: those in conflict
// with a saved host, and why any of those to be saved cannot be, with the
// field to correct. blocking counts the rows whose fields are wrong, which
// stop the import; a row's problem from the last save, with its key,
// shows until the row changes.
type migrationCheck struct {
	conflicts map[*migrationRow]bool
	saved     map[string]assets.Host
	problems  map[*migrationRow]string
	fields    map[*migrationRow]string
	blocking  int
}

func (a *App) checkMigration(m locales.Messages, f *migrationForm) migrationCheck {
	conflicts, final := f.choices()
	k := migrationCheck{conflicts: conflicts, saved: f.saved(), problems: map[*migrationRow]string{}, fields: map[*migrationRow]string{}}
	for _, r := range final {
		if field, p := migrationProblem(m, r, f.overwrites(k.saved, r)); p != "" {
			k.problems[r], k.fields[r] = p, field
			k.blocking++
		} else if r.problem != "" {
			k.problems[r], k.fields[r] = r.problem, "secret"
		}
	}
	return k
}

// migrationProblem is why a text import's row cannot be saved, and the
// field to correct (address, port, user, auth, credential or secret), ""
// when it can; old is the saved host it overwrites, whose secret a blank
// password or key of the same login keeps.
func migrationProblem(m locales.Messages, r *migrationRow, old *assets.Host) (field, problem string) {
	address := strings.TrimSpace(r.entry.Address)
	if strings.ContainsAny(address, " \t/@") || strings.Contains(address, ":") && !validAddr(address) {
		return "address", m.MigrationInvalidHost()
	}
	h := assets.Host{Address: address, Port: r.entry.Port, User: r.entry.User, Auth: r.auth, CredentialID: r.cred}
	h.Normalize()
	if err := h.Validate(); err != nil {
		var fe *assets.FieldError
		if errors.As(err, &fe) {
			field = fe.Field
		}
		return field, fieldError(m, err)
	}
	keep := old != nil && old.Auth == r.auth
	switch {
	case r.auth == assets.AuthPassword && r.password == "" && !keep:
		return "secret", m.CredPasswordRequired()
	case r.auth == assets.AuthKey && len(r.entry.PrivateKey) == 0 && r.entry.KeyPath == "" && !keep:
		return "secret", m.MigrationRelocateKey()
	}
	return "", ""
}

func validAddr(s string) bool { _, err := netip.ParseAddr(s); return err == nil }

// migrationPort is the port typed, -1 when it is none.
func migrationPort(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > 65535 {
		return -1
	}
	return n
}

// migrationGroups are the groups to choose for a text import's rows: the
// saved hosts', then those the rows and the batch edit name.
func (a *App) migrationGroups(f *migrationForm) []string {
	groups := a.groups()
	add := func(g string) {
		if g != "" && !slices.Contains(groups, g) {
			groups = append(groups, g)
		}
	}
	for _, r := range f.rows {
		add(r.group)
	}
	if f.batch.groupSet {
		add(f.batch.group)
	}
	return groups
}

// migrationAuthLabel is the login's label among choices, "" when gone.
func migrationAuthLabel(choices []authChoice, method assets.AuthMethod, cred string) string {
	for _, ch := range choices {
		if ch.method == method && ch.cred == cred {
			return ch.label
		}
	}
	return ""
}

// pickMigrationKey asks for a private key file and hands its path to set,
// unless the preview has closed or is saving meanwhile.
func (a *App) pickMigrationKey(m locales.Messages, f *migrationForm, set func(path string)) {
	pick := a.p.PickFile
	go func() {
		path, err := pick(m.MigrationRelocateKey())
		a.post(func() {
			if a.migration != f || f.saving {
				return
			}
			if err != nil {
				f.err = m.MigrationKeyError()
				return
			}
			if path != "" {
				set(path)
			}
		})
	}()
}

// migrationComposer is the text area the host list is typed or pasted in.
func (a *App) migrationComposer(m locales.Messages, tok theme.Tokens, f *migrationForm, height func() float32) {
	ui.Text(m.MigrationTextHelp()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
	in := formTextArea(&f.text).Placeholder(migrationTextExample).Label(m.MigrationTextLabel()).Style(style.Width(style.Fill), style.Height(func() style.Length { return style.Px(min(height(), theme.Space(80))) }), style.Dynamic(val(func() style.Attr { return style.Font(a.termFamily()) }))).AutoFocus()
	a.migrationHold.apply(f, in)
}

// applyMigrationBatch sets the batch edit's fields on the selected rows.
func (a *App) applyMigrationBatch(m locales.Messages, f *migrationForm) {
	b := &f.batch
	b.err = ""
	port := 0
	if strings.TrimSpace(b.port) != "" {
		if port = migrationPort(b.port); port < 0 {
			b.err = m.InvalidPort()
			return
		}
	}
	user := strings.TrimSpace(b.user)
	for _, r := range f.rows {
		if !r.selected {
			continue
		}
		if b.groupSet {
			r.group = b.group
		}
		if user != "" {
			r.entry.User = user
		}
		if port > 0 {
			r.port, r.entry.Port = strconv.Itoa(port), port
		}
		if b.auth == "" {
			continue
		}
		r.auth, r.cred, r.problem = b.auth, b.cred, ""
		switch {
		case b.auth == assets.AuthPassword && b.password != "":
			r.password = b.password
		case b.auth == assets.AuthKey && b.keyPath != "":
			clear(r.entry.PrivateKey)
			r.entry.KeyPath, r.entry.PrivateKey, r.pass = b.keyPath, nil, b.pass
		}
	}
}

// migrationBatchView edits the selected rows of a text import at once:
// a row of fields under their names, wrapping when the sheet is narrow.
func (a *App) migrationBatchView(m locales.Messages, tok theme.Tokens, f *migrationForm, choices []authChoice, groups []string) {
	b := &f.batch
	ui.Collapsible(m.MigrationBatchEdit(), bind(&b.open), func() {
		ui.Column().Style(style.Gap(theme.Space(2)), style.Width(style.Fill), style.Margin(theme.Space(2), 0, 0, 0)).Children(func() {
			ui.Row().Style(style.Wrap(true), style.Gap(theme.Space(3)), style.Align(style.End), style.Width(style.Fill)).Children(func() {
				migrationBatchField(tok, m.FieldGroup(), theme.Space(56), func() {
					a.migrationBatchGroup(m, b, groups)
				})
				migrationBatchField(tok, m.FieldUser(), theme.Space(36), func() {
					formTextInput(&b.user).Placeholder(m.MigrationUnchanged()).Label(m.FieldUser()).Style(style.Width(style.Fill))
				})
				migrationBatchField(tok, m.FieldPort(), theme.Space(24), func() {
					formTextInput(&b.port).Placeholder(m.MigrationUnchanged()).Label(m.FieldPort()).Error(val(func() string { return b.err })).Style(style.Width(style.Fill))
				})
				migrationBatchField(tok, m.FieldAuth(), theme.Space(44), func() {
					labels := []string{m.MigrationUnchanged()}
					for _, ch := range choices {
						labels = append(labels, ch.label)
					}
					var label string
					linked(&label, func() string {
						label := migrationAuthLabel(choices, b.auth, b.cred)
						if b.auth == "" || label == "" {
							label = m.MigrationUnchanged()
						}
						return label
					})
					formSelect(&label, labels).Label(m.FieldAuth()).Style(style.Width(style.Fill)).OnChange(func() {
						b.auth, b.cred = "", ""
						for _, ch := range choices {
							if ch.label == label {
								b.auth, b.cred = ch.method, ch.cred
							}
						}
					})
				})
				anew(func() int {
					switch b.auth {
					case assets.AuthPassword:
						return 1
					case assets.AuthKey:
						return 2
					}
					return 0
				}, func(v int) {
					switch v {
					case 1: // assets.AuthPassword
						migrationBatchField(tok, m.FieldPassword(), theme.Space(44), func() {
							formTextInput(&b.password).Password(true).Placeholder(m.MigrationUnchanged()).Label(m.FieldPassword()).Style(style.Width(style.Fill))
						})
					case 2: // assets.AuthKey
						migrationBatchField(tok, m.FieldPrivateKey(), theme.Space(40), func() {
							anew(func() string { return b.keyPath }, func(v string) {
								a.migrationKeyField(m, tok, f, v, m.MigrationUnchanged(), func(path string) { b.keyPath = path })
							})
						})
						migrationBatchField(tok, m.FieldPassphrase(), theme.Space(40), func() {
							formTextInput(&b.pass).Password(true).Placeholder(m.FieldPassphrase()).Label(m.FieldPassphrase()).Style(style.Width(style.Fill))
						})
					}
				})
				selected := func() bool { return slices.ContainsFunc(f.rows, func(r *migrationRow) bool { return r.selected }) }
				pill(m.MigrationApplyGroup(), false, false, func() bool { return !selected() }, func() {
					a.applyMigrationBatch(m, f)
				})
			})
			show(func() bool { return b.err != "" }, func() {
				ui.Text(val(func() string { return b.err })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
			})
		})
	}).Key("migration:batch")
}

// migrationBatchField is a field of the batch edit, width wide, under its
// name.
func migrationBatchField(tok theme.Tokens, label string, width float32, fn func()) {
	ui.Column().Style(style.Gap(theme.Space(1)), style.Width(width), style.Shrink(1), style.MinWidth(0)).Children(func() {
		ui.Text(label).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true))
		fn()
	})
}

// migrationBatchGroup chooses the batch edit's group, or names a new one.
func (a *App) migrationBatchGroup(m locales.Messages, b *migrationBatch, groups []string) {
	ui.Row().Style(style.Gap(theme.Space(1)), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
		show(func() bool { return b.adding }, func() {
			use := func() {
				name := strings.TrimSpace(b.newGroup)
				if name == "" {
					return
				}
				// A name differing only in case is the group already there.
				for _, g := range groups {
					if strings.EqualFold(g, name) {
						name = g
					}
				}
				b.group, b.groupSet, b.adding, b.newGroup = name, true, false, ""
			}
			formTextInput(&b.newGroup).Placeholder(m.NewGroup()).OnSubmit(use).Label(m.NewGroup()).AutoFocus().Style(style.Grow(1), style.Shrink(1))
			liveIconButton(func() IconButton {
				return IconButton{Icon: icons.Check, Label: m.MigrationUseGroup(), Disabled: strings.TrimSpace(b.newGroup) == ""}
			}, use)
			IconButton{Icon: icons.Close, Label: m.Cancel()}.Show(func() {
				b.adding, b.newGroup = false, ""
			})
		}, func() {
			var label string
			linked(&label, func() string {
				label := m.MigrationUnchanged()
				switch {
				case b.groupSet && b.group == "":
					label = m.NoGroup()
				case b.groupSet:
					label = b.group
				}
				return label
			})
			options := append([]string{m.MigrationUnchanged(), m.NoGroup()}, groups...)
			formCombobox(&label, options, style.Grow(1), style.Shrink(1), style.MinWidth(0)).Label(m.FieldGroup()).OnChange(func() {
				b.groupSet, b.group = label != m.MigrationUnchanged(), label
				if label == m.NoGroup() || !b.groupSet {
					b.group = ""
				}
			})
			IconButton{Icon: icons.NewFolder, Label: m.NewGroup()}.Show(func() {
				b.adding, b.newGroup = true, ""
			})
		})
	})
}

// migrationKeyField shows the key file chosen, or none while path is
// blank, and a button choosing another.
func (a *App) migrationKeyField(m locales.Messages, tok theme.Tokens, f *migrationForm, path, none string, set func(string)) {
	ui.Row().Style(style.Gap(theme.Space(2)), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
		show(func() bool { return a.p.PickFile != nil }, func() {
			IconButton{Icon: icons.OpenFile, Label: m.MigrationRelocateKey()}.Show(func() {
				a.pickMigrationKey(m, f, set)
			})
		})
		name := none
		if path != "" {
			name = filepath.Base(path)
		}
		if name != "" {
			ui.Text(name).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Shrink(1))
		}
	})
}

// migrationTable is a text import's rows in view, a field to a column
// under its name: every field edits, the field a row's problem names is
// marked, and the last column says what the import makes of the row.
func (a *App) migrationTable(m locales.Messages, tok theme.Tokens, f *migrationForm, k func() migrationCheck, choices []authChoice, groups []string) {
	shown := func() []*migrationRow {
		var out []*migrationRow
		for _, r := range f.rows {
			if f.visible(r) {
				out = append(out, r)
			}
		}
		return out
	}
	// At their least the columns fit a sheet in a 1000-wide window; in a
	// narrower one the table scrolls sideways. The status, whose lines
	// wrap, keeps its width as the others share what a wider sheet adds.
	cols := []ui.TableColumn{
		{ID: "pick", Width: theme.Space(8), Fixed: true},
		{Title: m.FieldName(), ID: "name", MinWidth: theme.Space(24)},
		{Title: m.FieldHost(), ID: "address", MinWidth: theme.Space(26)},
		{Title: m.FieldPort(), ID: "port", Width: theme.Space(16)},
		{Title: m.FieldUser(), ID: "user", MinWidth: theme.Space(18)},
		{Title: m.FieldGroup(), ID: "group", MinWidth: theme.Space(24)},
		{Title: m.FieldAuth(), ID: "auth", MinWidth: theme.Space(30)},
		{Title: m.MigrationColSecret(), ID: "secret", MinWidth: theme.Space(32)},
		{Title: m.MigrationColStatus(), ID: "status", Width: theme.Space(48)},
	}
	ui.Table(val(shown), func(r *migrationRow) *migrationRow { return r }, cols, func(r *migrationRow, col int) {
		// wrong is the row's problem when it names field, "" when not.
		wrong := func(fields ...string) func() string {
			return val(func() string {
				if k := k(); slices.Contains(fields, k.fields[r]) {
					return k.problems[r]
				}
				return ""
			})
		}
		switch cols[col].ID {
		case "pick":
			formCheckbox(&r.selected, "").Label(val(func() string { return m.ImportPick(r.name) }))
		case "name":
			formTextInput(&r.name).Placeholder(m.FieldName()).Label(m.FieldName()).Style(style.Grow(1), style.MinWidth(0))
		case "address":
			formTextInput(&r.entry.Address).Placeholder(m.FieldHost()).Label(m.FieldHost()).Error(wrong("address")).Style(style.Grow(1), style.MinWidth(0))
		case "port":
			formTextInput(&r.port).Placeholder(m.FieldPort()).Label(m.FieldPort()).Error(wrong("port")).Style(style.Grow(1), style.MinWidth(0)).OnChange(func() { r.entry.Port = migrationPort(r.port) })
			r.entry.Port = migrationPort(r.port)
		case "user":
			formTextInput(&r.entry.User).Placeholder(m.FieldUser()).Label(m.FieldUser()).Error(wrong("user")).Style(style.Grow(1), style.MinWidth(0))
		case "group":
			var group string
			linked(&group, func() string {
				group := r.group
				if group == "" {
					group = m.NoGroup()
				}
				return group
			})
			formSelect(&group, append([]string{m.NoGroup()}, groups...)).Label(m.FieldGroup()).Style(style.Grow(1), style.MinWidth(0)).OnChange(func() {
				r.group = group
				if group == m.NoGroup() {
					r.group = ""
				}
			})
		case "auth":
			var labels []string
			for _, ch := range choices {
				labels = append(labels, ch.label)
			}
			var label string
			linked(&label, func() string {
				label := migrationAuthLabel(choices, r.auth, r.cred)
				if label == "" {
					label = a.askLabel(m)
				}
				return label
			})
			formSelect(&label, labels).Label(m.FieldAuth()).Error(wrong("auth", "credential")).Style(style.Grow(1), style.MinWidth(0)).OnChange(func() {
				for _, ch := range choices {
					if ch.label == label {
						r.auth, r.cred, r.problem = ch.method, ch.cred, ""
					}
				}
			})
		case "secret":
			a.migrationSecretCell(m, tok, f, k, r, wrong("secret"))
		case "status":
			ui.Column().Style(style.Gap(theme.Space(1)), style.Grow(1), style.MinWidth(0)).Children(func() {
				on(func() string { return k().problems[r] }, func(p string) {
					if p != "" {
						migrationNote(icons.Warning, tok.Danger, p)
					}
				})
				show(func() bool { return k().conflicts[r] }, func() { migrationConflictView(m, tok, r) })
				rows(func() []migration.Issue { return r.entry.Issues }, func(_ int, issue migration.Issue) {
					migrationNote(icons.Warning, tok.Warning, migrationIssue(m, issue))
				})
				show(func() bool {
					return r.selected && k().problems[r] == "" && !k().conflicts[r] && len(r.entry.Issues) == 0
				}, func() {
					migrationNote(icons.Check, tok.Success, m.MigrationRowReady())
				})
			})
		}
	}).Style(style.Grow(1), style.Shrink(1), style.MinHeight(theme.Space(40)), style.Width(style.Fill))
}

// migrationSecretCell edits the secret of a row's login: its password, or
// its key file and the key's passphrase. A blank secret of the saved
// host's own login keeps its secret.
func (a *App) migrationSecretCell(m locales.Messages, tok theme.Tokens, f *migrationForm, k func() migrationCheck, r *migrationRow, wrong func() string) {
	on(func() bool {
		old := f.overwrites(k().saved, r)
		return old != nil && old.Auth == r.auth
	}, func(keeps bool) {
		password, none := m.FieldPassword(), ""
		if keeps {
			password, none = m.MigrationUnchanged(), m.MigrationUnchanged()
		}
		anew(func() int {
			switch r.auth {
			case assets.AuthPassword:
				return 1
			case assets.AuthKey:
				return 2
			}
			return 0
		}, func(v int) {
			switch v {
			case 1: // assets.AuthPassword
				// In the clear, as the list it came from has it, to check it.
				formTextInput(&r.password).Placeholder(password).Label(m.FieldPassword()).Error(wrong).Style(style.Grow(1), style.MinWidth(0))
			case 2: // assets.AuthKey
				ui.Column().Style(style.Gap(theme.Space(1)), style.Grow(1), style.MinWidth(0)).Children(func() {
					anew(func() string { return r.entry.KeyPath }, func(v string) {
						a.migrationKeyField(m, tok, f, v, none, func(path string) {
							clear(r.entry.PrivateKey)
							r.entry.KeyPath, r.entry.PrivateKey, r.problem = path, nil, ""
						})
					})
					formTextInput(&r.pass).Password(true).Placeholder(m.FieldPassphrase()).Label(m.FieldPassphrase()).Style(style.Width(style.Fill)).OnChange(func() {
						r.problem = ""
					})
				})
			}
		})
	})
}

// migrationNote is a line of what the import makes of a row.
func migrationNote(ic *icons.Icon, col style.Color, s string) {
	ui.Row().Style(style.Gap(theme.Space(1.5)), style.Align(style.Start), style.Width(style.Fill)).Children(func() {
		ui.Icon(ic.SVG).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.Margin(2, 0, 0, 0), style.TextColor(col))
		ui.Text(s).Style(style.FontSize(theme.Footnote), style.TextColor(col), style.Grow(1), style.Shrink(1), style.MinWidth(0))
	})
}

// migrationOutcomeView reports what a text import saved.
func migrationOutcomeView(m locales.Messages, tok theme.Tokens, o migrationOutcome) {
	col := tok.Success
	ui.Row().Key("migration:done").Style(style.Width(style.Fill), style.Padding(theme.Space(3)), style.Gap(theme.Space(2)), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Background(col.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(col.Alpha(0.22))).Children(func() {
		ui.Icon(icons.Check.SVG).Style(style.Width(16), style.Height(16), style.NoShrink(true), style.TextColor(col))
		ui.Text(m.MigrationResult(strconv.Itoa(o.added), strconv.Itoa(o.updated), strconv.Itoa(o.skipped))).Style(style.FontSize(theme.Body), style.Grow(1), style.Shrink(1))
	})
}
