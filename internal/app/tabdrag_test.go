package app

import (
	"slices"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

func twoTerminalTabs(t *testing.T) (*App, *ui.Tester) {
	t.Helper()
	a, tt := newTestApp(t)
	for _, name := range []string{"one", "two"} {
		h := savedHost(t, a, name, "127.0.0.1")
		cn, err := a.makeConn(h.ID, layout.Terminal, 0)
		if err != nil {
			t.Fatal(err)
		}
		a.ws.Open(cn.item())
		a.RenameTab(a.ws.ActiveTab().ID, name)
	}
	frame(tt)
	frame(tt)
	return a, tt
}

// tabEvent is a pointer event at (x, y) in the window.
func tabEvent(kind ui.PointerEventKind, button int, x, y float32) ui.PointerEvent {
	return ui.PointerEvent{Kind: kind, Button: button, Window: ui.Point{X: x, Y: y}}
}

func TestTabPressStateMachine(t *testing.T) {
	// nil tabPress (e.g. pane header) has unrestricted reorder, split and tear.
	var nilPress *tabPress
	if nilPress.canDrag() || !nilPress.canReorder() || !nilPress.canSplit() || !nilPress.canTear() {
		t.Fatalf("nil tabPress capabilities: drag=%v reorder=%v split=%v tear=%v",
			nilPress.canDrag(), nilPress.canReorder(), nilPress.canSplit(), nilPress.canTear())
	}

	t0 := time.Unix(1000, 0)

	// Fast press + downward slip stays a click.
	var p tabPress
	if p.input(tabEvent(ui.PointerPress, 0, 50, 38), t0, toolbarHeight) {
		t.Fatal("pointer down should not consume")
	}
	if p.canDrag() || p.canReorder() || p.canSplit() || p.canTear() {
		t.Fatal("fresh press must not allow dragging")
	}
	if p.input(tabEvent(ui.PointerMove, 0, 50, 70), t0.Add(50*time.Millisecond), toolbarHeight) {
		t.Fatal("downward slip should not arm reorder")
	}
	if p.stayedNear {
		t.Fatal("32 DIP slip should invalidate stayedNear")
	}
	if wait, armed := p.arm(t0.Add(tabDragHold)); wait != 0 || armed || p.canSplit() {
		t.Fatalf("moved press must not arm full drag: wait=%v armed=%v", wait, armed)
	}
	if clicked := p.input(tabEvent(ui.PointerRelease, 0, 50, 70), t0.Add(60*time.Millisecond), toolbarHeight); !clicked || p.down {
		t.Fatalf("fast slip release: clicked=%v down=%v", clicked, p.down)
	}

	// Horizontal drag within the tab bar band unlocks tabDragReorder only.
	p = tabPress{}
	p.input(tabEvent(ui.PointerPress, 0, 50, 20), t0, toolbarHeight)
	// Steep diagonal (|dx| <= 2*|dy|) must not trigger reorder.
	if p.input(tabEvent(ui.PointerMove, 0, 66, 28), t0, toolbarHeight) {
		t.Fatal("diagonal drag triggered reorder")
	}
	// Out-of-band horizontal move must not trigger reorder.
	if p.input(tabEvent(ui.PointerMove, 0, 80, toolbarHeight+4), t0, toolbarHeight) {
		t.Fatal("below-band drag triggered reorder")
	}
	// Dominant horizontal move inside band unlocks reorder.
	p.input(tabEvent(ui.PointerMove, 0, 70, 22), t0, toolbarHeight)
	if p.mode != tabDragReorder || !p.canDrag() || !p.canReorder() || p.canSplit() || p.canTear() {
		t.Fatalf("reorder mode capabilities: mode=%v drag=%v reorder=%v split=%v tear=%v",
			p.mode, p.canDrag(), p.canReorder(), p.canSplit(), p.canTear())
	}

	// Long-press while staying within tabHoldSlop unlocks tabDragFull.
	p = tabPress{}
	p.input(tabEvent(ui.PointerPress, 0, 50, 20), t0, toolbarHeight)
	p.input(tabEvent(ui.PointerMove, 0, 55, 25), t0.Add(100*time.Millisecond), toolbarHeight)
	if wait, armed := p.arm(t0.Add(100 * time.Millisecond)); wait != 150*time.Millisecond || armed || p.mode != tabDragNone {
		t.Fatalf("before hold threshold: wait=%v armed=%v mode=%v", wait, armed, p.mode)
	}
	if wait, armed := p.arm(t0.Add(tabDragHold)); wait != 0 || !armed || p.mode != tabDragFull {
		t.Fatalf("at hold threshold: wait=%v armed=%v mode=%v", wait, armed, p.mode)
	}
	if !p.canDrag() || !p.canReorder() || !p.canSplit() || !p.canTear() {
		t.Fatal("full mode missing drag capability")
	}

	// A press a drag takes, or given up, ends without a click.
	p = tabPress{}
	p.input(tabEvent(ui.PointerPress, 0, 80, 20), t0, toolbarHeight)
	if p.input(tabEvent(ui.PointerCancel, 0, 80, 20), t0, toolbarHeight) || p.down {
		t.Fatal("a canceled press clicked or stayed down")
	}

	// Non-primary buttons are ignored by tabPress.
	p = tabPress{}
	p.input(tabEvent(ui.PointerPress, 1, 50, 20), t0, toolbarHeight)
	if p.down {
		t.Fatal("right click should not start tabPress")
	}
}

// Fast clicks and fast slips (downward into pane or upward out of window)
// must never preview, split, or tear out; they switch to the tab and focus
// its terminal.
func TestTabPressNearPane(t *testing.T) {
	for _, tc := range []struct {
		name  string
		moves []float32
	}{
		{name: "click"},
		{name: "slip inside tab", moves: []float32{-6}},
		{name: "release in gutter", moves: []float32{3}},
		{name: "slip 4px into gutter", moves: []float32{4}},
		{name: "slip 6px into pane", moves: []float32{6}},
		{name: "slip 12px into pane", moves: []float32{12}},
		{name: "slip 24px into pane", moves: []float32{24}},
		{name: "slip 40px into pane", moves: []float32{40}},
		{name: "slip down and back", moves: []float32{24, 6}},
		{name: "slip upward out of window", moves: []float32{-50}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := twoTerminalTabs(t)
			fakeWindows(a)
			first := a.ws.Tabs[0]
			r := mustFind(t, tt, "one")
			x, y := r.X+r.W/2, float32(toolbarHeight-1)
			tt.Press(ui.Point{X: x, Y: y}, 0)
			end := y
			for _, dy := range tc.moves {
				end = y + dy
				tt.MoveTo(ui.Point{X: x, Y: end})
			}
			frame(tt)
			if a.dropPreview != nil {
				t.Errorf("unexpected drop preview during fast press/slip: %+v", a.dropPreview)
			}
			tt.Release(ui.Point{X: x, Y: end})
			frame(tt)
			frame(tt)
			tab := a.ws.ActiveTab()
			if len(a.wins) != 1 {
				t.Fatalf("fast slip tore out into %d windows", len(a.wins))
			}
			if len(a.ws.Tabs) != 2 || tab != first || !tt.Focused("Terminal one") {
				t.Fatalf("click/slip: %d tabs, active %q, terminal focused %v", len(a.ws.Tabs), tab.Title, tt.Focused("Terminal one"))
			}
		})
	}
}

