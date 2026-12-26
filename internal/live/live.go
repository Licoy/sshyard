// Package live lets views of MyGo 1.0 follow state kept in plain fields.
//
// A 1.0 view runs once and follows signals, while the app's state is plain
// fields that handlers and background results change. A State is the one
// signal of them all: whatever changes fields calls Changed, and what a
// view shows of them is read in functions that call Track, which run
// again then. Elements stay: only the bindings whose value differs
// update.
package live

import "github.com/egoist/mygo/ui"

// State tells the views reading plain fields that some changed. The zero
// State is ready to use and must not be copied.
type State struct{ rev ui.Signal[uint64] }

// Track makes the binding running follow the state.
func (s *State) Track() { s.rev.Get() }

// Rev counts the changes so far.
func (s *State) Rev() uint64 { return s.rev.Peek() }

// Changed runs what follows the state again. It is for the window's
// thread, in handlers and posted functions, never in a view's body.
func (s *State) Changed() { s.rev.Set(s.rev.Peek() + 1) }

// Val is fn as a binding following the state.
func Val[T any](s *State, fn func() T) func() T {
	return func() T {
		s.Track()
		return fn()
	}
}

// Bind is a signal for a widget editing the field p points to: the
// widget's edits go to the field, and the field's changes to the widget.
// It lasts as long as the component making it.
func Bind[T comparable](s *State, p *T) *ui.Signal[T] {
	sig, _ := Edit(s, p)
	return sig
}

// Edit is Bind for a widget with an OnChange, which MyGo runs before
// anything following the signal: sync, given to the widget as its first
// OnChange, has the others find the edit in the field already. A field
// they set back keeps what they set, and so does the widget.
func Edit[T comparable](s *State, p *T) (sig *ui.Signal[T], sync func()) {
	return editTo(s, func() T { return *p }, func(v T) { *p = v })
}

// BindTo is Bind for what get tells and set changes, as a field of an item
// that moves.
func BindTo[T comparable](s *State, get func() T, set func(T)) *ui.Signal[T] {
	sig, _ := editTo(s, get, set)
	return sig
}

func editTo[T comparable](s *State, get func() T, set func(T)) (*ui.Signal[T], func()) {
	last := ui.Untrack(get) // what the field and the signal both were
	sig := ui.NewSignal(last)
	sync := func() {
		v := sig.Peek()
		last = v
		if get() != v {
			set(v)
			s.Changed()
		}
	}
	n := 0
	ui.WatchFunc(func() int {
		s.Track()
		if v := sig.Get(); v != last || get() != last {
			n++
		}
		return n
	}, func(_, _ int) {
		if v := get(); v != last {
			last = v
			sig.Set(last)
		} else if sig.Peek() != last {
			sync()
		}
	}, nil)
	return sig, sync
}
