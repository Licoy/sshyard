package app

import (
	"context"
	"errors"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/keys"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// installForm is the sheet that installs a key credential's public key
// on a host.
type installForm struct {
	hostID string
	// cred is the label of the key chosen
	cred string
	// password is the host's password, for a host that asks each time;
	// passphrase the key's, when it is not saved
	password, passphrase         string
	needPassword, needPassphrase bool
	busy                         bool
	res                          *installResult
	// unknown is the host's key, seen for the first time: the install
	// goes on once it is trusted
	unknown *session.UnknownHostError
	// changed is the host's key, unlike the one saved: the install goes
	// on once the user trusts it in its place
	changed *session.HostKeyChangedError
}

// installResult is how an install went.
type installResult struct {
	credID string
	// added is false when the key was there already
	added bool
	// user is the account the key went to; switchUser the one the host
	// would log in as after switching to the key credential (its own user
	// name, else the host's). Switching is offered only when they match.
	user, switchUser string
	// keyUser is set when the key credential's own user name differs,
	// hostUser when the host's user name does (the key credential has none)
	keyUser, hostUser string
	// err stopped the install; verifyErr is the login with the key
	// alone failing after it
	err, verifyErr error
}

func (r *installResult) ok() bool { return r != nil && r.err == nil && r.verifyErr == nil }

func (a *App) openInstall(hostID string) {
	a.install, a.installing = &installForm{hostID: hostID}, true
}

// keyCredentials are the credentials that are private keys.
func (a *App) keyCredentials(m locales.Messages) []authChoice {
	var out []authChoice
	for _, cr := range a.store.Credentials() {
		if cr.Kind == assets.CredKey {
			out = append(out, authChoice{credLabel(m, cr), assets.AuthCredential, cr.ID})
		}
	}
	return out
}

// InstallKey logs in to h as it does now (its shared connection, or a
// new one with password for a host that asks each time), appends the
// public key of the key credential credID to ~/.ssh/authorized_keys over
// SFTP, then logs in anew with the key alone to prove it works.
func (a *App) InstallKey(ctx context.Context, h assets.Host, credID, password, passphrase string) installResult {
	res := installResult{credID: credID}
	cr, ok := a.store.Credential(credID)
	if !ok || cr.Kind != assets.CredKey {
		res.err = assets.ErrNotFound
		return res
	}
	pem, err := a.kc.Get(keychain.Cred(cr.ID, keychain.PrivateKey))
	if err != nil {
		res.err = err
		return res
	}
	pass := []byte(passphrase)
	pk := keychain.Cred(cr.ID, keychain.Passphrase)
	if len(pass) == 0 {
		a.mu.Lock()
		pass = []byte(a.typed[pk])
		a.mu.Unlock()
	}
	if len(pass) == 0 && !cr.AskPassphrase {
		pass, err = a.kc.Get(pk)
		if err != nil && !errors.Is(err, keychain.ErrNotFound) {
			res.err = err
			return res
		}
	}
	k, err := keys.Import(pem, pass)
	if err != nil {
		res.err = err
		return res
	}
	// The login as it is now, and the account it reaches: the key is
	// installed for that one, and checked for that one.
	res.user = a.loginUser(h)
	res.switchUser = cr.User
	if res.switchUser == "" {
		res.switchUser = h.User
	}
	switch {
	case res.switchUser == res.user:
	case cr.User != "":
		res.keyUser = cr.User
	default:
		res.hostUser = h.User
	}
	cur := &conn{host: h}
	cfg := a.hostConfig(h, cur, func(ctx context.Context) (session.Credentials, error) {
		if h.Auth == assets.AuthAsk && password != "" {
			return session.Credentials{Password: password}, nil
		}
		return a.credentials(cur, h)
	})
	client, release, err := a.pool.Acquire(ctx, cfg.Key, cfg)
	if err != nil {
		res.err = err
		return res
	}
	defer release()
	if h.Auth == assets.AuthAsk && password != "" {
		a.mu.Lock()
		a.typed["ask/"+h.ID] = password
		a.mu.Unlock()
	}
	fs, err := sftpsvc.New(client)
	if err != nil {
		res.err = err
		return res
	}
	defer fs.Close()
	if res.added, err = fs.InstallKey(k.Public, k.AuthorizedLine()); err != nil {
		res.err = err
		return res
	}
	if passphrase != "" && cr.AskPassphrase {
		a.mu.Lock()
		a.typed[pk] = passphrase
		a.mu.Unlock()
	}
	// A new connection, with the key alone.
	vcfg := a.hostConfig(h, cur, func(context.Context) (session.Credentials, error) {
		return session.Credentials{PrivateKey: pem, Passphrase: pass, User: res.user}, nil
	})
	vcfg.Pool, vcfg.Key = nil, ""
	vc, err := session.Dial(ctx, vcfg)
	if err != nil {
		res.verifyErr = err
		return res
	}
	vc.Close()
	return res
}

// canSwitch reports whether switching the host to the key would log in
// as the account the key was installed for.
func (r *installResult) canSwitch() bool { return r.switchUser == r.user }

// loginUser is the user h logs in as, resolved as a connection does: its
// credential's own user name, else the host's.
func (a *App) loginUser(h assets.Host) string {
	if h.Auth == assets.AuthCredential {
		if cr, ok := a.store.Credential(h.CredentialID); ok && cr.User != "" {
			return cr.User
		}
	}
	return h.User
}

// errSwitchUser refuses a switch that would log in as another account
// than the one the key was installed for.
var errSwitchUser = errors.New("the host would log in as another user with this key")

// SwitchToKey makes h log in with the credential credID, the key
// installed for user; it refuses when that would log in as anyone else.
func (a *App) SwitchToKey(hostID, credID, user string) error {
	h, ok := a.store.Get(hostID)
	if !ok {
		return assets.ErrNotFound
	}
	h.Auth, h.CredentialID = assets.AuthCredential, credID
	if a.loginUser(h) != user {
		return errSwitchUser
	}
	_, err := a.saveHostSecrets(h, false, hostAuthDeletes(h.ID))
	return err
}

func (a *App) startInstall(m locales.Messages, f *installForm, h assets.Host) {
	if !a.unlocked() {
		a.withSecrets(func() {
			if a.install == f {
				a.startInstall(m, f, h)
			}
		})
		return
	}

	var credID string
	for _, ch := range a.keyCredentials(m) {
		if ch.label == f.cred {
			credID = ch.cred
		}
	}
	if credID == "" {
		return
	}
	f.busy, f.res, f.unknown, f.changed = true, nil, nil, nil
	pw, pp := f.password, f.passphrase
	go func() {
		res := a.InstallKey(context.Background(), h, credID, pw, pp)
		a.post(func() {
			f.busy = false
			var u *session.UnknownHostError
			var ch *session.HostKeyChangedError
			switch {
			case errors.As(res.err, &u):
				f.unknown = u
			case errors.As(res.err, &ch):
				f.changed = ch
			case errors.Is(res.err, keys.ErrPassphraseNeeded):
				f.needPassphrase = true
			case errors.Is(res.err, session.ErrNoCredentials) && h.Auth == assets.AuthAsk:
				f.needPassword = true
			case h.Auth == assets.AuthAsk && session.Classify(res.err) == session.KindAuth:
				f.needPassword, f.password = true, ""
				f.res = &res
			default:
				f.res = &res
			}
		})
	}()
}

func (a *App) installView(m locales.Messages) {
	c := ui.Current()
	anew(func() *installForm { return a.install }, func(f *installForm) {
		if f == nil {
			return
		}
		h := func() assets.Host { v, _ := a.store.Get(f.hostID); return v }
		ok := func() bool { _, v := a.store.Get(f.hostID); return v }
		when(func() bool { return !ok() }, func() { a.install, a.installing = nil, false })
		show(ok, func() {
			tok := currentTokens()
			choices := func() []authChoice { return a.keyCredentials(m) }
			when(func() bool { return f.cred == "" && len(choices()) > 0 }, func() {
				f.cred = choices()[0].label
				for _, ch := range choices() {
					if h().Auth == assets.AuthCredential && ch.cred == h().CredentialID {
						f.cred = ch.label
					}
				}
			})
			modal(&a.installing, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Gap(16), style.Width(480)).Children(func() {
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						anew(func() style.Color { return tok.Tint(h().ID) }, func(v style.Color) {
							tile(icons.InstallKey, v, 36)
						})
						ui.Column().Style(style.Gap(1), style.Shrink(1)).Children(func() {
							sheetTitle(m.InstallKeyTitle())
							ui.Text(val(func() string { return h().Label() })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true))
						})
					})
					ui.Text(val(func() string { return m.InstallKeyNote(h().Label()) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
					show(func() bool { return len(choices()) == 0 }, func() {
						ui.Text(m.InstallNoKeys()).Style(style.FontSize(theme.Body))
					}, func() {
						ui.Form(func() {
							ui.Field(m.AuthKey(), func() {
								labels := func() []string {
									var labels []string
									for _, ch := range choices() {
										labels = append(labels, ch.label)
									}
									return labels
								}
								formSelectContent(&f.cred, labels, selectText).Label(m.AuthKey()).OnChange(func() {
									f.res, f.needPassphrase, f.passphrase = nil, false, ""
								})
							})
							show(func() bool { return f.needPassword }, func() {
								ui.Field(m.FieldPassword(), func() {
									in := formTextInput(&f.password).Password(true).Placeholder(m.InstallLoginPassword(h().User + "@" + h().Address))
									a.installHold.apply("pw", in.Element)
									in.OnSubmit(func() {
										if !f.busy {
											a.startInstall(m, f, h())
										}
									})
								})
							})
							show(func() bool { return f.needPassphrase }, func() {
								ui.Field(m.FieldPassphrase(), func() {
									in := formTextInput(&f.passphrase).Password(true)
									a.installHold.apply("pp", in.Element)
									in.OnSubmit(func() {
										if !f.busy {
											a.startInstall(m, f, h())
										}
									})
								})
							})
						})
					})
					show(func() bool {
						u := f.unknown
						return u != nil
					}, func() {
						anew(func() *session.UnknownHostError { return f.unknown }, func(u *session.UnknownHostError) {
							ui.Text(val(func() string { return m.HostKeyUnknown(h().Label(), u.Key.Type(), u.Fingerprint) })).Style(style.FontSize(theme.Footnote))
						})
					})
					show(func() bool {
						ch := f.changed
						return ch != nil
					}, func() {
						anew(func() *session.HostKeyChangedError { return f.changed }, func(ch *session.HostKeyChangedError) {
							anew(func() string { return a.pv(h().Label()) }, func(v string) {
								hostKeyChangeDetails(m, tok, v, ch)
							})
						})
					})
					anewValue(h, func(v assets.Host) {
						a.installResultView(m, tok, f, v)
					})
					ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(tok.Line))
					ui.Row().Style(style.Gap(8)).Children(func() {
						ui.Spacer()
						anew(func() *installResult { return f.res }, func(r *installResult) {
							show(func() bool {
								return r.ok() && r.canSwitch() && !(h().Auth == assets.AuthCredential && h().CredentialID == r.credID)
							}, func() {
								pill(m.KeepCurrent(), false, false, false, func() {
									a.installing = false
								})
								pill(m.SwitchAuth(), true, false, false, func() {
									if err := a.SwitchToKey(h().ID, r.credID, r.user); err != nil {
										c.AddToast(ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"})
									} else if cr, ok := a.store.Credential(r.credID); ok {
										c.AddToast(ui.Toast{Title: m.HostSwitched(h().Label(), cr.Name)})
									}
									a.installing = false
								})
							}, func() {
								show(func() bool { return r != nil && (r.ok() || r.verifyErr != nil) }, func() {
									pill(m.Close(), false, false, false, func() {
										a.installing = false
									})
								}, func() {
									pill(m.Cancel(), false, false, false, func() {
										a.installing = false
									})
									show(func() bool {
										u := f.unknown
										return u != nil
									}, func() {
										anew(func() *session.UnknownHostError { return f.unknown }, func(u *session.UnknownHostError) {
											pill(m.TrustAndConnect(), true, false, false, func() {
												if err := a.known.Add(u.Host, u.Key); err != nil {
													c.AddToast(ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"})
													return
												}
												a.startInstall(m, f, h())
											})
										})
									}, func() {
										show(func() bool {
											ch := f.changed
											return ch != nil
										}, func() {
											anew(func() *session.HostKeyChangedError { return f.changed }, func(ch *session.HostKeyChangedError) {
												pill(m.TrustNewKeyAndConnect(), false, true, false, func() {
													if err := a.known.Replace(ch.Host, ch.Key); err != nil {
														c.AddToast(ui.Toast{Title: knownHostsErrorText(m, err), Type: "error"})
														return
													}
													a.reconnectHostKeyChanged(ch.Host)
													a.startInstall(m, f, h())
												})
											})
										}, func() {
											label := func() string {
												label := m.Install()
												if f.busy {
													label = m.Installing()
												}
												return label
											}
											pill(label, true, false, func() bool { return f.busy || len(choices()) == 0 }, func() {
												a.startInstall(m, f, h())
											})
										})
									})
								})
							})
						})
					})
				})
			})
			when(func() bool { return !a.installing }, func() {
				a.install = nil
			})
		})
	})
}

