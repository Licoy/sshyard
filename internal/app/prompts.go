package app

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/netproxy"
	"github.com/Licoy/sshyard/internal/rdp"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

// statusText says where a session is, for its pane's header and banner.
func (a *App) statusText(m locales.Messages, h assets.Host, st session.Status, now time.Time) string {
	switch st.State {
	case session.Idle, session.Connecting:
		if st.PreConnect {
			return m.StatePreConnect()
		}
		if st.Hop != "" {
			return m.StateConnectingTo(st.Hop)
		}
		return m.StateConnecting()
	case session.Connected:
		return m.StateConnected()
	case session.Reconnecting:
		if st.PreConnect {
			return m.StatePreConnect()
		}
		if st.Attempt == 0 { // hostState summarizes sessions without a retry schedule.
			return m.FwdStateReconnecting()
		}
		secs := int(st.Retry.Sub(now).Round(time.Second) / time.Second)
		if secs < 0 {
			secs = 0
		}
		return m.StateReconnecting(strconv.Itoa(secs), strconv.Itoa(st.Attempt))
	case session.Exited:
		if st.HasExitCode {
			return m.StateExitedCode(strconv.Itoa(st.ExitCode))
		}
		return m.StateExited()
	case session.Failed:
		return a.errText(m, h, st.Err)
	case session.Disconnected:
		if hasSSH(h) && st.LostAfterReconnect() {
			if errors.Is(st.Err, session.ErrKeepAliveTimeout) || session.Classify(st.Err) == session.KindTimeout {
				return m.ErrReconnectTimeout(h.Label())
			}
			return m.ErrReconnectLost(h.Label())
		}
	}
	if st.Err != nil {
		return a.errText(m, h, st.Err)
	}
	return m.StateDisconnected()
}

// failedHost is the host whose hop err failed at: h, or one of its jump
// hosts.
func (a *App) failedHost(h assets.Host, err error) assets.Host {
	var he *session.HopError
	if errors.As(err, &he) && he.Jump {
		if j, ok := a.store.Get(he.ID); ok {
			return j
		}
	}
	return h
}

// proxyOf is the proxy the first hop to h goes through.
func (a *App) proxyOf(h assets.Host) (assets.Proxy, bool) {
	var path []assets.Host
	if h.ProxyID == "" {
		path, _ = a.store.JumpPath(h.ID)
	}
	return a.proxyOn(h, path)
}

// proxyOn is proxyOf for h dialed through path, its JumpPath.
func (a *App) proxyOn(h assets.Host, path []assets.Host) (assets.Proxy, bool) {
	id := h.ProxyID
	if id == "" && len(path) > 0 {
		id = path[0].ProxyID
	}
	return a.store.Proxy(id)
}

// errText explains a connection error to h in the user's language,
// naming the jump host or proxy it failed at.
func (a *App) errText(m locales.Messages, h assets.Host, err error) string {
	var identity *quickIdentityError
	if errors.As(err, &identity) {
		return identity.message(m)
	}
	if errors.Is(err, netproxy.ErrClientLimit) || errors.Is(err, netproxy.ErrHandshakeTooLarge) {
		return errText(m, h, err)
	}
	switch session.Classify(err) {
	case session.KindProxyAuth, session.KindProxy:
		px, _ := a.proxyOf(h)
		name := px.Name
		if name == "" {
			name = px.Addr()
		}
		if session.Classify(err) == session.KindProxyAuth {
			return m.ErrProxyAuth(name)
		}
		return m.ErrProxy(name, rootCause(err))
	}
	if errors.Is(err, assets.ErrJumpLoop) {
		return m.ErrJumpLoop()
	}
	f := a.failedHost(h, err)
	text := errText(m, f, err)
	if via, ok := a.hopBefore(h, err); ok && session.Classify(err) == session.KindNetwork {
		text = m.ErrNetworkVia(f.Label(), via.Label(), netReason(m, err))
	}
	if f.ID != h.ID {
		return m.ErrAtJump(f.Label(), text)
	}
	return text
}

