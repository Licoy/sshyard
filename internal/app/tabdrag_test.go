package app

import (
	"slices"
	"testing"

	"github.com/Licoy/sshyard/internal/layout"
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
	tt.Frame()
	tt.Frame()
	return a, tt
}

// Start on the bottom of an inactive tab; the other session's pane starts
// just below it. Only a deliberate drag may move the session into that pane.
func TestTabPressNearPane(t *testing.T) {
	for _, tc := range []struct {
		name          string
		moves         []float32
		cancel, split bool
	}{
		{name: "click"},
		{name: "slip inside tab", moves: []float32{-6}},
		{name: "release in gutter", moves: []float32{3}},
		{name: "drag ending in gutter", moves: []float32{4}},
		{name: "slip into pane", moves: []float32{6}},
		{name: "cancel slip", moves: []float32{6}, cancel: true},
		{name: "drag into pane", moves: []float32{12}, split: true},
		{name: "drag back to edge", moves: []float32{24, 6}, split: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := twoTerminalTabs(t)
			first, second := a.ws.Tabs[0], a.ws.Tabs[1]
			source := first.Focused().ID
			r := mustFind(t, tt, "one")
			x, y := r.X+r.W/2, float32(toolbarHeight-1)
			tt.Press(x, y)
			end := y
			for _, dy := range tc.moves {
				end = y + dy
				tt.Move(x, end)
			}
			tt.Frame()
			if (a.dropPreview != nil) != tc.split {
				t.Errorf("drop target while held: %+v", a.dropPreview)
			}
			if tc.cancel {
				tt.Key(0, ui.KeyEscape)
			}
			tt.Release(x, end)
			tt.Frame()
			tt.Frame()
			tab := a.ws.ActiveTab()
			switch {
			case tc.split:
				if len(a.ws.Tabs) != 1 || tab != second || len(tab.Panes()) != 2 || tab.Root.A.Item.ID != source {
					t.Fatalf("drop: %d tabs, active %q, panes %+v", len(a.ws.Tabs), tab.Title, tab.Items())
				}
			case tc.cancel:
				if len(a.ws.Tabs) != 2 || tab != second {
					t.Fatalf("canceled: %d tabs, active %q", len(a.ws.Tabs), tab.Title)
				}
			default:
				if len(a.ws.Tabs) != 2 || tab != first || !tt.Focused("Terminal one") {
					t.Fatalf("click: %d tabs, active %q, terminal focused %v", len(a.ws.Tabs), tab.Title, tt.Focused("Terminal one"))
				}
			}
		})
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
	tt.Frame()
	tt.Frame()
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
		tt.Release(x, r.Y+r.H/2)
		tt.Frame()
		tt.Frame()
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
