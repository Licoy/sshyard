package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/internal/updater"
	"github.com/Licoy/sshyard/locales"
	sysproxy "github.com/egoist/mygo/netproxy"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// proxyForm is the proxy editor's fields. Its password lives here only
// while the sheet is open; saving moves it into the keychain.
type proxyForm struct {
	isNew bool
	orig  assets.Proxy
	name  string
	// kind is the segmented control's index: 0 SOCKS5, 1 HTTP
	kind                int
	address, port, user string
	password, note      string
	err                 string
	// back is the sheet whose proxy select opened this one ("New
	// proxy…"), shown again when it closes; nil from the settings
	back *proxyBack
}

// proxyBack is where a proxy select's "New proxy…" goes back to.
type proxyBack struct {
	// owner is the form of the sheet the select is on, kept while the
	// proxy sheet shows; nil for a select on a page
	owner any
	// done shows that sheet again, with id the proxy saved, "" none
	done func(id string)
}

func (f *proxyForm) proxyKind() assets.ProxyKind {
	if f.kind == 1 {
		return assets.ProxyHTTP
	}
	return assets.ProxySOCKS5
}

func (a *App) openProxyForm(p *assets.Proxy, back *proxyBack) {
	f := &proxyForm{isNew: p == nil, back: back, port: "1080"}
	if p != nil {
		f.orig = *p
		f.name, f.address, f.port, f.user, f.note = p.Name, p.Address, strconv.Itoa(p.Port), p.User, p.Note
		if p.Kind == assets.ProxyHTTP {
			f.kind = 1
		}
	}
	a.proxyForm, a.proxyEditing = f, true
}

// closeProxyForm closes the sheet, back to the sheet that opened it with
// saved, the ID of the proxy saved ("" none), chosen.
func (a *App) closeProxyForm(saved string) {
	f := a.proxyForm
	a.proxyForm, a.proxyEditing = nil, false
	if f != nil && f.back != nil {
		f.back.done(saved)
	}
}

// proxyKeeps reports whether the proxy sheet showing came from the
// proxy select of the sheet editing owner, which stays to go back to.
func (a *App) proxyKeeps(owner any) bool {
	return a.proxyForm != nil && a.proxyForm.back != nil && a.proxyForm.back.owner == owner
}

// SaveProxyForm validates the sheet, saves the proxy and puts its
// password in the keychain.
func (a *App) SaveProxyForm(m locales.Messages) bool {
	f := a.proxyForm
	if f == nil {
		return false
	}
	f.err = ""
	port, err := strconv.Atoi(strings.TrimSpace(f.port))
	if err != nil || port < 1 || port > 65535 {
		f.err = m.InvalidPort()
		return false
	}
	p := f.orig
	p.Name, p.Kind, p.Address, p.Port, p.User, p.Note = f.name, f.proxyKind(), f.address, port, f.user, f.note
	// The password first, then the entry; a failure puts the old
	// password back.
	if f.isNew {
		p.ID = assets.NewID()
	}
	tx := &secretTx{kc: a.kc}
	fail := func(msg string) bool {
		if rerr := tx.rollback(); rerr != nil {
			msg = m.ErrKeychainRestore(msg, secretStoreErrorText(m, rerr))
		}
		f.err = msg
		return false
	}
	if !a.unlocked() && (f.password != "" || (!f.isNew && f.orig.User != "" && strings.TrimSpace(p.User) == "")) {
		draft := a.proxyForm
		a.withSecrets(func() {
			if a.proxyForm == draft {
				a.SaveProxyForm(m)
			}
		})
		return false
	}
	key := keychain.ProxyPassword(p.ID)
	switch {
	case !f.isNew && f.orig.User != "" && strings.TrimSpace(p.User) == "":
		err = tx.delete(key)
	case f.password != "":
		err = tx.set(key, []byte(f.password))
	}
	if err != nil {
		return fail(m.ErrKeychainSave(secretStoreErrorText(m, err)))
	}
	var saved assets.Proxy
	if f.isNew {
		saved, err = a.store.AddProxy(p)
	} else {
		saved, err = a.store.SaveProxy(p)
	}
	if err != nil {
		return fail(fieldError(m, err))
	}
	a.proxiesChanged()
	a.closeProxyForm(saved.ID)
	return true
}

// proxyNew is the proxy select's "New proxy…" choice, never an ID.
const proxyNew = "+new"

// proxyPick is what a proxy select offers and where its "New proxy…"
// goes.
type proxyPick struct {
	// system offers the system's proxy settings as "", none then being
	// settings.ProxyDirect; without it none is ""
	system bool
	// owner is the form of the sheet the select is on, nil on a page.
	// leave hides that sheet for the proxy sheet; back shows it again,
	// with id the proxy saved ("" none)
	owner any
	leave func()
	back  func(id string)
	// changed runs as the user chose another proxy, if any.
	changed func()
}

