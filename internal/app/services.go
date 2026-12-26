package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type servicesState struct {
	conn, connects int
	info           session.Services
	read, running  bool
	at             time.Time
	err            error
	query          string
	filter         int
	detail         *serviceDetail
	busy, confirm  bool
	target         session.Service
	action         string
	result         error
	// sudoLogs is whether the user alone may not read the system's
	// journal, noSudo whether sudo would not without a password.
	sudoLogs, noSudo bool
}

type serviceDetail struct {
	unit                session.Service
	open, running, auto bool
	tab, lines, gen     int
	text                string
	partial             bool // text leaves out what the user may not read
	err                 error
	at                  time.Time
}

func (s *servicesState) matches(tc *conn) bool {
	if s == nil || tc == nil || tc.s == nil || tc.id != s.conn {
		return false
	}
	status := tc.s.Status()
	return status.Connects == s.connects && status.State == session.Connected
}

func serviceError(m locales.Messages, err error) string {
	switch {
	case errors.Is(err, session.ErrNoSystemd):
		return m.ServiceMissing()
	case errors.Is(err, session.ErrServiceBus):
		return m.ServiceNoBus()
	case errors.Is(err, session.ErrServicePermission):
		return m.ServiceDenied()
	case errors.Is(err, session.ErrServiceOutput):
		return m.ServiceLimit()
	case errors.Is(err, context.DeadlineExceeded):
		return m.ServiceFailed(m.MetricsReasonTimeout())
	}
	return m.ServiceFailed(err.Error())
}

// readServices runs only while the pane is visible. A new session or SSH
// connection gets its own state, including confirmations and pending reads.
func (a *App) readServices(tc *conn, force bool) {
	c := ui.Current()
	s := a.services
	if s.running || s.busy {
		return
	}
	if !force && !s.at.IsZero() {
		if errors.Is(s.err, session.ErrNoSystemd) {
			return
		}
		if wait := 15*time.Second - c.Now().Sub(s.at); wait > 0 {
			a.wake(wait)
			return
		}
	}
	client := tc.s.Client()
	if client == nil {
		return
	}
	s.running, s.at = true, c.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		info, err := session.ListServices(ctx, client)
		cancel()
		a.post(func() {
			if a.services != s {
				return
			}
			s.err, s.running = err, false
			if err == nil {
				s.info, s.read = info, true
			}
		})
	}()
}

// A menu can outlive the tab, the confirmation, or even the SSH connection
// on which it was opened. Check the target both before and after the dialog.
func (a *App) canManageService(s *servicesState, tc *conn) bool {
	return s != nil && a.services == s && !s.busy && s.matches(tc) && a.sshConn(a.focused()) == tc && a.toolHere(layout.Services)
}

func (a *App) serviceAction(tc *conn, s *servicesState, u session.Service, action string) {
	if !a.canManageService(s, tc) {
		return
	}
	client := tc.s.Client()
	if client == nil || !s.matches(tc) {
		return
	}
	s.busy, s.result = true, nil
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		_, err := session.RunService(ctx, client, u, action)
		cancel()
		a.post(func() {
			if !s.matches(tc) {
				return
			}
			if a.services == s {
				s.busy, s.result, s.at, s.target, s.action = false, err, time.Time{}, u, action
			} else if err != nil {
				// The pane shows another session now: say it here.
				a.toasts = append(a.toasts, func(m locales.Messages) ui.Toast {
					return ui.Toast{Title: a.pv(u.Name + " · " + serviceError(m, err)), Type: "error"}
				})
			}
			if err == nil {
				a.toasts = append(a.toasts, func(m locales.Messages) ui.Toast {
					return ui.Toast{Title: m.ServiceDone(a.pv(u.Name)), Type: "success"}
				})
			}
		})
	}()
}

var serviceLines = []int{50, 100, 200, 500}

func (a *App) readServiceDetail(tc *conn, s *servicesState, d *serviceDetail) {
	c := ui.Current()
	if d.running {
		return
	}
	if !d.at.IsZero() {
		if !d.auto {
			return
		}
		if wait := 5*time.Second - c.Now().Sub(d.at); wait > 0 {
			a.wake(wait)
			return
		}
	}
	client := tc.s.Client()
	if client == nil {
		return
	}
	logs, lines, trySudo := d.tab == 1, serviceLines[d.lines], !s.noSudo
	gen, unit := d.gen, d.unit
	d.running, d.at = true, c.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		var log session.ServiceLog
		var err error
		if logs {
			log, err = session.ReadServiceLog(ctx, client, unit, lines, trySudo)
		} else {
			log.Text, err = session.RunService(ctx, client, unit, "show")
		}
		cancel()
		a.post(func() {
			if log.Sudo {
				s.sudoLogs, s.noSudo = true, log.Partial
			}
			if d.gen == gen {
				d.running, d.text, d.partial, d.err = false, log.Text, log.Partial, err
			}
		})
	}()
}

