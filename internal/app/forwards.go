package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/forward"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/netproxy"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// fwdRun is a port forward started this run. Its connection is in
// a.conns, so that the prompts for a password or a host key serve it as
// they serve the panes, but it is shown in no pane.
type fwdRun struct {
	f  assets.Forward
	fw *forward.Forward
	c  *conn
	// err is why it could not start at all (its password is missing)
	err error
}

// errFwdNoPassword is a forward asking its clients for a password the
// keychain no longer holds.
var errFwdNoPassword = errors.New("forward: password missing from the keychain")

// fwdRefresh is how often the connections listed are redrawn, for their
// duration and bytes.
const fwdRefresh = 2 * time.Second

func fwdKind(k assets.ForwardKind) forward.Kind {
	switch k {
	case assets.ForwardRemote:
		return forward.Remote
	case assets.ForwardDynamic:
		return forward.Dynamic
	}
	return forward.Local
}

// promptConns are the connections whose failures may ask for a secret:
// the panes', then the port forwards'.
func (a *App) promptConns() []int {
	var ids []int
	for _, it := range a.allItems() {
		ids = append(ids, it.ID)
	}
	var fw []int
	for _, r := range a.fwds {
		if r.c != nil {
			fw = append(fw, r.c.id)
		}
	}
	slices.Sort(fw)
	return append(ids, fw...)
}

// StartForward starts a saved port forward on its host's connection,
// opening one without a shell when no pane has it. A local port in use
// is returned at once; the forward shows the error until stopped.
func (a *App) StartForward(id string) error { return a.startForward(id, false) }

// startForward is StartForward; auto starts it with no one watching, so
// that a login asking questions fails rather than asking them.
func (a *App) startForward(id string, auto bool) error {
	if !a.ready() {
		return keychain.ErrLocked
	}
	if a.fwds[id] != nil {
		return nil
	}
	f, ok := a.store.Forward(id)
	if !ok {
		return assets.ErrNotFound
	}
	h, ok := a.store.Get(f.HostID)
	if !ok {
		return assets.ErrNotFound
	}
	if !a.unlocked() && (a.connectionNeedsSecrets(h) || (f.Kind == assets.ForwardDynamic && f.User != "")) {
		return keychain.ErrLocked
	}
	run := &fwdRun{f: f}
	a.fwds[id] = run
	r := forward.Rule{Kind: fwdKind(f.Kind), Listen: f.Listen(), Target: f.Target(), Protocol: netproxy.Protocol(f.Protocol)}
	if f.Kind == assets.ForwardDynamic && f.User != "" {
		pw, err := a.kc.Get(keychain.ForwardPassword(id))
		if err != nil {
			run.err = errFwdNoPassword
			return run.err
		}
		r.User, r.Password = f.User, string(pw)
	}
	a.nextConn++
	c := &conn{id: a.nextConn, host: h, unattended: auto}
	cfg := a.hostConfig(h, c, func(context.Context) (session.Credentials, error) { return a.credentials(c, h) })
	fw := forward.New(r, cfg, session.Options{KeepAlive: time.Duration(a.settings.KeepAliveSeconds) * time.Second})
	c.s, c.fw = fw.Session(), fw
	fw.SetOnChange(a.invalidate)
	run.fw, run.c = fw, c
	a.conns[c.id] = c
	return fw.Start()
}

// StopForward stops a port forward and the connections it relays.
func (a *App) StopForward(id string) {
	run := a.fwds[id]
	if run == nil {
		return
	}
	delete(a.fwds, id)
	if run.c != nil {
		delete(a.conns, run.c.id)
		run.c.close()
	}
	a.invalidate()
}

// ToggleForward starts a stopped forward and stops a started one.
func (a *App) ToggleForward(id string) error {
	if a.fwds[id] != nil {
		a.StopForward(id)
		return nil
	}
	return a.StartForward(id)
}

