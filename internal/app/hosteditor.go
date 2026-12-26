package app

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/keys"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/internal/vt"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// hostForm keeps the editor fields and unsaved host-owned secrets in memory.
type hostForm struct {
	isNew               bool
	orig                assets.Host
	name, address, port string
	user, group         string
	newGroup            string
	addingGroup         bool
	// icon and color are the host's look as chosen (Host.Icon and
	// Host.Color), "" for those picked from the address; emoji is the
	// icon field's text
	icon, color, emoji string
	// auth is the label chosen in the auth select (see authChoices),
	// "" until the editor first shows
	secret    credForm
	auth      string
	favorite  bool
	cwdFollow bool
	// keyPassword logs in with a saved password after the key, for a
	// server that wants both; keyPasswordSaved is whether the host
	// already keeps one (see hostSecretChanges)
	keyPassword, keyPasswordSaved bool
	// otpEnabled and otp configure automatic TOTP verification for SSH.
	otpEnabled bool
	otp        string
	// metricsIdx is 0 follow, 1 on, 2 off.
	metricsIdx int
	// exitCloseIdx is the host's exit choice, in hostExitCloseModes.
	exitCloseIdx int
	// antiIdleIdx is the host's anti-idle choice, in hostAntiIdleModes;
	// antiIdleSecs and antiIdleSend its interval and input as typed, ""
	// the setting's.
	antiIdleIdx                int
	antiIdleSecs, antiIdleSend string
	// proxy is the ID chosen in the proxy select ("" none); jumps the
	// jump chain's host IDs, first hop first; jumpPick the ID chosen to add
	proxy    string
	jumps    []string
	jumpPick string
	netOpen  bool
	// termDir, remoteDir and localDir are the host's default folders
	// (Host.TerminalDir, RemoteDir, LocalDir); dirsOpen shows them.
	termDir, remoteDir, localDir string
	dirsOpen                     bool
	// tmux is the tmux session the host's terminals attach to (Host.Tmux)
	tmux string
	// startup is the commands the host's terminals type as their shell
	// starts (Host.Startup), startupOrig those it had; startupGen renews
	// the field once a snippet is added to it, startupPick the snippet
	// select's label
	startup, startupOrig string
	startupGen           int
	startupPick          string
	// preConnect is the command this computer runs before the host is
	// dialed (Host.PreConnect), preConnectOrig the one it had;
	// preConnectTimeout its time in seconds as typed, "" the default
	preConnect, preConnectOrig string
	preConnectTimeout          string
	// connectTimeout is how long, in seconds as typed, dialing an SSH or
	// Telnet host may take (Host.ConnectTimeout), "" the default
	connectTimeout string
	// encoding is the output encoding of the host's new terminals
	// (Host.Encoding)
	encoding vt.OutputEncoding
	// term is the TERM of the host's new terminals (Host.Term), ""
	// the setting's; termCustom edits it as text rather than a preset.
	term       string
	termCustom bool
	// sessionLog logs the host's terminals as they connect
	// (Host.SessionLog)
	sessionLog bool
	// sftpSudo runs the host's SFTP through sudo (Host.SFTPSudo)
	sftpSudo bool
	// fileProtoIdx is the host's files protocol (Host.FileProtocol), in
	// fileProtocols
	fileProtoIdx int
	// transfers lets the host's terminals take ZMODEM and trzsz
	// transfers (not Host.TransfersOff)
	transfers bool
	// osc52 is the override's label once Advanced is open; osc52Code is
	// the saved policy ("", allow, ask, deny), so a save before that
	// keeps it. advOpen shows Advanced.
	osc52, osc52Code string
	advOpen          bool
	err              string
	// AI permission override. aiIdx 0 inherits. fullOK is set once the
	// full-access sheet has been confirmed for this edit.
	aiIdx, aiPrev int
	roots, sens   string
	aiOpen        bool
	fullOK        bool
	// promote is the temporary host being saved, whose panes then show
	// the new host
	promote string
	// from is the host a new one is cloned from, whose saved secrets it
	// copies unless replaced
	from string
	streamForm
	rdpForm
	renewalForm
	pathForm
}

// authChoice is one option of the editor's auth select.
type authChoice struct {
	label  string
	method assets.AuthMethod
	cred   string
}

// askLabel names the ask login: it tries the keys of this computer first
// when the setting allows.
func (a *App) askLabel(m locales.Messages) string {
	if a.lkOn.Load() {
		return m.AuthAuto()
	}
	return m.AuthAsk()
}

// authChoices are the editor's ways to log in: asking each time, the
// SSH agent, then every credential.
func (a *App) authChoices(m locales.Messages) []authChoice {
	out := []authChoice{{a.askLabel(m), assets.AuthAsk, ""}, {m.AuthAgent(), assets.AuthAgent, ""}}
	for _, cr := range a.store.Credentials() {
		if cr.Kind == assets.CredOTP {
			continue
		}
		kind := m.CredKindPassword()
		if cr.Kind == assets.CredKey {
			kind = m.CredKindKey()
		}
		out = append(out, authChoice{cr.Name + " · " + kind, assets.AuthCredential, cr.ID})
	}
	return out
}

// otpChoices lists saved OTP credentials available for SSH auto-verification.
func (a *App) otpChoices() []assets.Credential {
	var out []assets.Credential
	for _, cr := range a.store.Credentials() {
		if cr.Kind == assets.CredOTP {
			out = append(out, cr)
		}
	}
	return out
}

// otpLabel returns the display name of h's selected OTP credential, or "".
func (a *App) otpLabel(h assets.Host) string {
	if h.OTPID == "" {
		return ""
	}
	if cr, ok := a.store.Credential(h.OTPID); ok && cr.Kind == assets.CredOTP {
		return cr.Name
	}
	return ""
}

func (a *App) authLabel(m locales.Messages, h assets.Host) string {
	choices := a.protoAuthChoices(m, h.Protocol)
	for _, ch := range choices {
		if ch.method == h.Auth && ch.cred == h.CredentialID {
			return ch.label
		}
	}
	if !h.SSH() {
		return choices[0].label
	}
	return a.askLabel(m)
}