// proxySelect is the one proxy select of everything that goes out
// through a proxy, bound to its ID: none (or the system's and none),
// every saved proxy by name, one deleted as such, and "New proxy…",
// which swaps the sheet for the proxy sheet and comes back with the new
// proxy chosen.
func (a *App) proxySelect(m locales.Messages, id *string, o proxyPick) ui.Element {
	options := func() []string {
		opts := []string{""}
		if o.system {
			opts = append(opts, settings.ProxyDirect)
		}
		for _, p := range a.store.Proxies() {
			opts = append(opts, p.ID)
		}
		if !slices.Contains(opts, *id) && *id != proxyNew {
			opts = append(opts, *id)
		}
		return append(opts, proxyNew)
	}
	name := func(id string) string {
		switch {
		case id == proxyNew:
			return m.NewProxyChoice()
		case id == "" && o.system:
			return m.ProxySystem()
		case id == "" || id == settings.ProxyDirect && o.system:
			return m.ProxyNone()
		}
		for _, p := range a.store.Proxies() {
			if p.ID == id {
				return p.Name
			}
		}
		return m.ProxyMissing()
	}
	// prev is the choice before "New proxy…", which is none itself.
	var prev string
	linked(&prev, func() string {
		if *id == proxyNew {
			return prev
		}
		return *id
	})
	return formSelectContent(id, options, func(v string) {
		ui.Text(val(func() string { return name(v) })).Style(s.FontSize(theme.Body), s.TextColor(currentTokens().Text), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
	}).Label(m.FieldProxy()).OnChange(func() {
		if *id != proxyNew {
			if o.changed != nil {
				o.changed()
			}
			return
		}
		*id = prev
		if o.leave != nil {
			o.leave()
		}
		a.openProxyForm(nil, &proxyBack{owner: o.owner, done: o.back})
	})
}

// errProxyMissing is the dial of a route whose proxy was deleted: it
// goes nowhere rather than around it.
var errProxyMissing = errors.New("app: the chosen proxy was deleted")

// proxyRoute is how HTTP requests go out for the proxy choice id gives
// at each one (AIProvider.Proxy, Settings.UpdateProxy): "" through the
// system's proxy settings, PAC files included, settings.ProxyDirect
// straight, else through that saved proxy, looked up at each connection
// so that an edit applies to the next.
func (a *App) proxyRoute(id func() string) updater.Route {
	direct := a.p.Dial
	if direct == nil {
		direct = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	return updater.Route{
		Proxy: func(req *http.Request) (*url.URL, error) {
			if id() == "" {
				return sysproxy.Proxy(req)
			}
			return nil, nil
		},
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			switch v := id(); v {
			case "", settings.ProxyDirect:
				return direct(ctx, network, addr)
			default:
				px, ok := a.store.Proxy(v)
				if !ok {
					return nil, errProxyMissing
				}
				return a.proxyDialer(px).DialContext(ctx, network, addr)
			}
		},
	}
}

// routeUpdates sends the update window's requests through the proxy the
// settings choose.
func (a *App) routeUpdates() {
	id := a.settings.UpdateProxy
	a.updProxy = id
	a.upd.SetRoute(a.proxyRoute(func() string { return id }))
}

// proxiesChanged closes the connections kept through a proxy that was
// edited or deleted: the next requests dial it anew.
func (a *App) proxiesChanged() {
	a.mu.Lock()
	for _, hc := range a.proxyClients {
		hc.CloseIdleConnections()
	}
	a.mu.Unlock()
	a.routeUpdates()
}

// proxyClient is the HTTP client of the proxy choice id, one per choice
// so that connections are kept between requests.
func (a *App) proxyClient(id string) *http.Client {
	a.mu.Lock()
	defer a.mu.Unlock()
	if hc, ok := a.proxyClients[id]; ok {
		return hc
	}
	r := a.proxyRoute(func() string { return id })
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy, t.DialContext = r.Proxy, r.Dial
	if a.proxyClients == nil {
		a.proxyClients = map[string]*http.Client{}
	}
	a.proxyClients[id] = &http.Client{Transport: t}
	return a.proxyClients[id]
}

func proxyKindText(p assets.Proxy) string {
	if p.Kind == assets.ProxyHTTP {
		return "HTTP"
	}
	return "SOCKS5"
}

func (a *App) proxyView(m locales.Messages) {
	anew(func() *proxyForm { return a.proxyForm }, func(f *proxyForm) {
		if f == nil {
			return
		}
		tok := currentTokens()
		modal(&a.proxyEditing, func(panel ui.Element) {
			sheet(panel, tok)
			ui.Column().Style(s.Gap(18), s.Width(480)).Children(func() {
				title := func() string {
					title := m.EditProxy()
					if f.isNew {
						title = m.NewProxy()
					}
					return title
				}
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					tint := func() s.Color {
						tint := theme.Brand
						if !f.isNew {
							tint = tok.Tint(f.orig.ID)
						}
						return tint
					}
					anew(tint, func(v s.Color) {
						tile(icons.Proxy, v, 36)
					})
					ui.Column().Style(s.Gap(1), s.Shrink(1)).Children(func() {
						anew(title, func(v string) {
							sheetTitle(v)
						})
						show(func() bool { return f.name != "" }, func() {
							ui.Text(val(func() string { return f.name })).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted), s.SingleLine(true))
						})
					})
				})
				ui.Form(func() {
					ui.Field(m.FieldName(), func() {
						in := formTextInput(&f.name).Placeholder("office").AutoFocus()
						a.proxyHold.apply(f, in)
					})
					ui.Field(m.FieldType(), func() {
						prev := f.kind
						formSegmented(&f.kind, false, "SOCKS5", "HTTP").Label(m.FieldType()).OnChange(func() {
							// The usual port follows the kind, unless one was typed.
							def := map[int]string{0: "1080", 1: "8080"}
							if strings.TrimSpace(f.port) == "" || f.port == def[prev] {
								f.port = def[f.kind]
							}
							prev = f.kind
						})
					})
					ui.Field(m.FieldHost(), func() {
						formTextInput(&f.address).Placeholder("proxy.example.com")
					})
					ui.Field(m.FieldPort(), func() {
						formTextInput(&f.port).Style(s.Width(90))
					})
					ui.Field(m.FieldUser(), func() {
						formTextInput(&f.user).Placeholder(m.ProxyUserPlaceholder())
					})
					show(func() bool { return strings.TrimSpace(f.user) != "" }, func() {
						ui.Field(m.FieldPassword(), func() {
							ph := func() string {
								ph := ""
								if !f.isNew && f.orig.User != "" {
									ph = m.PasswordUnchanged()
								}
								return ph
							}
							formTextInput(&f.password).Password(true).Placeholder(val(ph))
						})
					})
					ui.Field(m.FieldNote(), func() {
						formTextInput(&f.note)
					})
				})
				ui.Text(m.ProxyFirstHop()).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted))
				show(func() bool { return !f.isNew }, func() {
					used := func() string {
						used := m.CredUnused()
						if hs := a.store.ProxyUsers(f.orig.ID); len(hs) > 0 {
							used = m.CredUsedBy(hostNames(hs))
						}
						return used
					}
					ui.Text(val(used)).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted))
				})
				show(func() bool { return f.err != "" }, func() {
					ui.Text(val(func() string { return f.err })).Style(s.FontSize(theme.Footnote), s.TextColor(tok.Danger))
				})
				ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(tok.Line))
				ui.Row().Style(s.Gap(8)).Children(func() {
					show(func() bool { return !f.isNew }, func() {
						pill(m.Delete(), false, true, false, func() {
							a.runSecretAction(func() error {
								if a.proxyForm != f {
									return nil
								}
								if err := a.DeleteProxy(f.orig.ID); err != nil {
									return err
								}
								a.proxyEditing = false
								return nil
							}, func(err error) { f.err = a.inUseText(m, err) })
						})
					})
					ui.Spacer()
					pill(m.Cancel(), false, false, false, func() {
						a.proxyEditing = false
					})
					pill(m.Save(), true, false, false, func() {
						a.SaveProxyForm(m)
					})
				})
			})
		})
		when(func() bool { return !a.proxyEditing && a.proxyForm == f }, func() {
			a.closeProxyForm("")
		})
	})
}

