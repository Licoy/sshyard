package app

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/localkeys"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

// promptKeyFor is promptKey for the failure err: a key file of this
// computer that needs its passphrase is asked for under its own key, as
// every host offering it shares the answer.
func (a *App) promptKeyFor(h assets.Host, kind session.Kind, err error) (string, bool) {
	var le *session.LocalKeyError
	if errors.As(err, &le) {
		return localKeyPrompt(le.ID), true
	}
	return a.promptKey(h, kind)
}

// rememberAfterLogin notes whether the passphrase typed in p is to be
// remembered; it is, once it logged in (rememberOnLogin), so that a
// wrong one is never kept.
func (a *App) rememberAfterLogin(p *credPrompt) {
	id := p.localKey.ID
	a.mu.Lock()
	defer a.mu.Unlock()
	if p.remember && p.value != "" {
		a.rememberKeys[id] = localkeys.Remembered{ID: id, Path: p.localKey.Path, Fingerprint: ssh.FingerprintSHA256(p.localKey.Public)}
	} else {
		delete(a.rememberKeys, id)
	}
}

// rememberOnLogin keeps the passphrase typed for the key id, which just
// logged in, when the user asked to remember it. It runs off the UI
// thread.
func (a *App) rememberOnLogin(id string) {
	a.mu.Lock()
	r, ok := a.rememberKeys[id]
	pass := a.typed[localKeyPrompt(id)]
	delete(a.rememberKeys, id)
	a.mu.Unlock()
	if !ok || pass == "" {
		return
	}
	key := keychain.LocalKeyPassphrase(id)
	err := a.kc.Set(key, []byte(pass))
	if err == nil {
		if err = a.lk.Remember(r); err != nil {
			a.kc.Delete(key)
		}
	}
	if err != nil {
		a.post(func() {
			a.toast(func(m locales.Messages) ui.Toast {
				return ui.Toast{Title: m.ErrKeychainSave(secretStoreErrorText(m, err)), Type: "error"}
			})
		})
	}
}

// skipLocalKey passes over the key asked about for this run: the panes
// waiting on it connect again with the other keys, else ask for the
// password.
func (a *App) skipLocalKey() {
	p := a.prompt
	if p == nil || p.localKey == nil {
		return
	}
	a.prompt, a.prompting = nil, false
	a.mu.Lock()
	a.skipKeys[p.localKey.ID] = true
	delete(a.rememberKeys, p.localKey.ID)
	a.mu.Unlock()
	if c := a.conns[p.conn]; c != nil {
		a.retryPrompted(c, p.key)
	}
}

// useRememberedPassphrase unlocks the encrypted store, where the
// passphrase asked for is remembered, and connects again with it.
func (a *App) useRememberedPassphrase() {
	p := a.prompt
	if p == nil || p.localKey == nil {
		return
	}
	a.withSecrets(func() {
		if a.prompt != p {
			return
		}
		a.prompt, a.prompting = nil, false
		if c := a.conns[p.conn]; c != nil {
			a.retryPrompted(c, p.key)
		}
	})
}

// forgetLocalKey drops the remembered passphrase of the key id.
func (a *App) forgetLocalKey(id string) error {
	if err := a.kc.Delete(keychain.LocalKeyPassphrase(id)); err != nil {
		return err
	}
	return a.lk.Forget(id)
}

// agentSocketChoice is published as a unit. The pool key carries only a
// revision, so even switching back cannot revive a previous connection.
type agentSocketChoice struct {
	path     string
	local    bool
	revision uint64
}

func usesAgent(h assets.Host) bool {
	return h.SSH() && (h.Auth == assets.AuthAgent || h.Auth == assets.AuthAsk)
}

func (a *App) agentPath(input string) string {
	if strings.HasPrefix(input, "~/") {
		if home := a.homeDir(); filepath.IsAbs(home) {
			return filepath.Join(home, input[2:])
		}
	}
	// Preserve invalid input so it can never silently select the default.
	return input
}

func (a *App) syncAgentSocket() {
	if !session.AgentSocketSupported {
		return
	}
	if e := &a.socketEditor; !e.dirty || e.input == a.settings.AgentSocket {
		e.input, e.dirty = a.settings.AgentSocket, false
	}
	path := a.agentPath(a.settings.AgentSocket)
	a.mu.Lock()
	defer a.mu.Unlock()
	if old := a.agentSocket; old.path != path || old.local != a.settings.LocalKeys {
		a.agentSocket = agentSocketChoice{path: path, local: a.settings.LocalKeys, revision: old.revision + 1}
	}
}

