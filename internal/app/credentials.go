package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/keys"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/internal/totp"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// credForm is the credential editor's fields. Its secrets live here only
// while the sheet is open; saving moves them into the keychain.
type credForm struct {
	isNew bool
	orig  assets.Credential
	name  string
	// kind is the segmented control's index: 0 a password, 1 a key, 2 an OTP secret
	kind       int
	user, note string
	password   string
	otpSecret  string
	// keyData is a key read from a file, pasted or dropped, not yet
	// decrypted; keyFrom names its file ("" pasted)
	keyData []byte
	keyFrom string
	// genKey is a key generated in the sheet, encoded on save
	genKey ed25519.PrivateKey
	// preview is what keyData (or genKey) reads as without the
	// passphrase; previewErr why it is no key
	preview    keys.Key
	previewErr error
	passphrase string
	askPass    bool
	// cert is the key's OpenSSH certificate to save, one key-cert.pub
	// line ("" none), read as certInfo; certErr is why the last one
	// loaded is none
	cert     string
	certInfo keys.Cert
	certErr  error
	err      string
	// back is the host editor that opened the sheet ("New credential…"),
	// shown again with the new credential chosen
	back *hostForm
}

func (f *credForm) isKey() bool { return f.kind == 1 }
func (f *credForm) isOTP() bool { return f.kind == 2 }

// loaded is whether the sheet has a new key to save.
func (f *credForm) loaded() bool { return f.genKey != nil || f.keyData != nil }

// setKey takes a key read from a file, the clipboard or a drop; a
// certificate goes to the certificate field.
func (f *credForm) setKey(data []byte, from string) {
	if keys.IsCert(data) {
		f.setCert(data)
		return
	}
	f.keyData, f.keyFrom, f.genKey, f.err = data, from, nil, ""
	f.preview, f.previewErr = keys.Import(data, nil)
	if errors.Is(f.previewErr, keys.ErrPassphraseNeeded) {
		f.previewErr = nil
	}
}

// setCert takes the key's certificate, read from a file, the clipboard
// or a drop; nil removes it.
func (f *credForm) setCert(data []byte) {
	f.cert, f.certInfo, f.certErr, f.err = "", keys.Cert{}, nil, ""
	if data == nil {
		return
	}
	c, err := keys.ParseCert(data)
	if err != nil {
		f.certErr = err
		return
	}
	f.cert, f.certInfo = c.Line, c
}

// certProblem is why the certificate cannot be saved with the key: it is
// for another key. A key whose public half is unknown (a legacy
// encrypted PEM) is not checked here; the connection checks it.
func (f *credForm) certProblem() error {
	if f.cert == "" {
		return nil
	}
	fp := f.orig.Fingerprint
	if f.loaded() {
		fp = f.preview.Fingerprint()
	}
	if !f.certInfo.Matches(fp) {
		return keys.ErrCertMismatch
	}
	return nil
}

// generate makes a new ed25519 key for the sheet.
func (f *credForm) generate() {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		f.err = err.Error()
		return
	}
	f.keyData, f.keyFrom, f.genKey, f.err = nil, "", priv, ""
	f.preview, f.previewErr = keys.Encode(priv, f.comment(), nil)
}

func (f *credForm) comment() string {
	if n := strings.TrimSpace(f.name); n != "" {
		return n
	}
	return "sshyard"
}

// encrypted is whether the key the sheet will save needs a passphrase.
func (f *credForm) encrypted() bool {
	switch {
	case f.genKey != nil:
		return f.passphrase != "" || f.askPass
	case f.keyData != nil:
		return f.preview.Encrypted
	}
	return f.orig.Kind == assets.CredKey && f.orig.Encrypted
}

func (a *App) openCredForm(cr *assets.Credential, back *hostForm) {
	f := &credForm{isNew: cr == nil, back: back}
	if cr != nil {
		f.orig = *cr
		f.name, f.user, f.note, f.askPass = cr.Name, cr.User, cr.Note, cr.AskPassphrase
		switch cr.Kind {
		case assets.CredKey:
			f.kind = 1
			f.loadCert(cr.Certificate)
		case assets.CredOTP:
			f.kind = 2
		}
	}
	a.credForm, a.credEditing = f, true
}

// openOTPForm opens the credential sheet preselected for a new OTP secret.
func (a *App) openOTPForm(back *hostForm) {
	a.openCredForm(nil, back)
	a.credForm.kind = 2
}