// Clicking the very top pixel over an inactive tab in fullscreen (no native
// title bar, no custom window controls) switches tabs cleanly.
func TestTabPressFullscreenTopEdge(t *testing.T) {
	a, tt := twoTerminalTabs(t)
	first := a.ws.Tabs[0]
	r := mustFind(t, tt, "one")
	tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: 1})
	frame(tt)
	frame(tt)
	if a.ws.ActiveTab() != first || !tt.Focused("Terminal one") {
		t.Fatalf("top-edge click: active %q, focused %v", a.ws.ActiveTab().Title, tt.Focused("Terminal one"))
	}
}

// TestTabDragReorders: a tab dropped on another's first half goes before
// it, on its second half after it; the shown tab stays shown.
func TestTabDragReorders(t *testing.T) {
	a, tt := newTestApp(t)
	for _, name := range []string{"one", "two", "three"} {
		if _, err := a.open(localID, layout.Terminal, openAt{}, nil); err != nil {
			t.Fatal(err)
		}
		a.RenameTab(a.ws.ActiveTab().ID, name)
	}
	frame(tt)
	frame(tt)
	order := func() []string {
		var out []string
		for _, tab := range a.ws.Tabs {
			out = append(out, tab.Title)
		}
		return out
	}
	drop := func(from, onto string, after bool) {
		t.Helper()
		r := mustFind(t, tt, onto)
		x := r.X + 2
		if after {
			x = r.X + r.W + 40
		}
		dragSidebarTo(t, tt, from, x, r.Y+r.H/2)
		tt.Release(ui.Point{X: x, Y: r.Y + r.H/2})
		frame(tt)
		frame(tt)
	}

	drop("three", "one", false)
	if got := order(); !slices.Equal(got, []string{"three", "one", "two"}) {
		t.Fatalf("before: %q", got)
	}
	if a.ws.ActiveTab().Title != "three" {
		t.Errorf("shown tab %q", a.ws.ActiveTab().Title)
	}
	drop("three", "two", true)
	if got := order(); !slices.Equal(got, []string{"one", "two", "three"}) {
		t.Fatalf("after: %q", got)
	}
	if a.ws.ActiveTab().Title != "three" || len(a.ws.Tabs[2].Panes()) != 1 {
		t.Errorf("shown tab %q, panes %d", a.ws.ActiveTab().Title, len(a.ws.Tabs[2].Panes()))
	}
}