// ForwardStatus is a forward's status, and whether it was started.
func (a *App) ForwardStatus(id string) (forward.Status, bool) {
	run := a.fwds[id]
	switch {
	case run == nil:
		return forward.Status{State: forward.Stopped}, false
	case run.err != nil:
		return forward.Status{State: forward.Error, Err: run.err}, true
	}
	st := run.fw.Status()
	// Its connection failed for a password or host key the user is being
	// asked for: it is still on its way.
	if st.State == forward.Error && st.Session.State == session.Failed && st.Session.Err != nil &&
		st.Session.Err == run.c.handled && (a.prompt != nil || a.hostKey != nil) {
		st.State, st.Err = forward.Connecting, nil
	}
	return st, true
}

// forwardConns are the connections a forward relays now, oldest first.
func (a *App) forwardConns(id string) []*netproxy.Conn {
	run := a.fwds[id]
	if run == nil || run.fw == nil {
		return nil
	}
	cs := run.fw.Conns.List()
	slices.SortFunc(cs, func(x, y *netproxy.Conn) int { return x.Start.Compare(y.Start) })
	return cs
}

// DisconnectForwardConn closes one connection of a forward.
func (a *App) DisconnectForwardConn(id string, conn uint64) {
	if run := a.fwds[id]; run != nil && run.fw != nil {
		run.fw.Conns.Close(conn)
	}
}

// runningForwards counts the forwards running through host id.
func (a *App) runningForwards(hostID string) int {
	n := 0
	for id, r := range a.fwds {
		if r.f.HostID == hostID {
			if st, _ := a.ForwardStatus(id); st.State == forward.Running {
				n++
			}
		}
	}
	return n
}

// autoStartForwards starts the forwards marked to start on launch.
func (a *App) autoStartForwards() {
	for _, f := range a.store.Forwards() {
		if f.AutoStart {
			a.startForward(f.ID, true)
		}
	}
}

// fwdStateText says what a forward is doing, and whether that is an error.
func (a *App) fwdStateText(m locales.Messages, f assets.Forward, st forward.Status) (string, bool) {
	switch st.State {
	case forward.Connecting:
		return m.FwdStateConnecting(), false
	case forward.Running:
		return m.FwdStateRunning(), false
	case forward.Reconnecting:
		return m.FwdStateReconnecting(), false
	case forward.Error:
		var rr *forward.RemoteRefusedError
		switch {
		case errors.Is(st.Err, forward.ErrPortInUse):
			return m.FwdPortInUse(), true
		case errors.As(st.Err, &rr):
			return m.FwdRemoteRefused(rr.Addr), true
		case errors.Is(st.Err, errFwdNoPassword):
			return m.FwdPasswordMissing(), true
		case st.Err == nil:
			return m.FwdError(m.StateDisconnected()), true
		}
		h, _ := a.store.Get(f.HostID)
		if r := a.fwds[f.ID]; r != nil && r.c != nil {
			h = a.failedHost(r.c.host, st.Err)
		}
		return m.FwdError(errText(m, h, st.Err)), true
	}
	return m.FwdStateStopped(), false
}

func fwdColor(tok theme.Tokens, s forward.State) style.Color {
	switch s {
	case forward.Running:
		return tok.Success
	case forward.Connecting, forward.Reconnecting:
		return tok.Warning
	case forward.Error:
		return tok.Danger
	}
	return tok.TextMuted
}

// fwdSummary is a forward in ssh's terms: "-L 127.0.0.1:8080 → db:5432".
func fwdSummary(f assets.Forward) string {
	switch f.Kind {
	case assets.ForwardDynamic:
		return "-D " + f.Listen()
	case assets.ForwardRemote:
		return "-R " + f.Listen() + " → " + f.Target()
	}
	return "-L " + f.Listen() + " → " + f.Target()
}

func fwdDuration(d time.Duration) string {
	s := int(d / time.Second)
	if s < 3600 {
		return fmt.Sprintf("%d:%02d", s/60, s%60)
	}
	return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
}