func (a *App) agentConnection(base string) (string, string) {
	a.mu.Lock()
	choice := a.agentSocket
	a.mu.Unlock()
	return base + "|agent:" + strconv.FormatUint(choice.revision, 10), choice.path
}

type agentSocketEditor struct {
	input          string
	dirty, focused bool
}

// Keep invalid drafts visible without changing any live dial settings.
func (a *App) saveAgentSocket(s *settings.Settings) bool {
	e := &a.socketEditor
	if !e.dirty || !session.ValidAgentSocket(a.agentPath(e.input)) {
		return false
	}
	if s.AgentSocket == e.input {
		e.dirty = false
		return false
	}
	s.AgentSocket = e.input
	return true
}

// Leaving the page can remove the input before it receives FocusLeft.
func (a *App) commitAgentSocket() {
	if !a.socketEditor.focused || (a.page == pageSettings && a.prefNow() == prefCredentials && a.prefSearch.query == "") {
		return
	}
	a.socketEditor.focused = false
	s := a.settings
	if a.saveAgentSocket(&s) {
		if err := a.ApplySettings(s); err != nil {
			a.toast(func(m locales.Messages) ui.Toast {
				return ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"}
			})
		}
	}
}

func (a *App) agentSocketField(g *settingsGroup, m locales.Messages, s *settings.Settings) (changed bool) {
	c, e := g.c, &a.socketEditor
	g.row(m.LocalKeysAgentSocket(), m.LocalKeysAgentSocketNote(), func() {
		ui.Column(c).Width(theme.Space(64)).Gap(theme.Space(1)).Children(func() {
			in := formTextInput(c.Key("localkeys:socket"), &e.input).Label(m.LocalKeysAgentSocket()).FillWidth()
			if in.Changed() {
				e.dirty = true
			}
			focused := in.Focused()
			switch {
			case in.Submitted() || in.FocusLeft() || (e.focused && !focused):
				changed = a.saveAgentSocket(s)
			case focused && e.dirty && in.Shortcut(0, ui.KeyEscape):
				e.input, e.dirty = s.AgentSocket, false
			}
			e.focused = focused
			if !session.ValidAgentSocket(a.agentPath(e.input)) {
				ui.Text(c, m.LocalKeysAgentSocketInvalid()).FontSize(theme.Caption).TextColor(g.tok.Danger)
			}
		})
	})
	return changed
}

// localKeysSection: whether hosts asking for their password first try
// the keys of this computer, whether MCP connections may, and the
// passphrases remembered for them.
func (a *App) localKeysSection(c *ui.Context, m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	a.settingsSection(c, tok, icons.Key, m.LocalKeysSection(), func(g *settingsGroup) {
		if session.AgentSocketSupported && a.agentSocketField(g, m, s) {
			*changed = true
		}
		g.row(m.LocalKeysTry(), m.LocalKeysTryNote(), func() {
			a.lkChoice = s.LocalKeys
			if formSwitch(c.Key("localkeys"), &a.lkChoice).Label(m.LocalKeysTry()).Changed() {
				s.LocalKeys, *changed = a.lkChoice, true
			}
		})
		g.row(m.LocalKeysMCP(), m.LocalKeysMCPNote(), func() {
			a.lkMCPChoice = s.LocalKeysMCP && s.LocalKeys
			if formDisabled(formSwitch(c.Key("localkeys:mcp"), &a.lkMCPChoice).Label(m.LocalKeysMCP()), !s.LocalKeys).Changed() {
				s.LocalKeysMCP, *changed = a.lkMCPChoice, true
			}
		})
		for _, r := range a.lk.Remembered() {
			g.row(m.RememberedKeyPassphrase(filepath.Base(r.Path)), a.homePath(r.Path)+" · "+r.Fingerprint, func() {
				if iconButton(c, "localkey:forget:"+r.ID, icons.Delete, m.ForgetKeyPassphrase()) {
					a.withSecrets(func() {
						if err := a.forgetLocalKey(r.ID); err != nil {
							a.toast(func(m locales.Messages) ui.Toast {
								return ui.Toast{Title: m.ErrKeychainDelete(secretStoreErrorText(m, err)), Type: "error"}
							})
						}
					})
				}
			})
		}
	})
}