// closeCredForm closes the sheet, back to the host editor that opened it.
// loadCert shows the certificate already saved with the key.
func (f *credForm) loadCert(line string) {
	if line != "" {
		f.setCert([]byte(line))
	}
}

func (a *App) closeCredForm() {
	f := a.credForm
	a.credForm, a.credEditing = nil, false
	if f != nil && f.back != nil {
		a.form, a.editing = f.back, true
	}
}

// keyError is a key that cannot be read, in the user's language.
func keyError(m locales.Messages, err error) string {
	var ue *keys.UnsupportedError
	switch {
	case errors.Is(err, keys.ErrPassphraseNeeded):
		return m.ErrKeyPassphraseNeeded()
	case errors.Is(err, keys.ErrPassphraseWrong):
		return m.ErrKeyPassphraseWrong()
	case errors.Is(err, keys.ErrTooCostly):
		return m.ErrKeyTooCostly()
	case errors.Is(err, keys.ErrCostly):
		return m.ErrKeyCostly()
	case errors.Is(err, keys.ErrPublicKey):
		return m.ErrPublicKey()
	case errors.Is(err, keys.ErrNotAKey):
		return m.ErrNotAKey()
	case errors.Is(err, keys.ErrCorrupt):
		return m.ErrKeyCorrupt()
	case errors.Is(err, keys.ErrNotACert):
		return m.ErrNotACert()
	case errors.Is(err, keys.ErrHostCert):
		return m.ErrHostCert()
	case errors.Is(err, keys.ErrCertMismatch):
		return m.ErrCertMismatch()
	case errors.As(err, &ue):
		return m.ErrKeyUnsupported(ue.What)
	}
	return m.ErrGeneric(err.Error())
}

