package app

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// knowsHostKey reports whether known_hosts has a key for h.
func (a *App) knowsHostKey(h assets.Host) bool {
	if h.IsRDP() {
		if a.rdpCerts == nil {
			return false
		}
		_, ok := a.rdpCerts.Known(h.Addr())
		return ok
	}
	return a.known != nil && h.SSH() && len(a.known.For(h.Addr())) > 0
}

// ForgetHostKey removes the keys known_hosts has for host id, so its next
// connection asks to trust its key again.
func (a *App) ForgetHostKey(id string) error {
	h, ok := a.store.Get(id)
	if ok && h.IsRDP() {
		if a.rdpCerts == nil {
			return nil
		}
		return a.rdpCerts.Forget(h.Addr())
	}
	if !ok || a.known == nil {
		return nil
	}
	return a.known.Forget(h.Addr())
}

// forgetHostKey is the host menu's Forget Host Key.
func (a *App) forgetHostKey(h assets.Host) {
	err := a.ForgetHostKey(h.ID)
	a.toast(func(m locales.Messages) ui.Toast {
		if err != nil {
			return ui.Toast{Title: knownHostsErrorText(m, err), Type: "error"}
		}
		return ui.Toast{Title: m.HostKeyForgotten(a.pv(h.Label()))}
	})
}

// knownKeyHosts are the labels of the saved hosts each line of
// known_hosts has a key for, by line: hashed lines name them only so.
func (a *App) knownKeyHosts() map[int][]string {
	out := map[int][]string{}
	for _, h := range a.store.List() {
		if !h.SSH() {
			continue
		}
		for _, k := range a.known.For(h.Addr()) {
			out[k.Line] = append(out[k.Line], h.Label())
		}
	}
	return out
}

// knownHostsPage lists the host keys SSHYard trusts, each of which can be
// removed, so a host whose key changed for good can be trusted again.
func (a *App) knownHostsPage(m locales.Messages, tok theme.Tokens) {
	c := ui.Current()
	show(func() bool { return !(a.known == nil) }, func() {
		path := func() string { return a.known.Path() }
		a.settingsSection(tok, nil, "", func(g *settingsGroup) {
			anew(func() string { return m.KnownHostsFile(a.homePath(path())) }, func(v string) {
				g.row(v, "", func() {
					show(func() bool { return a.p.OpenPath != nil }, func() {
						iconButton(icons.OpenFile, m.OpenDataFolder(), func() {
							if err := a.p.OpenPath(filepath.Dir(path())); err != nil {
								c.AddToast(ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"})
							}
						})
					})
				})
			})
		})
		keys := func() []session.KnownKey { return a.known.List() }
		show(func() bool { return len(keys()) == 0 }, func() {
			ui.Text(m.KnownHostsEmpty()).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted))
		}, func() {
			formTextInput(&a.khQuery).Placeholder(m.SearchHosts()).Label(m.SearchHosts()).Style(s.Width(s.Fill))
			title := func(k session.KnownKey) string {
				if k.Hashed() {
					return m.KnownHostsHashed()
				}
				return strings.Join(k.Hosts, ", ")
			}
			note := func(k session.KnownKey) string {
				note := k.Key.Type() + " · " + k.Fingerprint
				if used := a.knownKeyHosts()[k.Line]; len(used) > 0 {
					note += " · " + m.KnownHostsUsedBy(strings.Join(used, ", "))
				}
				return note
			}
			found := func() []session.KnownKey {
				q := strings.ToLower(strings.TrimSpace(a.khQuery))
				if q == "" {
					return keys()
				}
				return slices.DeleteFunc(slices.Clone(keys()), func(k session.KnownKey) bool {
					return !strings.Contains(strings.ToLower(title(k)+" "+note(k)), q)
				})
			}
			a.settingsSection(tok, nil, "", func(g *settingsGroup) {
				rows(found, func(_ int, k session.KnownKey) {
					anew(func() string { return a.pv(title(k)) }, func(title string) {
						g.liveRow(title, func() string { return a.pv(note(k)) }, func() {
							IconButton{Icon: icons.Delete, Label: m.RemoveHostKey(), Size: Small, Danger: true}.Show(func() {
								a.removeKnownKey(k)
							})
						})
					})
				})
				show(func() bool { return len(found()) == 0 }, func() {
					g.row(m.KnownHostsNoMatch(), "", func() {})
				})
			})
		})
	})
}

// removeKnownKey removes one line of known_hosts, shown on its page.
func (a *App) removeKnownKey(k session.KnownKey) {
	if err := a.known.Remove(k); err != nil {
		a.toast(func(m locales.Messages) ui.Toast {
			return ui.Toast{Title: knownHostsErrorText(m, err), Type: "error"}
		})
	}
}
