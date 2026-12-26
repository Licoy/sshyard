package app

import (
	"math"
	"testing"

	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestFormSelectBodyAndChoices(t *testing.T) {
	for _, fraction := range []float32{0.05, 0.5, 0.95} {
		t.Run(string(rune('A'+int(fraction*10))), func(t *testing.T) {
			selected := "first"
			tt := newTester(t, func() {
				ui.Column().Style(style.Padding(20)).Children(func() {
					formSelect(&selected, []string{"first", "second", "third"}).Label("Choice").Style(style.Width(240))
				})
			}, 400, 400)
			frame(tt)
			for _, want := range []string{"second", "third"} {
				r := mustFind(t, tt, "Choice")
				tt.ClickAt(ui.Point{X: r.X + r.W*fraction, Y: r.Y + r.H/2})
				mustClick(t, tt, want)
				if selected != want {
					t.Fatalf("selected %q want %q", selected, want)
				}
			}
		})
	}
}

func TestFormControlsDisabled(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		selected, on, checked, segment := "first", false, false, 0
		tt := newTester(t, func() {
			ui.Column().Style(style.Padding(20), style.Gap(20)).Children(func() {
				formDisabled(formSelect(&selected, []string{"first", "second", "third"}).Label("Choice").Style(style.Width(240)), disabled)
				formDisabled(formSwitch(&on).Label("Switch"), disabled)
				formDisabled(formCheckbox(&checked, "Checkbox"), disabled)
				formSegmented(&segment, disabled, "One", "Two")
			})
		}, 500, 500)
		frame(tt)
		for _, label := range []string{"Choice", "Switch", "Checkbox", "Two"} {
			mustClick(t, tt, label)
			if label == "Choice" {
				if tt.HasText("second") == disabled {
					t.Fatalf("disabled=%v select opened=%v", disabled, !disabled)
				}
				if !disabled {
					tt.Key(0, ui.KeyEscape)
				}
			}
		}
		if on != !disabled || checked != !disabled || segment != boolIndex(!disabled) {
			t.Fatalf("disabled=%v switch=%v check=%v segment=%d", disabled, on, checked, segment)
		}
	}
}