// hopBefore is the hop a failed one was dialled through, for an error on
// a jump chain past its first hop.
func (a *App) hopBefore(h assets.Host, err error) (assets.Host, bool) {
	var he *session.HopError
	if !errors.As(err, &he) || he.Index < 1 {
		return assets.Host{}, false
	}
	path, perr := a.store.JumpPath(h.ID)
	if perr != nil || he.Index-1 >= len(path) {
		return assets.Host{}, false
	}
	return path[he.Index-1], true
}

// netReason says why a network error happened in plain words, falling
// back to the system's text.
func netReason(m locales.Messages, err error) string {
	detail := rootCause(err)
	var oc *ssh.OpenChannelError
	if errors.As(err, &oc) {
		detail = oc.Message
	}
	low := strings.ToLower(detail)
	switch {
	case strings.Contains(low, "connection refused"), strings.Contains(low, "actively refused"):
		return m.NetRefused()
	case strings.Contains(low, "no route to host"), strings.Contains(low, "network is unreachable"), strings.Contains(low, "host is unreachable"):
		return m.NetUnreachable()
	case strings.Contains(low, "no such host"), strings.Contains(low, "server misbehaving"):
		return m.NetNoSuchHost()
	case strings.Contains(low, "i/o timeout"), strings.Contains(low, "timed out"):
		return m.NetTimedOut()
	case strings.Contains(low, "connection reset"), strings.Contains(low, "eof"), strings.Contains(low, "broken pipe"):
		return m.NetReset()
	case oc != nil:
		return m.NetRejected(detail)
	}
	return detail
}

// errText explains a connection error in the user's language.
func errText(m locales.Messages, h assets.Host, err error) string {
	if err == nil {
		return m.StateDisconnected()
	}
	if errors.Is(err, netproxy.ErrClientLimit) || errors.Is(err, netproxy.ErrHandshakeTooLarge) {
		return m.ErrGeneric(securityErrorText(m, err))
	}
	if t := serialErrText(m, h, err); t != "" {
		return t
	}
	if t := adbErrText(m, h, err); t != "" {
		return t
	}
	name := h.Label()
	switch session.Classify(err) {
	case session.KindAuth:
		return m.ErrAuth(h.User, name)
	case session.KindNegotiation:
		var mismatch *ssh.AlgorithmNegotiationError
		errors.As(err, &mismatch)
		return negotiationText(m, name, mismatch.What)
	case session.KindNetwork:
		return m.ErrNetwork(name, netReason(m, err))
	case session.KindTimeout:
		return m.ErrTimeout(name)
	case session.KindNoBanner:
		return m.ErrNoBanner(name)
	case session.KindNoShell:
		return m.ErrNoShell(name)
	case session.KindHostChanged:
		return m.ErrHostKeyChanged(name)
	case session.KindHostUnknown:
		var u *session.UnknownHostError
		if errors.As(err, &u) {
			return m.HostKeyUnknown(name, u.Key.Type(), u.Fingerprint)
		}
	case session.KindPassphrase:
		return m.ErrPassphrase(name)
	case session.KindChallenge:
		if errors.Is(err, session.ErrChallengeUnattended) {
			return m.ErrChallengeUnattended(name)
		}
		return m.ErrChallengeCanceled(name)
	case session.KindCertificate:
		return m.ErrCertificate(name)
	case session.KindPreConnect:
		return preConnectErrText(m, name, err)
	case session.KindNoCredentials:
		if h.Auth == assets.AuthAsk {
			return m.ErrAskPassword(name)
		}
		return m.ErrNoCredentials(name)
	case session.KindAgent:
		switch {
		case errors.Is(err, session.ErrAgentSocketInvalid):
			return m.LocalKeysAgentSocketInvalid()
		case errors.Is(err, session.ErrAgentSocketUnavailable):
			return m.LocalKeysAgentSocketUnavailable()
		case errors.Is(err, session.ErrAgentSocketEmpty):
			return m.LocalKeysAgentEmpty()
		case errors.Is(err, session.ErrAgentEmpty):
			return m.ErrAgentEmpty()
		}
		return m.ErrAgentUnavailable()
	case session.KindLocalKey:
		var le *session.LocalKeyError
		errors.As(err, &le)
		if le.Wrong {
			return m.ErrLocalKeyWrong(filepath.Base(le.Path))
		}
		return m.ErrLocalKeyPassphrase(filepath.Base(le.Path))
	}
	return m.ErrGeneric(rootCause(err))
}