// Immediate horizontal reorder mode never splits when wandering down into
// the pane and never tears out when wandering outside the window.
func TestTabDragReorderNeverSplitsOrTears(t *testing.T) {
	t.Run("wander into pane", func(t *testing.T) {
		a, tt := twoTerminalTabs(t)
		second := a.ws.Tabs[1]
		r := mustFind(t, tt, "one")
		sx, sy := r.X+r.W/2, r.Y+r.H/2
		tt.Press(ui.Point{X: sx, Y: sy}, 0)
		tt.MoveTo(ui.Point{X: sx + 24, Y: sy})
		frame(tt)
		tt.MoveTo(ui.Point{X: sx + 32, Y: sy})
		frame(tt)
		// Wander down into the active pane.
		paneY := float32(toolbarHeight + 40)
		tt.MoveTo(ui.Point{X: sx + 32, Y: paneY})
		frame(tt)
		if a.dropPreview != nil {
			t.Fatalf("reorder drag showed pane drop preview: %+v", a.dropPreview)
		}
		tt.Release(ui.Point{X: sx + 32, Y: paneY})
		frame(tt)
		frame(tt)
		if len(a.ws.Tabs) != 2 || len(second.Panes()) != 1 {
			t.Fatalf("reorder drag split pane: tabs=%d panes=%d", len(a.ws.Tabs), len(second.Panes()))
		}
	})

	t.Run("wander outside window", func(t *testing.T) {
		a, tt := twoTerminalTabs(t)
		fakeWindows(a)
		r := mustFind(t, tt, "one")
		sx, sy := r.X+r.W/2, r.Y+r.H/2
		tt.Press(ui.Point{X: sx, Y: sy}, 0)
		tt.MoveTo(ui.Point{X: sx + 24, Y: sy})
		frame(tt)
		tt.MoveTo(ui.Point{X: sx + 32, Y: sy})
		frame(tt)
		tt.MoveTo(ui.Point{X: sx + 32, Y: -20})
		frame(tt)
		tt.Release(ui.Point{X: sx + 32, Y: -20})
		frame(tt)
		frame(tt)
		if len(a.wins) != 1 || len(a.ws.Tabs) != 2 {
			t.Fatalf("reorder drag tore out window: wins=%d tabs=%d", len(a.wins), len(a.ws.Tabs))
		}
	})

	t.Run("drop back onto self", func(t *testing.T) {
		a, tt := twoTerminalTabs(t)
		r := mustFind(t, tt, "one")
		sx, sy := r.X+r.W/2, r.Y+r.H/2
		tt.Press(ui.Point{X: sx, Y: sy}, 0)
		tt.MoveTo(ui.Point{X: sx + 20, Y: sy})
		frame(tt)
		tt.MoveTo(ui.Point{X: sx + 24, Y: sy})
		frame(tt)
		tt.Release(ui.Point{X: sx + 24, Y: sy})
		frame(tt)
		frame(tt)
		if len(a.ws.Tabs) != 2 || len(a.ws.Tabs[1].Panes()) != 1 {
			t.Fatalf("self drop corrupted layout: tabs=%d", len(a.ws.Tabs))
		}
	})
}

