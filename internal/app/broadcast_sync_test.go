package app

import (
	"maps"
	"slices"
	"testing"

	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/vt"
	"github.com/Licoy/sshyard/locales"
)

func checkSyncGroup(t *testing.T, a *App, want ...*conn) {
	t.Helper()
	ids := map[int]bool{}
	for _, c := range want {
		ids[c.id] = true
	}
	if a.bc.live != (len(ids) > 0) || !maps.Equal(a.bc.synced, ids) {
		t.Fatalf("live=%v synced=%v, want %v", a.bc.live, a.bc.synced, ids)
	}
	for _, tab := range a.allTabs() {
		selected := slices.ContainsFunc(tab.Items(), func(item layout.Item) bool { return ids[item.ID] })
		if a.tabSynced(tab) != selected {
			t.Fatalf("wrong synchronization state for tab %d", tab.ID)
		}
	}
}

func TestCollapseBroadcastCurrentTab(t *testing.T) {
	a, tt, cs, shells := broadcastPair(t)
	a.ws.Activate(cs[0].id)
	a.ToggleTool(layout.Broadcast)
	a.bc.live = true
	a.bc.draft = "unfinished"
	a.collapseBroadcast(a.toolPane(layout.Broadcast))
	// The close runs later. Even the intervening tab change cannot retarget it.
	a.ws.Activate(cs[2].id)
	frame(tt)
	if a.toolPane(layout.Broadcast) != nil || a.bc.hidden != a.main || a.fanoutFrom(cs[2]) != nil {
		t.Fatal("collapsed pane remained open or picked up the new tab")
	}
	checkSyncGroup(t, a, cs[0], cs[1])
	keyIn(a, cs[1], inputEvent{Kind: inputText, Text: "x"})
	readExactly(t, tt, shells[0], "x")
	readExactly(t, tt, shells[1], "x")
	if !cs[2].s.LastInput().IsZero() {
		t.Fatal("newly active terminal received input")
	}

	_, restore := a.railAction(locales.In("en"), "broadcast")
	restore()
	frame(tt)
	if !a.toolHere(layout.Broadcast) || a.bc.hidden != nil || a.bc.draft != "unfinished" {
		t.Fatal("rail did not restore the existing configuration")
	}
	if !slices.Equal(a.broadcastTargets(), cs[:2]) || len(a.broadcastPanes()) != 3 {
		t.Fatal("restoring on another tab changed the selected terminals")
	}
	checkSyncGroup(t, a, cs[0], cs[1])
	a.CloseSession(a.toolPane(layout.Broadcast).id)
	checkSyncGroup(t, a)
	a.ToggleTool(layout.Broadcast)
	if a.fanoutFrom(cs[0]) != nil || a.bc.fixed != nil {
		t.Fatal("ordinary close left a live group")
	}
}

func TestCollapseBroadcastAllTabsAndStop(t *testing.T) {
	a, tt, cs, shells := broadcastPair(t)
	a.ToggleTool(layout.Broadcast)
	a.bc.live, a.bc.all = true, true
	a.bc.selectTerminal(cs[1], false)
	a.collapseBroadcast(a.toolPane(layout.Broadcast))
	frame(tt)
	srv, _ := startScript(t, "ready")
	added := connected(t, a, tt, srv)
	checkSyncGroup(t, a, cs[0], cs[2])
	if a.fanoutFrom(cs[1]) != nil || a.fanoutFrom(added) != nil {
		t.Fatal("excluded or newly connected terminal joined")
	}
	keyIn(a, cs[0], inputEvent{}, "one\ntwo")
	if !a.bc.pasteAsk || cs[0].s.Enters()+cs[2].s.Enters() != 0 {
		t.Fatal("multiline paste did not wait")
	}
	a.pasteHeld()
	readExactly(t, tt, shells[0], "\x1b[200~one\rtwo\x1b[201~")
	readExactly(t, tt, shells[2], "one\rtwo")
	if !cs[1].s.LastInput().IsZero() || !added.s.LastInput().IsZero() {
		t.Fatal("paste reached an unselected terminal")
	}

	keyIn(a, cs[0], inputEvent{}, "three\nfour")
	stale := cs[0].tv.fanout
	a.railEntries(locales.In("en"), "broadcast")[0].Do()
	checkSyncGroup(t, a)
	if a.bc.hidden != nil || a.bc.pasteAsk || a.bc.paste != "" || a.bc.fixed != nil {
		t.Fatal("stopping from the rail left a collapsed group or pending paste")
	}
	a.pasteHeld()
	a.ToggleTool(layout.Broadcast)
	a.bc.selectTerminal(added, false)
	a.bc.live = true
	stale(func(vt.Modes) []byte { t.Fatal("reused callback from stopped sync"); return nil })
	if cs[0].s.Enters() != 1 || cs[2].s.Enters() != 1 || !a.bc.left[cs[1].id] {
		t.Fatal("stale paste sent or exclusions lost")
	}
}

func TestCollapseBroadcastSelectionChanged(t *testing.T) {
	a, tt, cs, _ := broadcastPair(t)
	a.ws.Activate(cs[0].id)
	a.ToggleTool(layout.Broadcast)
	a.bc.live = true
	a.collapseBroadcast(a.toolPane(layout.Broadcast))
	frame(tt)
	a.ToggleTool(layout.Broadcast)
	keyIn(a, cs[0], inputEvent{}, "one\ntwo")
	if !a.bc.pasteAsk {
		t.Fatal("paste not held")
	}
	stale := cs[0].tv.fanout
	a.bc.selectTerminal(cs[1], false)
	a.bc.selectTerminal(cs[2], true)
	frame(tt)
	checkSyncGroup(t, a, cs[0], cs[2])
	a.pasteHeld()
	stale(func(vt.Modes) []byte { t.Fatal("stale input after changing selection"); return nil })
	for _, c := range cs {
		if !c.s.LastInput().IsZero() {
			t.Fatalf("stale paste reached %d", c.id)
		}
	}
}