// proxiesSection is the settings' list of proxies.
func (a *App) proxiesSection(m locales.Messages, tok theme.Tokens) {
	a.settingsSection(tok, nil, "", func(g *settingsGroup) {
		ps := func() []assets.Proxy { return a.store.Proxies() }
		show(func() bool { return len(ps()) == 0 }, func() {
			g.row(m.NoProxies(), "", func() {})
		})
		rows(ps, func(_ int, p assets.Proxy) {
			note := func() string {
				note := a.pv(proxyKindText(p) + " · " + p.Addr())
				if p.User != "" {
					note += " · " + p.User
				}
				if hs := a.store.ProxyUsers(p.ID); len(hs) > 0 {
					note += " — " + m.CredUsedBy(hostNames(hs))
				}
				return note
			}
			g.liveRow(p.Name, note, func() {
				iconButton(icons.Edit, m.Edit(), func() {
					a.openProxyForm(&p, nil)
				})
				iconButton(icons.Delete, m.Delete(), func() {
					a.runSecretAction(func() error { return a.DeleteProxy(p.ID) }, func(err error) { a.toastError(a.inUseText(m, err)) })
				})
			})
		})
		g.row("", "", func() {
			pill(m.NewProxy(), false, false, false, func() {
				a.openProxyForm(nil, nil)
			})
		})
	})
}
