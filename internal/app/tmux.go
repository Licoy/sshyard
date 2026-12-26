package app

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

// The tmux panel: the tmux sessions of the focused session's server, read
// again every tmuxEvery while the panel shows, with their windows and the
// terminals attached, and what can be done to them: create, attach in the
// focused terminal or a new tab, detach the focused terminal, rename and
// end.

// tmuxEvery is how often the panel reads the server again; tmuxTimeout
// bounds one tmux command.
const (
	tmuxEvery   = 5 * time.Second
	tmuxTimeout = 15 * time.Second
)

// Where a session the panel creates opens.
const (
	tmuxOpenHere = iota
	tmuxOpenTab
	tmuxOpenNone
)

// tmuxState is what the tmux panel read, of which session and for which
// terminal (tag), and what it does.
type tmuxState struct {
	conn, connects, gen int
	tag                 string
	running             bool
	at                  time.Time
	info                session.TmuxInfo
	read                bool
	err                 error
	// busy is the ID of the session acted on, tmuxBusyAll for an action
	// on none (detaching, creating), "" for none
	busy string
	// open are the sessions whose windows show, by ID
	open map[string]bool
	// confirm asks before the session confirmID ends
	confirm   bool
	confirmID string
	// formOpen shows form, the sheet creating or renaming a session;
	// formSeq counts the openings, for its focus
	formOpen bool
	form     tmuxForm
	formSeq  int
	hold     focusHold
}

const tmuxBusyAll = "*"

// tmuxForm is the sheet creating a session, or renaming the session id.
type tmuxForm struct {
	id        string
	name, dir string
	where     int
	err       string
}

// tmuxErrText is a failure of the panel in words.
func tmuxErrText(m locales.Messages, err error) string {
	if errors.Is(err, session.ErrNoTmux) {
		return m.TmuxMissing()
	}
	return m.TmuxFailed(err.Error())
}

// tmuxHere is tc when it is a terminal, the one the panel attaches in.
func tmuxHere(tc *conn) *conn {
	if tc == nil || tc.kind != layout.Terminal || tc.s == nil {
		return nil
	}
	return tc
}

// tmuxTag is the mark of here's shell, "" when it has none.
func tmuxTag(here *conn) string {
	if here == nil {
		return ""
	}
	if tag, ok := here.s.Tag(); ok {
		return tag
	}
	return ""
}

// readTmux lists tc's tmux sessions when it is time.
func (a *App) readTmux(tc *conn, tag string, now bool) {
	c := ui.Current()
	d := a.tmux
	connects := tc.s.Status().Connects
	if d.conn != tc.id || d.connects != connects || d.tag != tag {
		d.gen++
		d.conn, d.connects, d.tag, d.running, d.at = tc.id, connects, tag, false, time.Time{}
		d.info, d.read, d.err, d.busy = session.TmuxInfo{}, false, nil, ""
	}
	if d.running {
		return
	}
	if wait := tmuxEvery - c.Now().Sub(d.at); !now && !d.at.IsZero() && wait > 0 {
		a.wake(wait)
		return
	}
	if !now && errors.Is(d.err, session.ErrNoTmux) {
		return // no use asking again; the refresh button does
	}
	client := tc.s.Client()
	if client == nil {
		return
	}
	d.running, d.at = true, c.Now()
	gen := d.gen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), tmuxTimeout)
		info, err := session.TmuxList(ctx, client, tag)
		cancel()
		a.post(func() {
			if d.gen != gen {
				return
			}
			d.running, d.err = false, err
			if err == nil {
				d.info, d.read = info, true
				if tag != "" && a.conns[tc.id] == tc {
					a.tmuxSeen(tc, info, time.Now())
				}
			}
		})
	}()
}

// tmuxRun runs fn on tc's server as busy, then reads the sessions again:
// done follows on the UI thread when it worked, a toast when it did not.
func (a *App) tmuxRun(tc *conn, busy string, fn func(context.Context, *ssh.Client) error, done func()) {
	d := a.tmux
	client := tc.s.Client()
	if client == nil || d.busy != "" {
		return
	}
	d.busy = busy
	gen := d.gen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), tmuxTimeout)
		err := fn(ctx, client)
		cancel()
		a.post(func() {
			if d.gen == gen {
				d.busy, d.at = "", time.Time{} // read again at once
			}
			if err != nil {
				a.toasts = append(a.toasts, func(m locales.Messages) ui.Toast {
					return ui.Toast{Title: tmuxErrText(m, err), Type: "error"}
				})
				return
			}
			if done != nil {
				done()
			}
		})
	}()
}

