package app

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
)

// inputEvent is an input of the user to an element drawing and handling
// all of its content itself, as a terminal or a remote screen, in the
// order it came.
type inputEvent struct {
	Kind inputKind
	Key  ui.Key
	// PhysicalKey is Key by its place on the keyboard, whatever the layout
	// types, and Code tells the sides of the modifiers apart too.
	PhysicalKey ui.Key
	Code        ui.KeyCode
	Mods        ui.Modifiers
	Repeat      bool
	// Text of inputText, inputCompose and inputCommand, and Caret the rune
	// of an inputCompose's caret.
	Text  string
	Caret int
	// X and Y are where the pointer is, in the element's box.
	X, Y float32
	// Button is 0 for the primary button, 1 the secondary and 2 the
	// middle, -1 of a move with none held.
	Button, Clicks int
	// Canceled is a release that ends no gesture: the system took it.
	Canceled bool
	// DX and DY are what inputScroll scrolls by; Precise marks a touchpad,
	// and Momentum what goes on after the fingers left it.
	DX, DY            float32
	Precise, Momentum bool
	// Scale is what inputZoom zooms by.
	Scale float32
	// Time is when it came, by the window's clock.
	Time time.Time
}

type inputKind uint8

const (
	inputKeyDown inputKind = iota + 1
	inputKeyUp
	// inputText is text typed, or committed by an input method; that of a
	// key taken comes too.
	inputText
	// inputCompose is what an input method composes; an empty Text ends it.
	inputCompose
	// inputCommand is a command of the Edit menu: "copy", "cut", "paste",
	// "pasteAndMatchStyle" or "selectAll".
	inputCommand
	inputPointerDown
	inputPointerUp
	inputPointerMove
	inputScroll
	inputZoom
)

// keyInput is a key pressed as an inputEvent.
func keyInput(kind inputKind, ev ui.KeyEvent) inputEvent {
	return inputEvent{Kind: kind, Key: ev.Key, PhysicalKey: ev.Physical, Code: ev.Code, Mods: ev.Mods, Repeat: ev.Repeat, Time: ui.Current().Now()}
}

// observedInput is what ObserveInput tells as an inputEvent.
func observedInput(ev ui.InputEvent) inputEvent {
	out := inputEvent{Key: ev.Key, PhysicalKey: ev.Physical, Code: ev.Code, Mods: ev.Mods, Repeat: ev.Repeat, Text: ev.Text, Caret: ev.Caret,
		X: ev.X, Y: ev.Y, Button: ev.Button, Clicks: ev.Clicks, Canceled: ev.Canceled, Time: ui.Current().Now()}
	switch ev.Kind {
	case ui.InputKeyDown:
		out.Kind = inputKeyDown
	case ui.InputKeyUp:
		out.Kind = inputKeyUp
	case ui.InputText:
		out.Kind = inputText
	case ui.InputCompose:
		out.Kind = inputCompose
	case ui.InputCommand:
		out.Kind = inputCommand
	case ui.InputPointerDown:
		out.Kind = inputPointerDown
	case ui.InputPointerUp:
		out.Kind = inputPointerUp
	}
	return out
}

// onKeys gives fn the keys pressed while el has the focus; it reports
// whether it took one.
func onKeys(el ui.Element, fn func(inputEvent) bool) ui.Element {
	run := here()
	return el.OnKey(func(ev ui.KeyEvent) (took bool) {
		run(func() { took = fn(keyInput(inputKeyDown, ev)) })
		return took
	})
}

// onWheel gives fn the scrolling and pinching over el.
func onWheel(el ui.Element, fn func(inputEvent) bool) ui.Element {
	run := here()
	return el.OnScroll(func(ev ui.ScrollEvent) (took bool) {
		run(func() {
			took = fn(inputEvent{Kind: inputScroll, X: ev.X, Y: ev.Y, DX: ev.DX, DY: ev.DY, Precise: ev.Precise, Momentum: ev.Momentum, Mods: ev.Mods, Time: ui.Current().Now()})
		})
		if took {
			changes.Changed()
		}
		return took
	}).OnPinch(func(ev ui.Pinch) {
		run(func() {
			fn(inputEvent{Kind: inputZoom, X: ev.X, Y: ev.Y, Scale: ev.Scale, Mods: ui.Current().Modifiers(), Time: ui.Current().Now()})
		})
		changes.Changed()
	})
}

