package app

import (
	"os"
	"os/user"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/sshconfig"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Quick connect opens a terminal to a host typed on the spot, as
// user@host:port or an ssh command, on a temporary host: kept in memory
// while a pane uses it, never in hosts.json, its password (typed now or
// when asked) only in a.typed, and both gone when its last pane closes.

// tempPrefix starts the ID of a temporary host; saved IDs are hex.
const tempPrefix = "tmp-"

func isTemp(id string) bool { return strings.HasPrefix(id, tempPrefix) }

// host is the saved or temporary host of id.
func (a *App) host(id string) (assets.Host, bool) {
	if isLocal(id) {
		return a.localHost(id), true
	}
	if h, ok := a.store.Get(id); ok {
		return h, true
	}
	h, ok := a.temps[id]
	return h, ok
}

// dropTemp forgets the temporary host id, and what was typed for it,
// once no pane was opened on it.
func (a *App) dropTemp(id string) {
	if id == "" {
		return
	}
	for _, c := range a.conns {
		if c.temp == id {
			return
		}
	}
	delete(a.temps, id)
	a.mu.Lock()
	delete(a.typed, "ask/"+id)
	delete(a.typedGen, "ask/"+id)
	if _, ok := a.quickIdentities[id]; ok {
		delete(a.quickIdentities, id)
		for _, kind := range []keychain.Kind{keychain.Password, keychain.Passphrase} {
			key := keychain.Host(id, kind)
			delete(a.typed, key)
			delete(a.typedGen, key)
		}
	}
	a.mu.Unlock()
}

// localUser is who a host without a user logs in as, as with ssh.
func (a *App) localUser() string {
	if a.p.LocalUser != "" {
		return a.p.LocalUser
	}
	if u, err := user.Current(); err == nil && u.Username != "" {
		name := u.Username
		if i := strings.LastIndexAny(name, `\`); i >= 0 {
			name = name[i+1:] // DOMAIN\user on Windows
		}
		return name
	}
	for _, v := range []string{"USER", "USERNAME", "LOGNAME"} {
		if s := os.Getenv(v); s != "" {
			return s
		}
	}
	return "root"
}

// quickForm is the quick connect sheet's fields.
type quickForm struct {
	target   string
	auth     string // the label chosen, see quickChoices
	password string
	err      string
}

// quickChoices are how a quick connection logs in: a password typed
// now (or when asked), the agent, or a saved credential.
func (a *App) quickChoices(m locales.Messages) []authChoice {
	out := a.authChoices(m)
	out[0].label = m.QuickPassword()
	return out
}

// OpenQuickConnect shows the quick connect sheet.
func (a *App) OpenQuickConnect() {
	a.quick, a.quicking = &quickForm{}, true
}

// QuickConnect connects to what the sheet holds, on a new temporary host.
func (a *App) QuickConnect(m locales.Messages) bool {
	f := a.quick
	if f == nil {
		return false
	}
	f.err = ""
	if sh, ok, err := assets.ParseStreamURL(f.target); ok {
		if err != nil {
			f.err = m.QuickStreamInvalid()
			return false
		}
		return a.quickStream(m, f, sh)
	}
	hop, err := sshconfig.ParseQuick(f.target)
	if err != nil {
		f.err = m.QuickInvalid()
		if oe, ok := err.(*sshconfig.ErrQuickOption); ok {
			f.err = m.QuickOption(oe.Option)
		}
		return false
	}
	choices := a.quickChoices(m)
	ch := choices[0]
	for _, c := range choices {
		if c.label == f.auth {
			ch = c
		}
	}
	if hop.User == "" && ch.method == assets.AuthCredential {
		if cr, ok := a.store.Credential(ch.cred); ok && cr.User != "" {
			hop.User = cr.User
		}
	}
	h := a.quickSSH(hop, ch)
	return a.quickOpen(m, f, h)
}

func (a *App) quickSSH(hop sshconfig.Hop, choice authChoice) assets.Host {
	if hop.User == "" {
		hop.User = a.localUser()
	}
	a.nextTemp++
	return assets.Host{
		ID: tempPrefix + strconv.Itoa(a.nextTemp), Name: hop.Host, Address: hop.Host,
		Port: hop.Port, User: hop.User,
		Auth: choice.method, CredentialID: choice.cred, CwdFollow: true,
	}
}

// connectTemp opens a tab using credentials kept for this temporary host.
func (a *App) connectTemp(h assets.Host, password, identity string) (int, error) {
	a.temps[h.ID] = h
	if password != "" || identity != "" {
		a.mu.Lock()
		key := "ask/" + h.ID
		if identity != "" {
			if a.quickIdentities == nil {
				a.quickIdentities = make(map[string]string)
			}
			a.quickIdentities[h.ID] = identity
			key = keychain.Host(h.ID, keychain.Password)
		}
		if password != "" {
			a.typed[key] = password
			a.typedGen[key]++
		}
		a.mu.Unlock()
	}
	id, err := a.Connect(h.ID, openAt{})
	if err != nil {
		a.dropTemp(h.ID)
	}
	return id, err
}

func (a *App) quickOpen(m locales.Messages, f *quickForm, h assets.Host) bool {
	h.Normalize()
	if err := h.Validate(); err != nil {
		f.err = fieldError(m, err)
		return false
	}
	password := f.password
	f.password = ""
	if h.Auth != assets.AuthAsk {
		password = ""
	}
	if _, err := a.connectTemp(h, password, ""); err != nil {
		f.err = m.ErrGeneric(err.Error())
		return false
	}
	a.quick, a.quicking = nil, false
	return true
}

// quickStream connects to a Telnet or serial destination. It logs in
// with the password typed or the password credential chosen, by hand
// otherwise.
func (a *App) quickStream(m locales.Messages, f *quickForm, h assets.Host) bool {
	choices := a.quickChoices(m)
	ch := choices[0]
	for _, c := range choices {
		if c.label == f.auth {
			ch = c
		}
	}
	switch ch.method {
	case assets.AuthAsk:
		if f.password != "" {
			h.Auth = assets.AuthAsk
		}
	case assets.AuthCredential:
		cr, ok := a.store.Credential(ch.cred)
		if !ok || cr.Kind != assets.CredPassword {
			f.err = m.CredentialPasswordOnly()
			return false
		}
		h.Auth, h.CredentialID = assets.AuthCredential, cr.ID
		if h.User == "" {
			h.User = cr.User
		}
	}
	a.nextTemp++
	h.ID = tempPrefix + strconv.Itoa(a.nextTemp)
	return a.quickOpen(m, f, h)
}

// SaveTempAs opens the host editor on the temporary host of the pane id,
// to keep it; its panes then show the saved host.
func (a *App) SaveTempAs(id int) {
	cn := a.conns[id]
	if cn == nil || !isTemp(cn.host.ID) {
		return
	}
	h := cn.host
	if h.Auth == assets.AuthKey {
		// The CLI identity serves this session only. The save form can
		// choose a credential for future sessions independently.
		h.Auth = assets.AuthAsk
	}
	a.openEditor(&h)
	a.form.isNew, a.form.promote = true, h.ID
}

// promote moves the panes of the temporary host tmp to the saved h, with
// the password typed for it when h asks for one too.
func (a *App) promote(tmp string, h assets.Host) {
	for _, c := range a.conns {
		if c.host.ID == tmp {
			c.host = h
		}
	}
	if h.Auth == assets.AuthAsk {
		a.mu.Lock()
		if pw := a.typed["ask/"+tmp]; pw != "" {
			a.typed["ask/"+h.ID] = pw
			a.typedGen["ask/"+h.ID]++
		}
		a.mu.Unlock()
	}
	delete(a.temps, tmp)
}

func (a *App) quickView(m locales.Messages) {
	anew(func() *quickForm { return a.quick }, func(f *quickForm) {
		if f == nil {
			return
		}
		tok := currentTokens()
		modal(&a.quicking, func(panel ui.Element) {
			sheet(panel, tok)
			ui.Column().Style(style.Gap(18), style.Width(460)).Children(func() {
				ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
					tile(icons.Quick, theme.Brand, 36)
					ui.Column().Style(style.Gap(1), style.Shrink(1)).Children(func() {
						sheetTitle(m.QuickConnect())
						ui.Text(m.QuickConnectHint()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
					})
				})
				choices := func() []authChoice { return a.quickChoices(m) }
				when(func() bool { return f.auth == "" }, func() {
					f.auth = choices()[0].label
				})
				ui.Form(func() {
					ui.Field(m.QuickTarget(), func() {
						ui.Column().Style(style.Gap(4), style.Width(style.Fill)).Children(func() {
							in := formTextInput(&f.target).Placeholder("user@host:22").OnSubmit(func() {
								a.QuickConnect(m)
							}).AutoFocus()
							a.quickHold.apply(f, in)
							ui.Text(m.QuickStreamHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
						})
					})
					ui.Field(m.FieldAuth(), func() {
						labels := func() []string {
							var labels []string
							for _, ch := range choices() {
								labels = append(labels, ch.label)
							}
							return labels
						}
						anewValue(labels, func(v []string) {
							formSelect(&f.auth, v).Label(m.FieldAuth())
						})
					})
					show(func() bool { return f.auth == choices()[0].label }, func() {
						ui.Field(m.FieldPassword(), func() {
							formTextInput(&f.password).Password(true).Placeholder(m.QuickPasswordHint()).OnSubmit(func() {
								a.QuickConnect(m)
							})
						})
					})
				})
				ui.Text(m.QuickTempNote()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
				show(func() bool { return f.err != "" }, func() {
					ui.Text(val(func() string { return f.err })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
				})
				ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(tok.Line))
				ui.Row().Style(style.Gap(8)).Children(func() {
					ui.Spacer()
					pill(m.Cancel(), false, false, false, func() {
						a.quicking = false
					})
					pill(m.Connect(), true, false, func() bool { return strings.TrimSpace(f.target) == "" }, func() {
						a.QuickConnect(m)
					})
				})
			})
		})
		when(func() bool { return !a.quicking }, func() {
			if f.password != "" {
				f.password = ""
			}
			a.quick = nil
		})
	})
}
