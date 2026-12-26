package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/internal/vt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// dragScrollFixture is a terminal view drawn in a window taller than its
// box, so that a drag can be taken past its bottom and its top.
type dragScrollFixture struct {
	v  *termView
	tt *ui.Tester
}

func newDragScrollFixture(t *testing.T) *dragScrollFixture {
	t.Helper()
	term := vt.New(40, 6)
	var out strings.Builder
	for i := range 300 {
		fmt.Fprintf(&out, "line %d\r\n", i)
	}
	term.WriteString(out.String())
	f := &dragScrollFixture{v: newTermView(paintTarget{term}, 13)}
	pal := theme.For(theme.Auto, false).Terminal
	f.tt = newTester(t, func() {
		box := onInput(ui.Box().Style(s.Width(s.Fill), s.Height(200)), f.v.caret, func(ev inputEvent) bool { return f.v.input(ev, fakeClipboard{}) }).
			Draw(func(p *ui.Painter, r ui.Rect) { f.v.paint(p, r, &pal, true) })
		always(box.Repaint)
	}, 300, 500)
	frame(f.tt)
	return f
}

// TestTerminalDragScrollsSelection: a selection drag taken past the grid's
// bottom scrolls the view towards the live screen and its end covers the
// lines it goes by; past the top it scrolls back through the scrollback.
// Letting go stops it.
func TestTerminalDragScrollsSelection(t *testing.T) {
	f := newDragScrollFixture(t)
	v, tt := f.v, f.tt
	if v.rows < 2 || v.cellH <= 0 || v.cellW <= 0 {
		t.Fatalf("no grid: %d rows, cells %vx%v", v.rows, v.cellW, v.cellH)
	}
	v.offset = 50
	frame(tt)
	if v.offset != 50 {
		t.Fatalf("the view starts scrolled to %d", v.offset)
	}
	x := termPad + 5*v.cellW
	last := termPad + float32(v.rows)*v.cellH

	// Past the bottom: the view follows the pointer down.
	tt.Press(ui.Point{X: x, Y: termPad + v.cellH/2}, 0)
	before := v.offset
	tt.MoveTo(ui.Point{X: x, Y: last + 40})
	if v.dragScroll != 1 {
		t.Fatalf("a drag past the bottom scrolls the view %d", v.dragScroll)
	}
	frame(tt)
	if v.offset >= before {
		t.Fatalf("the drag did not scroll: offset %d, was %d", v.offset, before)
	}
	scrolled, end := v.offset, v.selB.Line
	tt.Advance(300 * time.Millisecond)
	if v.offset >= scrolled {
		t.Errorf("holding the drag did not scroll on: offset %d, was %d", v.offset, scrolled)
	}
	if want := v.first + v.rows - 1; v.selB.Line != want || v.selB.Line <= end {
		t.Errorf("the selection ends at line %d, want %d (%d before)", v.selB.Line, want, end)
	}
	tt.Release(ui.Point{X: x, Y: last + 40})
	if v.selecting || v.dragScroll != 0 {
		t.Fatalf("let go: selecting %v, scrolling %d", v.selecting, v.dragScroll)
	}
	stopped := v.offset
	tt.Advance(300 * time.Millisecond)
	if v.offset != stopped {
		t.Errorf("the view scrolled to %d after the release, from %d", v.offset, stopped)
	}

	// Past the top: back through the scrollback, the selection's end with it.
	tt.Press(ui.Point{X: x, Y: termPad + float32(v.rows-1)*v.cellH}, 0)
	before = v.offset
	tt.MoveTo(ui.Point{X: x, Y: 0})
	if v.dragScroll != -1 {
		t.Fatalf("a drag past the top scrolls the view %d", v.dragScroll)
	}
	frame(tt)
	if v.offset <= before {
		t.Fatalf("the drag did not scroll back: offset %d, was %d", v.offset, before)
	}
	tt.Advance(300 * time.Millisecond)
	if want := v.first; v.selB.Line != want {
		t.Errorf("the selection ends at line %d, want the top row %d", v.selB.Line, want)
	}
	tt.Release(ui.Point{X: x, Y: 0})
	if v.selecting || v.dragScroll != 0 {
		t.Fatalf("let go: selecting %v, scrolling %d", v.selecting, v.dragScroll)
	}
}

// TestTerminalEdgeRowClickStaysClick: a click on the grid's first or last
// row that wobbles within its cell neither scrolls the view nor selects,
// so an Alt click there still moves the shell's cursor.
func TestTerminalEdgeRowClickStaysClick(t *testing.T) {
	f := newDragScrollFixture(t)
	v, tt := f.v, f.tt
	v.offset = 50
	frame(tt)
	x := termPad + 5*v.cellW + v.cellW/2
	for _, y := range []float32{
		termPad + v.cellH*0.1,                           // the first row's top
		termPad + float32(v.rows)*v.cellH - v.cellH*0.1, // the last row's bottom
	} {
		tt.Press(ui.Point{X: x, Y: y}, 0)
		tt.MoveTo(ui.Point{X: x + 1, Y: y})
		frame(tt)
		if v.dragScroll != 0 || v.offset != 50 || v.selected {
			t.Errorf("a click at y %v: scrolling %d, offset %d, selected %v", y, v.dragScroll, v.offset, v.selected)
		}
		tt.Release(ui.Point{X: x + 1, Y: y})
		tt.Advance(time.Second) // the next click is one of its own
	}
}
