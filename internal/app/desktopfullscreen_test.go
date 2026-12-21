package app

import (
	"errors"
	"slices"
	"testing"

	"github.com/Licoy/sshyard/internal/applock"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/rdp"
	"github.com/egoist/mygo/ui"
)

func TestDesktopScreenRestoresSplit(t *testing.T) {
	w := testWin()
	tab := w.ws.Open(layout.Item{ID: 1, Kind: layout.Desktop})
	prev := w.ws.SplitFocused(layout.Row, layout.Item{ID: 2, Kind: layout.Terminal})
	root := tab.Root
	var requests []bool
	set := func(on bool) { requests = append(requests, on) }
	w.fullScreenChanged(false, set)
	w.enterDesktopScreen(1)
	if w.screen.id != 1 || tab.Focused().ID != 1 || w.focusReq != 1 || !slices.Equal(requests, []bool{true}) {
		t.Fatal("desktop did not take the window and keyboard")
	}
	w.fullScreenChanged(true, set)
	w.leaveDesktopScreen()
	if w.screen.id != 0 || tab.Root != root || tab.Focus != prev.ID || w.focusReq != 2 || len(tab.Panes()) != 2 {
		t.Fatal("leaving did not restore both panes and the original keyboard target")
	}
	w.fullScreenChanged(false, set)
	if !w.screen.available() || !slices.Equal(requests, []bool{true, false}) {
		t.Fatalf("unexpected native transitions %v", requests)
	}
}

func TestDesktopScreenWindowOwnership(t *testing.T) {
	a := &App{}
	a.initWindows()
	other := a.NewWindow()
	a.main.ws.Open(layout.Item{ID: 1, Kind: layout.Desktop})
	other.ws.Open(layout.Item{ID: 2, Kind: layout.Desktop})
	var requests []bool
	set := func(on bool) { requests = append(requests, on) }
	a.MainFullScreen(false, set)
	a.drain()
	other.fullScreenChanged(true, func(bool) { t.Fatal("changed an already full-screen window") })
	a.main.enterDesktopScreen(1)
	a.MainFullScreen(true, set)
	a.drain()
	other.enterDesktopScreen(2)
	other.leaveDesktopScreen()
	if !other.screen.full || a.main.screen.id != 1 {
		t.Fatal("windows did not preserve their own full-screen states")
	}
	a.MainFullScreen(false, set) // system menu
	a.drain()
	if a.main.screen.id != 0 || !a.main.screen.available() || !slices.Equal(requests, []bool{true}) {
		t.Fatalf("system exit was ignored or requested again: %v", requests)
	}
}

func TestDesktopScreenTabChangeDuringEntry(t *testing.T) {
	a := &App{winState: testWin()}
	a.ws.Open(layout.Item{ID: 1, Kind: layout.Desktop})
	a.ws.Open(layout.Item{ID: 2, Kind: layout.Terminal})
	a.selectTabNumber(1)
	var requests []bool
	set := func(on bool) { requests = append(requests, on) }
	a.fullScreenChanged(false, set)
	a.enterDesktopScreen(1)
	a.selectTabNumber(2)
	if a.screenDesktop() != nil || a.screen.id != 0 || a.focusReq != 2 || !slices.Equal(requests, []bool{true}) {
		t.Fatal("stole tab focus or toggled before native entry finished")
	}
	a.fullScreenChanged(true, set)
	a.fullScreenChanged(false, set)
	if a.focusReq != 2 || !slices.Equal(requests, []bool{true, false}) {
		t.Fatalf("wrong focus or transitions after entry: %d %v", a.focusReq, requests)
	}
}

func TestDesktopScreenLockCloseAndDisconnect(t *testing.T) {
	for _, event := range []string{"lock", "close", "disconnect"} {
		t.Run(event, func(t *testing.T) {
			a, tt := newTestApp(t)
			d := &desktop{s: rdp.New(rdp.Config{}, rdp.Options{})}
			cn := &conn{id: 1, kind: layout.Desktop, rd: d}
			a.conns[cn.id] = cn
			a.ws.Open(cn.item())
			var requests []bool
			set := func(on bool) { requests = append(requests, on) }
			a.fullScreenChanged(false, set)
			a.enterDesktopScreen(cn.id)
			a.fullScreenChanged(true, set)
			switch event {
			case "lock":
				a.lock.cfg.Method = applock.Password
				a.LockApp()
				tt.Frame() // the window lock gate runs at frame start
				if !a.appLocked() || !d.hidden {
					t.Fatal("desktop still visible while locked")
				}
			case "close":
				a.closeSession(cn.id)
			case "disconnect":
				d.s.Close()
				if a.screenDesktop() != nil {
					t.Fatal("disconnected desktop still selected")
				}
			}
			if a.screen.id != 0 || !slices.Equal(requests, []bool{true, false}) {
				t.Fatalf("did not leave full screen: %v", requests)
			}
		})
	}
}

func TestDesktopScreenResize(t *testing.T) {
	for _, st := range []rdp.State{rdp.Connected, rdp.Connecting, rdp.Reconnecting} {
		if !keepDesktopScreen(rdp.Status{State: st}) {
			t.Fatalf("resize ended full screen during %v", st)
		}
	}
	if keepDesktopScreen(rdp.Status{State: rdp.Reconnecting, Err: errors.New("network")}) || keepDesktopScreen(rdp.Status{State: rdp.Failed}) {
		t.Fatal("kept full screen after connection failure")
	}
}

func TestDesktopScreenInput(t *testing.T) {
	a := &App{winState: testWin()}
	a.ws.Open(layout.Item{ID: 1, Kind: layout.Desktop})
	a.fullScreenChanged(true, func(bool) { t.Fatal("unexpected native toggle") })
	a.enterDesktopScreen(1)
	d := &desktop{s: rdp.New(rdp.Config{}, rdp.Options{}), focused: true, held: map[rdp.Button]bool{rdp.ButtonLeft: true}}
	if !a.desktopInput(d, ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyEscape}, ui.Services{}) {
		t.Fatal("Escape did not reach desktop input")
	}
	d.setShown(false)
	if d.focused || len(d.held) != 0 {
		t.Fatal("hidden desktop retained input")
	}
}