// tmuxAttach shows the session id, window first (-1 its current), in the
// focused terminal: by switching its tmux client when it is attached to
// a session, by typing the attach command when its shell waits at its
// prompt, and else in a new tab, saying why.
func (a *App) tmuxAttach(tc *conn, id string, window int) {
	here := tmuxHere(tc)
	if here == nil {
		a.tmuxOpenTab(tc, id, window)
		return
	}
	mine, inTmux := a.tmux.info.Mine()
	tag := tmuxTag(here)
	// How it went: typed, or a new tab for a terminal running a program
	// (busy) or of which the server could not tell (unknown).
	var typed, busy, unknown bool
	a.tmuxRun(tc, id, func(ctx context.Context, client *ssh.Client) error {
		if inTmux {
			return session.TmuxSwitch(ctx, client, mine.TTY, id, window)
		}
		idle, err := session.TmuxShellIdle(ctx, client, tag)
		switch {
		case errors.Is(err, session.ErrTmuxUnknown):
			unknown = true
			return nil
		case err != nil:
			return err
		case !idle:
			busy = true
			return nil
		}
		typed = true
		return session.TmuxSelectWindow(ctx, client, id, window)
	}, func() {
		if busy || unknown {
			a.tmuxOpenTab(tc, id, window)
			a.toasts = append(a.toasts, func(m locales.Messages) ui.Toast {
				if busy {
					return ui.Toast{Title: m.TmuxBusyNewTab()}
				}
				return ui.Toast{Title: m.TmuxUnknownNewTab()}
			})
			return
		}
		if typed {
			if here.s.Status().State != session.Connected {
				return
			}
			here.s.Write([]byte(session.TmuxAttachCommand(id) + "\r"))
		}
		if here.start != nil {
			here.start.setMark(a.tmuxMarkOf(id))
		}
	})
}

// tmuxMarkOf is the mark of the session id, as the panel read it.
func (a *App) tmuxMarkOf(id string) *tmuxMark {
	if s, ok := a.tmux.info.Session(id); ok {
		return markOf(s, time.Now())
	}
	return &tmuxMark{id: id, at: time.Now()}
}

// tmuxOpenTab opens a terminal on tc's host in a new tab, which attaches
// to the session id, at window (-1 its current), once it is connected,
// and again after a reconnect.
func (a *App) tmuxOpenTab(tc *conn, id string, window int) {
	if session.TmuxAttachCommand(id) == "" {
		return
	}
	mark := a.tmuxMarkOf(id)
	open := func() {
		a.openTerminal(tc.host.ID, func(cn *conn) {
			if cn.start != nil {
				cn.start.mark = mark
			}
		})
	}
	if window < 0 {
		open()
		return
	}
	a.tmuxRun(tc, id, func(ctx context.Context, client *ssh.Client) error {
		return session.TmuxSelectWindow(ctx, client, id, window)
	}, open)
}

// tmuxFreeName is the first of main, main-2, … no session has.
func tmuxFreeName(ss []session.TmuxSession) string {
	taken := map[string]bool{}
	for _, s := range ss {
		taken[s.Name] = true
	}
	name := "main"
	for i := 2; taken[name]; i++ {
		name = "main-" + strconv.Itoa(i)
	}
	return name
}

// openTmuxForm opens the sheet creating a session (s nil) or renaming s.
func (a *App) openTmuxForm(tc *conn, s *session.TmuxSession) {
	d := a.tmux
	d.formSeq++
	d.formOpen = true
	if s != nil {
		d.form = tmuxForm{id: s.ID, name: s.Name}
		return
	}
	f := tmuxForm{name: tmuxFreeName(d.info.Sessions), dir: tc.host.TerminalDir, where: tmuxOpenHere}
	if here := tmuxHere(tc); here == nil {
		f.where = tmuxOpenTab
	} else if here.cwd != "" {
		f.dir = here.cwd
	}
	d.form = f
}

