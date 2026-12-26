package app

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/applock"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// methodLabel names a method of the app lock.
func methodLabel(m locales.Messages, method applock.Method) string {
	switch method {
	case applock.Password:
		return m.AppLockPassword()
	case applock.TOTP:
		return m.AppLockTotp()
	case applock.Both:
		return m.AppLockBoth()
	}
	return m.AppLockOff()
}

// idleLabel names a choice of applock.IdleChoices.
func idleLabel(m locales.Messages, minutes int) string {
	if minutes <= 0 {
		return m.AppLockNever()
	}
	return m.AppLockMinutes(strconv.Itoa(minutes))
}

// lockView is the main window while the app is locked: the fields that
// open it, and the store's unlock it may need for a one-time code.
func (a *App) lockView() {
	c := ui.Current()
	tok := currentTokens()
	m := locales.In(c.Locale())
	l := &a.lock
	wait := func() string { return a.waitText(m) }
	tick(func() time.Duration {
		if wait() != "" {
			return time.Second
		}
		return 0
	})
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(tok.Canvas), style.TextColor(tok.Text)).Children(func() {
		ui.Row().Key("locked-title").Style(style.Height(bandHeight()), style.Width(style.Fill)).DragWindow().Children(func() {
			ui.Spacer()
			a.windowButtons(m, tok)
		})
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(theme.Space(4))).Children(func() {
			ui.Image(a.logo).Style(style.Width(64), style.Height(64), style.Radius(theme.RadiusSheet)).Label(m.AppName())
			sheetTitle(m.AppLockedTitle())
			// A reset waits for the app to start again; a cancelled quit
			// leaves it here.
			show(func() bool { return l.resetting }, func() {
				ui.Text(m.AppLockResetPending()).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted), style.TextAlign(style.Center), style.MaxWidth(420))
				pill(m.AppLockResetRestart(), true, false, false, func() {
					a.relaunch()
				})
			}, func() {
				show(func() bool { return l.broken }, func() {
					ui.Text(m.AppLockBroken()).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted), style.TextAlign(style.Center), style.MaxWidth(420))
					show(func() bool { return l.err != "" }, func() {
						ui.Text(val(func() string { return l.err })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger), style.TextAlign(style.Center), style.MaxWidth(420))
					})
					// The store's record of the lock restores it.
					ui.Row().Style(style.Gap(theme.Space(2))).Children(func() {
						pill(m.AppLockResetEllipsis(), false, true, false, func() {
							l.resetOpen = true
						})
						show(func() bool { return !a.unlocked() }, func() {
							pill(m.SecretsRetry(), true, false, func() bool { return a.unlock.busy }, func() {
								a.withSecrets(nil)
							})
						})
					})
				}, func() {
					method := func() applock.Method { return l.cfg.Method }
					prompt := func() string {
						prompt := m.AppLockedPasswordPrompt()
						switch method() {
						case applock.TOTP:
							prompt = m.AppLockedCodePrompt()
						case applock.Both:
							prompt = m.AppLockedBothPrompt()
						}
						return prompt
					}
					ui.Text(val(prompt)).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted), style.TextAlign(style.Center), style.MaxWidth(420))
					ui.Column().Style(style.Width(320), style.Gap(theme.Space(3))).Children(func() {
						ui.Form(func() {
							first := true
							field := func(key, label string, value *string, code bool) {
								ui.Field(label, func() {
									in := formTextInput(value).OnSubmit(func() { a.SubmitAppUnlock(m) })
									if code {
										// A code alone opens as soon as it is typed.
										in.MaxLength(applock.Digits).OnChange(func() {
											if !method().NeedsPassword() && len(*value) == applock.Digits {
												a.SubmitAppUnlock(m)
											}
										})
									} else {
										in.Password(true)
									}
									in.Disabled(val(func() bool { return l.busy }))
									if first {
										in.AutoFocus()
										l.hold.apply(l.gen, in.Element)
										first = false
									}
								})
							}
							show(func() bool { return method().NeedsPassword() }, func() {
								on(func() string { return "lock:pw:" + strconv.Itoa(l.gen) }, func(v string) {
									field(v, m.AppLockPassword(), &l.password, false)
								})
							})
							show(func() bool { return method().NeedsCode() }, func() {
								on(func() string { return "lock:code:" + strconv.Itoa(l.gen) }, func(v string) {
									field(v, m.AppLockCode(), &l.code, true)
								})
							})
						})
						show(func() bool {
							msg := cmp.Or(wait(), l.err)
							return msg != ""
						}, func() {
							msg := func() string { return cmp.Or(wait(), l.err) }
							ui.Text(val(msg)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
						})
						ui.Row().Style(style.Width(style.Fill)).Children(func() {
							pill(m.AppLockResetEllipsis(), false, false, func() bool { return l.busy }, func() {
								l.resetOpen = true
							})
							ui.Spacer()
							pill(m.AppLockUnlock(), true, false, func() bool { return l.busy || wait() != "" }, func() {
								a.SubmitAppUnlock(m)
							})
						})
					})
				})
			})
		})
	})
	confirm(&l.resetOpen, func() string { return m.AppLockResetTitle() }, func() string { return m.AppLockResetBody() }, m.Cancel(), m.AppLockReset(), func() {
		if msg := a.ResetAppLock(m); msg != "" {
			l.err = msg
		}
	})
	a.unlockModal(m, tok)
	a.masterPasswordView(m)
}