func filterServices(units []session.Service, q string, filter int) []session.Service {
	q = strings.ToLower(strings.TrimSpace(q))
	visible := make([]session.Service, 0, len(units))
	for _, u := range units {
		if filter == 1 && u.Active != "active" || filter == 2 && u.Active != "inactive" || filter == 3 && u.Active != "failed" {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(u.Name), q) && !strings.Contains(strings.ToLower(u.Description), q) {
			continue
		}
		visible = append(visible, u)
	}
	return visible
}

func serviceKey(u session.Service) string {
	if u.User {
		return "user:" + u.Name
	}
	return "system:" + u.Name
}

func serviceGroup(m locales.Messages, u session.Service) string {
	if u.User {
		return m.ServiceUser()
	}
	if u.Custom {
		return m.ServiceCustom()
	}
	return m.ServiceSystem()
}

func serviceStateName(m locales.Messages, state string) string {
	switch state {
	case "active", "running":
		return m.ServiceRunning()
	case "inactive", "dead":
		return m.ServiceStopped()
	case "exited":
		return m.ServiceExited()
	case "failed":
		return m.ServiceFault()
	case "enabled":
		return m.ServiceEnabled()
	case "disabled":
		return m.ServiceDisabled()
	case "static":
		return m.ServiceStatic()
	case "masked", "masked-runtime":
		return m.ServiceMasked()
	case "activating", "starting", "initializing", "auto-restart":
		return m.ServiceStarting()
	case "deactivating", "stopping":
		return m.ServiceStopping()
	case "reloading":
		return m.ServiceReloading()
	case "degraded":
		return m.ServiceDegraded()
	case "alias":
		return m.ServiceAlias()
	case "generated":
		return m.ServiceGenerated()
	case "linked":
		return m.ServiceLinked()
	case "indirect":
		return m.ServiceIndirect()
	case "enabled-runtime", "linked-runtime", "transient":
		return m.ServiceRuntime()
	}
	return state
}