// negotiationText names only categories defined by x/crypto/ssh. Never
// show a peer's algorithm lists or interpolate an unknown category.
func negotiationText(m locales.Messages, host, what string) string {
	switch what {
	case "host key":
		return m.ErrHandshakeHostKey(host)
	case "key exchange":
		return m.ErrHandshakeKeyExchange(host)
	case "client to server cipher", "server to client cipher":
		return m.ErrHandshakeCipher(host)
	case "client to server MAC", "server to client MAC":
		return m.ErrHandshakeMac(host)
	case "client to server compression", "server to client compression":
		return m.ErrHandshakeCompression(host)
	}
	return m.ErrHandshakeAlgorithm(host)
}

func rootCause(err error) string {
	for {
		u := errors.Unwrap(err)
		if u == nil {
			return err.Error()
		}
		err = u
	}
}

// credPrompt asks for a password or a key's passphrase that is missing or
// was refused, for a pane's host or one of its jump hosts (host).
// Typed values serve this run under key; saved hosts can opt into an
// encrypted host-owned password for future connections.
type credPrompt struct {
	conn         int
	host         assets.Host
	key          string
	passphrase   bool
	savePassword bool
	value        string
	err          string
	// localKey is the key file of this computer whose passphrase is
	// asked; remember keeps the answer in the encrypted store.
	localKey *session.LocalKeyError
	remember bool
	// note says what was tried before the password was asked.
	note string
}

// hostKeyAsk asks whether to trust a host's key seen for the first time.
type hostKeyAsk struct {
	conn int
	err  *session.UnknownHostError
	err0 error // the whole failure, which names the hop
}

// hostKeyChange shows a host's key that changed beside the keys saved for
// it, for the user to trust in their place once they compared them.
type hostKeyChange struct {
	conn int
	err  *session.HostKeyChangedError
	err0 error // the whole failure, which names the hop
}

// reviewHostKey opens the review of the changed host key cn failed with.
func (a *App) reviewHostKey(cn *conn) {
	st := cn.s.Status()
	var e *session.HostKeyChangedError
	if errors.As(st.Err, &e) {
		a.keyChange, a.changingKey = &hostKeyChange{conn: cn.id, err: e, err0: st.Err}, true
	}
}

// ReplaceHostKey trusts the key under review in place of the saved ones
// and connects again the panes that failed for it.
func (a *App) ReplaceHostKey() error {
	k := a.keyChange
	a.keyChange, a.changingKey = nil, false
	if k == nil {
		return nil
	}
	if err := a.known.Replace(k.err.Host, k.err.Key); err != nil {
		return err
	}
	if c := a.conns[k.conn]; c != nil {
		a.focusReq = c.id
	}
	a.reconnectHostKeyChanged(k.err.Host)
	return nil
}

// reconnectHostKeyChanged connects again the panes that failed as the key
// of host (host:port as dialed) changed.
func (a *App) reconnectHostKeyChanged(host string) {
	for _, id := range a.promptConns() {
		cn := a.conns[id]
		if cn == nil || cn.s == nil {
			continue
		}
		st := cn.s.Status()
		var e *session.HostKeyChangedError
		if st.State == session.Failed && errors.As(st.Err, &e) && e.Host == host {
			cn.handled, cn.restoredQuiet = nil, false
			cn.s.Reconnect()
		}
	}
}

