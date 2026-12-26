package app

import (
	"github.com/Licoy/sshyard/internal/fileicons"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// extView is what a files pane shows of its external edits: the list
// (open), the question asked of one (prompt), the ones put off until
// they change, and the one whose tracking is to stop.
type extView struct {
	open       bool
	prompt     *extEdit
	promptOpen bool
	hushed     map[*extEdit]extHush
	stop       *extEdit
	stopOpen   bool
}

// extHush is what an edit was when its question was put off: it is asked
// again once that changes.
type extHush struct {
	state extState
	sum   [32]byte
}

func hushOf(ed *extEdit) extHush { return extHush{state: ed.state, sum: ed.observed.sum} }

// needsAnswer says an edit waits on the user: a save to upload, in ask
// mode, or a conflict with the server.
func (ed *extEdit) needsAnswer() bool {
	return ed.state == extConflict || ed.state == extChanged && ed.ask
}

// extEditEntry is the menu entry that edits the file p in an external
// editor: the one editor, a submenu of them, or one that sets one up.
func (a *App) extEditEntry(cn *conn, remote bool, p string, size int64, disabled bool, m locales.Messages) menuEntry {
	eds := a.settings.ExternalEditors
	edit := func(ed settings.ExternalEditor) func() {
		return func() { a.editExternally(cn, remote, p, size, extHow{editor: &ed}) }
	}
	switch len(eds) {
	case 0:
		return menuEntry{Icon: icons.ExternalEdit, Label: m.SetUpExternalEditor(), Do: func() { a.openSetting(prefFiles, m.ExternalEditors()) }}
	case 1:
		return menuEntry{Icon: icons.ExternalEdit, Label: m.EditExternallyIn(editorLabel(eds[0])), Disabled: disabled, Do: edit(eds[0])}
	}
	sub := make([]menuEntry, len(eds))
	for i, ed := range eds {
		sub[i] = menuEntry{Label: editorLabel(ed), Do: edit(ed)}
	}
	return menuEntry{Icon: icons.ExternalEdit, Label: m.EditExternally(), Disabled: disabled, Sub: sub}
}

// hiddenEntry switches the hidden files of the remote, or local, side of
// every files pane on and off (toggleHidden).
func (a *App) hiddenEntry(remote bool, m locales.Messages) menuEntry {
	return a.bound(actToggleHidden, menuEntry{Icon: icons.ShowHidden, Label: hiddenLabel(m, remote), Checked: a.showsHidden(remote), Do: func() { a.toggleHidden(remote) }})
}

// extEditsAction is the header's button for the pane's external edits,
// with how many there are; red while one needs a hand.
func (a *App) extEditsAction(cn *conn, m locales.Messages) barAction {
	fs := cn.fs
	b := IconButton{Icon: icons.ExternalEdit, Label: m.ExternalEdits(), Active: fs.extView.open, Size: Tiny, Badge: strconv.Itoa(len(fs.edits))}
	for _, ed := range fs.edits {
		if ed.state == extConflict || ed.state == extFailed {
			b.BadgeDanger = true
		}
	}
	return barAction{Key: "extedits", Button: b, Do: func() { fs.extView.open = true }}
}

// extStateText is what an edit's row says of it, and its color.
func extStateText(m locales.Messages, tok theme.Tokens, ed *extEdit) (string, s.Color) {
	switch ed.state {
	case extOpening:
		return m.ExtStateOpening(), tok.TextMuted
	case extChanged:
		return m.ExtStateChanged(), tok.Warning
	case extUploading:
		return m.ExtStateUploading(), tok.TextMuted
	case extConflict:
		return m.ExtStateConflict(), tok.Danger
	case extFailed:
		return m.ExtStateFailed(), tok.Danger
	}
	return m.ExtStateWatching(), tok.Success
}

// extViews draws what a pane asks and shows of its external edits.
func (a *App) extViews(cn *conn, tok theme.Tokens, m locales.Messages) {
	a.extEditsSheet(cn, tok, m)
	a.extPromptView(cn, m)
	a.extStopView(cn, m)
	a.extCloseView(cn, m)
}

// extEditsSheet lists the files of the pane open in other apps: what
// each is at, and what can be done to it.
func (a *App) extEditsSheet(cn *conn, tok theme.Tokens, m locales.Messages) {
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		v := &fs.extView
		show(func() bool { return v.open }, func() {
			modal(&v.open, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Key("extedits").Style(s.Gap(14), s.Width(600)).Children(func() {
					ui.Row().Style(s.Gap(12), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						tile(icons.ExternalEdit, theme.Brand, 36)
						ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1)).Children(func() {
							sheetTitle(m.ExternalEdits())
							ui.Text(m.ExternalEditsNote()).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted))
						})
					})
					box := ui.Column().Style(s.MinHeight(120), s.MaxHeight(360), s.Width(s.Fill), s.Padding(6), s.Radius(theme.RadiusCard-2), s.Background(tok.Fill))
					box.Children(func() {
						show(func() bool { return len(fs.edits) == 0 }, func() {
							ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
								ui.Text(m.ExternalEditsEmpty()).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted))
							})
						}, func() {
							ui.ScrollView().Key("extscroll").Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
								ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
									rows(func() []*extEdit { return fs.edits }, func(i int, ed *extEdit) {
										a.extEditRow(cn, tok, m, i, ed)
									})
								})
							})
						})
					})
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.Spacer()
						pill(m.Close(), true, false, false, func() {
							v.open = false
						})
					})
				})
			})
		})
	})
}