func (a *App) servicesPanel(m locales.Messages, tok theme.Tokens) {
	anew(func() *conn { return a.focused() }, func(cn *conn) {
		anew(func() *conn { return a.sshConn(cn) }, func(tc *conn) {
			show(func() bool {
				note := a.usageNote(m, cn, tc)
				return note != ""
			}, func() {
				note := func() string { return a.usageNote(m, cn, tc) }
				a.services = nil
				anew(note, func(v string) {
					panelNote(tok, v)
				})
			}, func() {
				when(func() bool { return !a.services.matches(tc) }, func() {
					a.services = &servicesState{conn: tc.id, connects: tc.s.Status().Connects}
				})
				anew(func() *servicesState { return a.services }, func(s *servicesState) {
					if s == nil {
						return
					}
					always(func() { a.readServices(tc, false) })
					ui.Row().Style(style.Align(style.Center), style.Gap(theme.Space(1)), style.Width(style.Fill)).Children(func() {
						summary := func() string {
							summary := s.info.Version
							if s.info.State != "" {
								summary += " · " + serviceStateName(m, s.info.State)
							}
							if s.read {
								summary += " · " + m.ItemsCount(len(s.info.Units))
							}
							return summary
						}
						ui.Text(val(summary)).Tooltip(val(func() string { return m.ServiceHostState() + " · " + summary() })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Grow(1), style.Shrink(1), style.SingleLine(true))
						show(func() bool { return s.running || s.busy }, func() {
							ui.Spinner()
						})
						liveIconButton(func() IconButton {
							return IconButton{Icon: icons.Refresh, Label: m.Refresh(), Disabled: s.running || s.busy}
						}, func() {
							a.readServices(tc, true)
						})
					})
					show(func() bool { return s.err != nil }, func() {
						anew(func() string { return a.pv(serviceError(m, s.err)) }, func(v string) {
							panelNote(tok, v)
						})
					})
					show(func() bool { return !s.read }, func() {
						show(func() bool { return s.err == nil }, func() {
							panelNote(tok, m.MonitorWaiting())
						})
					}, func() {
						show(func() bool { return s.result != nil }, func() {
							show(func() bool { return errors.Is(s.result, session.ErrServicePermission) && a.snippetTarget() == tc }, func() {
								ui.Row().Style(style.Align(style.Center), style.Gap(theme.Space(1)), style.Width(style.Fill)).Children(func() {
									ui.Text(m.ServicePermission()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Warning), style.Grow(1), style.Shrink(1))
									iconButton(icons.Terminal, m.ServiceInsert(), func() {
										a.insertServiceCommand(s, tc, s.target, s.action)
									})
								})
							}, func() {
								anew(func() string { return a.pv(serviceError(m, s.result)) }, func(v string) {
									panelNote(tok, v)
								})
							})
						})
						show(func() bool { return s.info.UserUnavailable }, func() {
							panelNote(tok, m.ServiceUserMissing())
						})
						searchField(m, tok, &s.query, m.ServiceSearch())
						formSegmented(&s.filter, false, m.ServiceAll(), m.ServiceRunning(), m.ServiceStopped(), m.ServiceFault()).Style(style.Width(style.Fill))
						units := computed(func() []session.Service { return filterServices(s.info.Units, s.query, s.filter) })
						show(func() bool { return len(units()) == 0 }, func() {
							panelNote(tok, m.ServiceEmpty())
						})
						// first tells the row that heads its group.
						first := func(i int) bool {
							all := units()
							return i >= 0 && i < len(all) && (i == 0 || all[i-1].Custom != all[i].Custom || all[i-1].User != all[i].User)
						}
						list := ui.List(val(units), serviceKey, func(u session.Service, r ui.ListRow) {
							ui.Column().Style(style.Width(style.Fill)).Children(func() {
								show(func() bool { return first(r.Index()) }, func() {
									ui.Text(serviceGroup(m, u)).Style(style.FontSize(theme.Footnote), style.FontWeight(600), style.TextColor(tok.TextMuted), style.Padding(theme.Space(2), theme.Space(1)))
								})
								a.serviceRow(m, tok, s, tc, u)
							})
						}).Label(m.SystemServices()).Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Width(style.Fill))
						type sought struct {
							query  string
							filter int
						}
						ui.Watch(val(func() sought { return sought{s.query, s.filter} }), func(_, was sought) {
							if was != (sought{}) || s.query != "" || s.filter != 0 {
								list.ScrollTo(0, style.Start)
							}
						})
						show(func() bool { return s.confirm }, func() {
							title := func() string { return serviceActionLabel(m, s.action) }
							host := func() string { return a.pv(tc.host.Label()) }
							unit := func() string { return serviceGroup(m, s.target) + " · " + a.pv(s.target.Name) }
							confirm(&s.confirm, title, func() string { return m.ServiceConfirm(host(), unit()) }, m.Cancel(), title(), func() {
								a.serviceAction(tc, s, s.target, s.action)
							})
						})
						show(func() bool {
							d := s.detail
							return d != nil && d.open
						}, func() {
							anew(func() *serviceDetail { return s.detail }, func(d *serviceDetail) {
								a.serviceSheet(m, tok, tc, s, d)
							})
						}, func() {
							s.detail = nil
						})
					})
				})
			})
		})
	})
}