func TestTabDragLongPress(t *testing.T) {
	t.Run("hold without drag switches tab", func(t *testing.T) {
		a, tt := twoTerminalTabs(t)
		first := a.ws.Tabs[0]
		r := mustFind(t, tt, "one")
		x, y := r.X+r.W/2, r.Y+r.H/2
		tt.Press(ui.Point{X: x, Y: y}, 0)
		tt.Advance(tabDragHold)
		frame(tt)
		tt.Release(ui.Point{X: x, Y: y})
		frame(tt)
		frame(tt)
		if len(a.ws.Tabs) != 2 || a.ws.ActiveTab() != first || !tt.Focused("Terminal one") {
			t.Fatalf("long-press click: tabs=%d active=%q focused=%v",
				len(a.ws.Tabs), a.ws.ActiveTab().Title, tt.Focused("Terminal one"))
		}
	})

	t.Run("zero-preview release into pane does not split", func(t *testing.T) {
		a, tt := twoTerminalTabs(t)
		r := mustFind(t, tt, "one")
		x, y := r.X+r.W/2, float32(toolbarHeight-1)
		tt.Press(ui.Point{X: x, Y: y}, 0)
		tt.Advance(tabDragHold)
		frame(tt)
		// Release directly over pane without any intervening move/preview frame.
		tt.Release(ui.Point{X: x, Y: float32(toolbarHeight + 40)})
		frame(tt)
		frame(tt)
		if len(a.ws.Tabs) != 2 {
			t.Fatalf("zero-preview drop split pane: tabs=%d", len(a.ws.Tabs))
		}
	})

	t.Run("hold then drag into pane splits", func(t *testing.T) {
		a, tt := twoTerminalTabs(t)
		first, second := a.ws.Tabs[0], a.ws.Tabs[1]
		source := first.Focused().ID
		r := mustFind(t, tt, "one")
		x, y := r.X+r.W/2, float32(toolbarHeight-1)
		tt.Press(ui.Point{X: x, Y: y}, 0)
		tt.Advance(tabDragHold)
		frame(tt)
		paneY := float32(toolbarHeight + 30)
		tt.MoveTo(ui.Point{X: x, Y: paneY})
		frame(tt)
		if a.dropPreview == nil {
			t.Fatal("expected drop preview after long-press drag into pane")
		}
		tt.Release(ui.Point{X: x, Y: paneY})
		frame(tt)
		frame(tt)
		tab := a.ws.ActiveTab()
		if len(a.ws.Tabs) != 1 || tab != second || len(tab.Panes()) != 2 || tab.Root.A.Item.ID != source {
			t.Fatalf("long-press split: tabs=%d active=%q panes=%+v", len(a.ws.Tabs), tab.Title, tab.Items())
		}
		if a.dropPreview != nil {
			t.Errorf("drop preview outlived split: %+v", a.dropPreview)
		}
	})

	t.Run("hold then drag into pane then Escape cancels", func(t *testing.T) {
		a, tt := twoTerminalTabs(t)
		second := a.ws.Tabs[1]
		r := mustFind(t, tt, "one")
		x, y := r.X+r.W/2, float32(toolbarHeight-1)
		tt.Press(ui.Point{X: x, Y: y}, 0)
		tt.Advance(tabDragHold)
		frame(tt)
		paneY := float32(toolbarHeight + 30)
		tt.MoveTo(ui.Point{X: x, Y: paneY})
		frame(tt)
		if a.dropPreview == nil {
			t.Fatal("expected drop preview before Escape")
		}
		tt.Key(0, ui.KeyEscape)
		frame(tt)
		if a.dropPreview != nil {
			t.Fatalf("drop preview stayed after Escape: %+v", a.dropPreview)
		}
		tt.Release(ui.Point{X: x, Y: paneY})
		frame(tt)
		frame(tt)
		if len(a.ws.Tabs) != 2 || a.ws.ActiveTab() != second {
			t.Fatalf("Escape cancel: tabs=%d active=%q", len(a.ws.Tabs), a.ws.ActiveTab().Title)
		}
	})

	t.Run("hold then drag outside window tears out", func(t *testing.T) {
		a, tt := twoTerminalTabs(t)
		fakeWindows(a)
		first := a.ws.Tabs[0]
		r := mustFind(t, tt, "one")
		x, y := r.X+r.W/2, r.Y+r.H/2
		tt.Press(ui.Point{X: x, Y: y}, 0)
		tt.Advance(tabDragHold)
		frame(tt)
		tt.MoveTo(ui.Point{X: x, Y: -20})
		frame(tt)
		tt.Release(ui.Point{X: x, Y: -20})
		frame(tt)
		waitFor(t, tt, "tab torn out to new window", func() bool { return len(a.wins) == 2 })
		if len(a.main.ws.Tabs) != 1 || len(a.wins[1].ws.Tabs) != 1 || a.wins[1].ws.Tabs[0] != first {
			t.Fatalf("tear out: main=%d new=%d", len(a.main.ws.Tabs), len(a.wins[1].ws.Tabs))
		}
	})
}

