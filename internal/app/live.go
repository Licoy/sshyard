package app

import (
	"fmt"
	"reflect"
	"strconv"
	"time"
	"unsafe"

	"github.com/Licoy/sshyard/internal/live"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// changes tells the views that plain fields of the app, or of a form,
// changed (see package live). It is one for the process, as MyGo's graph
// of signals is, so that widgets given only a pointer follow it too.
var changes live.State

// view is the window whose view is being made, or whose bindings run:
// the app's fields of a window (App.winState) are read as that window's.
// MyGo runs views and bindings on one thread.
var view struct {
	a *App
	w *winState
}

// in makes w of a the current window while fn runs.
func (a *App) in(w *winState, fn func()) {
	prev, was := view, a.winState
	view.a, view.w, a.winState = a, w, w
	defer func() { view, a.winState = prev, was }()
	fn()
}

// here is a func running others as the view being made now runs: in its
// window, whichever is current by then.
func here() func(fn func()) {
	a, w := view.a, view.w
	if a == nil {
		return func(fn func()) { fn() }
	}
	return func(fn func()) { a.in(w, fn) }
}

// val is fn as a binding that follows the app's fields, read in the
// window whose view makes it.
func val[T any](fn func() T) func() T {
	run := here()
	return live.Val(&changes, func() (v T) {
		run(func() { v = fn() })
		return v
	})
}

// memo is val for a value several bindings read: fn runs once for each
// change, and they run only as what it tells changes. A view made many
// times over, as a row of a long list, reads its state through one.
func memo[T comparable](fn func() T) func() T { return ui.NewMemo(val(fn)).Get }

// partOf is fn, making a part of the view for an item later, or doing
// something with it, in the window's view.
func partOf[T any](fn func(T)) func(T) {
	run := here()
	return func(v T) { run(func() { fn(v) }) }
}

// cellOf is fn, making the cell of an item in a column later, in the
// window's view.
func cellOf[T any](fn func(T, int)) func(T, int) {
	run := here()
	return func(v T, col int) { run(func() { fn(v, col) }) }
}

// part is fn, making a part of the view later, in the window's view.
func part(fn func()) func() {
	run := here()
	return func() { run(fn) }
}

// show makes then while cond holds, otherwise the other elements.
func show(cond func() bool, then func(), otherwise ...func()) { showOf(val(cond), then, otherwise...) }

// showOf is show for a condition of signals and memos alone, which the
// app's other changes do not run.
func showOf(cond func() bool, then func(), otherwise ...func()) {
	rest := make([]func(), len(otherwise))
	for i, fn := range otherwise {
		rest[i] = part(fn)
	}
	ui.Show(ui.NewMemo(cond), part(then), rest...)
}

// on makes elements for key, anew only when it changes: for a switch, or
// for several plain values a part of the view is made of.
//
// MyGo is given a count of the changes, not the key: a Tester and a window
// with developer tools print a key holding a pointer with all it points
// to, as a session that other goroutines change meanwhile.
func on[K comparable](key func() K, fn func(K)) {
	run := here()
	var last K
	n := 0
	get := val(key)
	count := ui.NewMemo(func() int {
		if k := get(); n == 0 || k != last {
			last = k
			n++
		}
		return n
	})
	ui.DynamicOn(count.Get, func(int) { run(func() { fn(last) }) })
}

// each makes a row for each item, keeping those whose key and item stay.
func each[T any, K comparable](items func() []T, key func(T) K, row func(T)) {
	run := here()
	ui.For(val(items), key, func(v T) { run(func() { row(v) }) })
}

// bind is a signal for a widget editing the field p points to.
func bind[T comparable](p *T) *ui.Signal[T] { return live.Bind(&changes, p) }

// edit is the element el makes for a widget editing the field p points
// to, whose OnChange finds the edit in the field.
func edit[T comparable](p *T, el func(*ui.Signal[T]) ui.Element) ui.Element {
	sig, sync := live.Edit(&changes, p)
	return el(sig).OnChange(sync)
}

// boolValue is a condition given as a value or as a function of the app's
// fields, which is then followed.
type boolValue interface{ bool | func() bool }

// bindTo is a signal for a widget editing what get tells and set changes:
// for a field of an item that moves, as a list grows.
func bindTo[T comparable](get func() T, set func(T)) *ui.Signal[T] {
	run := here()
	return live.BindTo(&changes, get, func(v T) { run(func() { set(v) }) })
}

// follow is v as a function a binding follows.
func follow[V boolValue](v V) func() bool {
	switch v := any(v).(type) {
	case func() bool:
		return val(v)
	case bool:
		return func() bool { return v }
	}
	panic("unreachable")
}

// textValue is a text given as a value or as a function of the app's
// fields, which is then followed.
type textValue interface{ string | func() string }

// followText is v as a function a binding follows.
func followText[V textValue](v V) func() string {
	switch v := any(v).(type) {
	case func() string:
		return val(v)
	case string:
		return func() string { return v }
	}
	panic("unreachable")
}

// rows makes a row for each item, anew when the item, or its place,
// changes: for items that are plain values, or shown by their place.
func rows[T any](items func() []T, row func(i int, v T)) { rowsOf(val(items), row) }

// sharedRows is rows for a list that is never changed in place, a new one
// taking its place: while it is the same, its items are not looked at.
func sharedRows[T any](items func() []T, row func(i int, v T)) {
	type id struct {
		first *T
		n     int
	}
	get := val(items)
	same := ui.NewMemo(func() id { l := get(); return id{unsafe.SliceData(l), len(l)} })
	rowsOf(func() []T { same.Get(); return ui.Untrack(get) }, row)
}

func rowsOf[T any](get func() []T, row func(i int, v T)) {
	type at struct {
		i   int
		v   T
		sum string
	}
	run := here()
	ui.For(func() []at {
		list := get()
		out := make([]at, len(list))
		// A pointer is the item whatever it points to becomes.
		format := "%+v"
		if reflect.TypeFor[T]().Kind() == reflect.Pointer {
			format = "%p"
		}
		for i, v := range list {
			out[i] = at{i, v, fmt.Sprintf(format, v)}
		}
		return out
	}, func(r at) string { return strconv.Itoa(r.i) + r.sum }, func(r at) { run(func() { row(r.i, r.v) }) })
}

// linked keeps *p, which a widget edits, what fn tells: the state it is
// made of, which the widget's OnChange sets. An edit it does not take, as
// one that failed or waits for an answer, is undone.
func linked[T comparable](p *T, fn func() T) {
	run := here()
	always(func() {
		var v T
		run(func() { v = fn() })
		if *p != v {
			*p = v
			changes.Changed()
		}
	})
}

// seeded is linked for a field that holds what is typed until it is
// applied: *p becomes what fn tells only as that changes.
func seeded[T comparable](p *T, fn func() T) {
	get := val(fn)
	*p = ui.Untrack(get)
	ui.Watch(get, func(v, _ T) {
		if *p != v {
			*p = v
			changes.Changed()
		}
	})
}

// when runs fn each time cond becomes true, and once if it is.
func when(cond func() bool, fn func()) {
	run := here()
	ui.Watch(val(cond), func(is, _ bool) {
		if is {
			run(func() { ui.Untrack(func() int { fn(); return 0 }) })
			changes.Changed()
		}
	})
}

// always runs fn now and as anything changes: for what a view, while it
// shows, has done rather than drawn. What it sets is seen by the parts of
// the view made after it, inside the elements beside it. reads read what
// else it follows, as whether the pointer is over an element.
func always(fn func(), reads ...func()) {
	run := here()
	n := 0
	ui.WatchFunc(func() int {
		changes.Track()
		for _, read := range reads {
			read()
		}
		n++
		return n
	}, func(_, _ int) {
		run(func() { ui.Untrack(func() int { fn(); return 0 }) })
	}, nil)
}

// settled runs commit as Enter is pressed in the field in, or as the focus
// leaves it, and revert as Escape is pressed while dirty: for a field
// that applies as a whole, a half-typed value being none.
func settled(in *ui.TextInputElement, commit func(), dirty func() bool, revert func()) {
	in.OnSubmit(commit)
	in.OnFocusLeave(func() { commit(); changes.Changed() })
	in.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 || k.Key != ui.KeyEscape || !dirty() {
			return false
		}
		revert()
		return true
	})
}