func TestCollapseBroadcastReconnectAndRemoval(t *testing.T) {
	a, tt, cs, _ := broadcastPair(t)
	disableAutoReconnect(t, a)
	srv, _ := startScript(t, "ready")
	peer := connected(t, a, tt, srv)
	a.ToggleTool(layout.Broadcast)
	a.bc.live, a.bc.all = true, true
	a.bc.selectTerminal(cs[2], false)
	a.collapseBroadcast(a.toolPane(layout.Broadcast))
	frame(tt)
	checkSyncGroup(t, a, cs[0], cs[1], peer)
	stale := a.fanoutFrom(cs[0])
	srv.Drop()
	waitFor(t, tt, "disconnected", func() bool { return peer.s.Status().State == session.Disconnected })
	peer.s.Reconnect()
	waitFor(t, tt, "reconnected", func() bool {
		st := peer.s.Status()
		return st.State == session.Connected && st.Connects == 2
	})
	frame(tt)
	checkSyncGroup(t, a, cs[0], cs[1])
	stale(func(vt.Modes) []byte { t.Fatal("stale input after reconnect"); return nil })
	if a.fanoutFrom(peer) != nil {
		t.Fatal("new shell inherited sync")
	}
	a.CloseSession(cs[0].id)
	checkSyncGroup(t, a, cs[1])
	a.CloseSession(cs[1].id)
	checkSyncGroup(t, a)
	if a.bc.hidden != nil || a.fanoutFrom(peer) != nil {
		t.Fatal("removing the last target reselected another terminal")
	}
}

func TestCollapseBroadcastAcrossWindows(t *testing.T) {
	a, tt, cs, _ := broadcastPair(t)
	fakeWindows(a)
	a.ws.Activate(cs[0].id)
	a.ToggleTool(layout.Broadcast)
	a.bc.live = true
	a.collapseBroadcast(a.toolPane(layout.Broadcast))
	frame(tt)
	w := a.NewWindow()
	if !a.movePane(cs[1].id, w) || !a.movePane(cs[2].id, w) {
		t.Fatal("move to second window failed")
	}
	frame(tt)
	checkSyncGroup(t, a, cs[0], cs[1])
	back := a.enter(w)
	a.ShowTool(layout.Broadcast)
	back()
	frame(tt)
	checkSyncGroup(t, a, cs[0], cs[1])
	a.collapseBroadcast(a.toolPane(layout.Broadcast))
	frame(tt)
	if a.bc.hidden != w {
		t.Fatal("collapsed group did not move to the new owner")
	}
	a.windowClosed(w, false)
	checkSyncGroup(t, a)
	if a.conns[cs[0].id] == nil || a.bc.hidden != nil || a.fanoutFrom(cs[0]) != nil {
		t.Fatal("sync survived owner window or closed unrelated terminal")
	}
}

func TestCollapseBroadcastKeepsStopReachable(t *testing.T) {
	a, tt, _, _ := broadcastPair(t)
	a.settings.SetRailShown("broadcast", false)
	a.ToggleTool(layout.Broadcast)
	a.bc.live = true
	a.collapseBroadcast(a.toolPane(layout.Broadcast))
	frame(tt)
	top, _ := a.visibleRailRows()
	if !slices.Contains(top, "broadcast") || a.settings.RailShown("broadcast") {
		t.Fatal("missing temporary access or changed the saved preference")
	}
	a.stopBroadcastSync()
	top, _ = a.visibleRailRows()
	if slices.Contains(top, "broadcast") {
		t.Fatal("temporary override survived stop")
	}
}

func TestCollapseBroadcastLocalDrop(t *testing.T) {
	a, tt, cs, shells := broadcastPair(t)
	a.ws.Activate(cs[0].id)
	a.ToggleTool(layout.Broadcast)
	a.bc.live = true
	a.collapseBroadcast(a.toolPane(layout.Broadcast))
	frame(tt)
	c := cs[0]
	end := a.syncInput(c)
	c.tv.pasteNow(dropText([]string{"/local file"}, "darwin", "/bin/zsh"))
	end()
	readExactly(t, tt, shells[0], "\x1b[200~/local\\ file \x1b[201~")
	if !cs[1].s.LastInput().IsZero() || c.tv.fanout != nil || c.tv.holdPaste != nil {
		t.Fatal("local file path broadcast or stale callback retained")
	}
}

func TestCollapseBroadcastRestart(t *testing.T) {
	dir, backend := t.TempDir(), keychain.NewMemory()
	rememberLayoutIn(t, dir)
	a, tt := appIn(t, dir, backend)
	srv, _ := startScript(t, "ready")
	c := connected(t, a, tt, srv)
	a.ToggleTool(layout.Broadcast)
	a.bc.live = true
	a.collapseBroadcast(a.toolPane(layout.Broadcast))
	frame(tt)
	checkSyncGroup(t, a, c)
	a.Close()
	checkSyncGroup(t, a)
	again, next := appIn(t, dir, backend)
	waitFor(t, next, "restored session", func() bool {
		return again.focused() != nil && again.focused().s.Status().State == session.Connected
	})
	checkSyncGroup(t, again)
	if again.bc.hidden != nil || again.toolPane(layout.Broadcast) != nil || again.fanoutFrom(again.focused()) != nil {
		t.Fatal("restart restored a collapsed pane or keyboard sync")
	}
}
