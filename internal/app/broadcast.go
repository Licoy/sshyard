package app

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/internal/vt"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The broadcast pane sends a command typed once to several terminals:
// those of the active tab, or of every tab, less those left out. Each
// terminal gets it as it takes a paste, as a snippet is sent.

var errBroadcastNoTarget = errors.New("broadcast: no terminal to send to")

// broadcastState is the broadcast pane's. None of it is saved: a
// command never goes anywhere on its own after a restart, nor does typing.
type broadcastState struct {
	// all sends to the terminals of every tab, not the active tab's only.
	all bool
	// left are the terminals left out, by pane (conn) ID.
	left map[int]bool
	// draft is the command typed; noEnter sends it without running it.
	draft   string
	noEnter bool
	// sent is how the last send went, by pane: nil once written. sending
	// counts the writes still going.
	sent    map[int]error
	sending int
	// confirm asks before sending held, several lines, run when
	// heldEnter; heldDraft when they are the draft's.
	confirm              bool
	held                 string
	heldEnter, heldDraft bool
	// live sends what is typed in a target to the other targets too;
	// synced are those targets, as of this frame, by pane ID.
	live   bool
	synced map[int]bool
	// pasteAsk asks before a paste of several lines, paste, into pane
	// pasteFrom while live.
	pasteAsk  bool
	paste     string
	pasteFrom int
	// history are the commands sent from the draft, the last last, kept
	// in memory only; back is how far Up went back in them, from typed.
	history []string
	back    int
	typed   string
}

// historyMax is how many commands sent the broadcast pane remembers.
const historyMax = 100

// remember keeps text, sent, the last of the history.
func (b *broadcastState) remember(text string) {
	b.back, b.typed = 0, ""
	if strings.TrimSpace(text) == "" || len(b.history) > 0 && b.history[len(b.history)-1] == text {
		return
	}
	b.history = append(b.history, text)
	if len(b.history) > historyMax {
		b.history = slices.Delete(b.history, 0, len(b.history)-historyMax)
	}
}

// recall steps through the history from text typed: back to an older
// command when up, else on to a newer one, and from the newest to what
// was typed. It reports false when there is none further.
func (b *broadcastState) recall(text string, up bool) (string, bool) {
	switch {
	case up && b.back < len(b.history):
		if b.back == 0 {
			b.typed = text
		}
		b.back++
	case !up && b.back > 0:
		b.back--
	default:
		return "", false
	}
	if b.back == 0 {
		return b.typed, true
	}
	return b.history[len(b.history)-b.back], true
}

// terminalPanes are the terminal panes of tabs, in order.
func (a *App) terminalPanes(tabs []*layout.Tab) []*conn {
	var out []*conn
	for _, t := range tabs {
		for _, p := range t.Panes() {
			if c := a.conns[p.Item.ID]; c != nil && c.kind == layout.Terminal && c.tv != nil && c.s != nil {
				out = append(out, c)
			}
		}
	}
	return out
}

// paneName names terminal pane c in a list of panes: its host, and its
// number when the host has more than one.
func (a *App) paneName(c *conn) string {
	name := a.pv(a.liveHost(c.host).Label())
	if c.termNo > 0 && a.hostTermPanes(c.host.ID) > 1 {
		name += " #" + strconv.Itoa(c.termNo)
	}
	return name
}

// broadcastPanes are the terminals a command may go to: the active tab's,
// or every tab's.
func (a *App) broadcastPanes() []*conn {
	if a.bc.all {
		return a.terminalPanes(a.allTabs())
	}
	// The active tab of the window the broadcast pane is in.
	ws := a.ws
	if c := a.toolPane(layout.Broadcast); c != nil {
		if w := a.winOf(c.id); w != nil {
			ws = w.ws
		}
	}
	if t := ws.ActiveTab(); t != nil {
		return a.terminalPanes([]*layout.Tab{t})
	}
	return nil
}

// broadcastTargets are the terminals a command goes to: the panes not
// left out.
func (a *App) broadcastTargets() []*conn {
	var out []*conn
	for _, c := range a.broadcastPanes() {
		if !a.bc.left[c.id] {
			out = append(out, c)
		}
	}
	return out
}

// multiLine reports text of several lines, once the line ends that end it
// are gone, as snippetBytes takes them off.
func multiLine(text string) bool {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	return strings.Contains(strings.TrimRight(text, "\n"), "\n")
}

