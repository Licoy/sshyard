package app

import (
	"runtime"
	"testing"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/egoist/mygo/ui"
)

func justAlt(vk uintptr) bool { return vk == vkMenu }

func TestTabSysCharDispatch(t *testing.T) {
	a, tt := newTestApp(t)
	ssh := savedHost(t, a, "term", "192.0.2.1")
	rdp, err := a.store.Add(assets.Host{Name: "desk", Protocol: assets.ProtoRDP, Address: "192.0.2.2", User: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []assets.Host{ssh, rdp} {
		cn, err := a.makeConn(h.ID, layout.Terminal, 0)
		if err != nil {
			t.Fatal(err)
		}
		a.ws.Open(cn.item())
	}
	a.settings.Shortcuts = map[string]string{actTab + "1": "alt+0", actTab + "9": "alt+7"}
	a.selectTabNumber(1)
	frame(tt)
	pressTabDigit(t, tt, a.main, '7', 1) // terminal to RDP
	a.selectTabNumber(2)
	frame(tt)
	pressTabDigit(t, tt, a.main, '0', 0) // RDP to terminal
	testTabSearch(t, tt, a)
	a.CloseSearch()
	frame(tt)
	pressTabDigit(t, tt, a.main, '0', 0) // sidebar button to terminal
	a.settings.Shortcuts = nil
	frame(tt)
	if a.tabKeys.bound('0') {
		t.Fatal("reset left the old mnemonic blocked")
	}
	tt.Key(appMods, ui.Key1)
	if a.ws.Active != 0 {
		t.Fatalf("default shortcut did not return after reset, tab %d", a.ws.Active)
	}
}

func testTabSearch(t *testing.T, tt *ui.Tester, a *App) {
	t.Helper()
	a.OpenSearch()
	frame(tt)
	tt.Type("term")
	if runtime.GOOS == "darwin" {
		// Option types text in a Mac field, even with that shortcut.
		tt.KeyPress(ui.Alt, ui.Key0)
		tt.Type("º")
		tt.KeyRelease(ui.Alt, ui.Key0)
		if a.search != "termº" || a.ws.Active != 1 {
			t.Fatalf("Option text: search %q, tab %d", a.search, a.ws.Active)
		}
	} else {
		pressTabDigit(t, tt, a.main, '0', 0)
		if a.search != "term" {
			t.Fatalf("search changed to %q", a.search)
		}
	}
}

// Inject the native messages around the real MyGo dispatch. Undo its
// switch before WM_SYSCHAR so a second action cannot hide behind the first.
func pressTabDigit(t *testing.T, tt *ui.Tester, w *winState, digit uintptr, want int) {
	t.Helper()
	key := &w.tabKeys
	start := w.ws.Active
	lp := uintptr(altContext | 8<<16 | 1)
	if start == want || key.take(tabKeyMessage{wmSysKeyDown, digit, lp}, justAlt) || w.ws.Active != start {
		t.Fatalf("Alt+%c: native handler took or ran the key down", digit)
	}
	tt.Key(ui.Alt, ui.Key0+ui.Key(digit-'0'))
	if w.ws.Active != want {
		t.Fatalf("Alt+%c: got tab %d, want %d", digit, w.ws.Active, want)
	}
	w.ws.Active = start
	ch := tabKeyMessage{wmSysChar, digit, lp}
	if !key.take(ch, justAlt) || key.take(ch, justAlt) || key.take(tabKeyMessage{wmSysKeyUp, digit, lp}, justAlt) {
		t.Fatalf("Alt+%c: expected just one system character consumed", digit)
	}
	frame(tt)
	if w.ws.Active != start {
		t.Fatalf("Alt+%c switched a second time", digit)
	}
}

func TestTabSysCharIsolation(t *testing.T) {
	a, tt := newTestApp(t)
	h := savedHost(t, a, "term", "192.0.2.1")
	w := a.NewWindow()
	for _, win := range []*winState{a.main, w} {
		for range 2 {
			cn, err := a.makeConn(h.ID, layout.Terminal, 0)
			if err != nil {
				t.Fatal(err)
			}
			win.ws.Open(cn.item())
		}
	}
	a.settings.Shortcuts = map[string]string{actTab + "1": "alt+1"}
	frame(tt)
	other := newTester(t, func() { a.windowView(w) }, 900, 560)
	frame(other)
	pressTabDigit(t, other, w, '1', 0)
	if a.main.ws.Active != 1 {
		t.Fatal("second window switched the main window's tab")
	}
	a.focusWindow(a.main)
	a.settle()
	a.OpenQuickConnect()
	frame(tt)
	tt.Key(ui.Alt, ui.Key1)
	if !a.quicking || a.ws.Active != 1 || a.tabKeys.bound('1') {
		t.Fatal("shortcut ran behind a sheet")
	}
	a.quicking = false
	a.openSettings(prefShortcuts)
	frame(tt)
	a.recording = actQuickConnect
	frame(tt)
	tt.Key(ui.Alt, ui.Key1)
	if a.recording != actQuickConnect || a.recordErr == "" || a.tabKeys.bound('1') || a.ws.Active != 1 {
		t.Fatal("recording did not keep the key for itself")
	}
	a.recording, a.lock.locked = "", true
	frame(tt)
	tt.Key(ui.Alt, ui.Key1)
	if a.tabKeys.bound('1') || a.ws.Active != 1 {
		t.Fatal("a tab shortcut remained active behind the lock")
	}
}

func TestTabSysCharMessages(t *testing.T) {
	var s tabSysChar
	s.digits[1] = true
	const origin = altContext | 2<<16 | 1
	down := tabKeyMessage{wmSysKeyDown, '1', origin}
	ch := tabKeyMessage{wmSysChar, '&', origin}
	for _, extra := range []uintptr{vkControl, vkShift, vkLWin, vkRWin} {
		s.take(down, func(vk uintptr) bool { return vk == vkMenu || vk == extra })
		if s.take(ch, justAlt) {
			t.Errorf("Alt with extra modifier %#x was consumed", extra)
		}
	}
	for _, m := range []tabKeyMessage{
		{wmSysKeyDown, '2', origin}, {wmSysKeyDown, 'A', origin}, {wmSysKeyDown, ' ', origin},
		{wmSysKeyDown, 0x73, origin}, {wmSysKeyDown, 0x79, 0}, {wmSysKeyDown, '1', 2 << 16},
		{wmKillFocus, 0, 0}, {wmKeyDown, '1', origin}, {wmKeyUp, '1', origin}, {wmSysKeyUp, '1', origin},
		{wmSysChar, ' ', origin}, {wmSysChar, '2', altContext | 3<<16}, {wmSysChar, '1', 2 << 16},
	} {
		s.take(down, justAlt)
		if s.take(m, justAlt) || s.take(ch, justAlt) {
			t.Errorf("%#v taken or left a stale key", m)
		}
	}
	var other tabSysChar
	s.take(down, justAlt)
	if other.take(ch, justAlt) || !s.take(ch, justAlt) {
		t.Fatal("translated character went to the wrong window")
	}
	const wmChar = 0x0102
	s.take(tabKeyMessage{wmSysKeyDown, 0x61, origin}, justAlt)
	if s.take(tabKeyMessage{wmChar, 'a', origin}, justAlt) || !s.take(ch, justAlt) {
		t.Error("keypad shortcut must take only the system character")
	}
}