// submitTmuxForm creates or renames the session, when its name will do.
func (a *App) submitTmuxForm(m locales.Messages, tc *conn) {
	d := a.tmux
	f := &d.form
	name := strings.TrimSpace(f.name)
	if !session.TmuxNameOK(name) {
		f.err = m.TmuxNameInvalid()
		return
	}
	for _, s := range d.info.Sessions {
		if s.Name == name && s.ID != f.id {
			f.err = m.TmuxNameTaken(name)
			return
		}
	}
	d.formOpen = false
	if f.id != "" {
		id := f.id
		a.tmuxRun(tc, id, func(ctx context.Context, client *ssh.Client) error {
			return session.TmuxRename(ctx, client, id, name)
		}, nil)
		return
	}
	var id string
	dir, where := strings.TrimSpace(f.dir), f.where
	a.tmuxRun(tc, tmuxBusyAll, func(ctx context.Context, client *ssh.Client) (err error) {
		id, err = session.TmuxNew(ctx, client, name, dir)
		return err
	}, func() {
		switch where {
		case tmuxOpenHere:
			a.tmuxAttach(tc, id, -1)
		case tmuxOpenTab:
			a.tmuxOpenTab(tc, id, -1)
		}
	})
}

// tmuxPanel is the tmux panel's body.
func (a *App) tmuxPanel(m locales.Messages, tok theme.Tokens) {
	when(func() bool { return a.tmux == nil }, func() {
		a.tmux = &tmuxState{open: map[string]bool{}}
	})
	anew(func() *tmuxState { return a.tmux }, func(d *tmuxState) {
		anew(func() *conn { return a.focused() }, func(cn *conn) {
			anew(func() *conn { return a.sshConn(cn) }, func(tc *conn) {
				show(func() bool {
					note := a.usageNote(m, cn, tc)
					return note != ""
				}, func() {
					note := func() string { return a.usageNote(m, cn, tc) }
					anew(note, func(v string) {
						panelNote(tok, v)
					})
				}, func() {
					anew(func() *conn { return tmuxHere(tc) }, func(here *conn) {
						always(func() { a.readTmux(tc, tmuxTag(here), false) })
						ui.Row().Key("tmuxtools").Style(style.Gap(8), style.Width(style.Fill), style.Align(style.Center)).Children(func() {
							summary := func() string {
								summary := ""
								if d.read {
									summary = m.TmuxSessionCount(len(d.info.Sessions))
									if d.info.Version != "" {
										summary = m.TmuxSummary(d.info.Version, summary)
									}
								}
								return summary
							}
							ui.Text(val(summary)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Grow(1), style.Shrink(1))
							show(func() bool { return d.running || d.busy == tmuxBusyAll }, func() {
								ui.Spinner()
							})
							liveIconButton(func() IconButton { return IconButton{Icon: icons.Refresh, Label: m.Refresh(), Disabled: d.running} }, func() {
								d.err = nil
								a.readTmux(tc, d.tag, true)
							})
							liveIconButton(func() IconButton {
								return IconButton{Icon: icons.Add, Label: m.TmuxNewSession(), Disabled: !d.read || d.busy != ""}
							}, func() {
								a.openTmuxForm(tc, nil)
							})
						})
						anew(func() int {
							switch {
							case d.err != nil:
								return 1
							case !d.read:
								return 2
							}
							return 0
						}, func(v int) {
							switch v {
							case 1: // d.err != nil
								ui.Row().Key("tmuxerr").Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Radius(theme.RadiusControl), style.Background(tok.Warning.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(tok.Warning.Alpha(0.3))).Children(func() {
									ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.Warning))
									ui.Text(val(func() string { return a.pv(tmuxErrText(m, d.err)) })).Style(style.FontSize(theme.Footnote), style.Shrink(1))
								})
							case 2: // !d.read
								ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
									ui.Spinner()
									panelNote(tok, m.MonitorWaiting())
								})
							}
						})
						show(func() bool { return d.read }, func() {
							mine := func() session.TmuxClient { v, _ := d.info.Mine(); return v }
							inTmux := func() bool { _, v := d.info.Mine(); return v }
							show(inTmux, func() {
								show(func() bool {
									_, ok := d.info.Session(mine().Session)
									return ok
								}, func() {
									s := func() session.TmuxSession { v, _ := d.info.Session(mine().Session); return v }
									ui.Row().Key("tmuxmine").Style(style.Width(style.Fill), style.Padding(6, 6, 6, 10), style.Gap(8), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Background(tok.Accent.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(tok.Accent.Alpha(0.3))).Children(func() {
										ui.Icon(icons.TmuxOn.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.Accent))
										ui.Text(val(func() string { return m.TmuxHereBanner(a.pv(s().Name)) })).Style(style.FontSize(theme.Footnote), style.Grow(1), style.Shrink(1))
										liveIconButton(func() IconButton {
											return IconButton{Icon: icons.Detach, Label: m.TmuxDetach(), Disabled: d.busy != "", Size: Small}
										}, func() {
											tty := mine().TTY
											a.tmuxRun(tc, tmuxBusyAll, func(ctx context.Context, client *ssh.Client) error {
												return session.TmuxDetach(ctx, client, tty)
											}, func() {
												if here.start != nil {
													here.start.setMark(nil)
												}
											})
										})
									})
								})
							})
							show(func() bool { return d.read && len(d.info.Sessions) == 0 }, func() {
								panelNote(tok, m.TmuxNone())
							}, func() {
								ui.ScrollView().Key("tmuxlist").Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
									ui.Column().Style(style.Width(style.Fill), style.Gap(theme.Space(2))).Children(func() {
										rows(func() []session.TmuxSession { return d.info.Sessions }, func(_ int, s session.TmuxSession) {
											anew(func() bool { return inTmux() && mine().Session == s.ID }, func(v bool) {
												a.tmuxCard(m, tok, tc, s, v)
											})
										})
									})
								})
							})
							a.tmuxFormView(m, tok, tc)
							a.tmuxConfirm(m, tc)
						})
					})
				})
			})
		})
	})
}