// forwardsSection is the sidebar's group of port forwards, below the
// hosts: a row each, with its state, connections and switch; a row
// clicked lists its connections. below says hosts are listed above it.
func (a *App) forwardsSection(m locales.Messages, tok theme.Tokens, below func() bool) {
	fs := func() []assets.Forward { return a.store.Forwards() }
	show(func() bool { return !(len(fs()) == 0) }, func() {
		anew(func() *bool { return a.section("fwd") }, func(v *bool) {
			sectionGap(ui.SidebarSection(m.PortForwards(), bind(v), func() {
				rows(fs, func(_ int, f assets.Forward) {
					a.forwardItem(m, tok, f)
				})
			}).Key("s:fwd"), below)
		})
	})
}

func (a *App) forwardItem(m locales.Messages, tok theme.Tokens, f assets.Forward) {
	c := ui.Current()
	st := func() forward.Status { v, _ := a.ForwardStatus(f.ID); return v }
	on := func() bool { _, v := a.ForwardStatus(f.ID); return v }
	open := func() bool { return a.fwdOpen[f.ID] }
	summary := func() string { return a.pv(fwdSummary(f)) + " · " + a.hostLabel(f.HostID) }
	label := f.Label()
	row := ui.Row().Key("fwd:"+f.ID).Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Padding(3, 4, 3, 10), style.Radius(theme.RadiusControl), style.Align(style.Center), style.Cursor(style.CursorPointer)).Label(m.FwdRowLabel(label)).Tooltip(val(summary))
	rowOver := hoverOf(row)
	row.Style(style.Dynamic(val(func() style.Attr {
		if open() {
			return style.Of(style.Background(tok.Fill))
		} else if rowOver() {
			return style.Of(style.Background(tok.Hover))
		}
		return style.Of()
	})))
	row.Children(func() {
		anew(func() style.Color { return fwdColor(tok, st().State) }, func(v style.Color) {
			dot(v)
		})
		ui.Text(label).Style(style.SingleLine(true), style.Grow(1), style.Shrink(1))
		show(func() bool { return on() && st().State != forward.Error }, func() {
			ui.Badge(val(func() string { return strconv.Itoa(st().Conns) }))
		})
		tip := func() string {
			tip := m.FwdStart()
			if on() {
				tip = m.FwdStop()
			}
			return tip
		}
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.Run, On: icons.RunOn, Label: tip(), Active: on(), Toggle: true, Size: Small}
		}, func() {
			a.runSecretAction(func() error { return a.ToggleForward(f.ID) }, func(err error) { a.toastError(m.ErrGeneric(secretStoreErrorText(m, err))) })
		})
	})
	a.contextMenu(row, func() []menuEntry {
		tip, ic := m.FwdStart(), icons.Run
		if on() {
			tip, ic = m.FwdStop(), icons.Stop
		}
		return []menuEntry{
			{Icon: ic, Label: tip, Do: func() {
				a.runSecretAction(func() error { return a.ToggleForward(f.ID) }, func(err error) { a.toastError(m.ErrGeneric(secretStoreErrorText(m, err))) })
			}},
			{Icon: icons.Edit, Label: m.Edit(), Do: func() {
				ff := f
				a.openFwdForm(m, &ff, "")
			}},
			menuSep,
			{Icon: icons.Delete, Label: m.Delete(), Danger: true, Do: func() { a.fwdDeleteID, a.fwdDeleting = f.ID, true }},
		}
	})
	row.OnClick(func() {
		a.fwdOpen[f.ID] = !open()
	})
	show(open, func() {
		ui.Column().Key("fwdconns:"+f.ID).Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(4), style.Padding(2, 4, 6, 25)).Children(func() {
			text := func() string { v, _ := a.fwdStateText(m, f, st()); return v }
			bad := func() bool { _, v := a.fwdStateText(m, f, st()); return v }
			col := func() style.Color {
				col := tok.TextMuted
				if bad() {
					col = tok.Danger
				}
				return col
			}
			ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Gap(1), style.Grow(1), style.Shrink(1)).Children(func() {
					ui.Text(val(text)).Style(style.FontSize(theme.Caption), style.Dynamic(val(func() style.Attr { return style.TextColor(col()) })))
					ui.Text(val(summary)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
				})
				IconButton{Icon: icons.Edit, Label: m.EditForward(), Size: Small}.Show(func() {
					ff := f
					a.openFwdForm(m, &ff, "")
				})
			})
			cs := func() []*netproxy.Conn { return a.forwardConns(f.ID) }
			show(func() bool { return on() && len(cs()) == 0 && st().State != forward.Error }, func() {
				ui.Text(m.FwdNoConns()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
			})
			now := func() time.Time { return c.Now() }
			rows(cs, func(_ int, cn *netproxy.Conn) {
				up := func() int64 { v, _ := cn.Bytes(); return v }
				down := func() int64 { _, v := cn.Bytes(); return v }
				ui.Row().Key("fc:"+strconv.FormatUint(cn.ID, 10)).Style(style.Width(style.Fill), style.Gap(4), style.Padding(4, 2, 4, 8), style.Radius(theme.RadiusControl), style.Background(tok.Fill), style.Align(style.Center)).Tooltip(val(func() string { return cn.Source + " → " + cn.Target })).Children(func() {
					ui.Column().Style(style.Gap(1), style.Grow(1), style.Shrink(1)).Children(func() {
						// The target is what people look for, so it gets
						// the first line; the narrow sidebar would
						// otherwise cut it off behind the source.
						ui.Text(val(func() string { return "→ " + cn.Target })).Style(style.FontSize(theme.Caption), style.SingleLine(true))
						src := func() string {
							src := m.FwdConnFrom(cn.Source)
							if cn.Protocol != "" {
								src = cn.Protocol + " · " + src
							}
							return src
						}
						ui.Text(val(src)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
						info := func() string {
							return fwdDuration(now().Sub(cn.Start)) + " · ↑" + humanSize(up()) + " ↓" + humanSize(down())
						}
						ui.Text(val(info)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
					})
					IconButton{Icon: icons.Disconnect, Label: m.FwdDisconnect(), Size: Small, Danger: true}.Show(func() {
						a.DisconnectForwardConn(f.ID, cn.ID)
					})
				})
			})
			tick(func() time.Duration {
				if on() {
					return fwdRefresh
				}
				return 0
			})
		})
	})
}