// hovers are the elements hoverOf watches, each for all who ask: an
// element has one hover handler.
var hovers = map[ui.Element]func() bool{}

// hoverOf tells whether the pointer is over el.
func hoverOf(el ui.Element) func() bool {
	if over := hovers[el]; over != nil {
		return over
	}
	in := ui.NewSignal(false)
	el.OnHover(in.Set)
	hovers[el] = in.Get
	ui.OnCleanup(func() { delete(hovers, el) })
	return in.Get
}

// computed is fn, run once for each change of the app's fields however
// many read it: for a list that takes work, or that several parts show.
func computed[T any](fn func() T) func() T {
	run := here()
	var at uint64
	var v T
	have := false
	return func() T {
		changes.Track()
		if rev := changes.Rev(); !have || rev != at {
			run(func() { v = fn() })
			at, have = rev, true
		}
		return v
	}
}

// tick has what follows the app's fields and the clock read them again
// after the wait fn tells, while that is over 0.
func tick(fn func() time.Duration) {
	c := ui.Current()
	wait := val(fn)
	ui.Effect(func() {
		if d := wait(); d > 0 {
			ui.OnCleanup(c.After(d, changes.Changed))
		}
	})
}

// confirm asks title and msg while *open is true, and runs do as ok is
// chosen.
func confirm(open *bool, title, msg func() string, cancel, ok string, do func()) {
	ui.AlertDialog(bind(open), val(title), val(msg), ui.AlertButton{Label: cancel}, ui.AlertButton{Label: ok, OnClick: part(do)})
}