// SaveCredForm validates the credential sheet, saves the credential and
// moves its secrets into the keychain.
func (a *App) SaveCredForm(m locales.Messages) bool {
	f := a.credForm
	if f == nil {
		return false
	}
	if strings.TrimSpace(f.name) == "" {
		f.err = m.RequiredField(m.FieldName())
		return false
	}
	kind := assets.CredPassword
	switch f.kind {
	case 1:
		kind = assets.CredKey
	case 2:
		kind = assets.CredOTP
	}
	fresh := f.isNew || f.orig.Kind != kind // nothing of this kind saved yet
	if fresh && kind == assets.CredPassword && f.password == "" {
		f.err = m.CredPasswordRequired()
		return false
	}
	if fresh && kind == assets.CredKey && !f.loaded() {
		f.err = m.CredKeyRequired()
		return false
	}
	if fresh && kind == assets.CredOTP && strings.TrimSpace(f.otpSecret) == "" {
		f.err = m.CredOTPSecretRequired()
		return false
	}
	var otpSecret []byte
	if kind == assets.CredOTP && strings.TrimSpace(f.otpSecret) != "" {
		var err error
		otpSecret, err = totp.ParseSecret(f.otpSecret)
		if err != nil {
			f.err = m.ErrOTPSecretInvalid()
			return false
		}
	}
	if !a.unlocked() {
		a.withSecrets(func() {
			if a.credForm == f {
				a.SaveCredForm(m)
			}
		})
		return false
	}
	f.err = ""
	cr := f.orig
	cr.Name, cr.User, cr.Note = f.name, f.user, f.note
	cr.Kind = kind
	set := map[keychain.Kind][]byte{}
	var drop []keychain.Kind
	switch kind {
	case assets.CredPassword:
		if f.password == "" && fresh {
			f.err = m.CredPasswordRequired()
			return false
		}
		if f.password != "" {
			set[keychain.Password] = []byte(f.password)
		}
		drop = []keychain.Kind{keychain.PrivateKey, keychain.Passphrase, keychain.OTP}
		cr.KeyType, cr.Fingerprint, cr.Encrypted, cr.AskPassphrase, cr.Certificate = "", "", false, false, ""
	case assets.CredOTP:
		if len(otpSecret) == 0 && fresh {
			f.err = m.CredOTPSecretRequired()
			return false
		}
		if len(otpSecret) > 0 {
			set[keychain.OTP] = otpSecret
		}
		drop = []keychain.Kind{keychain.Password, keychain.PrivateKey, keychain.Passphrase}
		cr.User, cr.KeyType, cr.Fingerprint, cr.Encrypted, cr.AskPassphrase, cr.Certificate = "", "", "", false, false, ""
	default:
		drop = []keychain.Kind{keychain.Password, keychain.OTP}
		pass := []byte(f.passphrase)
		var k keys.Key
		var err error
		switch {
		case f.genKey != nil:
			k, err = keys.Encode(f.genKey, f.comment(), pass)
		case f.keyData != nil:
			if f.previewErr != nil {
				f.err = keyError(m, f.previewErr)
				return false
			}
			k, err = a.loadKey(f.keyData, pass)
			// An OpenSSH key asked for each run is saved unread: its
			// public half names it.
			if errors.Is(err, keys.ErrPassphraseNeeded) && f.askPass && k.Public != nil && !keys.IsPPK(f.keyData) {
				err = nil
			}
			if a.askKeyCost(err, f.keyData, pass, func() {
				if a.credForm == f {
					a.SaveCredForm(m)
				}
			}) {
				return false
			}
		case fresh:
			f.err = m.CredKeyRequired()
			return false
		default:
			// The saved key stays; a passphrase typed now must open it.
			if cr.Encrypted && len(pass) > 0 {
				pem, gerr := a.kc.Get(keychain.Cred(cr.ID, keychain.PrivateKey))
				if gerr != nil {
					f.err = secretStoreErrorText(m, gerr)
					return false
				}
				_, err = keys.Import(pem, pass)
			}
		}
		if err != nil {
			f.err = keyError(m, err)
			return false
		}
		if f.loaded() {
			set[keychain.PrivateKey] = k.PEM
			cr.KeyType, cr.Fingerprint, cr.Encrypted = k.Type(), k.Fingerprint(), k.Encrypted
		}
		if f.cert != "" && !f.certInfo.Matches(cr.Fingerprint) {
			f.err = m.ErrCertMismatch()
			return false
		}
		cr.Certificate = f.cert
		cr.AskPassphrase = cr.Encrypted && f.askPass
		switch {
		case !cr.Encrypted || cr.AskPassphrase:
			drop = append(drop, keychain.Passphrase)
		case len(pass) > 0:
			set[keychain.Passphrase] = pass
		default:
			exists, err := a.kc.Exists(keychain.Cred(cr.ID, keychain.Passphrase))
			if err != nil {
				f.err = secretStoreErrorText(m, err)
				return false
			}
			if !exists || f.loaded() {
				f.err = m.ErrKeyPassphraseNeeded()
				return false
			}
		}
	}
	// Secrets first, then the entry, so the two never disagree: when
	// either fails, the keychain gets back what it had.
	if f.isNew {
		cr.ID = assets.NewID()
	}
	tx := &secretTx{kc: a.kc}
	fail := func(msg string) bool {
		if rerr := tx.rollback(); rerr != nil {
			msg = m.ErrKeychainRestore(msg, secretStoreErrorText(m, rerr))
		}
		f.err = msg
		return false
	}
	for _, kind := range keychain.Kinds {
		key := keychain.Cred(cr.ID, kind)
		var err error
		if v, ok := set[kind]; ok {
			err = tx.set(key, v)
		} else if slices.Contains(drop, kind) {
			err = tx.delete(key)
		}
		if err != nil {
			return fail(m.ErrKeychainSave(secretStoreErrorText(m, err)))
		}
	}
	var saved assets.Credential
	var err error
	if f.isNew {
		saved, err = a.store.AddCredential(cr)
	} else {
		saved, err = a.store.SaveCredential(cr)
	}
	if err != nil {
		return fail(fieldError(m, err))
	}
	// What was typed for the old secret no longer applies.
	a.mu.Lock()
	for _, kind := range []keychain.Kind{keychain.Password, keychain.Passphrase} {
		key := keychain.Cred(saved.ID, kind)
		if _, ok := set[kind]; ok || f.loaded() || !cr.AskPassphrase {
			delete(a.typed, key)
		}
	}
	a.mu.Unlock()
	if f.back != nil {
		if saved.Kind == assets.CredOTP {
			if f.back.protocol() == assets.ProtoSSH {
				f.back.otpEnabled = true
				f.back.otp = saved.Name
			}
		} else {
			f.back.auth = credLabel(m, saved)
		}
	}
	a.closeCredForm()
	return true
}

// credLabel formats a credential's name and kind for display in selectors.
func credLabel(m locales.Messages, cr assets.Credential) string {
	kind := m.CredKindPassword()
	switch cr.Kind {
	case assets.CredKey:
		kind = m.CredKindKey()
	case assets.CredOTP:
		kind = m.CredKindOTP()
	}
	return cr.Name + " · " + kind
}

