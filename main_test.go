package main

import (
	"errors"
	"runtime"
	"testing"

	"github.com/Licoy/sshyard/internal/app"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/egoist/mygo"
)

func TestThemeSource(t *testing.T) {
	for m, want := range map[theme.Mode]mygo.ThemeSource{theme.Auto: mygo.ThemeSystem, theme.Light: mygo.ThemeLight, theme.Dark: mygo.ThemeDark} {
		if got := themeSource(m); got != want {
			t.Errorf("themeSource(%q) = %q, want %q", m, got, want)
		}
	}
}

// TestAppMenuLeavesAppShortcuts verifies that the macOS menu bar takes none
// of the window's shortcuts the menu would otherwise get first: ⌘W (close
// pane), ⌘R (reconnect) and ⌘=, ⌘- and ⌘0 (zoom). The menu bar is set on
// macOS only, and its roles expand to other platforms' items elsewhere.
func TestAppMenuLeavesAppShortcuts(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the app menu is set on macOS only")
	}
	taken := map[string]bool{"CmdOrCtrl+W": true, "CmdOrCtrl+R": true, "CmdOrCtrl+Plus": true, "CmdOrCtrl+=": true, "CmdOrCtrl+-": true, "CmdOrCtrl+0": true}
	var walk func([]*mygo.MenuItem)
	walk = func(items []*mygo.MenuItem) {
		for _, it := range items {
			if taken[it.Accelerator] {
				t.Errorf("menu item %q (role %q) takes %s", it.Label, it.Role, it.Accelerator)
			}
			walk(it.Submenu)
		}
	}
	walk(appMenu().Items())
}

func TestStartsInTray(t *testing.T) {
	for _, c := range []struct {
		atLogin, showWindow, tray, want bool
	}{
		{true, false, true, true},
		{false, false, true, false}, // opened by the user
		{true, true, true, false},   // the window was asked for at login
		{true, false, false, false}, // no tray to bring it back from
	} {
		if got := startsInTray(c.atLogin, c.showWindow, c.tray); got != c.want {
			t.Errorf("startsInTray(%v, %v, %v) = %v", c.atLogin, c.showWindow, c.tray, got)
		}
	}
}

func TestWelcomeCloseBinding(t *testing.T) {
	var d *desktop
	calls := 0
	current := func() *desktop {
		calls++
		return d
	}
	for _, goos := range []string{"windows", "linux"} {
		if welcomeClose(goos, current) != nil {
			t.Fatalf("installed macOS welcome shortcut on %s", goos)
		}
	}
	closeWelcome := welcomeClose("darwin", current)
	if closeWelcome == nil || calls != 0 {
		t.Fatal("callback must be installed before the desktop exists")
	}
	// A late shortcut while quitting must resolve the live desktop and
	// stop there, without touching the native window being destroyed.
	d = &desktop{quitting: true}
	closeWelcome()
	if calls != 1 {
		t.Fatal("shortcut did not resolve its receiver when invoked")
	}
}

func TestWelcomeCloseWithoutTray(t *testing.T) {
	// No native window: an unavailable tray must be reported before any
	// show, hide or full-screen operation runs.
	d := &desktop{app: &app.App{}, trayErr: errors.New("tray unavailable")}
	closeWelcome := welcomeClose("darwin", func() *desktop { return d })
	closeWelcome()
	if d.mainOnlyHidden || d.changingVisibility || d.fullScreen.pending != hideNone {
		t.Fatal("shortcut started hiding without a tray")
	}
}

func TestFullScreenHideEvents(t *testing.T) {
	var f fullScreenHide
	exits := 0
	set := func(on bool) {
		if on {
			t.Fatal("requested full screen while hiding")
		}
		exits++
	}
	if f.wait(hideAll, false, set) {
		t.Fatal("normal window should hide immediately")
	}
	if !f.wait(hideMain, true, set) || exits != 0 {
		t.Fatal("toggled or hid while entering full screen")
	}
	f.enter(set)
	if exits != 1 {
		t.Fatal("missing exit request on entry")
	}
	if !f.wait(hideAll, true, set) || !f.wait(hideMain, false, set) || exits != 1 {
		t.Fatal("duplicate hide toggled full screen or hid before the exit event")
	}
	if f.leave() != hideAll || f.leave() != hideNone {
		t.Fatal("did not preserve the native close or ran it twice")
	}
	f.enter(set)
	if !f.wait(hideMain, true, set) || exits != 2 || f.leave() != hideMain {
		t.Fatal("full-screen shortcut must exit once and hide only the main window")
	}
}

func TestFullScreenHideCancellation(t *testing.T) {
	var f fullScreenHide
	exits := 0
	set := func(bool) { exits++ }
	f.wait(hideMain, true, set)
	f.cancel()
	f.enter(set)
	if exits != 0 {
		t.Fatal("cancelled during entry but still left full screen")
	}
	f.wait(hideMain, true, set)
	f.cancel()
	if exits != 1 || f.leave() != hideNone {
		t.Fatal("late exit hid the window after a reopen or quit")
	}
	f.enter(set)
	if !f.wait(hideMain, false, set) || exits != 1 || f.leave() != hideMain {
		t.Fatal("shortcut during an independent exit must wait without toggling")
	}
}
