package app

import (
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// window is an open window, for what works outside its view: the
// clipboard, links, and having it show what changed. A nil one, before
// the window opened, does nothing.
type window struct {
	c     *ui.Context
	asked atomic.Bool
}

// Invalidate has the views read the app's fields again, from any
// goroutine; asked again before they did, it is one.
func (w *window) Invalidate() {
	if w == nil || w.c == nil || !w.asked.CompareAndSwap(false, true) {
		return
	}
	w.c.Post(func() {
		w.asked.Store(false)
		changes.Changed()
	})
}

func (w *window) ReadClipboard() string {
	if w == nil || w.c == nil {
		return ""
	}
	return w.c.Clipboard().Text()
}

func (w *window) WriteClipboard(text string) {
	if w != nil && w.c != nil {
		w.c.WriteClipboard(text)
	}
}

func (w *window) ReadClipboardData(formats ...transfer.Format) transfer.Data {
	if w == nil || w.c == nil {
		return transfer.Data{}
	}
	return w.c.Clipboard().Data(formats...)
}

func (w *window) ClipboardFormats() []transfer.Format {
	if w == nil || w.c == nil {
		return nil
	}
	return w.c.Clipboard().Formats()
}

func (w *window) WriteClipboardData(data transfer.Data) {
	if w != nil && w.c != nil {
		w.c.Clipboard().SetData(data)
	}
}

func (w *window) OpenURL(url string) {
	if w != nil && w.c != nil {
		w.c.OpenURL(url)
	}
}

// wake has what follows the clock read again after d, or sooner when
// something else asked for that: it then asks anew.
func (a *App) wake(d time.Duration) {
	c := ui.Current()
	at := c.Now().Add(max(d, time.Millisecond))
	if a.wakeOff != nil && !a.waking.After(at) && a.waking.After(c.Now()) {
		return
	}
	if a.wakeOff != nil {
		a.wakeOff()
	}
	a.waking = at
	a.wakeOff = c.After(max(d, time.Millisecond), func() {
		a.wakeOff = nil
		changes.Changed()
	})
}