func (a *App) installResultView(m locales.Messages, tok theme.Tokens, f *installForm, h assets.Host) {
	anew(func() *installResult { return f.res }, func(r *installResult) {
		if r == nil {
			return
		}
		text := func(s string, col style.Color) {
			ui.Text(s).Style(style.FontSize(theme.Footnote), style.TextColor(col))
		}
		show(func() bool { return r.err != nil }, func() {
			detail := a.errText(m, h, r.err)
			for _, e := range []error{keys.ErrPassphraseWrong, keys.ErrCorrupt} {
				if errors.Is(r.err, e) {
					detail = keyError(m, e)
				}
			}
			text(m.InstallFailed(detail), tok.Danger)
		}, func() {
			show(func() bool { return r.added }, func() {
				text(m.InstallAdded(), tok.Text)
			}, func() {
				text(m.InstallAlready(), tok.Text)
			})
			show(func() bool { return r.verifyErr != nil }, func() {
				anew(func() string { return m.InstallVerifyFailed(a.errText(m, h, r.verifyErr)) }, func(v string) {
					text(v, tok.Danger)
				})
				text(m.InstallHints(), tok.TextMuted)
			}, func() {
				text(m.InstallVerified(), tok.Text)
				show(func() bool { return r.keyUser != "" }, func() {
					anew(func() string { return m.InstallOtherUser(r.user, r.keyUser) }, func(v string) {
						text(v, tok.TextMuted)
					})
				}, func() {
					show(func() bool { return !r.canSwitch() }, func() {
						anew(func() string { return m.InstallOtherHostUser(r.user, r.switchUser) }, func(v string) {
							text(v, tok.TextMuted)
						})
					}, func() {
						show(func() bool { return !(h.Auth == assets.AuthCredential && h.CredentialID == r.credID) }, func() {
							name := func() string {
								name := r.credID
								if cr, ok := a.store.Credential(r.credID); ok {
									name = cr.Name
								}
								return name
							}
							ui.Text(val(func() string { return m.SwitchToCredential(h.Label(), name()) })).Style(style.FontSize(theme.Body), style.FontWeight(500))
						})
					})
				})
			})
		})
	})
}
