package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// newTester is a window of view for the test, closed as the test ends: the
// views of all follow the same changes.
func newTester(t testing.TB, view func(), width, height float32) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(view, width, height)
	t.Cleanup(tt.Close)
	return tt
}

// frame draws the next frame after a test changed fields of the app
// itself, as it would tell of a change (App.invalidate).
func frame(tt interface{ Frame() }) {
	changes.Changed()
	tt.Frame()
}

// clickAtWith clicks at p while mods are held.
func clickAtWith(tt *ui.Tester, mods ui.Modifiers, p ui.Point) {
	tt.Press(p, mods)
	tt.Release(p)
}

// mustDoubleClick double-clicks the element labeled or showing s.
func mustDoubleClick(t *testing.T, tt *ui.Tester, s string) {
	t.Helper()
	mustClick(t, tt, s)
	tt.ClickCount(mustFind(t, tt, s).Center(), 2)
}
