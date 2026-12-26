package app

import (
	"testing"

	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

func TestSidebarResizeAndHide(t *testing.T) {
	a, tt := newTestApp(t)
	m := locales.In("en")
	y := float32(400)

	// Dragging the line beside the sidebar sizes it, within its bounds,
	// and the width is saved once it rests.
	x := a.sbWidth + 0.5
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.MoveTo(ui.Point{X: x + 100, Y: y})
	tt.Release(ui.Point{X: x + 100, Y: y})
	frame(tt)
	if a.sbWidth != 340 {
		t.Fatalf("width = %v, want 340", a.sbWidth)
	}
	x = a.sbWidth + 0.5
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.MoveTo(ui.Point{X: x + 400, Y: y})
	tt.Release(ui.Point{X: x + 400, Y: y})
	frame(tt)
	frame(tt)
	if a.sbWidth != sidebarMax {
		t.Fatalf("width = %v, want %v", a.sbWidth, sidebarMax)
	}
	tt.Advance(splitRest)
	frame(tt)
	if a.settings.SidebarWidth != sidebarMax {
		t.Fatalf("saved width = %v, want %v", a.settings.SidebarWidth, sidebarMax)
	}

	// The sidebar's foot hides it; the status bar's first button shows it.
	mustClick(t, tt, m.HideSidebar())
	frame(tt)
	if !a.settings.SidebarHidden {
		t.Fatal("sidebar not hidden")
	}

	// The settings' pages keep their sidebar.
	a.openSettings(a.prefNow())
	frame(tt)
	if a.sidebarHidden() {
		t.Fatal("settings hid their sidebar")
	}
	a.closeSettings()
	frame(tt)

	mustClick(t, tt, m.ShowSidebar())
	frame(tt)
	if a.settings.SidebarHidden {
		t.Fatal("sidebar not shown again")
	}
	if a.sbWidth != sidebarMax {
		t.Fatalf("width after showing = %v, want %v", a.sbWidth, sidebarMax)
	}
}