func (a *App) openEditor(h *assets.Host) {
	if h != nil && (h.Auth == assets.AuthKey || h.SSH() && (h.Startup || h.PreConnect)) && !a.unlocked() {
		a.withSecrets(func() { a.openEditor(h) })
		return
	}

	f := &hostForm{isNew: h == nil, port: "22", cwdFollow: true, encoding: vt.EncodingUTF8, transfers: true}
	f.loadStream(h)
	f.loadRDP(h)
	f.loadRenewal(h, time.Now())
	if h != nil {
		f.orig = *h
		f.transfers = !h.TransfersOff
		f.name, f.address, f.port = h.Name, h.Address, strconv.Itoa(h.Port)
		f.user, f.group, f.favorite, f.cwdFollow = h.User, h.Group, h.Favorite, h.CwdFollow
		f.icon, f.color = h.Icon, h.Color
		if !strings.HasPrefix(h.Icon, assets.IconPrefix) {
			f.emoji = h.Icon
		}
		f.metricsIdx = metricsIndex(h.Metrics)
		f.exitCloseIdx = exitCloseIndex(h.ExitClose)
		f.loadAntiIdle(*h)
		f.jumps = slices.Clone(h.JumpChain)
		f.proxy = h.ProxyID
		if h.ConnectTimeout > 0 {
			f.connectTimeout = strconv.Itoa(h.ConnectTimeout)
		}
		f.netOpen = f.proxy != "" || len(f.jumps) > 0 || f.connectTimeout != ""
		f.termDir, f.remoteDir, f.localDir = h.TerminalDir, h.RemoteDir, h.LocalDir
		f.loadPaths(h.PathFavorites)
		f.tmux = h.Tmux
		if h.SSH() && h.Startup {
			if data, err := a.kc.Get(keychain.HostStartup(h.ID)); err == nil {
				f.startup = string(data)
				clear(data)
			} else if !errors.Is(err, keychain.ErrNotFound) {
				f.err = secretStoreErrorText(locales.In(a.settings.Language), err)
			}
			f.startupOrig = f.startup
		}
		if h.SSH() && h.PreConnect {
			if data, err := a.kc.Get(keychain.HostPreConnect(h.ID)); err == nil {
				f.preConnect = string(data)
				clear(data)
			} else if !errors.Is(err, keychain.ErrNotFound) {
				f.err = secretStoreErrorText(locales.In(a.settings.Language), err)
			}
			f.preConnectOrig = f.preConnect
			if h.PreConnectTimeout > 0 {
				f.preConnectTimeout = strconv.Itoa(h.PreConnectTimeout)
			}
			f.netOpen = true
		}
		f.sessionLog = h.SessionLog
		f.sftpSudo = h.SFTPSudo
		f.fileProtoIdx = max(slices.Index(fileProtocols, h.FileProtocol), 0)
		if e := vt.OutputEncoding(h.Encoding); slices.Contains(vt.OutputEncodings(), e) {
			f.encoding = e
		}
		f.term = h.Term
		f.termCustom = h.Term != "" && !slices.Contains(termPresets, h.Term)
		f.dirsOpen = f.termDir != "" || f.remoteDir != "" || f.localDir != ""
		f.osc52Code = h.OSC52
		f.advOpen = h.OSC52 != ""
		f.aiIdx = hostModeIndex(h.AIPolicy.Mode)
		f.aiPrev = f.aiIdx
		f.roots = strings.Join(h.AIPolicy.WritableRoots, "\n")
		f.sens = strings.Join(h.AIPolicy.Sensitive, "\n")
		f.aiOpen = h.AIPolicy.Mode != "" || f.roots != "" || f.sens != ""
		if h.SSH() && h.OTPID != "" {
			f.otpEnabled = true
			f.otp = a.otpLabel(*h)
		}
	}
	f.secret.isNew = true
	if h != nil {
		f.secret.isNew = h.Auth != assets.AuthPassword && h.Auth != assets.AuthKey
		f.secret.askPass = h.AskPassphrase
		if h.Auth == assets.AuthKey {
			f.secret.loadCert(h.Certificate)
			if data, err := a.kc.Get(keychain.Host(h.ID, keychain.PrivateKey)); err == nil {
				k, kerr := keys.Import(data, nil)
				if kerr != nil && !errors.Is(kerr, keys.ErrPassphraseNeeded) {
					f.err = keyError(locales.In(a.settings.Language), kerr)
				}
				f.secret.orig = assets.Credential{Kind: assets.CredKey, KeyType: k.Type(), Fingerprint: k.Fingerprint(), Encrypted: k.Encrypted}
			} else if !errors.Is(err, keychain.ErrNotFound) {
				f.err = secretStoreErrorText(locales.In(a.settings.Language), err)
			}
			if saved, err := a.kc.Exists(keychain.Host(h.ID, keychain.Password)); err == nil {
				f.keyPassword, f.keyPasswordSaved = saved, saved
			} else if f.err == "" {
				f.err = secretStoreErrorText(locales.In(a.settings.Language), err)
			}
		}
	}
	if h != nil && a.editPaths == h.ID && h.ID != "" {
		f.pathsOpen, f.pathsShow = true, true
	}
	a.editPaths = ""
	a.form, a.editing = f, true
}

// openClone opens the editor on a new host with h's settings and saved
// secrets, as a start for a similar one.
func (a *App) openClone(h assets.Host) {
	if (h.Auth == assets.AuthPassword || h.Auth == assets.AuthKey || h.SSH() && (h.Startup || h.PreConnect)) && !a.unlocked() {
		a.withSecrets(func() { a.openClone(h) })
		return
	}
	a.openEditor(&h)
	f := a.form
	f.isNew, f.from = true, h.ID
	f.orig.ID, f.orig.Created, f.orig.Updated = "", time.Time{}, time.Time{}
}

