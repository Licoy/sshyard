package app

import (
	"errors"
	"maps"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/vt"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

// A reconnect keeps both the pane and its session, but starts a new shell.
type broadcastLink struct {
	s        *session.Session
	connects int
}

type broadcastGroup map[int]broadcastLink

func broadcastShell(c *conn) broadcastLink {
	if c != nil && c.kind == layout.Terminal && c.tv != nil && c.s != nil {
		if st := c.s.Status(); st.State == session.Connected {
			return broadcastLink{c.s, st.Connects}
		}
	}
	return broadcastLink{}
}

// Once collapsed, show all candidates on reopening but check only the
// pinned shells. Moving the pane or changing tabs never edits the group.
func (b *broadcastState) selected(c *conn) bool {
	if b.left[c.id] {
		return false
	}
	if b.fixed == nil {
		return true
	}
	link, ok := b.fixed[c.id]
	return ok && link == broadcastShell(c)
}

func (b *broadcastState) selectTerminal(c *conn, on bool) {
	b.epoch++
	if !on {
		if b.left == nil {
			b.left = map[int]bool{}
		}
		b.left[c.id] = true
		delete(b.fixed, c.id)
		return
	}
	if b.fixed != nil {
		link := broadcastShell(c)
		if link.s == nil {
			return
		}
		b.fixed[c.id] = link
	}
	delete(b.left, c.id)
}

func (a *App) broadcastActions(c *conn, m locales.Messages) []barAction {
	if !a.bc.live {
		return nil
	}
	return []barAction{{
		Key:    "collapse",
		Button: IconButton{Icon: icons.WinMinimize, Label: m.BroadcastCollapse(), Size: Tiny},
		Do:     func() { a.collapseBroadcast(c) },
	}}
}

func (a *App) collapseBroadcast(c *conn) {
	if a.conns[c.id] != c || c.kind != layout.Broadcast || !a.bc.live {
		return
	}
	// Capture now, before a queued close or another tab can change scope.
	fixed, owner := a.syncGroup(), a.winOf(c.id)
	if len(fixed) == 0 || owner == nil {
		a.stopBroadcastSync()
		return
	}
	a.bc.fixed = fixed
	a.bc.epoch++
	epoch := a.bc.epoch
	a.post(func() {
		if epoch != a.bc.epoch || a.conns[c.id] != c || !a.bc.live || a.winOf(c.id) != owner {
			return
		}
		a.bc.hidden = owner
		a.CloseSession(c.id)
		if t := owner.ws.ActiveTab(); t != nil {
			owner.focusReq = t.Focused().ID
		}
	})
}

func (a *App) stopBroadcastSync() {
	b := &a.bc
	b.live, b.synced = false, nil
	b.epoch++
	b.clearPaste()
	if b.hidden != nil {
		b.hidden, b.fixed = nil, nil
	}
}

func (a *App) closeBroadcast() {
	a.stopBroadcastSync()
	a.bc.fixed = nil
	a.bc.confirm, a.bc.held = false, ""
}

// syncGroup snapshots the live shells, including when the pane is absent.
func (a *App) syncGroup() broadcastGroup {
	b := &a.bc
	if !b.live {
		return nil
	}
	group := broadcastGroup{}
	if b.fixed != nil {
		for id, link := range b.fixed {
			if !b.left[id] && broadcastShell(a.conns[id]) == link {
				group[id] = link
			}
		}
	} else if a.toolPane(layout.Broadcast) != nil {
		for _, c := range a.broadcastTargets() {
			if link := broadcastShell(c); link.s != nil {
				group[c.id] = link
			}
		}
	}
	return group
}

// syncSet updates the indicators and retires shells as they disappear.
func (a *App) syncSet() map[int]bool {
	if !a.bc.live {
		return nil
	}
	group := a.syncGroup()
	if a.bc.fixed != nil {
		a.bc.fixed = group
	}
	if len(group) == 0 {
		a.stopBroadcastSync()
		return nil
	}
	out := map[int]bool{}
	for id := range group {
		out[id] = true
	}
	return out
}

// Scope callbacks to one input event. A paste chosen from the menu has
// its own event, possibly long after the pointer press that opened it.
func (a *App) syncInput(c *conn) func() {
	c.tv.fanout = a.fanoutFrom(c)
	c.tv.holdPaste = func(text string) bool { return a.holdPaste(c, text) }
	return func() { c.tv.fanout, c.tv.holdPaste = nil, nil }
}

// A menu or delayed input can still hold a terminal's previous callback.
// Never send that input after stopping, changing targets or reconnecting.
func (a *App) fanoutFrom(from *conn) func(func(vt.Modes) []byte) {
	group, epoch := a.syncGroup(), a.bc.epoch
	if _, ok := group[from.id]; !ok || a.conns[from.id] != from {
		return nil
	}
	return func(encode func(vt.Modes) []byte) {
		if epoch != a.bc.epoch || !maps.Equal(group, a.syncGroup()) {
			return
		}
		a.relaySynced(group, from.id, encode)
	}
}

func (a *App) relaySynced(group broadcastGroup, from int, encode func(vt.Modes) []byte) {
	for id, link := range group {
		if id != from && a.sendSynced(link, encode(link.s.Term.Modes())) {
			tv := a.conns[id].tv
			tv.offset, tv.selected = 0, false
		}
	}
}

func (a *App) sendSynced(link broadcastLink, payload []byte) bool {
	if len(payload) == 0 {
		return false
	}
	if err := link.s.SendAtConnection(link.connects, payload); err != nil {
		if errors.Is(err, session.ErrInputBusy) {
			a.snippetSendResult(errSnippetBusy)
		} else {
			a.snippetSendResult(errSnippetDisconnected)
		}
		return false
	}
	return true
}

func (b *broadcastState) clearPaste() {
	b.pasteAsk, b.paste, b.pasteFrom, b.pasteGroup = false, "", 0, nil
}

// Hold the actual recipients with the text. A confirmation must never
// authorize a different terminal, even if the count is unchanged.
func (a *App) holdPaste(from *conn, text string) bool {
	if from.tv.fanout == nil || !multiLine(text) {
		return false
	}
	group := a.syncGroup()
	if _, ok := group[from.id]; !ok {
		return false
	}
	a.bc.paste, a.bc.pasteFrom, a.bc.pasteAsk, a.bc.pasteGroup = text, from.id, true, group
	return true
}

func (a *App) pasteHeld() {
	text, id, group := a.bc.paste, a.bc.pasteFrom, a.bc.pasteGroup
	a.bc.clearPaste()
	if group == nil {
		return
	}
	if !maps.Equal(group, a.syncGroup()) {
		a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.BroadcastPasteChanged(), Type: "error"} })
		return
	}
	from := a.conns[id]
	encode := func(m vt.Modes) []byte { return pasteBytes(text, m) }
	if !a.sendSynced(group[id], encode(from.s.Term.Modes())) {
		return
	}
	from.tv.suggest.pasted(from.s.Term, text)
	from.tv.noteInput()
	a.relaySynced(group, id, encode)
}