// onPresses gives fn the pointer's presses on el, with the moves and the
// release of each.
func onPresses(el ui.Element, fn func(inputEvent) bool) ui.Element {
	run := here()
	return el.OnPointer(func(ev ui.PointerEvent) {
		out := inputEvent{X: ev.X, Y: ev.Y, Button: ev.Button, Clicks: ev.Clicks, Mods: ev.Mods, Time: ui.Current().Now()}
		switch ev.Kind {
		case ui.PointerPress:
			out.Kind = inputPointerDown
		case ui.PointerMove:
			out.Kind = inputPointerMove
		case ui.PointerRelease, ui.PointerCancel:
			out.Kind, out.Canceled = inputPointerUp, ev.Kind == ui.PointerCancel
		}
		run(func() {
			if fn(out) && out.Kind == inputPointerMove {
				changes.Changed()
			}
		})
	})
}

// onMoves gives fn the pointer's moves over el without a press.
func onMoves(el ui.Element, fn func(inputEvent) bool) ui.Element {
	run := here()
	return el.OnPointerMove(func(x, y float32) {
		c := ui.Current()
		run(func() {
			if fn(inputEvent{Kind: inputPointerMove, X: x, Y: y, Button: -1, Mods: c.Modifiers(), Time: c.Now()}) {
				changes.Changed()
			}
		})
	})
}

// onInput gives fn all input to el, which takes text as an editor does:
// caret is where it goes, in el's box.
func onInput(el ui.Element, caret func() ui.Rect, fn func(inputEvent) bool) ui.Element {
	onKeys(onWheel(onMoves(onPresses(el, fn), fn), fn), fn)
	return el.TextClient(&rawText{el: el, caret: caret, fn: fn, run: here()})
}

// rawText hands what is typed into an element to its onInput.
type rawText struct {
	el    ui.Element
	caret func() ui.Rect
	fn    func(inputEvent) bool
	run   func(func())
	busy  bool // composing
}

func (r *rawText) send(ev inputEvent) (took bool) {
	ev.Time = ui.Current().Now()
	r.run(func() { took = r.fn(ev) })
	changes.Changed()
	return took
}

func (r *rawText) InsertText(s string, _ bool, _, _ int) {
	r.busy = false
	r.send(inputEvent{Kind: inputText, Text: s})
}

func (r *rawText) Compose(s string, caret int, _ bool, _, _ int) {
	r.busy = s != ""
	r.send(inputEvent{Kind: inputCompose, Text: s, Caret: caret})
}

func (r *rawText) EndComposition() {
	if r.busy {
		r.busy = false
		r.send(inputEvent{Kind: inputCompose})
	}
}

func (r *rawText) TextInputState() ui.TextInputState {
	var at ui.Rect
	r.run(func() { at = r.caret() })
	b := r.el.Bounds()
	at.X, at.Y = at.X+b.X, at.Y+b.Y
	return ui.TextInputState{Caret: at}
}

func (r *rawText) KeyReleased(ev ui.KeyEvent) (took bool) {
	r.run(func() { took = r.fn(keyInput(inputKeyUp, ev)) })
	return took
}

func (r *rawText) Command(name string, run bool) bool {
	switch name {
	case "copy", "cut", "paste", "pasteAndMatchStyle", "selectAll":
	default:
		return false
	}
	return !run || r.send(inputEvent{Kind: inputCommand, Text: name})
}

// menuPress reports whether the press ev opens a context menu: the
// secondary button's, or the primary one's with Control on macOS.
func menuPress(ev inputEvent) bool {
	return ev.Button == 1 || ev.Button == 0 && ev.Mods&ui.Ctrl != 0 && runtime.GOOS == "darwin"
}