func osc52Choices(m locales.Messages) (labels, codes []string) {
	return []string{m.Osc52Follow(), m.Osc52Allow(), m.Osc52Ask(), m.Osc52Deny()},
		[]string{"", settings.OSC52Allow, settings.OSC52Ask, settings.OSC52Deny}
}

// syncOSC52Label makes the select's label match the saved code, and
// remembers a label the user already picked so a language change keeps it.
func syncOSC52Label(m locales.Messages, f *hostForm) []string {
	labels, codes := osc52Choices(m)
	if i := slices.Index(labels, f.osc52); i >= 0 {
		f.osc52Code = codes[i]
		return labels
	}
	f.osc52 = labels[0]
	for i, code := range codes {
		if code == f.osc52Code {
			f.osc52 = labels[i]
		}
	}
	return labels
}

// osc52CodeFrom is the policy to save: the label when Advanced has shown
// it, otherwise the code the host already had.
func osc52CodeFrom(m locales.Messages, f *hostForm) string {
	labels, codes := osc52Choices(m)
	if i := slices.Index(labels, f.osc52); i >= 0 {
		return codes[i]
	}
	return f.osc52Code
}

// fieldError is a host field's problem in the user's language.
func fieldError(m locales.Messages, err error) string {
	var fe *assets.FieldError
	if !errors.As(err, &fe) {
		return m.ErrGeneric(secretStoreErrorText(m, err))
	}
	label := map[string]string{"name": m.FieldName(), "address": m.FieldHost(), "port": m.FieldPort(),
		"user": m.FieldUser(), "auth": m.FieldAuth(), "credential": m.FieldAuth(), "otp": m.FieldOTP(), "device": m.FieldDevice(),
		"adbDevice": m.FieldAdbDevice()}[fe.Field]
	switch {
	case fe.Field == "port":
		return m.InvalidPort()
	case fe.Field == "serial":
		return m.InvalidSerialSettings()
	case fe.Field == "width" || fe.Field == "height":
		return m.RdpInvalidSize()
	case fe.Field == "term":
		return m.TermTypeInvalid()
	case fe.Field == "startup":
		return m.StartupInvalid()
	case fe.Field == "pathFavorites" && fe.Reason == "taken":
		return m.PathFavoriteDuplicate()
	case fe.Field == "pathFavorites" && fe.Reason == "too many":
		return m.PathFavoritesTooMany(strconv.Itoa(assets.PathFavoritesMax))
	case fe.Field == "pathFavorites":
		return m.PathFavoriteInvalid()
	case fe.Field == "preConnect":
		return m.PreConnectInvalid()
	case fe.Field == "jump" && fe.Reason == "not ssh":
		return m.JumpNotSSH()
	case fe.Field == "host" && fe.Reason == "not ssh":
		return m.ForwardNotSSH()
	case fe.Field == "credential" && fe.Reason == "password only":
		return m.CredentialPasswordOnly()
	case fe.Field == "kind" && fe.Reason == "password only":
		return m.CredentialKeepPassword()
	case fe.Field == "credential" && fe.Reason == "otp not login":
		return m.CredentialNotLogin()
	case fe.Field == "kind" && fe.Reason == "login in use":
		return m.CredentialKeepLogin()
	case fe.Field == "kind" && fe.Reason == "otp in use":
		return m.CredentialKeepOTP()
	case fe.Field == "otp":
		return m.OtpRequired()
	}
	if fe.Reason == "taken" {
		return m.NameTaken()
	}
	return m.RequiredField(label)
}