// paneForwards marks a terminal pane's header with the forwards running
// through its host.
func (a *App) paneForwards(m locales.Messages, tok theme.Tokens, hostID string) {
	n := func() int { return a.runningForwards(hostID) }
	show(func() bool { return !(n() == 0) }, func() {
		tip := func() string { return m.FwdRunningOnHost(n()) }
		ui.Row().Key("fwds").Style(style.NoShrink(true), style.Gap(3), style.Padding(1, 6), style.Radius(theme.Capsule), style.Background(tok.Success.Alpha(0.14)), style.Align(style.Center)).Label(val(tip)).Tooltip(val(tip)).Children(func() {
			ui.Icon(icons.Forward.SVG).Style(style.Width(12), style.Height(12), style.TextColor(tok.Success))
			ui.Text(val(func() string { return strconv.Itoa(n()) })).Style(style.FontSize(theme.Caption), style.FontWeight(500), style.TextColor(tok.Success), style.SingleLine(true))
		})
	})
}

// fwdForm is the port forward editor's fields. Its password lives here
// only while the sheet is open; saving moves it into the keychain.
type fwdForm struct {
	isNew bool
	orig  assets.Forward
	name  string
	// kind is the segmented control's index: 0 -L, 1 -R, 2 -D
	kind                   int
	hostID                 string
	listenAddr, listenPort string
	targetAddr, targetPort string
	proto                  string // the protocol select's label
	user, password, note   string
	autoStart              bool
	err                    string
}

var fwdKinds = []assets.ForwardKind{assets.ForwardLocal, assets.ForwardRemote, assets.ForwardDynamic}
var fwdProtos = []assets.ForwardProtocol{assets.ProtoAuto, assets.ProtoHTTP, assets.ProtoSOCKS4, assets.ProtoSOCKS5}

func fwdProtoLabels(m locales.Messages) []string {
	return []string{m.FwdProtoAuto(), "HTTP", "SOCKS4/4a", "SOCKS5"}
}