// hostNames are the labels of hosts, joined.
func hostNames(hs []assets.Host) string {
	var names []string
	for _, h := range hs {
		names = append(names, h.Label())
	}
	return strings.Join(names, ", ")
}

// keychainDeleteError is a delete that stopped because the keychain
// would not remove a secret; the entry is kept, so a retry can finish.
type keychainDeleteError struct{ err error }

func (e *keychainDeleteError) Error() string { return e.err.Error() }
func (e *keychainDeleteError) Unwrap() error { return e.err }

// DeleteCredential removes a credential and its secrets. The hosts that
// use it switch to rebind; with rebind nil a credential in use is kept
// (an *assets.InUseError). The secrets go first: when the keychain fails,
// the credential and its hosts stay as they were (a *keychainDeleteError),
// and only then are the hosts rebound and the entry removed.
func (a *App) DeleteCredential(id string, rebind *authChoice) error {
	if rebind != nil && rebind.cred == id {
		return errors.New("app: a credential cannot replace itself")
	}
	cr, ok := a.store.Credential(id)
	if !ok {
		return assets.ErrNotFound
	}
	users := a.store.CredentialUsers(id)
	if rebind == nil && len(users) > 0 {
		return a.store.DeleteCredential(id) // the in-use error
	}
	if rebind != nil && rebind.cred != "" {
		rebindCr, ok := a.store.Credential(rebind.cred)
		if !ok {
			return assets.ErrNotFound
		}
		if cr.Kind == assets.CredOTP && rebindCr.Kind != assets.CredOTP {
			return &assets.FieldError{Field: "otp", Reason: "not otp"}
		}
		if cr.Kind != assets.CredOTP && rebindCr.Kind == assets.CredOTP {
			return &assets.FieldError{Field: "credential", Reason: "otp not login"}
		}
	}
	if err := a.kc.DeleteCred(id); err != nil {
		return &keychainDeleteError{err}
	}
	for _, h := range users {
		if cr.Kind == assets.CredOTP {
			h.OTPID = rebind.cred
		} else {
			h.Auth, h.CredentialID = rebind.method, rebind.cred
		}
		if _, err := a.store.Update(h); err != nil {
			return err
		}
	}
	if err := a.store.DeleteCredential(id); err != nil {
		return err
	}
	a.mu.Lock()
	for _, kind := range []keychain.Kind{keychain.Password, keychain.Passphrase} {
		delete(a.typed, keychain.Cred(id, kind))
	}
	a.mu.Unlock()
	return nil
}

// DeleteProxy removes a proxy no host uses, and its password; the
// password goes first.
func (a *App) DeleteProxy(id string) error {
	p, ok := a.store.Proxy(id)
	if !ok {
		return assets.ErrNotFound
	}
	if us := a.store.ProxyUsers(id); len(us) > 0 {
		return a.store.DeleteProxy(id) // the in-use error
	}
	if p.User != "" {
		if err := a.kc.Delete(keychain.ProxyPassword(id)); err != nil {
			return &keychainDeleteError{err}
		}
	}
	if err := a.store.DeleteProxy(id); err != nil {
		return err
	}
	a.proxiesChanged()
	return nil
}

// pickKeyFile reads a key through the system's open dialog, off the UI
// thread.
func (a *App) pickKeyFile(m locales.Messages, f *credForm) {
	if a.p.PickFile == nil {
		return
	}
	title := m.KeyChooseFile()
	go func() {
		path, err := a.p.PickFile(title)
		if path == "" && err == nil {
			return
		}
		var data, cert []byte
		if err == nil {
			data, err = os.ReadFile(path)
			cert = certBeside(path)
		}
		a.post(func() { a.loadKeyFile(m, f, path, data, cert, err) })
	}()
}

// loadKeyFile takes a key file, or a certificate file, read from path;
// cert is the certificate found beside the key, nil none.
func (a *App) loadKeyFile(m locales.Messages, f *credForm, path string, data, cert []byte, err error) {
	if a.credForm != f && (a.form == nil || &a.form.secret != f) {
		return
	}
	if err != nil {
		f.err = m.ErrReadFile(filepath.Base(path), err.Error())
		return
	}
	f.setKey(data, filepath.Base(path))
	if cert != nil && !keys.IsCert(data) {
		f.setCert(cert)
	}
}

