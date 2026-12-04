package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	// tabDragHold is how long a tab must be pressed still before it unlocks
	// pane splitting and window tear-out.
	tabDragHold = 250 * time.Millisecond
	// tabHoldSlop is the movement radius (in DIPs) allowed while holding a
	// tab before the long-press hold is invalidated.
	tabHoldSlop = 10
	// tabReorderSlop is the horizontal travel (in DIPs) within the tab bar
	// that immediately enters tab-bar reorder mode.
	tabReorderSlop = 16
)

type tabDragMode uint8

const (
	tabDragNone tabDragMode = iota
	tabDragReorder
	tabDragFull
)

// tabPress decouples clicking a tab from dragging it. MyGo starts a drag
// after 4 DIPs, so mounting chip.Drag unconditionally turns fast clicks and
// slight downward trackpad slips into accidental pane splits or tear-outs.
//
// Two explicit gestures unlock dragging:
//   - Horizontal drag (>= tabReorderSlop, |dx| > 2*|dy|, inside the tab bar)
//     immediately enters tabDragReorder (tab-bar reordering only).
//   - Long-press (>= tabDragHold while staying within tabHoldSlop) enters
//     tabDragFull (tab reordering, pane splitting with preview, and tear-out).
//
// A nil *tabPress represents a non-tab drag source (e.g. a pane header),
// which keeps unrestricted drag capabilities.
type tabPress struct {
	down       bool
	downAt     time.Time
	start      ui.Point
	stayedNear bool
	mode       tabDragMode
	clicked    bool
	previewed  bool
}

func (p *tabPress) input(ev ui.InputEvent, b ui.Rect, bandH float32) bool {
	if p == nil || ev.Button != 0 {
		return false
	}
	x, y := b.X+ev.X, b.Y+ev.Y
	switch ev.Kind {
	case ui.InputPointerDown:
		p.down = true
		p.downAt = ev.Time
		p.start = ui.Point{X: x, Y: y}
		p.stayedNear = true
		p.mode = tabDragNone
		p.clicked = false
		p.previewed = false
		return false
	case ui.InputPointerMove:
		if !p.down {
			return false
		}
		dx, dy := x-p.start.X, y-p.start.Y
		if dx*dx+dy*dy >= tabHoldSlop*tabHoldSlop {
			p.stayedNear = false
		}
		adx, ady := abs32(dx), abs32(dy)
		if p.mode == tabDragNone && adx >= tabReorderSlop && adx > 2*ady && y >= 0 && y <= bandH {
			p.mode = tabDragReorder
			return true
		}
		return false
	case ui.InputPointerUp:
		if !p.down {
			return false
		}
		wasClick := !ev.Canceled && (p.mode == tabDragNone || (p.mode == tabDragFull && p.stayedNear))
		p.reset()
		if wasClick {
			p.clicked = true
			return true
		}
		return false
	}
	return false
}

// arm advances the long-press timer when the tab is still held near its
// press origin. It returns any remaining wait duration for Context.After and
// whether tabDragFull became armed on this call.
func (p *tabPress) arm(now time.Time) (wait time.Duration, armedNow bool) {
	if p == nil || !p.down || p.mode != tabDragNone || !p.stayedNear {
		return 0, false
	}
	elapsed := now.Sub(p.downAt)
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed < tabDragHold {
		return tabDragHold - elapsed, false
	}
	p.mode = tabDragFull
	return 0, true
}

// sync reconciles gesture state with MyGo's press/drag state each frame.
// Pressing a child control inside the tab (such as its close button) sends
// InputPointerDown to the chip's handler while MyGo presses the child, so
// held and dragging are both false; clearing down immediately prevents that
// press from arming a drag. When a real drag has just ended, down is cleared
// on the drop frame while mode and previewed stay intact for targets later in
// the same frame, then reset runs on the next idle frame.
func (p *tabPress) sync(held, dragging bool) {
	if p == nil || held || dragging {
		return
	}
	if p.down {
		p.down = false
		p.downAt = time.Time{}
		p.stayedNear = false
		if p.mode == tabDragNone {
			p.previewed = false
		}
		return
	}
	p.reset()
}

// reset clears active gesture state while preserving a pending click.
func (p *tabPress) reset() {
	if p == nil {
		return
	}
	p.down = false
	p.downAt = time.Time{}
	p.start = ui.Point{}
	p.stayedNear = false
	p.mode = tabDragNone
	p.previewed = false
}

func (p *tabPress) canDrag() bool    { return p != nil && p.mode != tabDragNone }
func (p *tabPress) canReorder() bool { return p == nil || p.mode != tabDragNone }
func (p *tabPress) canSplit() bool   { return p == nil || p.mode == tabDragFull }
func (p *tabPress) canTear() bool    { return p == nil || p.mode == tabDragFull }

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