// lockedWindowView is an editor's window while the app is locked: it
// opens in the main window, and the window's title names no file.
func (a *App) lockedWindowView(cn *conn) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Watch(val(func() bool { return cn.ed.win != nil && cn.ed.title != m.AppName() }), func(stale, _ bool) {
		if ew := cn.ed; stale {
			ew.title = m.AppName()
			w, title := ew.win, ew.title
			go w.SetTitle(title)
		}
	})
	a.lockedBody()
}

// lockedBody is what a window but the main one shows while the app is
// locked, or its secrets are: no more than the way to the main window,
// whose lock screen opens it.
func (a *App) lockedBody() {
	c := ui.Current()
	tok := currentTokens()
	m := locales.In(c.Locale())
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.TextColor(tok.Text), style.Align(style.Center), style.Justify(style.Center), style.Gap(theme.Space(4))).Children(func() {
		glyph(icons.Lock, tok.TextMuted, 32)
		sheetTitle(m.AppLockedTitle())
		pill(m.AppLockShowMain(), true, false, false, func() {
			a.activateMainWindow()
		})
	})
}

// lockFormView is the sheet setting the app lock up, changing or
// removing it.
func (a *App) lockFormView(m locales.Messages) {
	on(func() *lockForm { return a.lock.form }, func(f *lockForm) {
		if f == nil {
			return
		}
		tok := currentTokens()
		cur := func() applock.Config { return a.lock.cfg }
		title, action := m.AppLockEnableTitle(), m.Save()
		switch f.mode {
		case lockChange:
			title = m.AppLockChangeTitle()
		case lockDisable:
			title, action = m.AppLockDisableTitle(), m.AppLockTurnOff()
		}
		// The method may come to need one as it is chosen.
		when(func() bool { return a.freshSecret(f) && f.secret == nil }, func() { a.ensureSecret(f) })
		stickyModal(&a.lock.formOpen, func(panel ui.Element) {
			sheet(panel, tok)
			ui.Column().Style(style.Gap(18), style.Width(460)).Children(func() {
				ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
					tile(icons.Lock, tok.TintAt(6), 36)
					sheetTitle(title)
				})
				// Each field submits the sheet; the first one holds the focus.
				first := true
				field := func(key, label string, value *string, code bool) {
					ui.Field(label, func() {
						in := formTextInput(value).OnSubmit(func() { a.SubmitLockForm(m) })
						if code {
							in.MaxLength(applock.Digits)
						} else {
							in.Password(true)
						}
						in.Disabled(val(func() bool { return f.busy }))
						if first {
							in.AutoFocus()
							a.lock.formHold.apply(f, in.Element)
							first = false
						}
					})
				}
				next := func() applock.Method { return f.next() }
				ui.Form(func() {
					show(func() bool { return f.mode != lockEnable }, func() {
						show(func() bool { return cur().Method.NeedsPassword() }, func() {
							field("lf:curpw", m.AppLockCurrentPassword(), &f.curPassword, false)
						})
						show(func() bool { return cur().Method.NeedsCode() }, func() {
							field("lf:curcode", m.AppLockCurrentCode(), &f.curCode, true)
						})
					})
					show(func() bool { return !(f.mode == lockDisable) }, func() {
						labels := make([]string, len(applock.Methods))
						for i, method := range applock.Methods {
							labels[i] = methodLabel(m, method)
						}
						ui.Field(m.AppLockMethod(), func() {
							formSegmented(&f.method, func() bool { return f.busy }, labels...).Label(m.AppLockMethod())
						})
						show(func() bool { return next().NeedsPassword() }, func() {
							field("lf:pw", m.AppLockPassword(), &f.password, false)
							field("lf:confirm", m.ConfirmPassword(), &f.confirm, false)
						})
						on(func() int {
							switch {
							case !next().NeedsCode():
								return 1
							case !a.freshSecret(f):
								return 2
							default:
								return 3
							}
						}, func(v int) {
							switch v {
							case 1: // !next().NeedsCode()
							case 2: // !a.freshSecret(f)
								ui.Field("", func() {
									ui.Text(m.AppLockKeepAuthenticator()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
								})
							case 3: //
								ui.Field("", func() {
									ui.Column().Style(style.Gap(8), style.Width(style.Fill), style.MinWidth(0)).Children(func() {
										ui.Text(m.AppLockScan()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
										ui.Row().Style(style.Gap(16), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
											show(func() bool { return f.qr != nil }, func() {
												ui.Image(f.qr).Style(style.Width(132), style.Height(132), style.NoShrink(true), style.Radius(theme.RadiusSmall)).Label(m.AppLockQrAlt())
											})
											ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(4)).Children(func() {
												ui.Text(m.AppLockSetupKey()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
												ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
													ui.Text(val(func() string { return groupKey(applock.EncodeSecret(f.secret)) })).Style(style.FontSize(theme.Footnote), style.Shrink(1), style.MinWidth(0), style.Dynamic(val(func() style.Attr { return style.Font(a.fonts.term) }))).Selectable()
													iconButton(icons.Copy, m.AppLockCopyKey(), func() {
														a.copySecret(applock.EncodeSecret(f.secret))
													})
												})
											})
										})
									})
								})
								field("lf:code", m.AppLockCode(), &f.code, true)
							}
						})
					})
				})
				show(func() bool { return f.err != "" }, func() {
					ui.Text(val(func() string { return f.err })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
				})
				ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(tok.Line))
				ui.Row().Style(style.Gap(8)).Children(func() {
					ui.Spacer()
					pill(m.Cancel(), false, false, false, func() {
						a.lock.formOpen = false
					})
					pill(action, true, f.mode == lockDisable, func() bool { return f.busy }, func() {
						a.SubmitLockForm(m)
					})
				})
			})
		})
		when(func() bool { return !a.lock.formOpen && a.lock.form == f }, func() {
			a.closeLockForm()
		})
	})
}