// sendBroadcast starts writing text to each target, encoded for its
// terminal, run when enter. Each target's outcome lands in bc.sent: a
// terminal disconnected or unable to take the text safely is skipped, the
// others still get it. The error is why nothing could start.
func (a *App) sendBroadcast(text string, enter bool) error {
	if a.bc.sending > 0 {
		return errSnippetBusy
	}
	if err := assets.ValidateSnippetContent(text); err != nil {
		return err
	}
	targets := a.broadcastTargets()
	if len(targets) == 0 {
		return errBroadcastNoTarget
	}
	a.bc.sent = map[int]error{}
	for _, c := range targets {
		if c.s.Status().State != session.Connected {
			a.bc.sent[c.id] = errSnippetDisconnected
			continue
		}
		payload, err := snippetBytes(text, enter, c.s.Term.Modes())
		if err != nil {
			a.bc.sent[c.id] = err
			continue
		}
		w, err := c.s.CaptureInput()
		if err != nil {
			a.bc.sent[c.id] = errSnippetDisconnected
			continue
		}
		a.bc.sending++
		id, v := c.id, c.tv
		go func() {
			err := writeSnippet(w, payload)
			a.post(func() {
				a.bc.sending--
				a.bc.sent[id] = err
				if err == nil {
					v.offset, v.scrollAcc = 0, 0
					v.selected, v.selecting = false, false
				}
			})
		}()
	}
	return nil
}

// submitBroadcast sends the draft, as broadcastText does.
func (a *App) submitBroadcast() {
	a.broadcastText(a.bc.draft, !a.bc.noEnter, true)
}

// broadcastText sends text to the targets, run when enter; several lines
// it holds until confirmed. The draft's, once sent, goes to the history
// and leaves the draft.
func (a *App) broadcastText(text string, enter, draft bool) {
	if multiLine(text) {
		a.bc.held, a.bc.heldEnter, a.bc.heldDraft, a.bc.confirm = text, enter, draft, true
		return
	}
	a.startBroadcast(text, enter, draft)
}

// confirmBroadcast sends what is held.
func (a *App) confirmBroadcast() {
	text := a.bc.held
	a.bc.held = ""
	a.startBroadcast(text, a.bc.heldEnter, a.bc.heldDraft)
}

// startBroadcast sends text, telling why when it cannot; sent, the
// draft's goes to the history and leaves the draft.
func (a *App) startBroadcast(text string, enter, draft bool) {
	if err := a.sendBroadcast(text, enter); err != nil {
		a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: broadcastErrorText(m, err), Type: "error"} })
		return
	}
	if draft {
		a.bc.remember(text)
		if a.bc.draft == text {
			a.bc.draft = ""
		}
	}
}

// broadcastSnippet sends snippet id to the targets, as it is set to be
// sent, once the secrets are unlocked.
func (a *App) broadcastSnippet(id string) {
	if !a.unlocked() {
		a.withSecrets(func() { a.broadcastSnippet(id) })
		return
	}
	n, ok := a.store.Snippet(id)
	content, err := a.snippetContent(id)
	if err != nil || !ok {
		if err == nil {
			err = assets.ErrNotFound
		}
		a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: snippetErrorText(m, err), Type: "error"} })
		return
	}
	a.fillSnippet(n.Name, content, snippetVarsFor{submit: locales.Messages.BroadcastSend}, func(text string) error {
		a.broadcastText(text, n.SendEnter, false)
		return nil
	})
}

// syncSet are the terminals what is typed goes to while live: the
// targets, by pane ID; nil when not live.
func (a *App) syncSet() map[int]bool {
	if !a.bc.live || a.toolPane(layout.Broadcast) == nil {
		return nil
	}
	out := map[int]bool{}
	for _, c := range a.broadcastTargets() {
		out[c.id] = true
	}
	return out
}

// fanoutFrom is how terminal from sends what is typed in it to the other
// targets while live, each encoded for its own terminal; nil when from is
// not a target. A terminal disconnected is passed over.
func (a *App) fanoutFrom(from *conn) func(func(vt.Modes) []byte) {
	if !a.bc.live || a.toolPane(layout.Broadcast) == nil {
		return nil
	}
	targets := a.broadcastTargets()
	if !slices.Contains(targets, from) {
		return nil
	}
	return func(encode func(vt.Modes) []byte) {
		for _, c := range targets {
			if c == from || c.s.Status().State != session.Connected {
				continue
			}
			if b := encode(c.s.Term.Modes()); len(b) > 0 {
				c.tv.offset, c.tv.selected = 0, false
				c.tv.target.Write(b)
			}
		}
	}
}

// holdPaste holds a paste of several lines into terminal from while it
// sends to others, until confirmed. It reports whether it held it.
func (a *App) holdPaste(from *conn, text string) bool {
	if from.tv.fanout == nil || !multiLine(text) {
		return false
	}
	a.bc.paste, a.bc.pasteFrom, a.bc.pasteAsk = text, from.id, true
	return true
}

// pasteHeld pastes what is held into its terminal and the other targets.
func (a *App) pasteHeld() {
	text, from := a.bc.paste, a.conns[a.bc.pasteFrom]
	a.bc.paste = ""
	if from == nil || from.tv == nil {
		return
	}
	from.tv.fanout = a.fanoutFrom(from)
	from.tv.pasteNow(text)
}