// hostKeyChangeDetails explains a changed host key: the keys saved for the
// host, the one it offers now and how to check it.
func hostKeyChangeDetails(m locales.Messages, tok theme.Tokens, name string, e *session.HostKeyChangedError) {
	ui.Text(m.HostKeyChanged(name)).Style(style.FontSize(theme.Footnote))
	ui.Column().Style(style.Gap(4), style.Padding(10, 12), style.Radius(theme.RadiusControl), style.Background(tok.Fill), style.Width(style.Fill)).Children(func() {
		rows(func() []ssh.PublicKey { return e.Old }, func(_ int, k ssh.PublicKey) {
			ui.Text(m.HostKeySaved(k.Type(), ssh.FingerprintSHA256(k))).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
		ui.Text(val(func() string { return m.HostKeyOffered(e.Key.Type(), e.Fingerprint) })).Style(style.FontSize(theme.Caption), style.FontWeight(600))
	})
	ui.Text(m.HostKeyVerifyHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
}

// checkFailures opens a prompt for a session that failed for want of what
// the user can give: a password, a passphrase, trust in a host key.
func (a *App) checkFailures(m locales.Messages) {
	if a.prompt != nil || a.hostKey != nil || a.certAsk != nil {
		return
	}
	for _, id := range a.promptConns() {
		c := a.conns[id]
		if c != nil && c.rd != nil && !c.restoredQuiet {
			if a.checkDesktopFailure(c, m) {
				return
			}
			continue
		}
		if c == nil || c.s == nil || c.restoredQuiet {
			continue
		}
		st := c.s.Status()
		if st.State != session.Failed || st.Err == nil || st.Err == c.handled {
			continue
		}
		c.handled = st.Err
		switch session.Classify(st.Err) {
		case session.KindNoCredentials, session.KindAuth, session.KindPassphrase, session.KindLocalKey:
			kind := session.Classify(st.Err)
			h := a.failedHost(c.host, st.Err)
			key, pass := a.promptKeyFor(h, kind, st.Err)
			if key == "" {
				continue // the editor is where a missing key goes
			}
			p := &credPrompt{conn: id, host: h, key: key, passphrase: pass}
			var le *session.LocalKeyError
			a.mu.Lock()
			if errors.As(st.Err, &le) {
				// Asked again, as the passphrase was wrong: keep the choice
				// to remember it.
				_, pending := a.rememberKeys[le.ID]
				p.localKey, p.remember = le, pending || a.lk.IsRemembered(le.ID)
			}
			if gen, ok := c.tried[key]; ok && gen < a.typedGen[key] && a.typed[key] != "" {
				// It failed with what was typed before the latest
				// answer: try that one instead of asking again.
				a.mu.Unlock()
				if c.s != nil {
					c.s.Reconnect()
				}
				continue
			}
			var kr *session.KeysRefusedError
			switch {
			case errors.As(st.Err, &kr):
				p.note = m.LocalKeysRefused(strconv.Itoa(kr.Offered))
			case kind == session.KindAuth || errors.Is(st.Err, session.ErrPassphraseWrong) || le != nil && le.Wrong:
				p.err = errText(m, h, st.Err)
			}
			delete(a.typed, key)
			a.mu.Unlock()
			// The panes that need the same secret (on the host, or on
			// hosts sharing the credential) failed with it: one prompt
			// answers for all of them.
			for _, o := range a.sameSecretFailures(c, key) {
				o.handled = o.s.Status().Err
			}
			a.prompt, a.prompting = p, true
		case session.KindHostUnknown:
			var u *session.UnknownHostError
			if errors.As(st.Err, &u) {
				a.hostKey, a.askingKey = &hostKeyAsk{conn: id, err: u, err0: st.Err}, true
			}
		}
		return
	}
}

// SubmitPrompt retains the non-UI entry point used by connection flows.
func (a *App) SubmitPrompt() { a.submitPrompt(locales.In(a.settings.Language)) }

func (a *App) submitPrompt(m locales.Messages) {
	if a.prompt != nil && (a.prompt.savePassword || a.prompt.localKey != nil && a.prompt.remember) && !a.unlocked() {
		draft := a.prompt
		a.withSecrets(func() {
			if a.prompt == draft {
				a.submitPrompt(m)
			}
		})
		return
	}

	p := a.prompt
	if p == nil {
		return
	}
	c := a.conns[p.conn]
	if c == nil {
		a.prompt, a.prompting = nil, false
		return
	}
	if p.savePassword {
		if err := a.savePromptPassword(m, p); err != nil {
			p.err = m.ErrKeychainSave(secretStoreErrorText(m, err))
			return
		}
	}
	a.prompt, a.prompting = nil, false
	if p.localKey != nil {
		a.rememberAfterLogin(p)
	}
	a.mu.Lock()
	a.typed[p.key] = p.value
	a.typedGen[p.key]++
	a.mu.Unlock()
	a.retryPrompted(c, p.key)
}

// retryPrompted connects c again, and the other panes that failed for the
// secret of key with it.
func (a *App) retryPrompted(c *conn, key string) {
	a.focusReq = c.id
	others := a.sameSecretFailures(c, key)
	if c.s != nil {
		c.s.Reconnect()
	} else if c.rd != nil {
		a.reconnectDesktop(c)
	}
	// The first to reconnect dials the connection the others then share.
	for _, o := range others {
		if o.s != nil {
			o.s.Reconnect()
		} else if o.rd != nil {
			a.reconnectDesktop(o)
		}
	}
}

// sameSecretFailures are the other panes that failed for want of the
// secret of key, as c did.
func (a *App) sameSecretFailures(c *conn, key string) []*conn {
	var out []*conn
	for _, id := range a.promptConns() {
		o := a.conns[id]
		if o != nil && o != c && o.rd != nil {
			st := o.rd.s.Status()
			if k := desktopFailed(st.Err); st.State == rdp.Failed && promptable(k) {
				if ok, _ := a.promptKeyFor(a.failedHost(o.host, st.Err), k, st.Err); ok == key {
					out = append(out, o)
				}
			}
			continue
		}
		if o == nil || o == c || o.s == nil {
			continue
		}
		st := o.s.Status()
		if st.State != session.Failed {
			continue
		}
		switch k := session.Classify(st.Err); k {
		case session.KindNoCredentials, session.KindAuth, session.KindPassphrase, session.KindLocalKey:
			if ok, _ := a.promptKeyFor(a.failedHost(o.host, st.Err), k, st.Err); ok == key {
				out = append(out, o)
			}
		}
	}
	return out
}

// TrustHostKey adds the key asked about to known_hosts and connects again.
func (a *App) TrustHostKey() error {
	k := a.hostKey
	a.hostKey, a.askingKey = nil, false
	if k == nil {
		return nil
	}
	if err := a.known.Add(k.err.Host, k.err.Key); err != nil {
		return err
	}
	if c := a.conns[k.conn]; c != nil && c.s != nil {
		a.focusReq = c.id
		c.s.Reconnect()
	} else if c != nil && c.rd != nil {
		a.focusReq = c.id
		a.reconnectDesktop(c)
	}
	return nil
}

func (a *App) promptsView(m locales.Messages) {
	c := ui.Current()
	a.sudoPromptView(m)
	a.challengeView(m)
	show(func() bool {
		p := a.prompt
		return p != nil
	}, func() {
		anew(func() *credPrompt { return a.prompt }, func(p *credPrompt) {
			title := func() string {
				title := m.PasswordPromptTitle(a.pv(p.host.Target()))
				switch {
				case p.localKey != nil:
					title = m.LocalKeyPromptTitle(filepath.Base(p.localKey.Path))
				case p.passphrase:
					title = m.PassphrasePromptTitle(a.pv(p.host.Target()))
				}
				return title
			}
			tok := currentTokens()
			modal(&a.prompting, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Gap(14), style.Width(380)).Children(func() {
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						anewValue(func() assets.Host { return a.liveHost(p.host) }, func(v assets.Host) {
							hostAvatar(tok, v, 36)
						})
						ui.Text(val(title)).Style(style.FontSize(theme.Title3), style.FontWeight(600), style.Shrink(1))
					})
					show(func() bool { return p.localKey != nil }, func() {
						ui.Text(val(func() string { return a.homePath(p.localKey.Path) + " · " + ssh.FingerprintSHA256(p.localKey.Public) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
					})
					show(func() bool { return p.note != "" }, func() {
						ui.Text(val(func() string { return p.note })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
					})
					show(func() bool { return p.err != "" }, func() {
						ui.Text(val(func() string { return p.err })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
					})
					in := formTextInput(&p.value).Password(true).OnSubmit(func() { a.submitPrompt(m) }).AutoFocus().Label(val(title)).Style(style.Width(style.Fill))
					ui.Watch(val(func() string { return p.err }), func(err, _ string) { a.promptHold.apply([2]any{p, err}, in) })
					hint := func() string {
						hint := m.TypedNotSaved()
						switch {
						case p.savePassword:
							hint = m.SaveHostPasswordHint()
						case p.localKey != nil && p.remember:
							hint = m.RememberKeyPassphraseHint()
						}
						return hint
					}
					ui.Text(val(hint)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
					show(func() bool { return a.canSavePromptPassword(p) }, func() {
						formCheckbox(&p.savePassword, m.SavePasswordCredential())
					})
					show(func() bool { return p.localKey != nil }, func() {
						formCheckbox(&p.remember, m.RememberKeyPassphrase())
						// A remembered passphrase is in the store, which is locked.
						show(func() bool { return a.lk.IsRemembered(p.localKey.ID) && !a.unlocked() }, func() {
							ui.Row().Children(func() {
								pill(m.UseRememberedPassphrase(), false, false, false, func() {
									a.useRememberedPassphrase()
								})
							})
						})
					})
					ui.Row().Style(style.Gap(8), style.Margin(4, 0, 0, 0)).Children(func() {
						show(func() bool { return p.localKey != nil }, func() {
							pill(m.SkipLocalKey(), false, false, false, func() {
								a.skipLocalKey()
							})
						})
						ui.Spacer()
						pill(m.Cancel(), false, false, false, func() {
							a.prompting = false
						})
						pill(m.Connect(), true, false, false, func() {
							a.submitPrompt(m)
						})
					})
				})
			})
			when(func() bool { return !a.prompting }, func() {
				a.prompt = nil
			})
		})
	})
	show(func() bool {
		k := a.hostKey
		return k != nil
	}, func() {
		anew(func() *hostKeyAsk { return a.hostKey }, func(k *hostKeyAsk) {
			name := func() string {
				name := k.err.Host
				if cn := a.conns[k.conn]; cn != nil {
					name = a.failedHost(cn.host, k.err0).Label()
				}
				return name
			}
			ask(&a.askingKey, func() string { return m.HostKeyUnknownTitle() }, func() string { return m.HostKeyUnknown(name(), k.err.Key.Type(), k.err.Fingerprint) }, ui.AlertButton{Label: m.Cancel()}, ui.AlertButton{Label: m.TrustAndConnect(), OnClick: func() {
				if err := a.TrustHostKey(); err != nil {
					c.AddToast(ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"})
				}
			}})
			when(func() bool { return !a.askingKey }, func() {
				a.hostKey = nil
			})
		})
	})
	a.desktopCertView(m)
	show(func() bool {
		k := a.keyChange
		return k != nil
	}, func() {
		anew(func() *hostKeyChange { return a.keyChange }, func(k *hostKeyChange) {
			name := func() string {
				name := k.err.Host
				if cn := a.conns[k.conn]; cn != nil {
					name = a.failedHost(cn.host, k.err0).Label()
				}
				return name
			}
			tok := currentTokens()
			modal(&a.changingKey, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Gap(14), style.Width(440)).Children(func() {
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						tile(icons.HostKey, tok.Danger, 36)
						sheetTitle(m.HostKeyChangedTitle())
					})
					{
						type made struct {
							a string
							b *session.HostKeyChangedError
						}
						anew(func() made { return made{a.pv(name()), k.err} }, func(v made) {
							hostKeyChangeDetails(m, tok, v.a, v.b)
						})
					}
					ui.Row().Style(style.Gap(8), style.Margin(4, 0, 0, 0)).Children(func() {
						ui.Spacer()
						pill(m.Cancel(), false, false, false, func() {
							a.changingKey = false
						})
						pill(m.TrustNewKeyAndConnect(), false, true, false, func() {
							if err := a.ReplaceHostKey(); err != nil {
								c.AddToast(ui.Toast{Title: knownHostsErrorText(m, err), Type: "error"})
							}
						})
					})
				})
			})
			when(func() bool { return !a.changingKey }, func() {
				a.keyChange = nil
			})
		})
	})
}

// knownHostsErrorText explains a failed change to known_hosts.
func knownHostsErrorText(m locales.Messages, err error) string {
	if errors.Is(err, session.ErrKnownHostsChanged) {
		return m.KnownHostsChanged()
	}
	return m.ErrGeneric(err.Error())
}

// hostID is the ID of the connection's host, for its tint.
func hostID(cn *conn) string {
	if cn == nil {
		return ""
	}
	return cn.host.ID
}