// openFwdForm opens the forward sheet on f, or on a new forward through
// hostID.
func (a *App) openFwdForm(m locales.Messages, f *assets.Forward, hostID string) {
	ff := &fwdForm{isNew: f == nil, listenAddr: "127.0.0.1", targetAddr: "127.0.0.1"}
	ff.proto = fwdProtoLabels(m)[0]
	if f != nil {
		ff.orig = *f
		ff.name, ff.listenAddr, ff.listenPort = f.Name, f.ListenAddr, strconv.Itoa(f.ListenPort)
		ff.targetAddr, ff.user, ff.note, ff.autoStart = f.TargetAddr, f.User, f.Note, f.AutoStart
		if f.TargetPort != 0 {
			ff.targetPort = strconv.Itoa(f.TargetPort)
		}
		ff.kind = max(slices.Index(fwdKinds, f.Kind), 0)
		ff.proto = fwdProtoLabels(m)[max(slices.Index(fwdProtos, f.Protocol), 0)]
		ff.hostID = f.HostID
	} else {
		_, ids := a.hostChoices()
		if slices.Contains(ids, hostID) {
			ff.hostID = hostID
		} else if len(ids) > 0 {
			ff.hostID = ids[0]
		}
	}
	a.fwdForm, a.fwdEditing = ff, true
}

// forward is the sheet's forward, as it would be saved.
func (f *fwdForm) forward(m locales.Messages) (assets.Forward, string) {
	out := f.orig
	out.Name, out.Kind, out.ListenAddr, out.TargetAddr = f.name, fwdKinds[f.kind], f.listenAddr, f.targetAddr
	out.User, out.Note, out.AutoStart = f.user, f.note, f.autoStart
	out.HostID = f.hostID
	out.Protocol = fwdProtos[max(slices.Index(fwdProtoLabels(m), f.proto), 0)]
	port := func(s string) (int, bool) {
		p, err := strconv.Atoi(strings.TrimSpace(s))
		return p, err == nil && p >= 1 && p <= 65535
	}
	var ok bool
	if out.ListenPort, ok = port(f.listenPort); !ok {
		return out, m.InvalidPort()
	}
	if out.Kind != assets.ForwardDynamic {
		if out.TargetPort, ok = port(f.targetPort); !ok {
			return out, m.InvalidPort()
		}
	}
	out.Normalize()
	return out, ""
}

// SaveFwdForm validates the sheet, saves the forward and puts its
// password in the keychain; a forward running starts again with it.
func (a *App) SaveFwdForm(m locales.Messages) bool {
	f := a.fwdForm
	if f == nil {
		return false
	}
	f.err = ""
	out, msg := f.forward(m)
	if msg != "" {
		f.err = msg
		return false
	}
	if err := out.Validate(); err != nil {
		f.err = fwdFieldError(m, err)
		return false
	}
	auth := out.Kind == assets.ForwardDynamic && out.User != ""
	if auth && f.password == "" && (f.isNew || f.orig.User == "" || f.orig.Kind != assets.ForwardDynamic) {
		f.err = m.RequiredField(m.FieldPassword())
		return false
	}
	if f.isNew {
		out.ID = assets.NewID()
	}
	tx := &secretTx{kc: a.kc}
	fail := func(msg string) bool {
		if rerr := tx.rollback(); rerr != nil {
			msg = m.ErrKeychainRestore(msg, secretStoreErrorText(m, rerr))
		}
		f.err = msg
		return false
	}
	if !a.unlocked() && (f.password != "" || (!f.isNew && f.orig.Kind == assets.ForwardDynamic && f.orig.User != "" && !auth)) {
		draft := a.fwdForm
		a.withSecrets(func() {
			if a.fwdForm == draft {
				a.SaveFwdForm(m)
			}
		})
		return false
	}
	key := keychain.ForwardPassword(out.ID)
	var err error
	switch {
	case !auth && !f.isNew && f.orig.Kind == assets.ForwardDynamic && f.orig.User != "":
		err = tx.delete(key)
	case f.password != "":
		err = tx.set(key, []byte(f.password))
	}
	if err != nil {
		return fail(m.ErrKeychainSave(secretStoreErrorText(m, err)))
	}
	var saved assets.Forward
	if f.isNew {
		saved, err = a.store.AddForward(out)
	} else {
		saved, err = a.store.SaveForward(out)
	}
	if err != nil {
		return fail(fwdFieldError(m, err))
	}
	a.fwdForm, a.fwdEditing = nil, false
	if a.fwds[saved.ID] != nil {
		a.StopForward(saved.ID)
		a.StartForward(saved.ID)
	}
	return true
}

