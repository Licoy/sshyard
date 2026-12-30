package app

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// transferCounts is how many transfers there are in each state, how much
// they copied, and how fast the running ones go together. failed counts
// the canceled too, which are tried again alike.
type transferCounts struct {
	all, active, running, paused, failed, canceled, done int
	// bytes of size are copied; dropped is the size of the canceled ones,
	// which size leaves out.
	bytes, size, dropped int64
	speed                float64
}

func (n *transferCounts) add(t *sftpsvc.Transfer) {
	n.all++
	size := max(t.Total, t.Bytes)
	switch t.State {
	case sftpsvc.Running:
		n.running++
		n.speed += t.Speed
	case sftpsvc.Paused:
		n.paused++
	case sftpsvc.Failed:
		n.failed++
	case sftpsvc.Canceled:
		n.failed++
		n.canceled++
		n.dropped += size
		size = 0
	case sftpsvc.Done:
		n.done++
	}
	if t.Active() {
		n.active++
	}
	n.bytes += min(t.Bytes, size)
	n.size += size
}

// merge adds the counts of others.
func (n *transferCounts) merge(o transferCounts) {
	n.all += o.all
	n.active += o.active
	n.running += o.running
	n.paused += o.paused
	n.failed += o.failed
	n.canceled += o.canceled
	n.done += o.done
	n.bytes += o.bytes
	n.size += o.size
	n.dropped += o.dropped
	n.speed += o.speed
}

// percent is how far they are together, 0 to 100, by size, or by number
// where no size is known. It is 100 only once all are done. The canceled
// ones are not waited for, but count as missing once nothing goes on.
func (n transferCounts) percent() int {
	files, size := n.all-n.canceled, n.size
	if n.active == 0 {
		files, size = n.all, size+n.dropped
	}
	switch {
	case files == 0:
		return 0
	case n.done == files:
		return 100
	case size > 0:
		return min(int(n.bytes*100/size), 99)
	}
	return n.done * 100 / files
}

func countTransfers(ts []sftpsvc.Transfer) transferCounts {
	var n transferCounts
	for i := range ts {
		n.add(&ts[i])
	}
	return n
}

// transferBatch is what the user copied at once, as the transfers sheet
// shows it.
type transferBatch struct {
	id int
	// name is the first of the items files and folders chosen.
	name  string
	items int
	dir   sftpsvc.Direction
	// mixed is a comparison's batch, copying both ways.
	mixed  bool
	open   bool
	counts transferCounts
}

// label names b: its one file or folder, or the first of several.
func (b transferBatch) label(m locales.Messages) string {
	if b.items > 1 {
		return m.TransferItems(shownName(b.name), strconv.Itoa(b.items))
	}
	return shownName(b.name)
}

// transferRow is a row of the transfers sheet: the transfer id, or the
// head of its batch with 0. nested is one under such a head.
type transferRow struct {
	batch, id int
	nested    bool
}

// transferGroups is a queue as the transfers sheet shows it.
type transferGroups struct {
	list    []sftpsvc.Transfer
	at      map[int]int // of a transfer's ID in list
	batches map[int]*transferBatch
	counts  transferCounts
	rows    []transferRow
	// failed is how many of rows are failed transfers.
	failed int
}

// groupTransfers groups list, in the order it was queued, by batch, the
// newest first. A batch of several files has a head, and its files under
// it while it is open: the newest one, unless open says otherwise of it.
// The files done or canceled come after the others, each part as queued,
// so that a row moves only as its transfer ends.
func groupTransfers(list []sftpsvc.Transfer, open map[int]bool) transferGroups {
	g := transferGroups{list: list, at: make(map[int]int, len(list)), batches: map[int]*transferBatch{}}
	type files struct {
		b          *transferBatch
		names      map[string]bool
		last       string
		going, end []int
	}
	by := map[int]*files{}
	newest := 0
	for i := range list {
		t := &list[i]
		g.at[t.ID] = i
		g.counts.add(t)
		name, _, _ := strings.Cut(t.Name, "/")
		f := by[t.Batch]
		if f == nil {
			f = &files{b: &transferBatch{id: t.Batch, name: name, dir: t.Dir}, names: map[string]bool{}}
			by[t.Batch], g.batches[t.Batch] = f, f.b
			newest = max(newest, t.Batch)
		}
		f.b.counts.add(t)
		f.b.mixed = f.b.mixed || t.Dir != f.b.dir
		// A folder's files come one after the other.
		if name != f.last || len(f.names) == 0 {
			f.names[name], f.last = true, name
		}
		if t.State == sftpsvc.Done || t.State == sftpsvc.Canceled {
			f.end = append(f.end, i)
		} else {
			f.going = append(f.going, i)
		}
	}
	for _, id := range slices.Backward(slices.Sorted(maps.Keys(by))) {
		f := by[id]
		f.b.items = len(f.names)
		var chosen bool
		if f.b.open, chosen = open[id]; !chosen {
			f.b.open = id == newest
		}
		many := f.b.counts.all > 1
		if many {
			g.rows = append(g.rows, transferRow{batch: id})
			if !f.b.open {
				continue
			}
		}
		for _, i := range slices.Concat(f.going, f.end) {
			g.rows = append(g.rows, transferRow{batch: id, id: list[i].ID, nested: many})
			if list[i].State == sftpsvc.Failed {
				g.failed++
			}
		}
	}
	return g
}

