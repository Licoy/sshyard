package app

import (
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Bindings, branches and rows of a window read that window's fields,
// whichever window is current as they run again.
func TestViewsKeepTheirWindow(t *testing.T) {
	main, other := &winState{query: "main"}, &winState{query: "other"}
	a := &App{winState: main}
	rows := []string{"r1"}
	tt := newTester(t, func() {
		a.in(other, func() {
			ui.Text(val(func() string { return "bound " + a.query }))
			show(func() bool { return a.query != "hidden" }, func() { ui.Text("shown " + a.query) })
			on(func() string { return a.query }, func(string) { ui.Text("on " + a.query) })
			each(func() []string { return rows }, func(r string) string { return r }, func(r string) { ui.Text(r + " " + a.query) })
		})
	}, 400, 300)
	frame(tt)
	other.query, rows = "second", []string{"r1", "r2"}
	changes.Changed()
	frame(tt)
	for _, want := range []string{"bound second", "on second", "r2 second"} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	other.query = "hidden"
	changes.Changed()
	frame(tt)
	if tt.HasText("shown") {
		t.Error("branch still shown")
	}
	if a.winState != main || view.a != nil {
		t.Fatal("current window not restored")
	}
}

// A shared list is looked at again only as another takes its place.
func TestSharedRowsFollowTheList(t *testing.T) {
	list := []string{"a", "b"}
	made := 0
	tt := newTester(t, func() {
		sharedRows(func() []string { return list }, func(_ int, v string) {
			made++
			ui.Text(v)
		})
	}, 200, 200)
	frame(tt)
	frame(tt)
	if made != 2 {
		t.Fatalf("made %d rows for an unchanged list, want 2", made)
	}
	list = []string{"a", "c", "d"}
	frame(tt)
	if made != 4 || !tt.HasText("d") || tt.HasText("b") {
		t.Fatalf("made %d rows, want 4 with the list's new items", made)
	}
	list = nil
	frame(tt)
	if tt.HasText("a") {
		t.Fatal("rows stayed for an empty list")
	}
}

// What reads a memo runs only as the value changes.
func TestMemoRunsReadersOnChange(t *testing.T) {
	n, reads := 1, 0
	newTester(t, func() {
		v := memo(func() int { return n })
		ui.Text(func() string { reads++; return strconv.Itoa(v()) })
	}, 200, 200)
	before := reads
	changes.Changed()
	if reads != before {
		t.Fatal("a reader ran though the value stayed")
	}
	n = 2
	changes.Changed()
	if reads != before+1 {
		t.Fatalf("a reader ran %d times for one change", reads-before)
	}
}