// syncPasteDialog asks before a paste held.
func (a *App) syncPasteDialog(m locales.Messages) {
	show(func() bool { return !a.bc.pasteAsk }, func() {
		a.bc.paste = ""
	}, func() {
		n := func() int { return len(a.syncSet()) }
		confirm(&a.bc.pasteAsk, func() string { return m.BroadcastPasteTitle() }, func() string { return m.BroadcastPasteConfirm(strconv.Itoa(n())) }, m.Cancel(), m.Paste(), func() {
			a.pasteHeld()
		})
	})
}

// broadcastErrorText says why a send to a terminal, or all of them,
// failed.
func broadcastErrorText(m locales.Messages, err error) string {
	switch {
	case errors.Is(err, errBroadcastNoTarget):
		return m.BroadcastNoTarget()
	case errors.Is(err, errSnippetBusy):
		return m.BroadcastBusy()
	}
	return snippetErrorText(m, err)
}

// broadcastPanel is what the broadcast pane shows: where the command
// goes, the terminals it goes to, each with how the last send went, and
// the command, which takes the keyboard when focus.
func (a *App) broadcastPanel(m locales.Messages, tok theme.Tokens, focus func() bool) {
	panes := func() []*conn { return a.broadcastPanes() }
	targets := func() []*conn { return a.broadcastTargets() }
	ui.Column().Key("broadcast").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		// Short, the pane keeps the command: what is above it scrolls.
		gutterScroll(ui.ScrollView().Key("bc:list").Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Width(style.Fill))).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(2), theme.Space(3)), style.Gap(theme.Space(2))).Children(func() {
				var scope int
				linked(&scope, func() int {
					scope := 0
					if a.bc.all {
						scope = 1
					}
					return scope
				})
				formSegmented(&scope, false, m.BroadcastThisTab(), m.BroadcastAllTabs()).Style(style.AlignSelf(style.Start)).OnChange(func() { a.bc.all = scope == 1 })
				ui.Row().Key("bc:live").Style(style.Width(style.Fill), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
					ic := func() *icons.Icon {
						ic := icons.Keyboard
						if a.bc.live {
							ic = icons.KeyboardOn
						}
						return ic
					}
					ui.Icon(val(func() *ui.SVG { return ic().SVG })).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.Accent))
					ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(1)).Children(func() {
						ui.Text(m.BroadcastLive()).Style(style.FontSize(theme.Footnote), style.SingleLine(true))
						ui.Text(m.BroadcastLiveNote()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
					})
					formSwitch(&a.bc.live).Label(m.BroadcastLive()).Style(style.NoShrink(true))
				})
				show(func() bool { return len(panes()) > 0 }, func() {
					ui.Text(val(func() string { return m.BroadcastSelected(strconv.Itoa(len(targets())), strconv.Itoa(len(panes()))) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
				})
			})
			ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
			ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(2)), style.Gap(theme.Space(0.5))).Children(func() {
				show(func() bool { return len(panes()) == 0 }, func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(8), theme.Space(4)), style.Align(style.Center)).Children(func() {
						panelNote(tok, m.BroadcastNoTarget())
					})
				}, func() {
					rows(panes, func(_ int, cn *conn) {
						a.broadcastRow(m, tok, cn)
					})
				})
			})
		})
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
		a.broadcastComposer(m, tok, func() int { return len(targets()) }, focus)
	})
	ask(&a.bc.confirm, func() string { return m.BroadcastConfirmTitle() }, func() string { return m.BroadcastConfirm(strconv.Itoa(len(targets()))) },
		ui.AlertButton{Label: m.Cancel()}, ui.AlertButton{Label: m.BroadcastSend(), OnClick: a.confirmBroadcast})
	when(func() bool { return !a.bc.confirm }, func() {
		a.bc.held = ""
	})
}