// tmuxCard is a session: its name, windows, clients and folder, its
// windows when opened, and what can be done to it.
func (a *App) tmuxCard(m locales.Messages, tok theme.Tokens, tc *conn, s session.TmuxSession, mine bool) {
	c := ui.Current()
	anew(func() *tmuxState { return a.tmux }, func(d *tmuxState) {
		busy := func() bool { return d.busy != "" }
		open := func() bool { return d.open[s.ID] }
		a.contentCard(tok).Style(style.Width(style.Fill), style.Padding(theme.Space(3)), style.Gap(theme.Space(2))).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
				softTile(icons.Tmux, tok.Tint(s.Name), 22)
				ui.Column().Style(style.Gap(2), style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
					ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
						ui.Text(val(func() string { return a.pv(s.Name) })).Style(style.FontSize(theme.Body), style.FontWeight(600), style.SingleLine(true), style.Shrink(1))
						if mine {
							ui.Box().Style(style.Padding(1, 7), style.Radius(theme.Capsule), style.Background(tok.Accent.Alpha(0.15)), style.NoShrink(true)).Children(func() {
								ui.Text(m.TmuxThisTerminal()).Style(style.FontSize(theme.Caption), style.FontWeight(500), style.TextColor(tok.Accent), style.SingleLine(true))
							})
						}
					})
					state, col := m.TmuxNotAttached(), tok.TextMuted
					if s.Attached > 0 {
						state, col = m.TmuxAttachedCount(s.Attached), tok.Success
					}
					ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
						dot(col)
						ui.Text(m.TmuxWindowCount(s.Windows)+" · "+state).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Shrink(1))
					})
				})
				liveIconButton(func() IconButton {
					ic, label := icons.Collapse, m.TmuxShowWindows()
					if open() {
						ic, label = icons.Expand, m.TmuxHideWindows()
					}
					return IconButton{Icon: ic, Label: label, Active: open(), Toggle: true, Disabled: len(s.Wins) == 0, Size: Small}
				}, func() {
					d.open[s.ID] = !open()
				})
			})
			// Its folder, and how long ago it was last used.
			if s.Path != "" || !s.Activity.IsZero() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
					t := ui.Text(val(func() string { return a.pv(s.Path) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Grow(1), style.Shrink(1), style.MinWidth(0))
					t.Style(style.Dynamic(val(func() style.Attr { return style.Font(a.termFamily()) })))
					if !s.Activity.IsZero() {
						d := func() time.Duration { return c.Now().Sub(s.Activity) }
						ui.Text(val(func() string { return m.TmuxActiveAgo(fmtDur(m, d())) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.NoShrink(true))
						tickDur(d)
					}
				})
			}
			show(open, func() {
				ui.Column().Key("wins").Style(style.Gap(2), style.Width(style.Fill), style.Padding(theme.Space(1), 0)).Children(func() {
					for _, w := range s.Wins {
						idx := strconv.Itoa(w.Index)
						ui.Row().Key("w"+idx).Style(style.Gap(6), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
							col := tok.Line
							if w.Active {
								col = tok.Accent
							}
							dot(col)
							ui.Text(val(func() string { return idx + ": " + a.pv(w.Name) })).Style(style.FontSize(theme.Footnote), style.SingleLine(true), style.Grow(1), style.Shrink(1), style.MinWidth(0))
							ui.Text(m.TmuxPaneCount(w.Panes)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.NoShrink(true))
							liveIconButton(func() IconButton {
								return IconButton{Icon: icons.Terminal, Label: m.TmuxAttachWindow(idx), Disabled: busy(), Size: Small}
							}, func() {
								a.tmuxAttach(tc, s.ID, w.Index)
							})
						})
					}
				})
			})
			ui.Row().Key("acts").Style(style.Gap(2), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Terminal, Label: m.TmuxAttachHere(), Disabled: busy() || mine || tmuxHere(tc) == nil}
				}, func() {
					a.tmuxAttach(tc, s.ID, -1)
				})
				liveIconButton(func() IconButton { return IconButton{Icon: icons.OpenInTab, Label: m.TmuxOpenTab(), Disabled: busy()} }, func() {
					a.tmuxOpenTab(tc, s.ID, -1)
				})
				liveIconButton(func() IconButton { return IconButton{Icon: icons.Rename, Label: m.TmuxRename(), Disabled: busy()} }, func() {
					a.openTmuxForm(tc, &s)
				})
				ui.Spacer()
				show(func() bool { return d.busy == s.ID }, func() {
					ui.Spinner()
				})
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Delete, Label: m.TmuxKill(), Danger: true, Disabled: busy()}
				}, func() {
					d.confirm, d.confirmID = true, s.ID
				})
			})
		})
	})
}