func TestTabDragCloseButtonNeverDrags(t *testing.T) {
	findClose := func(t *testing.T, tt *ui.Tester, tabLabel string) ui.Rect {
		t.Helper()
		r := mustFind(t, tt, tabLabel)
		tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		frame(tt)
		// Close button sits at the trailing end of the tab chip.
		return mustFind(t, tt, "Close Tab")
	}

	t.Run("press and hold close button closes tab without dragging", func(t *testing.T) {
		a, tt := twoTerminalTabs(t)
		second := a.ws.Tabs[1]
		xbtn := findClose(t, tt, "one")
		cx, cy := xbtn.X+xbtn.W/2, xbtn.Y+xbtn.H/2
		tt.Press(ui.Point{X: cx, Y: cy}, 0)
		tt.Advance(300 * time.Millisecond)
		frame(tt)
		tt.Release(ui.Point{X: cx, Y: cy})
		frame(tt)
		frame(tt)
		if len(a.ws.Tabs) != 1 || a.ws.ActiveTab() != second || len(second.Panes()) != 1 {
			t.Fatalf("close button: tabs=%d active=%q panes=%d",
				len(a.ws.Tabs), a.ws.ActiveTab().Title, len(second.Panes()))
		}
	})

	t.Run("hold close button and move into pane never splits", func(t *testing.T) {
		a, tt := twoTerminalTabs(t)
		second := a.ws.Tabs[1]
		xbtn := findClose(t, tt, "one")
		cx, cy := xbtn.X+xbtn.W/2, xbtn.Y+xbtn.H/2
		tt.Press(ui.Point{X: cx, Y: cy}, 0)
		tt.Advance(300 * time.Millisecond)
		frame(tt)
		paneY := float32(toolbarHeight + 40)
		tt.MoveTo(ui.Point{X: cx, Y: paneY})
		frame(tt)
		if a.dropPreview != nil {
			t.Fatalf("dragging from close button showed drop preview: %+v", a.dropPreview)
		}
		tt.Release(ui.Point{X: cx, Y: paneY})
		frame(tt)
		frame(tt)
		if len(a.ws.Tabs) != 2 || a.ws.ActiveTab() != second || len(second.Panes()) != 1 {
			t.Fatalf("close button drag: tabs=%d active=%q panes=%d",
				len(a.ws.Tabs), a.ws.ActiveTab().Title, len(second.Panes()))
		}
	})
}