func (a *App) extEditRow(cn *conn, tok theme.Tokens, m locales.Messages, i int, ed *extEdit) {
	name := func() string { return shownName(ed.name) }
	ui.Column().Key("ext:"+strconv.Itoa(i)).Style(s.Width(s.Fill), s.Padding(6, 8), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
			anew(func() *fileicons.Icon { return entryIcon(sftpsvc.Entry{Name: ed.name}) }, func(v *fileicons.Icon) {
				fileImage(v, 20)
			})
			ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(val(name)).Style(s.FontSize(theme.Footnote), s.FontWeight(600), s.SingleLine(true))
				where := func() string { return a.pv(shownName(ed.remote)) }
				ui.Text(val(where)).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted), s.SingleLine(true)).Tooltip(val(where))
			})
			text := func() string { v, _ := extStateText(m, tok, ed); return v }
			col := func() s.Color { _, v := extStateText(m, tok, ed); return v }
			ui.Row().Style(s.NoShrink(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				show(func() bool { return ed.state == extOpening || ed.state == extUploading }, func() {
					ui.Spinner().Style(s.Width(12), s.Height(12))
				})
				lbl := ui.Text(val(text)).Style(s.FontSize(theme.Caption), s.SingleLine(true), s.Dynamic(val(func() s.Attr { return s.TextColor(col()) })))
				lbl.Tooltip(val(func() string {
					if ed.err == nil {
						return ""
					}
					return externalErrorText(m, ed.err)
				}))
			})
			ui.Row().Style(s.NoShrink(true), s.Gap(2)).Children(func() {
				canUpload := func() bool { return ed.state == extChanged || ed.state == extFailed }
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Upload, Label: m.ExtUploadNow(name()), Size: Small, Disabled: !canUpload()}
				}, func() {
					a.extUploadNow(cn, ed)
				})
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.OpenFile, Label: m.ExtReveal(name()), Size: Small, Disabled: ed.state == extOpening || a.p.OpenPath == nil}
				}, func() {
					a.extReveal(cn, ed)
				})
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Close, Label: m.ExtStop(name()), Size: Small, Danger: true, Disabled: ed.state == extUploading}
				}, func() {
					a.askExtStop(cn, ed)
				})
			})
		})
		show(func() bool { return ed.state == extConflict }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Padding(0, 0, 0, 30)).Children(func() {
				pill(m.ExtTakeServer(), false, false, false, func() {
					a.extTakeServer(cn, ed)
				})
				pill(m.ExtOverwrite(), false, true, false, func() {
					a.extOverwrite(cn, ed)
				})
			})
		})
	})
}

// askExtStop stops tracking an edit, after asking when its copy holds
// changes the server does not have.
func (a *App) askExtStop(cn *conn, ed *extEdit) {
	for _, u := range cn.fs.extUnsynced() {
		if u == ed {
			cn.fs.extView.stop, cn.fs.extView.stopOpen = ed, true
			return
		}
	}
	a.extStop(cn, ed)
}

