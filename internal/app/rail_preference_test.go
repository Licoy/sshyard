package app

import (
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

func TestMergeSettingsKeepsLocalRailWidth(t *testing.T) {
	local, incoming := settings.Default(), settings.Default()
	local.RailWidth = 64
	incoming.RailWidth = 56
	if got := mergeSettings(local, incoming); got.RailWidth != local.RailWidth {
		t.Fatalf("restored rail preference = %v, want local %v", got.RailWidth, local.RailWidth)
	}
}

// TestRailDrag: dragging the rail's line saves the width only once let
// go, within its limits; a canceled drag saves nothing, the arrows resize
// it while it has the focus and a double click resets it.
func TestRailDrag(t *testing.T) {
	a, tt := newTestApp(t)
	grip := func() (x, y float32) {
		r, ok := tt.Find(locales.In("en").RailResize())
		if !ok {
			t.Fatal("no divider")
		}
		return r.X + r.W/2, r.Y + r.H/2
	}
	want := func(step string, w float32) {
		t.Helper()
		if got := a.Settings().RailWidth; got != w {
			t.Fatalf("%s: rail width %v, want %v", step, got, w)
		}
	}
	x, y := grip()
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.MoveTo(ui.Point{X: x - 20, Y: y})
	want("held", settings.RailWidthDefault)
	tt.Release(ui.Point{X: x - 20, Y: y})
	frame(tt)
	want("let go", settings.RailWidthDefault+20)

	x, y = grip()
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.MoveTo(ui.Point{X: x + 10, Y: y})
	tt.CancelPress()
	frame(tt)
	want("canceled", settings.RailWidthDefault+20)

	tt.Key(0, ui.KeyLeft)
	frame(tt)
	want("left arrow", settings.RailWidthDefault+24)

	x, y = grip()
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.MoveTo(ui.Point{X: x - 400, Y: y})
	tt.Release(ui.Point{X: x - 400, Y: y})
	frame(tt)
	want("past the limit", settings.RailWidthMax)

	tt.Advance(time.Second)
	x, y = grip()
	tt.ClickAt(ui.Point{X: x, Y: y})
	tt.ClickCount(ui.Point{X: x, Y: y}, 2)
	frame(tt)
	want("double click", settings.RailWidthDefault)
}