func TestTabMenuSplitIntoCurrentTab(t *testing.T) {
	m := locales.In("en")
	rightLabel := m.SplitIntoCurrentTabRight()
	downLabel := m.SplitIntoCurrentTabDown()

	for _, tc := range []struct {
		name  string
		label string
		axis  layout.Axis
	}{
		{name: "right", label: rightLabel, axis: layout.Row},
		{name: "down", label: downLabel, axis: layout.Column},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := twoTerminalTabs(t)
			first, second := a.ws.Tabs[0], a.ws.Tabs[1]
			source, target := first.Focused().ID, second.Focused().ID
			if err := tt.RightClick("one"); err != nil {
				t.Fatal(err)
			}
			if err := chooseMenu(a, tt, tc.label); err != nil {
				t.Fatalf("%v: %q", err, menuOf(a))
			}
			waitFor(t, tt, "merged into active tab", func() bool { return len(a.ws.Tabs) == 1 })
			frame(tt)
			frame(tt)
			tab := a.ws.ActiveTab()
			if tab != second || tab.Root.Leaf() || tab.Root.Axis != tc.axis ||
				tab.Root.A.Item.ID != target || tab.Root.B.Item.ID != source {
				t.Fatalf("merged layout: active=%q root=%+v", tab.Title, tab.Root)
			}
			if tab.Focused().ID != source || !tt.Focused("Terminal one") {
				t.Fatalf("focus after merge: focused=%d termFocused=%v", tab.Focused().ID, tt.Focused("Terminal one"))
			}
		})
	}

	entryDisabled := func(t *testing.T, entries []menuEntry, label string) bool {
		t.Helper()
		i := slices.IndexFunc(entries, func(e menuEntry) bool { return !e.Sep && e.Label == label })
		if i < 0 {
			t.Fatalf("missing %q in %q", label, menuLabels(entries))
		}
		return entries[i].Disabled
	}

	t.Run("disabled on active tab", func(t *testing.T) {
		a, _ := twoTerminalTabs(t)
		entries := a.tabEntries(m, 1) // active tab "two"
		if !entryDisabled(t, entries, rightLabel) || !entryDisabled(t, entries, downLabel) {
			t.Fatal("split-into-current entries must be disabled on active tab")
		}
	})

	t.Run("disabled on multi-pane inactive tab", func(t *testing.T) {
		a, tt := twoTerminalTabs(t)
		// Split tab 0 so it has 2 panes, then switch back to tab 1.
		a.ws.Active = 0
		h := savedHost(t, a, "three", "127.0.0.1")
		cn, err := a.makeConn(h.ID, layout.Terminal, 0)
		if err != nil {
			t.Fatal(err)
		}
		a.ws.SplitFocused(layout.Row, cn.item())
		a.ws.Active = 1
		frame(tt)
		entries := a.tabEntries(m, 0)
		if !entryDisabled(t, entries, rightLabel) || !entryDisabled(t, entries, downLabel) {
			t.Fatal("split-into-current entries must be disabled on multi-pane tab")
		}
	})

	t.Run("disabled when pane does not fit active tab", func(t *testing.T) {
		a, tt := newTestApp(t)
		h1 := savedHost(t, a, "f1", "127.0.0.1")
		h2 := savedHost(t, a, "f2", "127.0.0.1")
		c1, err := a.makeConn(h1.ID, layout.Files, 0)
		if err != nil {
			t.Fatal(err)
		}
		c2, err := a.makeConn(h2.ID, layout.Files, 0)
		if err != nil {
			t.Fatal(err)
		}
		a.ws.Open(c1.item())
		a.ws.Open(c2.item()) // active tab already has a Files pane
		frame(tt)
		entries := a.tabEntries(m, 0)
		if !entryDisabled(t, entries, rightLabel) || !entryDisabled(t, entries, downLabel) {
			t.Fatal("split-into-current entries must be disabled when !a.fits")
		}
		if a.splitTabIntoCurrent(a.main, a.ws.Tabs[0].ID, layout.Right) {
			t.Fatal("splitTabIntoCurrent must reject incompatible pane")
		}
	})
}

// Dragging from a pane header (press == nil) still splits immediately without
// waiting for tabDragHold.
func TestTabDragPaneHeaderImmediate(t *testing.T) {
	a, tt := newTestApp(t)
	h := savedHost(t, a, "box", "127.0.0.1")
	c1, err := a.makeConn(h.ID, layout.Terminal, 0)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := a.makeConn(h.ID, layout.Terminal, 0)
	if err != nil {
		t.Fatal(err)
	}
	a.ws.Open(c1.item())
	a.ws.SplitFocused(layout.Row, c2.item())
	frame(tt)
	frame(tt)

	src, dst := a.paneBounds[c2.id], a.paneBounds[c1.id]
	if src.W == 0 || dst.W == 0 {
		t.Fatalf("pane bounds %v %v", src, dst)
	}
	// Drag c2's header directly onto c1's bottom edge with no Advance/hold.
	x, y := src.X+40, src.Y+14
	tx, ty := dst.X+dst.W/2, dst.Y+dst.H*0.9
	tt.Press(ui.Point{X: x, Y: y}, 0)
	for i := 1; i <= 6; i++ {
		f := float32(i) / 6
		tt.MoveTo(ui.Point{X: x + (tx-x)*f, Y: y + (ty-y)*f})
		frame(tt)
	}
	if a.dropPreview == nil || a.dropPreview.pane != a.paneNode(c1.id) || a.dropPreview.edge != layout.Bottom {
		t.Fatalf("pane header drop preview: %+v", a.dropPreview)
	}
	tt.Release(ui.Point{X: tx, Y: ty})
	frame(tt)
	frame(tt)
	tab := a.ws.ActiveTab()
	if tab.Root.Leaf() || tab.Root.Axis != layout.Column ||
		tab.Root.A.Item.ID != c1.id || tab.Root.B.Item.ID != c2.id {
		t.Fatalf("pane header split layout: %+v", tab.Root)
	}
}
