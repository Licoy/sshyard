package live

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestBindBothWays(t *testing.T) {
	var s State
	name := "a"
	var in ui.Element
	tt := ui.NewTester(func() { ui.TextInput(Bind(&s, &name)).AutoFocus().Ref(&in) }, 200, 100)
	tt.Frame()
	tt.Type("b")
	tt.Frame()
	if name != "ab" && name != "ba" {
		t.Fatalf("typed: %q", name)
	}
	name = "reset"
	s.Changed()
	tt.Frame()
	if !slices.Contains(tt.Texts(), "reset") {
		t.Fatalf("field change not shown: %q", tt.Texts())
	}
	if name != "reset" {
		t.Fatalf("field overwritten: %q", name)
	}
	if !in.Focused() {
		t.Fatal("focus lost")
	}
}

// A click's handler changes a plain field; the root's observer posts
// Changed, which must run after the handler.
func TestInputPostsChangedAfterHandler(t *testing.T) {
	var s State
	n := 0
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.Root().ObserveInput(func(ui.InputEvent) { c.Post(s.Changed) })
		ui.Button("Go").OnClick(func() { n++ })
		ui.Text(Val(&s, func() string { return "n=" + string(rune('0'+n)) }))
	}, 200, 100)
	tt.Frame()
	tt.Click("Go")
	tt.Frame()
	if n != 1 || !tt.HasText("n=1") {
		t.Fatalf("n=%d, shown %q", n, tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("owned writes: %v", w)
	}
}

// A widget's OnChange finds the edit in the field, and one that sets the
// field back has the widget show that again.
func TestEditReachesTheFieldBeforeOnChange(t *testing.T) {
	var s State
	on, seen, kept, text, typed := false, false, false, "", ""
	var back *ui.Signal[bool]
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			sig, sync := Edit(&s, &on)
			ui.Switch(sig, "").OnChange(sync).OnChange(func() { seen = on }).Label("sw")
			back, sync = Edit(&s, &kept)
			ui.Switch(back, "").OnChange(sync).OnChange(func() { kept = false }).Label("back")
			in, sync := Edit(&s, &text)
			ui.TextInput(in).OnChange(sync).OnChange(func() { typed = text }).Label("in").AutoFocus()
		})
	}, 300, 200)
	tt.Frame()
	tt.Type("ab")
	tt.Frame()
	if text != "ab" || typed != "ab" {
		t.Errorf("typed ab: the field has %q, OnChange read %q", text, typed)
	}
	tt.Click("sw")
	tt.Frame()
	if !on || !seen {
		t.Errorf("turned on: the field is %v, OnChange read %v", on, seen)
	}
	tt.Click("back")
	tt.Frame()
	if kept || back.Peek() {
		t.Errorf("turned back by OnChange: the field is %v, the widget %v", kept, back.Peek())
	}
}