// batchStatus is what the head of a batch says of it.
func batchStatus(m locales.Messages, n transferCounts) string {
	s := strconv.Itoa(n.done) + "/" + strconv.Itoa(n.all)
	percent := strconv.Itoa(n.percent())
	switch {
	case n.active > 0 && n.active == n.paused:
		s += " · " + m.TransferPaused(percent)
	case n.active > 0:
		s += " · " + percent + "%"
		if n.speed > 0 {
			s += " · " + humanSize(int64(n.speed)) + "/s"
		}
	case n.done == n.all:
		s += " · " + m.TransferDoneShort()
	case n.failed == n.canceled:
		s += " · " + m.TransferCanceled()
	}
	if broke := n.failed - n.canceled; broke > 0 {
		s += " · " + m.TransferFailedCount(strconv.Itoa(broke))
	}
	return s
}

// directionIcon is the icon of a transfer going d.
func directionIcon(d sftpsvc.Direction) *icons.Icon {
	switch d {
	case sftpsvc.Download:
		return icons.Download
	case sftpsvc.Relay:
		return icons.Relay
	}
	return icons.Upload
}

// batchHead is the row of a batch of several files: what was copied, how
// far it is, and buttons for all of it. pad is the room at its end.
func (fs *filesState) batchHead(id int, groups func() transferGroups, pad func() float32, tok theme.Tokens, m locales.Messages) {
	trs := fs.transfers
	var last transferBatch
	b := memo(func() transferBatch {
		if b := groups().batches[id]; b != nil {
			last = *b
		}
		return last
	})
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Width(style.Fill), style.Height(26), style.Dynamic(val(func() style.Attr { return style.Padding(0, pad(), 0, 2) }))).Children(func() {
		liveIconButton(func() IconButton {
			b := b()
			ic, label := icons.Collapse, m.TransferShowFiles(b.label(m))
			if b.open {
				ic, label = icons.Expand, m.TransferHideFiles(b.label(m))
			}
			return IconButton{Icon: ic, Label: label, Size: Tiny, Toggle: true, Active: b.open}
		}, func() {
			if fs.batchOpen == nil {
				fs.batchOpen = map[int]bool{}
			}
			fs.batchOpen[id] = !b().open
		})
		ui.Icon(val(func() *ui.SVG {
			if b().mixed {
				return icons.Transfers.SVG
			}
			return directionIcon(b().dir).SVG
		})).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.TextMuted))
		name := val(func() string { return b().label(m) })
		ui.Text(name).Tooltip(name).Style(style.FontSize(theme.Footnote), style.FontWeight(600), style.SingleLine(true), style.Width(200), style.NoShrink(true))
		ui.ProgressBar(val(func() float64 { return float64(b().counts.percent()) / 100 })).Style(style.Grow(1))
		ui.Text(val(func() string { return batchStatus(m, b().counts) })).Style(style.FontSize(theme.Caption), style.SingleLine(true), style.MinWidth(190), style.NoShrink(true), style.TextColor(val(func() style.Color {
			if n := b().counts; n.failed > n.canceled {
				return tok.Danger
			}
			return tok.TextMuted
		})))
		ui.Row().Style(style.Gap(2), style.MinWidth(52), style.NoShrink(true), style.Justify(style.End)).Children(func() {
			button := func(cond func(transferCounts) bool, ic *icons.Icon, label func(string) string, do func(int)) {
				show(func() bool { return cond(b().counts) }, func() {
					liveIconButton(func() IconButton { return IconButton{Icon: ic, Label: label(b().label(m)), Size: Small} }, func() { do(id) })
				})
			}
			button(func(n transferCounts) bool { return n.failed > 0 }, icons.Reconnect, m.RetryTransfer, trs.RetryBatch)
			button(func(n transferCounts) bool { return n.active > n.paused }, icons.Pause, m.PauseTransfer, trs.PauseBatch)
			button(func(n transferCounts) bool { return n.active > 0 && n.active == n.paused }, icons.Resume, m.ResumeTransfer, trs.ResumeBatch)
			button(func(n transferCounts) bool { return n.active > 0 }, icons.Close, m.CancelTransfer, trs.CancelBatch)
		})
	})
}