// broadcastRow is a terminal of the broadcast panel: whether the command
// goes to it, and how the last send to it went.
func (a *App) broadcastRow(m locales.Messages, tok theme.Tokens, cn *conn) {
	st := func() session.State { return cn.s.Status().State }
	ui.Row().Key("bc:row:"+strconv.Itoa(cn.id)).Style(style.Width(style.Fill), style.MinHeight(32), style.Padding(theme.Space(1), theme.Space(2)), style.Gap(theme.Space(2)), style.Align(style.Center), style.Radius(theme.RadiusControl)).Children(func() {
		var on bool
		linked(&on, func() bool { return !a.bc.left[cn.id] })
		anew(func() string { return a.paneName(cn) }, func(name string) {
			formCheckbox(&on, name).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0)).OnChange(func() {
				if on {
					delete(a.bc.left, cn.id)
					return
				}
				if a.bc.left == nil {
					a.bc.left = map[int]bool{}
				}
				a.bc.left[cn.id] = true
			})
		})
		type sent struct {
			connected, done bool
			why             string
		}
		anew(func() sent {
			err, done := a.bc.sent[cn.id]
			v := sent{connected: st() == session.Connected, done: done}
			if err != nil {
				v.why = broadcastErrorText(m, err)
			}
			return v
		}, func(v sent) {
			switch {
			case !v.connected:
				ui.Text(m.SnippetDisconnected()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Shrink(1))
			case v.why != "":
				// Why, in its tooltip: the row keeps one line.
				ui.Row().Style(style.Gap(theme.Space(1)), style.Align(style.Center), style.NoShrink(true)).Label(v.why).Tooltip(v.why).Children(func() {
					ui.Icon(icons.Warning.SVG).Style(style.Width(12), style.Height(12), style.TextColor(tok.Danger))
					ui.Text(m.BroadcastNotSent()).Style(style.FontSize(theme.Caption), style.TextColor(tok.Danger), style.SingleLine(true))
				})
			case v.done:
				ui.Row().Style(style.Gap(theme.Space(1)), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					ui.Icon(icons.Check.SVG).Style(style.Width(12), style.Height(12), style.TextColor(tok.Success))
					ui.Text(m.BroadcastSent()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
				})
			}
		})
		anew(func() style.Color { return stateColor(tok, st()) }, func(v style.Color) {
			dot(v)
		})
	})
}

// broadcastComposer is where the command is typed: Enter sends it,
// Shift+Enter starts a new line.
func (a *App) broadcastComposer(m locales.Messages, tok theme.Tokens, targets func() int, focus func() bool) {
	ui.Column().Key("bc:composer").Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(theme.Space(3)), style.Gap(theme.Space(2))).Children(func() {
		in := ui.TextAreaBase(bind(&a.bc.draft)).Placeholder(m.BroadcastPlaceholder()).Lines(3, 8).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Mods != 0 {
					return false
				}
				switch k.Key {
				case ui.KeyEnter:
					text := k.Text()
					a.post(func() {
						a.bc.draft = text
						a.submitBroadcast()
					})
					return true
				case ui.KeyUp, ui.KeyDown:
					// A command of one line goes through those sent; in
					// several, the arrows move the caret.
					if text := k.Text(); !strings.Contains(text, "\n") {
						if s, ok := a.bc.recall(text, k.Key == ui.KeyUp); ok {
							k.SetText(s)
							return true
						}
					}
				}
				return false
			}).Key("bc:draft").Label(m.BroadcastPlaceholder()).Style(style.FontSize(theme.Body), style.Padding(theme.Space(1.5), theme.Space(2)), style.Width(style.Fill), style.Radius(theme.RadiusControl), style.Background(tok.Fill), style.Dynamic(val(func() style.Attr { return style.Font(a.termFamily()) })))
		when(focus, func() {
			a.focusReq = 0
			in.Focus()
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
			var run bool
			linked(&run, func() bool {
				run := !a.bc.noEnter
				return run
			})
			formCheckbox(&run, m.BroadcastRun()).Style(style.Shrink(1)).OnChange(func() { a.bc.noEnter = !run })
			ui.Spacer()
			show(func() bool { return a.bc.sending > 0 }, func() {
				ui.Spinner()
			})
			a.menuButton("bc:snippets", func() IconButton {
				return IconButton{Icon: icons.API, Label: m.BroadcastSnippet(), Disabled: targets() == 0 || a.bc.sending > 0}
			}, func() []menuEntry {
				return a.broadcastSnippetEntries(m)
			})
			empty := func() bool { return strings.TrimSpace(a.bc.draft) == "" }
			liveIconButton(func() IconButton {
				return IconButton{Icon: icons.Send, Label: m.BroadcastSend(), Prominent: true, Disabled: empty() || targets() == 0 || a.bc.sending > 0}
			}, func() {
				a.submitBroadcast()
			})
		})
	})
}

// broadcastSnippetEntries are the snippets, by group, each sent to the
// targets as it is chosen.
func (a *App) broadcastSnippetEntries(m locales.Messages) []menuEntry {
	all := a.store.Snippets()
	if len(all) == 0 {
		return []menuEntry{{Label: m.SnippetEmptyTitle(), Disabled: true}}
	}
	var out []menuEntry
	for i, n := range all {
		if i > 0 && n.Group != all[i-1].Group {
			out = append(out, menuSep)
		}
		note := m.SnippetInsert()
		if n.SendEnter {
			note = m.SnippetSendEnter()
		}
		id := n.ID
		out = append(out, menuEntry{Icon: icons.API, Label: n.Name, InlineNote: note, Do: func() { a.broadcastSnippet(id) }})
	}
	return out
}