// SaveForm validates the editor and saves the host.
func (a *App) SaveForm(m locales.Messages) bool {
	f := a.form
	if f == nil {
		return false
	}
	if f.addingGroup && !a.addHostGroup(m, f) {
		return false
	}
	// A serial host has no port: its line is its address. An ADB host's
	// device names its port, if it has one.
	port, err := 0, error(nil)
	if p := f.protocol(); p != assets.ProtoSerial && p != assets.ProtoADB {
		port, err = strconv.Atoi(strings.TrimSpace(f.port))
		if err != nil || port < 1 || port > 65535 {
			f.err = m.InvalidPort()
			return false
		}
	}
	h := f.orig
	h.Name, h.Address, h.Port, h.User, h.Group = f.name, f.address, port, f.user, f.group
	h.Favorite, h.CwdFollow, h.Metrics = f.favorite, f.cwdFollow, metricsMode(f.metricsIdx)
	h.ExitClose = exitCloseModeAt(f.exitCloseIdx)
	h.Icon, h.Color = f.icon, f.color
	f.applyStream(&h)
	if !f.applyRDP(&h) {
		f.err = m.RdpInvalidSize()
		return false
	}
	f.applyRenewal(&h)
	if f.auth == "" {
		f.auth = a.authLabel(m, h)
	}
	h.Auth, h.CredentialID = assets.AuthAsk, ""
	if !h.SSH() {
		h.Auth = assets.AuthNone
	}
	for _, ch := range a.protoAuthChoices(m, h.Protocol) {
		if ch.label == f.auth {
			h.Auth, h.CredentialID = ch.method, ch.cred
		}
	}
	h.OTPID = ""
	if h.SSH() && f.otpEnabled {
		for _, cr := range a.otpChoices() {
			if cr.Name == f.otp {
				h.OTPID = cr.ID
				break
			}
		}
		if h.OTPID == "" {
			f.err = m.OtpRequired()
			return false
		}
	}
	h.ProxyID = f.proxy
	h.JumpChain = slices.Clone(f.jumps)
	h.TerminalDir, h.RemoteDir, h.LocalDir = f.termDir, f.remoteDir, f.localDir
	h.PathFavorites = f.pathFavorites()
	h.Tmux = strings.TrimSpace(f.tmux)
	h.Encoding = string(f.encoding)
	h.Term = f.term
	h.SessionLog = f.sessionLog
	h.SFTPSudo = f.sftpSudo
	h.FileProtocol = fileProtocols[f.fileProtoIdx]
	h.TransfersOff = !f.transfers
	if h.SSH() && h.Tmux != "" && !session.TmuxNameOK(h.Tmux) {
		f.err = m.TmuxNameInvalid()
		return false
	}
	if h.SSH() {
		if err := assets.ValidateStartup(f.startup); err != nil {
			f.err = fieldError(m, err)
			return false
		}
	}
	h.Startup = startupText(f) != ""
	if h.SSH() {
		if err := assets.ValidatePreConnect(f.preConnect); err != nil {
			f.err, f.netOpen = fieldError(m, err), true
			return false
		}
	}
	h.PreConnect, h.PreConnectTimeout = h.SSH() && preConnectText(f) != "", 0
	if t := strings.TrimSpace(f.preConnectTimeout); h.PreConnect && t != "" {
		n, err := strconv.Atoi(t)
		if err != nil || n < 1 || n > assets.PreConnectMaxTimeout {
			f.err, f.netOpen = m.PreConnectTimeoutInvalid(strconv.Itoa(assets.PreConnectMaxTimeout)), true
			return false
		}
		h.PreConnectTimeout = n
	}
	h.ConnectTimeout = 0
	if t := strings.TrimSpace(f.connectTimeout); (h.SSH() || h.Protocol == assets.ProtoTelnet) && t != "" {
		n, err := strconv.Atoi(t)
		if err != nil || n < 1 || n > assets.ConnectMaxTimeout {
			f.err, f.netOpen = m.ConnectTimeoutInvalid(strconv.Itoa(assets.ConnectMaxTimeout)), true
			return false
		}
		h.ConnectTimeout = n
	}
	if msg := f.applyAntiIdle(m, &h); msg != "" {
		f.err = msg
		return false
	}
	h.OSC52 = osc52CodeFrom(m, f)
	mode := ""
	if f.aiIdx >= 0 && f.aiIdx < 4 {
		mode = []string{"", "ask", "review", "full"}[f.aiIdx]
	}
	if mode == "full" && f.orig.AIPolicy.Mode != "full" && !f.fullOK {
		a.openFull("host", 0)
		return false
	}
	h.AIPolicy.Mode = mode
	h.AIPolicy.WritableRoots = linesOf(f.roots)
	h.AIPolicy.Sensitive = linesOf(f.sens)
	h.Certificate = f.secret.cert
	if h.Auth == assets.AuthKey && f.secret.certProblem() != nil {
		f.err = m.ErrCertMismatch()
		return false
	}
	h.Normalize()
	if err := h.Validate(); err != nil {
		f.err = fieldError(m, err)
		return false
	}
	if !a.unlocked() && hostFormNeedsSecrets(f, h) {
		draft := a.form
		a.withSecrets(func() {
			if a.form == draft {
				a.SaveForm(m)
			}
		})
		return false
	}
	h, err = a.saveHostForm(m, f, h)
	if errors.Is(err, assets.ErrJumpLoop) {
		f.err, f.netOpen = m.ErrJumpLoop(), true
		return false
	}
	if errors.Is(err, errCostAsked) {
		return false
	}
	if err != nil {
		f.err = fieldError(m, err)
		return false
	}
	for _, c := range a.conns {
		if c.host.ID == h.ID {
			a.invalidateAI(c)
			a.refreshMode(c)
			a.applyIdleSend(c)
		}
	}
	if f.promote != "" {
		a.promote(f.promote, h)
	}
	a.selected = h.ID
	a.form, a.editing = nil, false
	return true
}

// DeleteHost removes a host, unless other hosts jump through it or
// forwards use it (an *assets.InUseError naming them).
func (a *App) DeleteHost(id string) error {
	if err := a.deleteHostSecrets(id); err != nil {
		return err
	}
	if err := a.deleteHostChats(id); err != nil {
		return err
	}
	delete(a.chatList, id)
	a.mu.Lock()
	delete(a.typed, "ask/"+id)
	a.mu.Unlock()
	a.lk.ForgetHost(id)
	a.dropMCPHost(id)
	if a.selectedHost() == "" {
		a.selected = ""
	}
	return nil
}

// inUseText says what still uses an entry that cannot be deleted.
func (a *App) inUseText(m locales.Messages, err error) string {
	var iu *assets.InUseError
	var kd *keychainDeleteError
	if errors.As(err, &kd) {
		return m.ErrKeychainDelete(secretStoreErrorText(m, kd.err))
	}
	if !errors.As(err, &iu) {
		return m.ErrGeneric(err.Error())
	}
	var names []string
	for _, id := range iu.Hosts {
		if h, ok := a.store.Get(id); ok {
			id = h.Label()
		}
		names = append(names, id)
	}
	for _, id := range iu.Forwards {
		if f, ok := a.store.Forward(id); ok {
			id = f.Label()
		}
		names = append(names, id)
	}
	return m.InUse(strings.Join(names, ", "))
}

