package app

import "github.com/egoist/mygo/ui"

// MyGo starts dragging after 4 DIPs. Near the foot of a tab that is
// already enough to reach the pane below. Keep a press a click until it
// has travelled 12 DIPs, even if it leaves the chip.
type tabPress struct {
	start   ui.Point
	near    bool
	clicked bool
}

func (p *tabPress) input(ev ui.InputEvent, b ui.Rect) {
	x, y := b.X+ev.X, b.Y+ev.Y
	switch ev.Kind {
	case ui.InputPointerDown:
		p.start, p.near = ui.Point{X: x, Y: y}, true
	case ui.InputPointerMove:
		const slop = 12
		dx, dy := x-p.start.X, y-p.start.Y
		if dx*dx+dy*dy >= slop*slop {
			p.near = false
		}
	case ui.InputPointerUp:
		// Before MyGo starts dragging, releasing just below the tab in
		// the gutter produces neither a click nor a drop.
		if !ev.Canceled && ev.Y >= b.H && ev.X >= 0 && ev.X < b.W {
			p.finishClick()
		}
	}
}

func (p *tabPress) isClick() bool { return p != nil && p.near }

// A short drag has no MyGo click. Let the source tab handle it as one.
func (p *tabPress) finishClick() bool {
	if p.isClick() {
		p.clicked = true
		return true
	}
	return false
}