func boolIndex(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestFormControlsDisabledAncestor(t *testing.T) {
	selected, on, checked, segment := "first", false, false, 0
	tt := newTester(t, func() {
		ui.Column().Style(style.Padding(20), style.Gap(20)).Disabled(true).Children(func() {
			formSelect(&selected, []string{"first", "second"}).Label("Choice")
			formSwitch(&on).Label("Switch")
			formCheckbox(&checked, "Checkbox")
			formSegmented(&segment, false, "One", "Two")
		})
	}, 400, 400)
	frame(tt)
	for _, label := range []string{"Choice", "Switch", "Checkbox", "Two"} {
		mustClick(t, tt, label)
	}
	if on || checked || segment != 0 || selected != "first" || tt.HasText("second") {
		t.Fatal("disabled ancestor allowed changes")
	}
}

func TestFormSelectKeyboard(t *testing.T) {
	selected, changed := "first", 0
	tt := newTester(t, func() {
		ui.Column().Style(style.Padding(20)).Children(func() {
			formSelect(&selected, []string{"first", "second", "third"}).Label("Choice").AutoFocus().OnChange(func() { changed++ })
		})
	}, 400, 400)
	frame(tt)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	if selected != "second" || changed != 1 {
		t.Fatalf("keyboard selection=%q changed=%d", selected, changed)
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEscape)
	if tt.HasText("third") || selected != "second" {
		t.Fatal("Escape did not close popup without changing selection")
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnd)
	tt.Key(0, ui.KeySpace)
	if selected != "third" || changed != 2 {
		t.Fatalf("Space selection=%q changed=%d", selected, changed)
	}
}

func TestFormEditableControls(t *testing.T) {
	text, area, selected := "", "", "first"
	tt := newTester(t, func() {
		ui.Column().Style(style.Padding(20), style.Gap(20)).Children(func() {
			formTextInput(&text).Label("Text").Style(style.Width(240))
			formTextArea(&area).Label("Area").Style(style.Width(240))
			formCombobox(&selected, []string{"first", "second", "third"}, style.Width(240)).Label("Search")
		})
	}, 400, 500)
	frame(tt)
	for _, label := range []string{"Text", "Area", "Search"} {
		mustClick(t, tt, label)
		tt.Command("selectAll")
		tt.Type("second")
		if label == "Search" {
			if tt.HasText("third") {
				t.Fatal("editable combobox did not filter")
			}
			tt.Key(0, ui.KeyEnter)
		}
	}
	if text != "second" || area != "second" || selected != "second" {
		t.Fatalf("edited values=%q %q %q", text, area, selected)
	}
}

func TestNumberHelpers(t *testing.T) {
	if got := numberDecimals(10); got != 0 {
		t.Fatalf("decimals(10)=%d want 0", got)
	}
	if got := numberDecimals(0.05); got != 2 {
		t.Fatalf("decimals(0.05)=%d want 2", got)
	}
	for _, bad := range []string{"", " ", "abc", "NaN", "Inf", "-Inf", "+Inf"} {
		if v, ok := parseNumber(bad); ok {
			t.Fatalf("parseNumber(%q)=(%v, true) want false", bad, v)
		}
	}
	if v, ok := parseNumber(" 3600 "); !ok || v != 3600 {
		t.Fatalf("parseNumber(3600)=(%v, %v)", v, ok)
	}
	if got := clampNumber(3600, 10, 1800, 0); got != 1800 {
		t.Fatalf("clamp high=%v want 1800", got)
	}
	if got := clampNumber(5, 10, 1800, 0); got != 10 {
		t.Fatalf("clamp low=%v want 10", got)
	}
	if got := clampNumber(0.75, 0, 2, 1); got != 0.8 {
		t.Fatalf("clamp decimal=%v want 0.8", got)
	}
	if got := clampNumber(-0.01, -1, 1, 1); got != 0 || math.Signbit(got) {
		t.Fatalf("clamp -0 got %v signbit=%v", got, math.Signbit(got))
	}
}

func TestFormNumberInputCommitAndClamp(t *testing.T) {
	m := locales.In("en")
	val := 120.0
	edits := 0
	escapes := 0
	disabled := false
	tt := newTester(t, func() {
		ui.Column().Style(style.Padding(20), style.Gap(16)).Children(func() {
			formNumberInput(&val, 10, 1800, 10, "Timeout", func() bool { return disabled }, func() { edits++ })
			ui.Button("Other").Key("other")
		})
		ui.Shortcut(0, ui.KeyEscape, func() {
			escapes++
		})
	}, 400, 240)
	frame(tt)

	typeDigits := func(s string) {
		mustClick(t, tt, "Timeout")
		tt.Command("selectAll")
		for _, r := range s {
			tt.Type(string(r))
		}
	}

	// Typing 3600 digit-by-digit must not commit intermediate prefixes (36, 360);
	// pressing Enter commits and clamps to 1800.
	typeDigits("3600")
	if val != 120 || edits != 0 {
		t.Fatalf("during typing 3600: val=%v changes=%d want 120, 0", val, edits)
	}
	tt.Key(0, ui.KeyEnter)
	if val != 1800 || edits != 1 {
		t.Fatalf("after Enter on 3600: val=%v changes=%d want 1800, 1", val, edits)
	}

	// Typing 300 and pressing Enter commits 300; then typing 2000 digit-by-digit
	// and blurring must clamp to 1800, not leave prefix 200.
	typeDigits("300")
	tt.Key(0, ui.KeyEnter)
	if val != 300 || edits != 2 {
		t.Fatalf("after Enter on 300: val=%v changes=%d want 300, 2", val, edits)
	}
	typeDigits("2000")
	if val != 300 {
		t.Fatalf("during typing 2000: val=%v want 300", val)
	}
	mustClick(t, tt, "Other")
	if val != 1800 || edits != 3 {
		t.Fatalf("after blur on 2000: val=%v changes=%d want 1800, 3", val, edits)
	}

	// Below minimum clamps to lo on Enter.
	typeDigits("5")
	tt.Key(0, ui.KeyEnter)
	if val != 10 || edits != 4 {
		t.Fatalf("after Enter on 5: val=%v changes=%d want 10, 4", val, edits)
	}

	// Clearing with Backspace and blurring restores previous value instead of
	// committing an intermediate prefix.
	val = 120
	changes.Changed()
	frame(tt)
	mustClick(t, tt, "Timeout")
	tt.Key(0, ui.KeyBackspace)
	tt.Key(0, ui.KeyBackspace)
	tt.Key(0, ui.KeyBackspace)
	mustClick(t, tt, "Other")
	if val != 120 || edits != 4 {
		t.Fatalf("after clearing and blur: val=%v changes=%d want 120, 4", val, edits)
	}

	// Invalid text does not change value.
	typeDigits("abc")
	tt.Key(0, ui.KeyEnter)
	if val != 120 || edits != 4 {
		t.Fatalf("after invalid text: val=%v changes=%d want 120, 4", val, edits)
	}

	// Escape reverts dirty edit without propagating; second Escape propagates.
	typeDigits("999")
	tt.Key(0, ui.KeyEscape)
	if val != 120 || escapes != 0 {
		t.Fatalf("first Escape: val=%v escapes=%d want 120, 0", val, escapes)
	}
	tt.Key(0, ui.KeyEscape)
	if escapes != 1 {
		t.Fatalf("second Escape: escapes=%d want 1", escapes)
	}

	// Buttons and Up/Down step cleanly.
	mustClick(t, tt, m.NumberIncrease())
	if val != 130 {
		t.Fatalf("after Increase: val=%v want 130", val)
	}
	mustClick(t, tt, m.NumberDecrease())
	if val != 120 {
		t.Fatalf("after Decrease: val=%v want 120", val)
	}
	typeDigits("300")
	tt.Key(0, ui.KeyUp)
	if val != 310 {
		t.Fatalf("after Up from typed 300: val=%v want 310", val)
	}

	// Disabled ignores clicks and keys.
	disabled = true
	changes.Changed()
	frame(tt)
	mustClick(t, tt, m.NumberIncrease())
	if val != 310 {
		t.Fatalf("disabled Increase changed val to %v", val)
	}
}
