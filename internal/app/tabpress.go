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

// tabPress decouples clicking a tab from dragging it: a fast click, or a
// slight downward trackpad slip, must not split a pane or tear the tab out.
// The tab drags from tabReorderSlop on, and what takes it asks its mode; a
// drag let go before a gesture unlocked it is a click.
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
	// dragged is set while a drag that took this press lasts: one from the
	// close button inside the tab never pressed the tab.
	dragged bool
	// previewed is when the drag first showed where it would split a pane,
	// zero while it has not.
	previewed time.Time
}

// input follows ev, a pointer event of the tab at now, in a title bar
// bandH high, and reports whether it ended as a click.
func (p *tabPress) input(ev ui.PointerEvent, now time.Time, bandH float32) bool {
	if p == nil || ev.Button != 0 {
		return false
	}
	switch ev.Kind {
	case ui.PointerPress:
		*p = tabPress{down: true, downAt: now, start: ev.Window, stayedNear: true}
	case ui.PointerMove:
		if !p.down {
			return false
		}
		p.move(ev.Window, bandH)
	case ui.PointerRelease:
		if !p.down {
			return false
		}
		p.down = false
		return p.mode == tabDragNone || (p.mode == tabDragFull && p.stayedNear)
	case ui.PointerCancel:
		// A drag took the press, moved on to here, or it was given up.
		if p.down {
			p.move(ev.Window, bandH)
			p.down, p.dragged = false, true
		}
	}
	return false
}

// move follows the pointer to at, pressed on the tab or dragging it.
func (p *tabPress) move(at ui.Point, bandH float32) {
	if p == nil || !p.down && !p.dragged {
		return
	}
	dx, dy := at.X-p.start.X, at.Y-p.start.Y
	if dx*dx+dy*dy >= tabHoldSlop*tabHoldSlop {
		p.stayedNear = false
	}
	adx, ady := abs32(dx), abs32(dy)
	if p.mode == tabDragNone && adx >= tabReorderSlop && adx > 2*ady && at.Y >= 0 && at.Y <= bandH {
		p.mode = tabDragReorder
	}
}

// drag follows the tab's drag beginning and ending, and reports whether it
// ended as a click: let go before a gesture unlocked it. What is dropped
// asks the mode after the end.
func (p *tabPress) drag(on bool) bool {
	if !on {
		click := p.dragged && !p.canDrag()
		p.dragged = false
		return click
	}
	if !p.dragged {
		*p = tabPress{}
	}
	p.previewed = time.Time{}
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