// groupKey is a setup key in groups of four, as it is easier to type.
func groupKey(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// securityPage is the settings' page of the app lock.
func (a *App) securityPage(m locales.Messages, tok theme.Tokens) {
	c := ui.Current()
	cfg := func() applock.Config { return a.lock.cfg }
	enabled := func() bool { return cfg().Enabled() }
	a.settingsSection(tok, icons.Lock, m.AppLockSection(), func(g *settingsGroup) {
		g.liveRow(m.AppLockMethod(), func() string { return methodLabel(m, cfg().Method) }, func() {
			show(func() bool { return !enabled() }, func() {
				pill(m.AppLockEnableEllipsis(), false, false, false, func() {
					a.openLockForm(lockEnable)
				})
			}, func() {
				pill(m.AppLockDisableEllipsis(), false, true, false, func() {
					a.openLockForm(lockDisable)
				})
				pill(m.AppLockChangeEllipsis(), false, false, false, func() {
					a.openLockForm(lockChange)
				})
			})
		})
		g.row(m.AppLockIdle(), m.AppLockIdleNote(), func() {
			labels := make([]string, len(applock.IdleChoices))
			for i, n := range applock.IdleChoices {
				labels[i] = idleLabel(m, n)
			}
			sel := idleLabel(m, cfg().IdleMinutes)
			formSelect(&sel, labels).Label(m.AppLockIdle()).Style(style.Width(140)).OnChange(func() {
				if i := slices.Index(labels, sel); i >= 0 {
					if err := a.setLockIdle(applock.IdleChoices[i]); err != nil {
						c.AddToast(ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"})
					}
				}
			})
		})
		g.row(m.AppLockOnSleep(), "", func() {
			var sleep bool
			linked(&sleep, func() bool {
				sleep := cfg().LockOnSleep
				return sleep
			})
			formSwitch(&sleep).Label(m.AppLockOnSleep()).OnChange(func() {
				if err := a.setLockOnSleep(sleep); err != nil {
					c.AddToast(ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"})
				}
			})
		})
		g.row(m.AppLockNow(), "", func() {
			pill(m.AppLockAction(), false, false, func() bool { return !enabled() }, func() {
				a.LockApp()
			})
		})
	})
	ui.Text(m.AppLockScopeNote()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.Padding(0, 4))
}
