package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/uploadfilter"
	"github.com/Licoy/sshyard/locales"
)

func TestGroupTransfers(t *testing.T) {
	tr := func(id, batch int, name string, st sftpsvc.TransferState) sftpsvc.Transfer {
		return sftpsvc.Transfer{ID: id, Batch: batch, Name: name, State: st}
	}
	list := []sftpsvc.Transfer{
		tr(1, 1, "old/a", sftpsvc.Done),
		tr(2, 1, "old/b", sftpsvc.Failed),
		tr(3, 2, "one.txt", sftpsvc.Running),
		tr(4, 3, "x.txt", sftpsvc.Done),
		tr(5, 3, "dir/y", sftpsvc.Running),
		tr(6, 1, "old/c/d", sftpsvc.Queued), // queued as others were
		tr(7, 3, "dir/z", sftpsvc.Canceled),
		tr(8, 3, "w.txt", sftpsvc.Queued),
	}
	head := func(b int) transferRow { return transferRow{batch: b} }
	in := func(b, id int) transferRow { return transferRow{batch: b, id: id, nested: true} }
	alone := transferRow{batch: 2, id: 3}
	check := func(what string, open map[int]bool, failed int, want ...transferRow) transferGroups {
		t.Helper()
		g := groupTransfers(list, open)
		if !slices.Equal(g.rows, want) || g.failed != failed {
			t.Errorf("%s: %d failed in rows %v, want %d in %v", what, g.failed, g.rows, failed, want)
		}
		return g
	}
	// The newest first and open, what ended at its end; a lone file has
	// no head.
	g := check("as it opens", nil, 0, head(3), in(3, 5), in(3, 8), in(3, 4), in(3, 7), alone, head(1))
	check("toggled", map[int]bool{1: true, 3: false}, 1, head(3), alone, head(1), in(1, 2), in(1, 6), in(1, 1))

	if i := g.at[6]; list[i].ID != 6 {
		t.Errorf("transfer 6 found at %d", i)
	}
	if g.counts.all != 8 || g.counts.active != 4 || g.counts.failed != 2 || g.counts.canceled != 1 {
		t.Errorf("all together: %+v", g.counts)
	}
	m := locales.In("en")
	for id, want := range map[int]string{1: "old", 2: "one.txt", 3: "x.txt and others (3 items)"} {
		if got := g.batches[id].label(m); got != want {
			t.Errorf("batch %d is %q, want %q", id, got, want)
		}
	}

	// Progress alone moves no row; ending moves only the one that did.
	list[4].Bytes, list[4].Total = 5, 10
	check("progress", nil, 0, head(3), in(3, 5), in(3, 8), in(3, 4), in(3, 7), alone, head(1))
	list[4].State = sftpsvc.Done
	check("one done", nil, 0, head(3), in(3, 8), in(3, 4), in(3, 5), in(3, 7), alone, head(1))
}

func TestTransferCountsPercent(t *testing.T) {
	tr := func(st sftpsvc.TransferState, bytes, total int64) sftpsvc.Transfer {
		return sftpsvc.Transfer{State: st, Bytes: bytes, Total: total}
	}
	for _, tc := range []struct {
		what string
		ts   []sftpsvc.Transfer
		want int
	}{
		{"none", nil, 0},
		{"by size, not by number", []sftpsvc.Transfer{tr(sftpsvc.Done, 10, 10), tr(sftpsvc.Running, 20, 90)}, 30},
		{"empty files, by number", []sftpsvc.Transfer{tr(sftpsvc.Done, 0, 0), tr(sftpsvc.Running, 0, 0)}, 50},
		{"all empty and done", []sftpsvc.Transfer{tr(sftpsvc.Done, 0, 0)}, 100},
		{"copied but not over", []sftpsvc.Transfer{tr(sftpsvc.Done, 10, 10), tr(sftpsvc.Running, 5, 5)}, 99},
		{"a source that grew", []sftpsvc.Transfer{tr(sftpsvc.Running, 20, 10), tr(sftpsvc.Queued, 0, 20)}, 50},
		{"the canceled not waited for", []sftpsvc.Transfer{tr(sftpsvc.Canceled, 0, 1000), tr(sftpsvc.Running, 5, 10)}, 50},
		{"done but for the canceled", []sftpsvc.Transfer{tr(sftpsvc.Canceled, 0, 30), tr(sftpsvc.Done, 10, 10)}, 25},
		{"all canceled", []sftpsvc.Transfer{tr(sftpsvc.Canceled, 0, 30)}, 0},
	} {
		if got := countTransfers(tc.ts).percent(); got != tc.want {
			t.Errorf("%s: %d%%, want %d%%", tc.what, got, tc.want)
		}
	}
}

// What one upload, download, copy or comparison queues is one batch,
// after its questions are answered too.
func TestActionsQueueBatches(t *testing.T) {
	skipWindowsSFTP(t)
	a, tt, fc, root := filesPane(t)
	local := fc.fs.local.dir
	write(t, filepath.Join(local, "proj", "a.txt"), "a")
	write(t, filepath.Join(local, "proj", "sub", "b.txt"), "bb")
	write(t, filepath.Join(local, "c.txt"), "ccc")
	open := filepath.Join(root, "open")
	if err := os.Mkdir(open, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o777); err != nil {
		t.Fatal(err)
	}
	n := 0
	queued := func(what string, files int) {
		t.Helper()
		n++
		waitFor(t, tt, what, func() bool {
			fc.fs.transfers.Wait()
			b := groupTransfers(fc.fs.transfers.List(), nil).batches[n]
			return b != nil && b.counts.done == files && b.counts.all == files
		})
		if got := len(groupTransfers(fc.fs.transfers.List(), nil).batches); got != n {
			t.Fatalf("%s: %d batches, want %d", what, got, n)
		}
	}

	a.Upload(fc, []string{filepath.Join(local, "proj"), filepath.Join(local, "c.txt")}, open)
	waitFor(t, tt, "unsafe prompt", func() bool { return fc.fs.unsafeDst != nil && fc.fs.unsafeDstOpen })
	a.approveUnsafeDst(fc, fc.fs.unsafeDst)
	queued("upload", 3)
	if got := countTransfers(fc.fs.transfers.List()).size; got != 6 {
		t.Errorf("batch size %d, want 6", got)
	}
	a.Download(fc, []string{open + "/proj"}, t.TempDir())
	queued("download", 2)
	a.Relay(fc, fc, []string{open + "/proj"}, root)
	queued("copy", 2)

	c := fc.fs.remote.client
	from, to := filepath.Join(local, "proj"), filepath.Join(root, "proj")
	write(t, filepath.Join(from, "new.txt"), "new")
	write(t, filepath.Join(to, "sub", "back.txt"), "back")
	diffs, err := c.CompareDirs(t.Context(), from, to, uploadfilter.Options{})
	if err != nil {
		t.Fatal(err)
	}
	k := &compareAsk{}
	for _, d := range diffs {
		r := compareRow{Difference: d, selected: true}
		switch d.Rel {
		case "sub/back.txt":
			r.dir = sftpsvc.Download
		case "new.txt":
			r.dir = sftpsvc.Upload
		default:
			continue
		}
		k.rows = append(k.rows, r)
	}
	a.enqueueCompared(fc, &conflictAsk{dir: sftpsvc.Upload, compared: k})
	queued("comparison", 2)
	if b := groupTransfers(fc.fs.transfers.List(), nil).batches[n]; !b.mixed {
		t.Error("a comparison both ways is not mixed")
	}
}