// anew is on, for callers with a name on of their own.
func anew[K comparable](key func() K, fn func(K)) { on(key, fn) }

// anewValue makes elements for a value that can't be compared with ==,
// anew when its contents change.
func anewValue[V any](value func() V, fn func(V)) {
	run := here()
	var last V
	n := 0
	get := val(value)
	key := ui.NewMemo(func() int {
		v := get()
		if n == 0 || !reflect.DeepEqual(v, last) {
			last = v
			n++
		}
		return n
	})
	ui.DynamicOn(key.Get, func(int) { run(func() { fn(last) }) })
}

// pressOf tells whether el is being pressed.
func pressOf(el ui.Element) func() bool {
	down := ui.NewSignal(false)
	el.OnPointer(func(e ui.PointerEvent) {
		switch e.Kind {
		case ui.PointerPress:
			down.Set(true)
		case ui.PointerRelease, ui.PointerCancel:
			down.Set(false)
		}
	})
	return down.Get
}

// ask shows an alert with buttons while *open is true.
func ask(open *bool, title, msg func() string, buttons ...ui.AlertButton) {
	for i := range buttons {
		if fn := buttons[i].OnClick; fn != nil {
			buttons[i].OnClick = part(fn)
		}
	}
	ui.AlertDialog(bind(open), val(title), val(msg), buttons...)
}

// dropAt is where something dragged is over an element: in its box, and
// whether it is past its middle, from the left and from the top.
type dropAt struct {
	X, Y        float32
	Right, Down bool
}

// dropZone makes el take values of type T dragged onto it: draw paints
// over it while one is dragged there, and take runs as one is dropped.
func dropZone[T any](el ui.Element, draw func(p *ui.Painter, r ui.Rect, v T, at dropAt), take func(v T, at dropAt)) {
	run := here()
	var over bool
	var v T
	var at dropAt
	where := func(p ui.Point) dropAt {
		b := el.Bounds()
		x, y := p.X-b.X, p.Y-b.Y
		return dropAt{x, y, x >= b.W/2, y >= b.H/2}
	}
	el.OnDragMove(func(d T, p ui.Point) {
		over, v, at = true, d, where(p)
		el.Repaint()
	}).OnDragOver(func(_ T, in bool) {
		if !in {
			over = false
			el.Repaint()
		}
	}).OnDrop(func(d T, p ui.Point) {
		run(func() { take(d, where(p)) })
		changes.Changed()
	}).DrawOver(func(p *ui.Painter, r ui.Rect) {
		if over {
			run(func() { draw(p, r, v, at) })
		}
	})
}

// fileDrops makes el take files dragged from outside the app, tinted
// while some are over it.
func fileDrops(el ui.Element, tok theme.Tokens, take func(files []string)) {
	run := here()
	over := ui.NewSignal(false)
	el.OnFileDragOver(over.Set).OnFileDrop(func(files []string) {
		run(func() { take(files) })
		changes.Changed()
	}).Style(style.Dynamic(func() style.Attr {
		if over.Get() {
			return style.Background(tok.Accent.Alpha(0.08))
		}
		return style.Of()
	}))
}

// drops makes el take values of type T dragged onto it which ok accepts,
// tinted while one is over it.
func drops[T any](el ui.Element, tok theme.Tokens, ok func(T) bool, take func(T)) {
	run := here()
	over := ui.NewSignal(false)
	el.OnDragOver(func(v T, in bool) {
		run(func() { over.Set(in && ok(v)) })
	}).OnDrop(func(v T, _ ui.Point) {
		run(func() {
			if ok(v) {
				take(v)
			}
		})
		changes.Changed()
	}).Style(style.Dynamic(func() style.Attr {
		if over.Get() {
			return style.Background(tok.Accent.Alpha(0.08))
		}
		return style.Of()
	}))
}

// onDoubleClick runs fn as el is double-clicked.
func onDoubleClick(el ui.Element, fn func()) ui.Element {
	return el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks == 2 {
			fn()
			changes.Changed()
		}
	})
}

// picture is a bitmap that changes, for ui.Image.
func picture(fn func() *ui.Bitmap) func() ui.ImageSource {
	return val(func() ui.ImageSource {
		if b := fn(); b != nil {
			return b
		}
		return nil
	})
}

// pos is i, a choice in a list of n, kept within it.
func pos(i, n int) int { return max(0, min(i, n-1)) }

// keepAccent keeps the rows chosen of tb in the accent without the focus
// too, as the cells color their text for.
func keepAccent[T any, K comparable](tb *ui.TableElement[T, K]) *ui.TableElement[T, K] {
	tb.Rows.KeepAccent()
	return tb
}