// tmuxFormView is the sheet creating or renaming a session.
func (a *App) tmuxFormView(m locales.Messages, tok theme.Tokens, tc *conn) {
	anew(func() *tmuxState { return a.tmux }, func(d *tmuxState) {
		show(func() bool { return d.formOpen }, func() {
			f := &d.form
			creating := f.id == ""
			title, ic := m.TmuxRename(), icons.Rename
			if creating {
				title, ic = m.TmuxNewSession(), icons.Tmux
			}
			stickyModal(&d.formOpen, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Gap(18), style.Width(400)).Children(func() {
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						tile(ic, theme.Brand, 36)
						sheetTitle(title)
					})
					ui.Form(func() {
						ui.Field(m.TmuxName(), func() {
							in := formTextInput(&f.name).OnSubmit(func() {
								a.submitTmuxForm(m, tc)
							}).AutoFocus()
							d.hold.apply(d.formSeq, in)
							in.OnChange(func() {
								f.err = ""
							})
						})
						show(func() bool { return f.err != "" }, func() {
							ui.Text(val(func() string { return f.err })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
						})
						if creating {
							ui.Field(m.TmuxDir(), func() {
								formTextInput(&f.dir).Placeholder(m.TmuxDirPlaceholder()).OnSubmit(func() {
									a.submitTmuxForm(m, tc)
								})
							})
							ui.Field(m.TmuxOpenIn(), func() {
								formSegmented(&f.where, false, m.TmuxThisTerminal(), m.NewTab(), m.TmuxOpenBackground()).
									Label(m.TmuxOpenIn())
							})
						}
					})
					ui.Row().Style(style.Gap(8)).Children(func() {
						ui.Spacer()
						pill(m.Cancel(), false, false, false, func() {
							d.formOpen = false
						})
						label := m.Save()
						if creating {
							label = m.Create()
						}
						pill(label, true, false, false, func() {
							a.submitTmuxForm(m, tc)
						})
					})
				})
			})
		})
	})
}

// tmuxConfirm asks before a session ends, saying so when terminals are
// still attached to it.
func (a *App) tmuxConfirm(m locales.Messages, tc *conn) {
	anew(func() *tmuxState { return a.tmux }, func(d *tmuxState) {
		show(func() bool { return d.confirm }, func() {
			s := func() session.TmuxSession { v, _ := d.info.Session(d.confirmID); return v }
			ok := func() bool { _, v := d.info.Session(d.confirmID); return v }
			show(func() bool { return !ok() }, func() {
				d.confirm = false
			}, func() {
				msg := func() string {
					msg := m.TmuxKillConfirm(a.pv(s().Name))
					if s().Attached > 0 {
						msg = m.TmuxKillConfirmAttached(a.pv(s().Name))
					}
					return msg
				}
				confirm(&d.confirm, func() string { return m.TmuxKill() }, msg, m.Cancel(), m.TmuxEnd(), func() {
					id := s().ID
					a.tmuxRun(tc, id, func(ctx context.Context, client *ssh.Client) error {
						return session.TmuxKill(ctx, client, id)
					}, nil)
				})
			})
		})
	})
}