func (a *App) extStopView(cn *conn, m locales.Messages) {
	v := &cn.fs.extView
	anew(func() *extEdit { return v.stop }, func(ed *extEdit) {
		if ed == nil {
			return
		}
		confirm(&v.stopOpen, func() string { return m.ExtStopTitle(shownName(ed.name)) }, func() string { return m.ExtStopMessage() }, m.Cancel(), m.ExtStopConfirm(), func() {
			a.extStop(cn, ed)
		})
		when(func() bool { return !v.stopOpen }, func() {
			v.stop = nil
		})
	})
}

// extPromptView asks about the first edit waiting on the user, unless
// that question was put off and nothing changed since.
func (a *App) extPromptView(cn *conn, m locales.Messages) {
	on(func() *filesState { return cn.fs }, func(fs *filesState) {
		v := &fs.extView
		// next is the first edit that asks, none while the list, when open,
		// answers there.
		next := func() *extEdit {
			if v.open {
				return nil
			}
			for _, e := range fs.edits {
				if _, hushed := v.hushed[e]; e.needsAnswer() && !hushed {
					return e
				}
			}
			return nil
		}
		always(func() {
			for e, h := range v.hushed {
				if fs.externalEdit(e.remote) != e || h != hushOf(e) {
					delete(v.hushed, e)
				}
			}
			if ed := next(); v.prompt != ed {
				v.prompt, v.promptOpen = ed, ed != nil
			}
		})
		type asked struct {
			ed       *extEdit
			conflict bool
		}
		on(func() asked { return asked{v.prompt, v.prompt != nil && v.prompt.state == extConflict} }, func(q asked) {
			ed := q.ed
			if ed == nil {
				return
			}
			name := func() string { return shownName(ed.name) }
			if q.conflict {
				ask(&v.promptOpen, func() string { return m.ExtConflictTitle(name()) }, m.ExtConflictMessage, ui.AlertButton{Label: m.ExtLater()},
					ui.AlertButton{Label: m.ExtTakeServer(), OnClick: func() { a.extTakeServer(cn, ed) }},
					ui.AlertButton{Label: m.ExtOverwrite(), OnClick: func() { a.extOverwrite(cn, ed) }})
			} else {
				ask(&v.promptOpen, func() string { return m.ExtAskTitle(name()) }, func() string { return m.ExtAskMessage(name()) },
					ui.AlertButton{Label: m.ExtDontUpload(), OnClick: func() { a.extSkip(cn, ed) }},
					ui.AlertButton{Label: m.Upload(), OnClick: func() { a.extUploadNow(cn, ed) }})
			}
			when(func() bool { return !v.promptOpen && v.prompt == ed }, func() {
				if ed.needsAnswer() {
					if v.hushed == nil {
						v.hushed = map[*extEdit]extHush{}
					}
					v.hushed[ed] = hushOf(ed)
				}
				v.prompt = nil
			})
		})
	})
}

// extCloseView confirms closing a pane whose external edits have changes
// the server does not have; once none is left it closes without asking.
func (a *App) extCloseView(cn *conn, m locales.Messages) {
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		show(func() bool { return fs.extCloseAsk }, func() {
			left := func() []*extEdit { return fs.extUnsynced() }
			when(func() bool { return len(left()) == 0 }, func() { a.extConfirmClose(cn) })
			show(func() bool { return len(left()) > 0 }, func() {
				names := func() []string {
					names := make([]string, 0, 4)
					for i, ed := range left() {
						if i == 3 {
							names = append(names, "…")
							break
						}
						names = append(names, shownName(ed.name))
					}
					return names
				}
				open := true
				confirm(&open, func() string { return m.ExtCloseTitle() }, func() string { return m.ExtCloseMessage(strings.Join(names(), m.ExtNameSeparator())) }, m.Cancel(), m.ExtCloseAnyway(), func() {
					a.extConfirmClose(cn)
				})
				when(func() bool { return !open }, func() { fs.extCloseAsk, fs.extCloseDo = false, nil })
			})
		})
	})
}
