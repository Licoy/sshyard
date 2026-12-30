package app

import (
	"strconv"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// transferStatus is what the status bar tells of the files panes'
// transfers.
type transferStatus struct {
	// going adds up the batches with something yet to end, their files
	// done too, so that it nears 100% rather than follow each file.
	going transferCounts
	// failed is how many failed in the other batches, not canceled.
	failed int
	// pane is the one whose transfers a click shows, 0 for none.
	pane int
}

// transferStatusOf adds up the transfers each goes through.
func transferStatusOf(each func(func(*sftpsvc.Transfer))) (st transferStatus) {
	batches := map[int]*transferCounts{}
	each(func(t *sftpsvc.Transfer) {
		n := batches[t.Batch]
		if n == nil {
			n = &transferCounts{}
			batches[t.Batch] = n
		}
		n.add(t)
	})
	for _, n := range batches {
		if n.active > 0 {
			st.going.merge(*n)
		} else {
			st.failed += n.failed - n.canceled
		}
	}
	return st
}

// transferStatus adds up the files panes of every workspace window, as
// the status bar counts their sessions. The pane it names has transfers
// going, or failed ones when none has: the one of the tab shown first,
// which its focused pane is when it is a files pane, then in the order of
// the windows and tabs.
func (a *App) transferStatus() (all transferStatus) {
	shown := a.tabPane(a.ws.ActiveTab(), layout.Files)
	best := 0
	for _, it := range a.allItems() {
		cn := a.conns[it.ID]
		if cn == nil || cn.kind != layout.Files || cn.fs == nil {
			continue
		}
		st := transferStatusOf(cn.fs.transfers.Each)
		all.going.merge(st.going)
		all.failed += st.failed
		rank := 0
		switch {
		case st.going.active > 0:
			rank = 3
		case st.failed > 0:
			rank = 1
		}
		if rank > 0 && cn == shown {
			rank++
		}
		if rank > best {
			best, all.pane = rank, cn.id
		}
	}
	return all
}

// openTransfers shows the transfers of the files pane id: their sheet is
// in the pane, so the pane, its tab and its window show too.
func (a *App) openTransfers(id int) {
	cn, w := a.conns[id], a.winOf(id)
	if cn == nil || cn.fs == nil || w == nil {
		return
	}
	other := w != a.winState
	defer a.enter(w)()
	a.showPane(cn)
	cn.fs.queueOpen = true
	if other {
		a.focusWindow(w)
	}
}

// transferSummary says how many of n are going and done, and how fast.
func transferSummary(m locales.Messages, n transferCounts) string {
	s := m.TransferSummary(strconv.Itoa(n.active), strconv.Itoa(n.done), strconv.Itoa(n.all))
	if n.speed > 0 {
		s += " · " + humanSize(int64(n.speed)) + "/s"
	}
	return s
}

// statusTransfers is the status bar's button for the transfers going on,
// or, as the badge of a files pane's button, for those that failed. The
// queues tell when they change; it needs no clock.
func (a *App) statusTransfers(m locales.Messages, tok theme.Tokens) {
	st := memo(a.transferStatus)
	show(func() bool { return st().pane != 0 }, func() {
		failed := func() bool { return st().going.active == 0 }
		tip := val(func() string {
			if failed() {
				return m.Transfers() + " · " + m.TransferFailedCount(strconv.Itoa(st().failed))
			}
			return m.Transfers() + " · " + transferSummary(m, st().going)
		})
		b := ui.ButtonBase().Key("transfers").Label(tip).Tooltip(tip)
		over := hoverOf(b)
		b.Style(style.NoShrink(true), style.Gap(theme.Space(1)), style.Align(style.Center), style.Padding(1, 8), style.Radius(theme.Capsule), style.Cursor(style.CursorPointer), style.Dynamic(val(func() style.Attr {
			col, alpha := tok.Accent, float32(0.14)
			if failed() {
				col = tok.Danger
			}
			if over() {
				alpha = 0.24
			}
			return style.Of(style.TextColor(col), style.Background(col.Alpha(alpha)))
		})))
		b.Children(func() {
			ui.Icon(icons.Transfers.SVG).Style(style.Width(12), style.Height(12))
			ui.Text(val(func() string {
				if failed() {
					return strconv.Itoa(st().failed)
				}
				return strconv.Itoa(st().going.percent()) + "%"
			})).Style(style.FontSize(theme.Caption), style.FontWeight(600), style.SingleLine(true))
		})
		b.OnClick(part(func() { a.openTransfers(st().pane) }))
	})
}