// certBeside is the certificate OpenSSH looks for beside a key file,
// path-cert.pub, nil when there is none.
func certBeside(path string) []byte {
	data, err := readKeyFile(path + "-cert.pub")
	if err != nil || !keys.IsCert(data) {
		return nil
	}
	return data
}

// pickCertFile reads a certificate through the system's open dialog, off
// the UI thread.
func (a *App) pickCertFile(m locales.Messages, f *credForm) {
	if a.p.PickFile == nil {
		return
	}
	title := m.CertChooseFile()
	go func() {
		path, err := a.p.PickFile(title)
		if path == "" && err == nil {
			return
		}
		var data []byte
		if err == nil {
			data, err = readKeyFile(path)
		}
		a.post(func() {
			if a.credForm != f && (a.form == nil || &a.form.secret != f) {
				return
			}
			if err != nil {
				f.err = m.ErrReadFile(filepath.Base(path), err.Error())
				return
			}
			f.setCert(data)
		})
	}()
}

// maxKeyFile bounds what a drop reads: no key is near a megabyte.
const maxKeyFile = 1 << 20

func readKeyFile(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxKeyFile {
		return nil, keys.ErrNotAKey
	}
	return os.ReadFile(path)
}

func (a *App) credView(m locales.Messages) {
	show(func() bool { return a.credForm != nil }, func() {
		anew(func() *credForm { return a.credForm }, func(f *credForm) {
			tok := currentTokens()
			modal(&a.credEditing, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Gap(18), style.Width(500)).Children(func() {
					title := func() string {
						title := m.EditCredential()
						if f.isNew {
							title = m.NewCredential()
						}
						return title
					}
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						ic, tint := icons.Password, theme.Brand
						switch {
						case f.isKey():
							ic = icons.Key
						case f.isOTP():
							ic = icons.OTP
						}
						if !f.isNew {
							tint = tok.Tint(f.orig.ID)
						}
						tile(ic, tint, 36)
						ui.Column().Style(style.Gap(1), style.Shrink(1)).Children(func() {
							anew(title, func(v string) {
								sheetTitle(v)
							})
							show(func() bool { return f.name != "" }, func() {
								ui.Text(val(func() string { return f.name })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true))
							})
						})
					})
					ui.Form(func() {
						ui.Field(m.FieldName(), func() {
							in := formTextInput(&f.name).Placeholder("ops").AutoFocus()
							a.credHold.apply(f, in)
						})
						ui.Field(m.FieldType(), func() {
							formSegmented(&f.kind, false, m.CredKindPassword(), m.CredKindPrivateKey(), m.CredKindOTP()).Label(m.FieldType()).OnChange(func() {
								f.err = ""
							})
						})
						show(func() bool { return !f.isOTP() }, func() {
							ui.Field(m.FieldUser(), func() {
								formTextInput(&f.user).Placeholder(m.CredUserPlaceholder())
							})
						})
						anew(func() int {
							switch {
							case f.isKey():
								return 1
							case f.isOTP():
								return 2
							default:
								return 3
							}
						}, func(v int) {
							switch v {
							case 1: // f.isKey()
								ui.Field(m.FieldPrivateKey(), func() {
									a.keyPicker(m, tok, f)
								})
								ui.Field(m.FieldCertificate(), func() {
									a.certPicker(m, tok, f)
								})
								show(func() bool { return f.encrypted() || f.genKey != nil }, func() {
									ui.Field(m.FieldPassphrase(), func() {
										ph := func() string {
											ph := ""
											if !f.isNew && !f.loaded() && f.orig.Encrypted {
												ph = m.PasswordUnchanged()
											}
											return ph
										}
										formTextInput(&f.passphrase).Password(true).Placeholder(val(ph))
									})
									ui.Field("", func() {
										formCheckbox(&f.askPass, m.AskPassphraseEachTime())
									})
								})
							case 2: // f.isOTP()
								ui.Field(m.FieldOTPSecret(), func() {
									ph := func() string {
										ph := m.CredOTPSecretPlaceholder()
										if !f.isNew && f.orig.Kind == assets.CredOTP {
											ph = m.PasswordUnchanged()
										}
										return ph
									}
									formTextInput(&f.otpSecret).Password(true).Placeholder(val(ph))
								})
							case 3: //
								ui.Field(m.FieldPassword(), func() {
									ph := func() string {
										ph := ""
										if !f.isNew && f.orig.Kind == assets.CredPassword {
											ph = m.PasswordUnchanged()
										}
										return ph
									}
									formTextInput(&f.password).Password(true).Placeholder(val(ph))
								})
							}
						})
						ui.Field(m.FieldNote(), func() {
							formTextInput(&f.note)
						})
					})
					show(func() bool { return !f.isNew }, func() {
						used := func() string {
							used := m.CredUnused()
							if hs := a.store.CredentialUsers(f.orig.ID); len(hs) > 0 {
								used = m.CredUsedBy(hostNames(hs))
							}
							return used
						}
						ui.Text(val(used)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
					})
					show(func() bool { return f.err != "" }, func() {
						ui.Text(val(func() string { return f.err })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
					})
					ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(tok.Line))
					ui.Row().Style(style.Gap(8)).Children(func() {
						show(func() bool { return !f.isNew }, func() {
							pill(m.Delete(), false, true, false, func() {
								a.askDeleteCred(m, f.orig.ID)
							})
						})
						ui.Spacer()
						pill(m.Cancel(), false, false, false, func() {
							a.credEditing = false
						})
						pill(m.Save(), true, false, false, func() {
							a.SaveCredForm(m)
						})
					})
				})
			})
			when(func() bool { return !a.credEditing && a.credForm == f }, func() {
				a.closeCredForm()
			})
		})
	})
	a.credDeleteView(m)
}