func (a *App) editorView(m locales.Messages) {
	show(func() bool { return a.form != nil }, func() {
		anew(func() *hostForm { return a.form }, func(f *hostForm) {
			tok := currentTokens()
			modal(&a.editing, func(panel ui.Element) {
				sheet(panel, tok)
				// The form scrolls between the title and the buttons when the
				// window is too short for it.
				ui.Column().Style(style.Gap(18), style.Width(560), style.Shrink(1), style.MinHeight(0)).Children(func() {
					title := func() string {
						title := m.EditHost()
						switch {
						case f.promote != "":
							title = m.SaveAsHost()
						case f.isNew:
							title = m.NewHost()
						}
						return title
					}
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						name := func() string {
							name := f.name
							if name == "" {
								name = f.address
							}
							return name
						}
						anewValue(func() assets.Host { return f.look() }, func(v assets.Host) {
							hostAvatar(tok, v, 36)
						})
						ui.Column().Style(style.Gap(1), style.Shrink(1)).Children(func() {
							anew(title, func(v string) {
								sheetTitle(v)
							})
							show(func() bool { return name() != "" }, func() {
								ui.Text(val(name)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true))
							})
						})
					})
					sheetScroll(ui.ScrollView().Key("f:scroll").Style(style.Shrink(1), style.MinHeight(0))).Children(func() {
						sideForm(func() {
							sideField(m.FieldName(), func() {
								in := formTextInput(&f.name).Placeholder("web-01").Label(m.FieldName()).AutoFocus()
								if !f.addingGroup {
									a.editorHold.apply(f, in)
								}
							})
							a.protocolField(m, f)
							proto := func() assets.Protocol { return f.protocol() }
							show(func() bool { return proto() == assets.ProtoTelnet }, func() {
								sideField("", func() {
									notice("f:plain", icons.Warning, tok.Warning, m.TelnetPlaintext())
								})
							})
							show(func() bool { return proto() == assets.ProtoRDP }, func() {
								sideField("", func() {
									ui.Text(m.RdpHostHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
								})
							})
							show(func() bool { return proto() == assets.ProtoADB }, func() {
								sideField("", func() {
									ui.Text(m.AdbHostHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
								})
							})
							// An Android device's shell is reached through the adb
							// server: no user, login or network of its own.
							isADB := func() bool { return proto() == assets.ProtoADB }
							anew(func() int {
								switch proto() {
								case assets.ProtoSerial:
									return 1
								case assets.ProtoADB:
									return 2
								default:
									return 3
								}
							}, func(v int) {
								switch v {
								case 1: // assets.ProtoSerial
									a.serialFields(m, tok, f)
								case 2: // assets.ProtoADB
									a.adbFields(m, tok, f)
								case 3: //
									sideField(m.FieldHost(), func() {
										formTextInput(&f.address).Placeholder("example.com")
									})
									sideField(m.FieldPort(), func() {
										formTextInput(&f.port).Style(style.Width(90))
									})
								}
							})
							userHint := func() string {
								userHint := "root"
								if proto() == assets.ProtoRDP {
									userHint = "Administrator"
								}
								return userHint
							}
							show(func() bool { return !isADB() }, func() {
								sideField(m.FieldUser(), func() {
									formTextInput(&f.user).Placeholder(val(userHint))
								})
							})
							sideField(m.FieldGroup(), func() {
								a.hostGroupField(m, f)
							})
							sideField(m.FieldAppearance(), func() {
								a.lookFields(m, tok, &f.icon, &f.emoji, &f.color, m.AutoIcon(), m.AutoColor())
							})
							show(func() bool { return !isADB() }, func() {
								anew(proto, func(v assets.Protocol) {
									a.hostLoginFields(m, tok, f, v)
								})
							})
							show(func() bool { return proto() != assets.ProtoSerial && !isADB() }, func() {
								sideField("", func() {
									ui.Collapsible(m.Network(), bind(&f.netOpen), func() {
										a.networkFields(m, tok, f)
									}).Key("f:net")
								})
							})
							show(func() bool { return proto() == assets.ProtoSSH }, func() {
								sideField("", func() {
									ui.Collapsible(m.DefaultDirs(), bind(&f.dirsOpen), func() {
										a.dirFields(m, tok, f)
									}).Key("f:dirs")
								})
								sideField("", func() {
									sec := ui.Collapsible(m.PathFavorites(), bind(&f.pathsOpen), func() {
										a.pathFields(m, tok, f)
									}).Key("f:paths")
									when(func() bool { return f.pathsShow }, func() {
										sec.ScrollIntoView(ui.ScrollIntoViewOptions{})
										f.pathsShow = false
									})
								})
								fileProtocolField(m, tok, f)
								show(func() bool { return fileProtocols[f.fileProtoIdx] != assets.FileSCP }, func() {
									sftpSudoField(m, tok, f)
								})
								sideField(m.TmuxAutoAttach(), func() {
									ui.Column().Style(style.Gap(4), style.Width(style.Fill)).Children(func() {
										formTextInput(&f.tmux).Placeholder(m.TmuxAutoAttachPlaceholder()).Label(m.TmuxAutoAttach()).Style(style.Width(style.Fill))
										ui.Text(m.TmuxAutoAttachHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
									})
								})
								a.startupField(m, tok, f)
								sideField(m.MetricsBar(), func() {
									ui.Column().Style(style.Gap(4)).Children(func() {
										formSegmented(&f.metricsIdx, val(func() bool { return !a.settings.MetricsEnabled }), m.MetricsFollow(), m.MetricsHostOn(), m.MetricsHostOff()).Label(m.MetricsBar())
										show(func() bool { return !a.settings.MetricsEnabled }, func() {
											ui.Text(m.MetricsDisabledGlobally()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
										})
									})
								})
								exitCloseField(m, f)
								a.antiIdleField(m, tok, f)
							}, func() {
								show(func() bool { return proto() == assets.ProtoRDP }, func() {
									a.rdpFields(m, tok, f)
								}, func() {
									show(func() bool { return !isADB() }, func() {
										a.streamTermFields(m, tok, f)
										show(func() bool { return proto() == assets.ProtoTelnet }, func() {
											a.antiIdleField(m, tok, f)
										})
									})
								})
							})
							show(func() bool { return proto() != assets.ProtoRDP }, func() {
								encodingField(m, tok, f)
								show(func() bool { return f.protocol() != assets.ProtoSerial }, func() {
									a.termTypeField(m, tok, f)
								})
								sessionLogField(m, tok, f)
								a.transfersField(m, tok, f)
							})
							sideField("", func() {
								ui.Collapsible(m.RenewalSection(), bind(&f.renewOpen), func() {
									a.renewalFields(m, tok, f)
								}).Key("f:renewal")
							})
							show(func() bool { return proto() != assets.ProtoRDP }, func() {
								sideField("", func() {
									ui.Collapsible(m.Advanced(), bind(&f.advOpen), func() {
										labels := func() []string { return syncOSC52Label(m, f) }
										ui.Column().Style(style.Gap(6), style.Width(style.Fill), style.Margin(8, 0, 0, 0)).Children(func() {
											ui.Text(m.Osc52Title()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
											anewValue(labels, func(v []string) {
												formSelect(&f.osc52, labels()).Label(m.Osc52Title()).Style(style.Width(style.Fill))
											})
										})
									}).Key("f:adv")
								})
								sideField("", func() {
									anew(func() bool { return proto() == assets.ProtoSSH }, func(v bool) {
										a.aiHostFields(m, tok, f, v)
									})
								})
							})
							sideField("", func() {
								ui.Column().Style(style.Gap(6)).Children(func() {
									show(func() bool { return proto() == assets.ProtoSSH }, func() {
										formCheckbox(&f.cwdFollow, m.CwdFollow())
										ui.Text(m.HostCwdFollowHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
									})
									formCheckbox(&f.favorite, m.Favorite())
								})
							})
						})
					})
					show(func() bool { return f.err != "" }, func() {
						ui.Text(val(func() string { return f.err })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
					})
					ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(tok.Line))
					ui.Row().Style(style.Gap(8)).Children(func() {
						show(func() bool { return !f.isNew }, func() {
							pill(m.Delete(), false, true, false, func() {
								a.deleteID, a.deleting = f.orig.ID, true
								a.editing = false
							})
						})
						ui.Spacer()
						pill(m.Cancel(), false, false, false, func() {
							a.editing = false
						})
						pill(m.Save(), true, false, false, func() {
							a.SaveForm(m)
						})
					})
				})
			})
			when(func() bool {
				return !a.editing && (a.credForm == nil || a.credForm.back != f) && !a.proxyKeeps(f) && !a.snippetVarsKeep(f)
			}, func() {
				a.form = nil
			})
		})
	})
	show(func() bool { return a.deleting }, func() {
		name := func() string {
			name := a.deleteID
			if h, ok := a.store.Get(a.deleteID); ok {
				name = h.Label()
			}
			return name
		}
		ask(&a.deleting, func() string { return m.DeleteHost() }, func() string { return m.DeleteHostConfirm(name()) }, ui.AlertButton{Label: m.Cancel()}, ui.AlertButton{Label: m.Delete(), OnClick: func() {
			id := a.deleteID
			a.runSecretAction(func() error { return a.DeleteHost(id) }, func(err error) { a.toastError(a.inUseText(m, err)) })
		}})
	})
}

// hostLoginFields are the editor's login: how the host of proto logs in,
// the secrets saved for it and what that login does.
func (a *App) hostLoginFields(m locales.Messages, tok theme.Tokens, f *hostForm, proto assets.Protocol) {
	sideField(m.FieldAuth(), func() {
		when(func() bool { return f.auth == "" }, func() {
			f.auth = a.authLabel(m, f.orig)
		})
		formSelectOrNew(&f.auth, func() []string {
			var labels []string
			for _, ch := range a.protoAuthChoices(m, proto) {
				labels = append(labels, ch.label)
			}
			return labels
		}, m.NewCredentialChoice(), func() {
			// The credential sheet replaces the editor, then comes back
			// with the new credential chosen.
			a.openCredForm(nil, f)
			a.editing = false
		}).Label(m.FieldAuth())
	})
	a.hostSecretFields(m, tok, f)
	if proto == assets.ProtoSSH {
		sideField(m.FieldOTP(), func() {
			formCheckbox(&f.otpEnabled, m.OtpEnableAuto())
		})
		show(func() bool { return f.otpEnabled }, func() {
			sideField("", func() {
				otps := func() []assets.Credential { return a.otpChoices() }
				when(func() bool { return f.otp == "" && len(otps()) > 0 }, func() {
					f.otp = otps()[0].Name
				})
				formSelectOrNew(&f.otp, func() []string {
					var labels []string
					for _, cr := range otps() {
						labels = append(labels, cr.Name)
					}
					return labels
				}, m.NewOTPChoice(), func() {
					a.openOTPForm(f)
					a.editing = false
				}).Label(m.FieldOTP())
			})
			sideField("", func() {
				ui.Text(m.OtpAutoHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
			})
		})
	}
	show(func() bool { return proto == assets.ProtoRDP && f.auth == m.AuthManual() }, func() {
		sideField("", func() {
			ui.Text(m.RdpManualLoginHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	}, func() {
		show(func() bool { return proto != assets.ProtoSSH && proto != assets.ProtoRDP && f.auth != m.AuthManual() }, func() {
			sideField("", func() {
				ui.Text(m.AutoLoginHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
			})
		})
	})
}

// networkFields are the editor's network section: the proxy of the first
// hop, and the jump hosts dialed through in order, which drag reorders.
func (a *App) networkFields(m locales.Messages, tok theme.Tokens, f *hostForm) {
	ui.Column().Style(style.Gap(10), style.Width(style.Fill), style.Margin(8, 0, 0, 0)).Children(func() {
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Text(m.FieldProxy()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.Width(92))
			a.proxySelect(m, &f.proxy, proxyPick{owner: f,
				leave: func() { a.editing = false },
				back: func(id string) {
					a.form, a.editing = f, true
					if id != "" {
						f.proxy = id
					}
				}}).Style(style.Grow(1))
		})
		show(func() bool {
			p := f.protocol()
			return p == assets.ProtoSSH || p == assets.ProtoTelnet
		}, func() {
			ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.Text(m.ConnectTimeout()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.Width(92))
				formTextInput(&f.connectTimeout).Placeholder(strconv.Itoa(int(session.DefaultTimeout / time.Second))).Label(m.ConnectTimeout()).Style(style.Grow(1))
			})
		})
		// Telnet goes through a proxy only: jump hosts are SSH. A remote
		// desktop is reached through them too.
		show(func() bool { p := f.protocol(); return p == assets.ProtoSSH || p == assets.ProtoRDP }, func() {
			ui.Text(m.FieldJumpHosts()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
			show(func() bool { return len(f.jumps) == 0 }, func() {
				ui.Text(m.NoJumpHosts()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
			}, func() {
				// More than five scroll, the remove buttons clear of the bar.
				end := func() float32 {
					end := float32(4)
					if len(f.jumps) > 5 {
						end += scrollGutter
					}
					return end
				}
				ui.List(val(func() []string { return f.jumps }), func(id string) string { return id }, func(id string, r ui.ListRow) {
					ui.Row().Style(style.Height(34), style.Gap(8), style.Align(style.Center), style.Width(style.Fill), style.Dynamic(val(func() style.Attr { return style.Padding(0, end(), 0, 8) }))).Children(func() {
						ui.Text(func() string { return strconv.Itoa(r.Index() + 1) }).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Width(14))
						tile(icons.JumpHost, tok.Tint(id), 20)
						ui.Text(val(func() string { return a.hostLabel(id) })).Style(style.FontSize(theme.Body), style.SingleLine(true), style.Grow(1), style.Shrink(1))
						iconButton(icons.Close, m.RemoveJumpHost(), func() {
							f.jumps = slices.DeleteFunc(slices.Clone(f.jumps), func(s string) bool { return s == id })
						})
					})
				}).RowLabel(func(id string) string { return a.hostLabel(id) }).Reorder(func(rows []int, to int) { f.moveJumps(rows, to); changes.Changed() }).Style(style.Width(style.Fill), style.Radius(theme.RadiusControl), style.BorderWidth(1), style.BorderColor(tok.Line), style.Background(tok.Fill), style.Dynamic(val(func() style.Attr { return style.Height(float32(34 * min(len(f.jumps), 5))) })))
			})
			ids := func() []string { _, v := a.hostChoices(); return v }
			pick := func() []string {
				pick := []string{""}
				for _, id := range ids() {
					if id != f.orig.ID && !slices.Contains(f.jumps, id) {
						pick = append(pick, id)
					}
				}
				return pick
			}
			show(func() bool { return len(pick()) > 1 }, func() {
				// It adds the host chosen, then shows the add prompt again.
				add := m.AddJumpHost()
				formSelectContent(&f.jumpPick, pick, a.hostSelectContent(add)).Label(add).Style(style.Width(style.Fill)).OnChange(func() {
					id := f.jumpPick
					f.jumpPick = ""
					if id != "" && slices.Contains(pick(), id) {
						f.jumps = append(slices.Clone(f.jumps), id)
					}
				})
			})
			show(func() bool { return f.protocol() == assets.ProtoSSH }, func() {
				a.preConnectFields(m, tok, f)
			})
		})
	})
}

// preConnectFields are the command this computer runs before the host
// is dialed, and how long it may run.
func (a *App) preConnectFields(m locales.Messages, tok theme.Tokens, f *hostForm) {
	ui.Text(m.PreConnectCommand()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
	formTextArea(&f.preConnect).Placeholder(m.PreConnectPlaceholder()).Label(m.PreConnectCommand()).Style(style.Width(style.Fill), style.Height(56), style.Dynamic(val(func() style.Attr { return style.Font(a.termFamily()) })))
	ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Text(m.PreConnectTimeout()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.Width(92))
		formTextInput(&f.preConnectTimeout).Placeholder(strconv.Itoa(int(session.PreConnectDefaultTimeout / time.Second))).Label(m.PreConnectTimeout()).Style(style.Grow(1))
	})
	ui.Text(m.PreConnectHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
}

// dirFields are the editor's default folders: where the host's terminal
// and the two sides of its Files panes start.
func (a *App) dirFields(m locales.Messages, tok theme.Tokens, f *hostForm) {
	ui.Column().Style(style.Gap(10), style.Width(style.Fill), style.Margin(8, 0, 0, 0)).Children(func() {
		rows(func() []struct {
			key   string
			label string
			hint  string
			value *string
		} {
			return []struct {
				key, label, hint string
				value            *string
			}{
				{"f:tdir", m.DefaultDirTerminal(), "~", &f.termDir},
				{"f:rdir", m.DefaultDirRemote(), "~", &f.remoteDir},
				{"f:ldir", m.DefaultDirLocal(), a.localHome(), &f.localDir},
			}
		}, func(_ int, d struct {
			key   string
			label string
			hint  string
			value *string
		}) {
			ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.Text(d.label).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.Width(92))
				formTextInput(d.value).Placeholder(d.hint).Label(d.label).Style(style.Grow(1))
			})
		})
		ui.Text(m.DefaultDirsHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
	})
}

// startupField is the commands the host's terminals type each time their
// shell starts, to which a saved snippet's body can be added.
func (a *App) startupField(m locales.Messages, tok theme.Tokens, f *hostForm) {
	sideField(m.StartupCommands(), func() {
		ui.Column().Style(style.Gap(6), style.Width(style.Fill)).Children(func() {
			formTextArea(&f.startup).Placeholder("source ~/.venv/bin/activate").Label(m.StartupCommands()).Style(style.Width(style.Fill), style.Height(72), style.Dynamic(val(func() style.Attr { return style.Font(a.termFamily()) })))
			show(func() bool {
				snippets := a.store.Snippets()
				return len(snippets) > 0
			}, func() {
				snippets := func() []assets.Snippet { return a.store.Snippets() }
				labels := func() []string {
					labels := []string{m.StartupFromSnippet()}
					for _, n := range snippets() {
						label := n.Name
						if n.Group != "" {
							label = n.Group + " / " + n.Name
						}
						labels = append(labels, label)
					}
					return labels
				}
				linked(&f.startupPick, func() string { return m.StartupFromSnippet() })
				formSelect(&f.startupPick, labels()).Label(m.StartupFromSnippet()).Style(style.Width(style.Fill)).OnChange(func() {
					if i := slices.Index(labels()[1:], f.startupPick); i >= 0 {
						a.addStartupSnippet(m, f, snippets()[i].ID)
					}
					f.startupPick = m.StartupFromSnippet()
				})
			})
			ui.Text(m.StartupCommandsHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	})
}

// addStartupSnippet adds the body of the snippet of id to the editor's
// startup commands, a copy that later edits of the snippet leave alone.
func (a *App) addStartupSnippet(m locales.Messages, f *hostForm, id string) {
	if !a.unlocked() {
		a.withSecrets(func() {
			if a.form == f {
				a.addStartupSnippet(m, f, id)
			}
		})
		return
	}
	n, ok := a.store.Snippet(id)
	body, err := a.snippetContent(id)
	if err != nil || !ok {
		f.err = m.StartupSnippetUnreadable()
		return
	}
	// The commands run with no one to ask, so the variables are filled in
	// as the snippet is added, in a sheet in place of the editor's.
	to := snippetVarsFor{submit: locales.Messages.SnippetVarsAdd, owner: f,
		leave: func() { a.editing = false },
		back:  func() { a.form, a.editing = f, true }}
	if err := a.fillSnippet(n.Name, body, to, func(text string) error {
		if strings.TrimSpace(f.startup) != "" {
			text = strings.TrimRight(f.startup, "\r\n") + "\n" + text
		}
		f.startup = text
		f.startupGen++
		return nil
	}); err != nil {
		f.err = m.StartupSnippetUnreadable()
	}
}

// startupText is the editor's startup commands as saved: one per line,
// without the blank lines.
func startupText(f *hostForm) string { return strings.Join(assets.StartupLines(f.startup), "\n") }

// startupChanges are what saving h does to its startup commands: write
// them when they are new or changed, delete them when they are gone.
func startupChanges(f *hostForm, h assets.Host) []keychain.Change {
	return commandChanges(keychain.HostStartup(h.ID), f.isNew, h.Startup, f.orig.Startup, startupText(f), f.startupOrig)
}

// preConnectText is the editor's pre-connect command as saved, without
// the blank lines.
func preConnectText(f *hostForm) string {
	return strings.Join(assets.StartupLines(f.preConnect), "\n")
}

// preConnectChanges are what saving h does to its pre-connect command.
func preConnectChanges(f *hostForm, h assets.Host) []keychain.Change {
	return commandChanges(keychain.HostPreConnect(h.ID), f.isNew, h.PreConnect, f.orig.PreConnect, preConnectText(f), f.preConnectOrig)
}

// commandChanges writes a host's commands, kept under key, when they are
// new or changed, and deletes them when they are gone.
func commandChanges(key string, isNew, now, before bool, text, orig string) []keychain.Change {
	switch {
	case now && (isNew || !before || text != strings.Join(assets.StartupLines(orig), "\n")):
		return []keychain.Change{{Key: key, Value: []byte(text)}}
	case !now && before && !isNew:
		return []keychain.Change{{Key: key, Delete: true}}
	}
	return nil
}

// encodingField is the output encoding the host's new terminals start
// with; each open terminal still switches its own.
func encodingField(m locales.Messages, tok theme.Tokens, f *hostForm) {
	sideField(m.TerminalEncoding(), func() {
		ui.Column().Style(style.Gap(4), style.Width(style.Fill)).Children(func() {
			encodings := vt.OutputEncodings()
			labels := make([]string, len(encodings))
			for i, e := range encodings {
				labels[i] = outputEncodingLabel(m, e)
			}
			var label string
			linked(&label, func() string {
				label := outputEncodingLabel(m, f.encoding)
				return label
			})
			formSelect(&label, labels).Label(m.TerminalEncoding()).Style(style.Width(style.Fill)).OnChange(func() {
				if i := slices.Index(labels, label); i >= 0 {
					f.encoding = encodings[i]
				}
			})
			ui.Text(m.TerminalEncodingHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	})
}

// fileProtocols are the choices of fileProtocolField, in order.
var fileProtocols = []assets.FileProtocol{assets.FileAuto, assets.FileSFTP, assets.FileSCP}

// fileProtocolField is how the host's files panes reach its files.
func fileProtocolField(m locales.Messages, tok theme.Tokens, f *hostForm) {
	sideField(m.FileProtocol(), func() {
		ui.Column().Style(style.Gap(4), style.Width(style.Fill)).Children(func() {
			formSegmented(&f.fileProtoIdx, false, m.FileProtocolAuto(), "SFTP", "SCP").Label(m.FileProtocol())
			hint := func() string {
				return []string{m.FileProtocolAutoHint(), m.FileProtocolSftpHint(), m.FileProtocolScpHint()}[f.fileProtoIdx]
			}
			ui.Text(val(hint)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	})
}

// sftpSudoField is whether the host's files panes open the files as
// root, through sudo.
func sftpSudoField(m locales.Messages, tok theme.Tokens, f *hostForm) {
	sideField(m.SftpSudo(), func() {
		ui.Column().Style(style.Gap(4), style.Width(style.Fill)).Children(func() {
			formCheckbox(&f.sftpSudo, m.SftpSudoOn())
			ui.Text(m.SftpSudoHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	})
}

// sessionLogField is whether the host's terminals are logged as they
// connect.
func sessionLogField(m locales.Messages, tok theme.Tokens, f *hostForm) {
	sideField(m.SessionLogs(), func() {
		ui.Column().Style(style.Gap(4), style.Width(style.Fill)).Children(func() {
			formCheckbox(&f.sessionLog, m.LogAuto())
			ui.Text(m.LogAutoHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	})
}

// transfersField lets the host's terminals take ZMODEM and trzsz
// transfers, which the global setting turned off turns off for all.
func (a *App) transfersField(m locales.Messages, tok theme.Tokens, f *hostForm) {
	sideField(m.TermXferSection(), func() {
		ui.Column().Style(style.Gap(4), style.Width(style.Fill)).Children(func() {
			formCheckbox(&f.transfers, m.TermXferHost())
			hint := func() string {
				hint := m.TermXferHostHint()
				if !a.settings.AnyTerminalTransferEnabled() {
					hint = m.TermXferDisabledGlobally()
				}
				return hint
			}
			ui.Text(val(hint)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	})
}

// moveJumps moves the jump hosts at rows to before the one at to.
func (f *hostForm) moveJumps(rows []int, to int) { f.jumps = moveRows(f.jumps, rows, to) }

// moveRows moves the rows of s (in order) to before index to.
func moveRows[T any](s []T, rows []int, to int) []T {
	var moved, rest []T
	before := 0
	for i, v := range s {
		if slices.Contains(rows, i) {
			moved = append(moved, v)
			if i < to {
				before++
			}
		} else {
			rest = append(rest, v)
		}
	}
	to -= before
	return slices.Concat(rest[:to], moved, rest[to:])
}