func fwdFieldError(m locales.Messages, err error) string {
	var fe *assets.FieldError
	if errors.As(err, &fe) && fe.Reason != "not ssh" {
		switch fe.Field {
		case "host":
			return m.RequiredField(m.FwdHost())
		case "target":
			return m.RequiredField(m.FwdTarget())
		}
	}
	return fieldError(m, err)
}

// DeleteForward stops a port forward, then removes it and its password;
// the password goes first.
func (a *App) DeleteForward(id string) error {
	f, ok := a.store.Forward(id)
	if !ok {
		return assets.ErrNotFound
	}
	if f.Kind == assets.ForwardDynamic && f.User != "" {
		if err := a.kc.Delete(keychain.ForwardPassword(id)); err != nil {
			return &keychainDeleteError{err}
		}
	}
	if err := a.store.DeleteForward(id); err != nil {
		return err
	}
	a.StopForward(id)
	delete(a.fwdOpen, id)
	return nil
}

func (a *App) fwdView(m locales.Messages) {
	anew(func() *fwdForm { return a.fwdForm }, func(f *fwdForm) {
		if f == nil {
			return
		}
		tok := currentTokens()
		modal(&a.fwdEditing, func(panel ui.Element) {
			sheet(panel, tok)
			ui.Column().Style(style.Gap(18), style.Width(500)).Children(func() {
				title := func() string {
					title := m.EditForward()
					if f.isNew {
						title = m.NewForward()
					}
					return title
				}
				ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
					tint := func() style.Color {
						tint := theme.Brand
						if !f.isNew {
							tint = tok.Tint(f.orig.ID)
						}
						return tint
					}
					anew(tint, func(v style.Color) {
						tile(icons.Forward, v, 36)
					})
					ui.Column().Style(style.Gap(1), style.Shrink(1)).Children(func() {
						anew(title, func(v string) {
							sheetTitle(v)
						})
						show(func() bool {
							_, msg := f.forward(m)
							return msg == ""
						}, func() {
							out := func() assets.Forward { v, _ := f.forward(m); return v }
							ui.Text(val(func() string { return fwdSummary(out()) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true))
						})
					})
				})
				dyn := func() bool { return fwdKinds[f.kind] == assets.ForwardDynamic }
				ui.Form(func() {
					ui.Field(m.FieldName(), func() {
						in := formTextInput(&f.name).Placeholder(m.FwdNamePlaceholder()).AutoFocus()
						a.fwdHold.apply(f, in)
					})
					ui.Field(m.FieldType(), func() {
						formSegmented(&f.kind, false, m.FwdKindLocal(), m.FwdKindRemote(), m.FwdKindDynamic()).Label(m.FieldType())
					})
					ui.Field(m.FwdHost(), func() {
						ids := func() []string { _, v := a.hostChoices(); return v }
						formSelectContent(&f.hostID, ids, a.hostSelectContent("")).Label(m.FwdHost())
					})
					listen := func() string {
						listen := m.FwdListenLocal()
						if fwdKinds[f.kind] == assets.ForwardRemote {
							listen = m.FwdListenRemote()
						}
						return listen
					}
					anew(listen, func(v string) {
						ui.Field(v, func() {
							ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
								formTextInput(&f.listenAddr).Placeholder("127.0.0.1").Label(val(listen)).Style(style.Grow(1))
								ui.Text(":").Style(style.TextColor(tok.TextMuted))
								formTextInput(&f.listenPort).Placeholder("8080").Label(m.FieldPort()).Style(style.Width(80))
							})
						})
					})
					show(func() bool { return !dyn() }, func() {
						target := func() string {
							target := m.FwdTargetRemote()
							if fwdKinds[f.kind] == assets.ForwardRemote {
								target = m.FwdTargetLocal()
							}
							return target
						}
						anew(target, func(v string) {
							ui.Field(v, func() {
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									formTextInput(&f.targetAddr).Placeholder("127.0.0.1").Label(val(target)).Style(style.Grow(1))
									ui.Text(":").Style(style.TextColor(tok.TextMuted))
									formTextInput(&f.targetPort).Placeholder("80").Label(m.FieldPort()).Style(style.Width(80))
								})
							})
						})
					}, func() {
						ui.Field(m.FwdProtocol(), func() {
							formSelect(&f.proto, fwdProtoLabels(m)).Label(m.FwdProtocol())
						})
						ui.Field(m.FieldUser(), func() {
							formTextInput(&f.user).Placeholder(m.FwdUserPlaceholder())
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
					})
					ui.Field(m.FwdAutoStart(), func() {
						formSwitch(&f.autoStart).Label(m.FwdAutoStart())
					})
					ui.Field(m.FieldNote(), func() {
						formTextInput(&f.note)
					})
				})
				ui.Text(val(func() string { return fwdHint(m, fwdKinds[f.kind]) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
				probe := func() assets.Forward {
					probe := assets.Forward{ListenAddr: strings.TrimSpace(f.listenAddr)}
					if probe.ListenAddr == "" {
						probe.ListenAddr = "127.0.0.1"
					}
					return probe
				}
				show(func() bool { return fwdKinds[f.kind] != assets.ForwardRemote && probe().Exposed() }, func() {
					warn := func() string {
						warn := m.FwdExposed(probe().ListenAddr)
						if dyn() && strings.TrimSpace(f.user) == "" {
							warn += " " + m.FwdExposedAuth()
						}
						return warn
					}
					ui.Row().Key("ff:warn").Style(style.Padding(8, 10), style.Gap(8), style.Radius(theme.RadiusControl), style.Background(tok.Warning.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(tok.Warning.Alpha(0.35))).Children(func() {
						ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.Warning))
						ui.Text(val(warn)).Style(style.FontSize(theme.Footnote), style.Shrink(1))
					})
				})
				show(func() bool { return f.err != "" }, func() {
					ui.Text(val(func() string { return f.err })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
				})
				ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(tok.Line))
				ui.Row().Style(style.Gap(8)).Children(func() {
					show(func() bool { return !f.isNew }, func() {
						pill(m.Delete(), false, true, false, func() {
							// The sheet closes; the confirmation asks on its own.
							a.fwdDeleteID, a.fwdDeleting = f.orig.ID, true
							a.fwdEditing = false
						})
					})
					ui.Spacer()
					pill(m.Cancel(), false, false, false, func() {
						a.fwdEditing = false
					})
					pill(m.Save(), true, false, false, func() {
						a.SaveFwdForm(m)
					})
				})
			})
		})
		when(func() bool { return !a.fwdEditing }, func() {
			a.fwdForm = nil
		})
	})
}

// fwdDeleteView confirms deleting a forward, from its row's menu or its
// sheet; a keychain error is reported and the rule is kept.
func (a *App) fwdDeleteView(m locales.Messages) {
	show(func() bool { return a.fwdDeleting }, func() {
		name := func() string {
			name := a.fwdDeleteID
			if f, ok := a.store.Forward(a.fwdDeleteID); ok {
				name = f.Label()
			}
			return name
		}
		confirm(&a.fwdDeleting, func() string { return m.DeleteForward() }, func() string { return m.DeleteForwardConfirm(name()) }, m.Cancel(), m.Delete(), func() {
			id := a.fwdDeleteID
			a.runSecretAction(func() error { return a.DeleteForward(id) }, func(err error) { a.toastError(a.inUseText(m, err)) })
		})
	})
}

func fwdHint(m locales.Messages, k assets.ForwardKind) string {
	switch k {
	case assets.ForwardRemote:
		return m.FwdHintRemote()
	case assets.ForwardDynamic:
		return m.FwdHintDynamic()
	}
	return m.FwdHintLocal()
}