func (a *App) serviceRow(m locales.Messages, tok theme.Tokens, s *servicesState, tc *conn, u session.Service) {
	name := func() string { return a.pv(u.Name) }
	state, col := serviceStateName(m, u.Active), tok.TextMuted
	switch u.Active {
	case "failed":
		col = tok.Danger
	case "active":
		col = tok.Success
		if u.Sub == "exited" {
			state = serviceStateName(m, u.Sub)
		}
	case "activating", "deactivating", "reloading":
		col = tok.Warning
	}
	open := func(tab int) { s.detail = &serviceDetail{unit: u, open: true, tab: tab, lines: 1} }
	entries := func() []menuEntry { return a.serviceEntries(m, s, tc, u, open) }
	box := ui.Row().Style(style.Align(style.Center), style.Width(style.Fill), style.Gap(theme.Space(1)), style.Radius(theme.RadiusControl))
	boxOver := hoverOf(box)
	box.Style(style.Dynamic(val(func() style.Attr {
		if boxOver() {
			return style.Of(style.Background(tok.Hover))
		}
		return style.Of()
	})))
	box.Children(func() {
		row := ui.ButtonBase().Key("unit").Label(val(name)).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Padding(theme.Space(1.5), theme.Space(1)), style.Gap(theme.Space(2)), style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer))
		row.Style(style.Background(tok.Accent.Alpha(0))).Style(style.TextColor(tok.Text)).Children(func() {
			dot(col)
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(theme.Space(.5))).Children(func() {
				ui.Text(val(func() string { return strings.TrimSuffix(name(), ".service") })).Style(style.FontSize(theme.Body), style.FontWeight(600), style.SingleLine(true)).Tooltip(val(name))
				if u.Description != "" {
					ui.Text(val(func() string { return a.pv(u.Description) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
				}
			})
			ui.Column().Style(style.Align(style.End), style.Gap(theme.Space(.5))).Children(func() {
				ui.Text(state).Style(style.FontSize(theme.Footnote), style.TextColor(col), style.SingleLine(true))
				ui.Text(serviceStateName(m, u.Boot)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
			})
		})
		row.OnClick(func() {
			open(0)
		})
		a.menuButton("service:"+serviceKey(u), func() IconButton { return IconButton{Icon: icons.More, Label: m.ServiceDetails(), Size: Small} }, entries)
	})
	a.contextMenu(box, entries)
}

func serviceActionAvailable(u session.Service, action string) bool {
	switch action {
	case "start":
		return u.Active != "active" && !strings.HasPrefix(u.Boot, "masked")
	case "stop":
		return u.Active != "inactive"
	case "restart":
		return !strings.HasPrefix(u.Boot, "masked")
	case "reload":
		return u.Active == "active"
	case "enable", "disable":
		// The rest (static, masked, generated, transient, …) have no
		// links to make or remove.
		switch u.Boot {
		case "enabled":
			return action == "disable"
		case "disabled":
			return action == "enable"
		case "enabled-runtime", "linked", "linked-runtime", "indirect":
			return true
		}
	}
	return false
}

func serviceActionLabel(m locales.Messages, action string) string {
	switch action {
	case "start":
		return m.ServiceStart()
	case "stop":
		return m.ServiceStop()
	case "restart":
		return m.ServiceRestart()
	case "reload":
		return m.ServiceReload()
	case "enable":
		return m.ServiceEnable()
	case "disable":
		return m.ServiceDisable()
	case "follow":
		return m.ServiceFollow()
	}
	return ""
}

func (a *App) serviceEntries(m locales.Messages, s *servicesState, tc *conn, u session.Service, open func(int)) []menuEntry {
	es := []menuEntry{
		{Label: m.ServiceDetails(), Icon: icons.Info, Do: func() { open(0) }},
		{Label: m.ServiceLogs(), Icon: icons.Logs, Do: func() { open(1) }}, menuSep,
	}
	var terminal []menuEntry
	for _, action := range []string{"start", "stop", "restart", "reload", "enable", "disable", "follow"} {
		if _, err := session.ServiceCommand(u, action); err != nil {
			continue
		}
		label := serviceActionLabel(m, action)
		terminal = append(terminal, menuEntry{Label: label, Disabled: a.snippetTarget() != tc, Do: func() { a.insertServiceCommand(s, tc, u, action) }})
		if action == "follow" {
			continue
		}
		disabled := s.busy || !serviceActionAvailable(u, action)
		es = append(es, menuEntry{Label: label, Disabled: disabled, Danger: action == "stop", Do: func() {
			if !a.canManageService(s, tc) {
				return
			}
			s.target, s.action, s.confirm = u, action, true
		}})
	}
	return append(es, menuSep, menuEntry{Label: m.ServiceInsert(), Icon: icons.Terminal, Sub: terminal})
}

func (a *App) insertServiceCommand(s *servicesState, tc *conn, u session.Service, action string) {
	if a.services != s || !s.matches(tc) || a.snippetTarget() != tc || !a.toolHere(layout.Services) {
		return
	}
	cmd, err := session.ServiceCommand(u, action)
	if err != nil {
		return
	}
	if !u.User && (action != "follow" || s.sudoLogs) {
		cmd = "sudo " + cmd
	}
	if err := a.sendInputTo(tc, func() (string, error) { return cmd, nil }, false); err != nil {
		a.toasts = append(a.toasts, func(m locales.Messages) ui.Toast { return ui.Toast{Title: snippetErrorText(m, err), Type: "error"} })
	}
}
