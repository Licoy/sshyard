package app

import (
	"testing"

	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

func TestRememberLayoutGeneralSwitch(t *testing.T) {
	a, _ := newTestApp(t)
	s, changed := a.Settings(), false
	m := locales.In("en")
	tt := newTester(t, func() {
		a.prefGeneral(m, currentTokens(), &s, &changed)
	}, 900, 1400)
	tt.SetLocale("en")
	frame(tt)
	if a.Settings().RememberLayout {
		t.Fatal("layout preference must default off")
	}
	label := mustFind(t, tt, m.RememberLayout())
	note := mustFind(t, tt, m.RememberLayoutNote())
	// The switch sits at the right edge of its settings row, vertically
	// centered across the label and note, while Find returns the row text first.
	x, y := float32(900-14-18), (label.Y+note.Y+note.H)/2
	tt.ClickAt(ui.Point{X: x, Y: y})
	frame(tt)
	if !s.RememberLayout || !changed {
		t.Fatal("layout switch did not turn on")
	}
	changed = false
	tt.ClickAt(ui.Point{X: x, Y: y})
	frame(tt)
	if s.RememberLayout || !changed {
		t.Fatal("layout switch did not turn back off")
	}
}