// keyPicker is the key field: a drop zone with what was loaded, and
// buttons to choose a file, paste or generate.
func (a *App) keyPicker(m locales.Messages, tok theme.Tokens, f *credForm) {
	c := ui.Current()
	ui.Column().Style(style.Gap(8), style.Width(style.Fill)).Children(func() {
		zone := ui.Column().Key("cf:drop").Style(style.Gap(4), style.Padding(10, 12), style.Width(style.Fill), style.Radius(theme.RadiusControl), style.BorderWidth(1), style.BorderColor(tok.Line), style.Background(tok.Fill))
		over := ui.NewSignal(false)
		zone.Style(style.BorderColor(func() style.Color {
			if over.Get() {
				return tok.Accent
			}
			return tok.Line
		}))
		// A key and its certificate may be dropped together.
		zone.OnFileDragOver(over.Set).OnFileDrop(func(files []string) {
			for _, p := range files {
				data, err := readKeyFile(p)
				var cert []byte
				if err == nil && !keys.IsCert(data) {
					cert = certBeside(p)
				}
				a.loadKeyFile(m, f, p, data, cert, err)
			}
			changes.Changed()
		})
		zone.Children(func() {
			anew(func() int {
				switch {
				case f.previewErr != nil:
					return 1
				case f.loaded() && f.preview.Public != nil:
					return 2
				case f.loaded():
					return 3
				case !f.isNew && f.orig.Kind == assets.CredKey:
					return 4
				default:
					return 5
				}
			}, func(v int) {
				switch v {
				case 1: // f.previewErr != nil
					ui.Text(val(func() string { return keyError(m, f.previewErr) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
				case 2: // f.loaded() && f.preview.Public != nil
					ui.Text(val(func() string { return m.KeyInfo(f.preview.Type(), f.preview.Fingerprint()) })).Style(style.FontSize(theme.Footnote), style.SingleLine(true))
					a.keyNotes(m, tok, f)
				case 3: // f.loaded()
					// A legacy encrypted PEM: its public half is sealed too.
					a.keyNotes(m, tok, f)
				case 4: // !f.isNew && f.orig.Kind == assets.CredKey
					ui.Text(val(func() string { return m.KeyInfo(f.orig.KeyType, f.orig.Fingerprint) })).Style(style.FontSize(theme.Footnote), style.SingleLine(true))
					show(func() bool { return f.orig.Encrypted }, func() {
						ui.Text(m.KeyEncrypted()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
					})
				case 5: //
					ui.Text(m.KeyDropHint()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
				}
			})
		})
		ui.Row().Style(style.Gap(4)).Children(func() {
			iconButton(icons.OpenFile, m.KeyChooseFile(), func() {
				a.pickKeyFile(m, f)
			})
			iconButton(icons.Paste, m.Paste(), func() {
				if s := c.Clipboard().Text(); strings.TrimSpace(s) != "" {
					f.setKey([]byte(s), "")
				}
			})
			iconButton(icons.Generate, m.KeyGenerate(), func() {
				f.generate()
			})
		})
	})
}

// certPicker is the certificate field: what the key's certificate
// certifies, and buttons to choose a file, paste or remove it.
func (a *App) certPicker(m locales.Messages, tok theme.Tokens, f *credForm) {
	c := ui.Current()
	ui.Row().Style(style.Gap(8), style.Width(style.Fill), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Gap(2), style.Grow(1), style.Shrink(1)).Children(func() {
			anew(func() int {
				switch {
				case f.certErr != nil:
					return 1
				case f.cert == "":
					return 2
				default:
					return 3
				}
			}, func(v int) {
				switch v {
				case 1: // f.certErr != nil
					ui.Text(val(func() string { return keyError(m, f.certErr) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
				case 2: // f.cert == ""
					ui.Text(m.CertHint()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
				case 3: //
					ci := func() keys.Cert { return f.certInfo }
					ui.Text(val(func() string { return m.CertInfo(ci().Key.Type(), ci().KeyId) })).Style(style.FontSize(theme.Footnote), style.SingleLine(true))
					users := func() string {
						users := m.CertAnyPrincipal()
						if len(ci().ValidPrincipals) > 0 {
							users = strings.Join(ci().ValidPrincipals, ", ")
						}
						return users
					}
					ui.Text(val(func() string { return m.CertPrincipals(users()) + " · " + certValidity(m, ci(), time.Now()) })).Style(style.FontSize(theme.Caption), style.TextColor(val(func() style.Color {
						if ci().Expired(time.Now()) {
							return tok.Danger
						}
						return tok.TextMuted
					})))
					show(func() bool { return f.certProblem() != nil }, func() {
						ui.Text(m.ErrCertMismatch()).Style(style.FontSize(theme.Caption), style.TextColor(tok.Danger))
					})
				}
			})
		})
		ui.Row().Style(style.Gap(4), style.NoShrink(true)).Children(func() {
			iconButton(icons.Certificate, m.CertChooseFile(), func() {
				a.pickCertFile(m, f)
			})
			iconButton(icons.Paste, m.CertPaste(), func() {
				if s := c.Clipboard().Text(); strings.TrimSpace(s) != "" {
					f.setCert([]byte(s))
				}
			})
			show(func() bool { return f.cert != "" }, func() {
				IconButton{Icon: icons.Delete, Label: m.CertRemove(), Danger: true}.Show(func() {
					f.setCert(nil)
				})
			})
		})
	})
}

// certValidity says until when a certificate is valid.
func certValidity(m locales.Messages, ci keys.Cert, now time.Time) string {
	const layout = "2006-01-02 15:04"
	switch {
	case ci.Expired(now):
		return m.CertExpired(ci.Before().Local().Format(layout))
	case ci.Early(now):
		return m.CertNotYet(ci.After().Local().Format(layout))
	case ci.Forever():
		return m.CertForever()
	}
	return m.CertValidUntil(ci.Before().Local().Format(layout))
}

func (a *App) keyNotes(m locales.Messages, tok theme.Tokens, f *credForm) {
	note := func(s string) {
		ui.Text(s).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
	}
	anew(func() int {
		switch {
		case f.genKey != nil:
			return 1
		case f.keyFrom != "":
			return 2
		}
		return 0
	}, func(v int) {
		switch v {
		case 1: // f.genKey != nil
			note(m.KeyGenerated())
		case 2: // f.keyFrom != ""
			anew(func() string { return m.KeyFromFile(f.keyFrom) }, func(v string) {
				note(v)
			})
		}
	})
	show(func() bool { return f.keyData != nil && keys.IsPPK(f.keyData) }, func() {
		note(m.KeyPuttyConverted())
	})
	show(func() bool { return f.keyData != nil && f.preview.Encrypted }, func() {
		note(m.KeyEncrypted())
	})
}

// askDeleteCred opens the delete dialog of a credential.
func (a *App) askDeleteCred(m locales.Messages, id string) {
	a.credDelete, a.credDeleting = id, true
	if cr, ok := a.store.Credential(id); ok && cr.Kind == assets.CredOTP {
		a.rebindChoice = m.OtpDisableChoice()
	} else {
		a.rebindChoice = a.askLabel(m)
	}
	a.credEditing = false
	if f := a.credForm; f != nil {
		f.back = nil // the host editor behind it may name it
	}
}

// rebindChoices are what the hosts of a deleted credential may switch to.
func (a *App) rebindChoices(m locales.Messages, id string) []authChoice {
	if cr, ok := a.store.Credential(id); ok && cr.Kind == assets.CredOTP {
		out := []authChoice{{label: m.OtpDisableChoice()}}
		for _, c := range a.store.Credentials() {
			if c.Kind == assets.CredOTP && c.ID != id {
				out = append(out, authChoice{label: c.Name, cred: c.ID})
			}
		}
		return out
	}
	var out []authChoice
	for _, ch := range a.authChoices(m) {
		if ch.cred != id {
			out = append(out, ch)
		}
	}
	return out
}

func (a *App) credDeleteView(m locales.Messages) {
	show(func() bool { return a.credDeleting }, func() {
		id := func() string { return a.credDelete }
		cr := func() assets.Credential { v, _ := a.store.Credential(id()); return v }
		ok := func() bool { _, v := a.store.Credential(id()); return v }
		when(func() bool { return !ok() }, func() { a.credDeleting = false })
		show(ok, func() {
			users := func() []assets.Host { return a.store.CredentialUsers(id()) }
			show(func() bool { return len(users()) == 0 }, func() {
				confirm(&a.credDeleting, func() string { return m.DeleteCredential() }, func() string { return m.DeleteCredentialConfirm(cr().Name) }, m.Cancel(), m.Delete(), func() {
					a.runSecretAction(func() error { return a.DeleteCredential(id(), nil) }, func(err error) { a.toastError(a.inUseText(m, err)) })
				})
			}, func() {
				tok := currentTokens()
				modal(&a.credDeleting, func(panel ui.Element) {
					sheet(panel, tok)
					ui.Column().Style(style.Gap(16), style.Width(440)).Children(func() {
						sheetTitle(m.DeleteCredential())
						ui.Text(val(func() string { return m.DeleteCredentialInUse(cr().Name, hostNames(users())) })).Style(style.FontSize(theme.Body))
						choices := func() []authChoice { return a.rebindChoices(m, id()) }
						labels := func() []string {
							var labels []string
							for _, ch := range choices() {
								labels = append(labels, ch.label)
							}
							return labels
						}
						ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
							ui.Text(m.RebindTo()).Style(style.FontSize(theme.Body))
							anewValue(labels, func(v []string) {
								formSelect(&a.rebindChoice, labels()).Label(m.RebindTo()).Style(style.Width(240))
							})
						})
						ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(tok.Line))
						ui.Row().Style(style.Gap(8)).Children(func() {
							ui.Spacer()
							pill(m.Cancel(), false, false, false, func() {
								a.credDeleting = false
							})
							pill(m.RebindAndDelete(), false, true, false, func() {
								for _, ch := range choices() {
									if ch.label == a.rebindChoice {
										a.runSecretAction(func() error { return a.DeleteCredential(id(), &ch) }, func(err error) { a.toastError(a.inUseText(m, err)) })
										break
									}
								}
								a.credDeleting = false
							})
						})
					})
				})
			})
		})
	})
}

// credentialsSection lists the credentials in Settings.
func (a *App) credentialsSection(m locales.Messages, tok theme.Tokens) {
	a.settingsSection(tok, nil, "", func(g *settingsGroup) {
		crs := func() []assets.Credential { return a.store.Credentials() }
		show(func() bool { return len(crs()) == 0 }, func() {
			g.row(m.NoCredentials(), "", func() {})
		})
		rows(crs, func(_ int, cr assets.Credential) {
			note := func() string {
				note := m.CredKindPassword()
				switch cr.Kind {
				case assets.CredKey:
					note = m.KeyInfo(cr.KeyType, cr.Fingerprint)
				case assets.CredOTP:
					note = m.CredKindOTP()
				}
				if hs := a.store.CredentialUsers(cr.ID); len(hs) > 0 {
					note += " — " + m.CredUsedBy(hostNames(hs))
				}
				return note
			}
			g.liveRow(cr.Name, note, func() {
				iconButton(icons.Edit, m.Edit(), func() {
					a.openCredForm(&cr, nil)
				})
				iconButton(icons.Delete, m.Delete(), func() {
					a.askDeleteCred(m, cr.ID)
				})
			})
		})
		g.row("", "", func() {
			pill(m.NewCredential(), false, false, false, func() {
				a.openCredForm(nil, nil)
			})
		})
	})
}
