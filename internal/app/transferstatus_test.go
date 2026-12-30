package app

import (
	"context"
	"io/fs"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/sftpsvc"
)

func TestTransferStatusOf(t *testing.T) {
	list := []*sftpsvc.Transfer{
		// Over: only its failure counts, and only while nothing goes on.
		{ID: 1, Batch: 1, State: sftpsvc.Done, Bytes: 900, Total: 900},
		{ID: 2, Batch: 1, State: sftpsvc.Failed, Total: 100},
		{ID: 3, Batch: 1, State: sftpsvc.Canceled, Total: 100},
		// Going on, its file done too.
		{ID: 4, Batch: 2, State: sftpsvc.Done, Bytes: 50, Total: 50},
		{ID: 5, Batch: 2, State: sftpsvc.Running, Bytes: 10, Total: 100, Speed: 3},
		{ID: 6, Batch: 3, State: sftpsvc.Queued, Total: 50},
		{ID: 7, Batch: 3, State: sftpsvc.Canceled, Total: 1000},
	}
	each := func(fn func(*sftpsvc.Transfer)) {
		for t := range slices.Values(list) {
			fn(t)
		}
	}
	st := transferStatusOf(each)
	if n := st.going; n.all != 4 || n.active != 2 || n.running != 1 || n.done != 1 || n.speed != 3 || n.percent() != 30 {
		t.Errorf("going %+v, %d%%", n, n.percent())
	}
	if st.failed != 1 {
		t.Errorf("%d failed, want 1", st.failed)
	}
	list = list[:1]
	if st := transferStatusOf(each); st != (transferStatus{}) {
		t.Errorf("all done: %+v", st)
	}
}

// The status bar adds up the files panes of all windows, and opens the
// transfers of one with something going on, wherever it is.
func TestTransferStatusPane(t *testing.T) {
	a, _ := newTestApp(t)
	pane := func(w *winState, id int) *conn {
		cn := &conn{id: id, kind: layout.Files, fs: a.newFiles()}
		cn.fs.transfers.Client = func(ctx context.Context) (*sftpsvc.Client, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		t.Cleanup(func() { cn.fs.transfers.CancelAll(); cn.fs.transfers.Wait() })
		a.conns[id] = cn
		w.ws.Open(cn.item())
		return cn
	}
	w := newWinState(2, a.main.ws.Sibling())
	a.wins = append(a.wins, w)
	one, two, other := pane(a.main, 101), pane(a.main, 102), pane(w, 103)
	dir := t.TempDir()
	add := func(cn *conn) {
		cn.fs.transfers.Add(sftpsvc.Download, "/srv/f", filepath.Join(dir, "f"), "f")
	}
	check := func(what string, pane, active, failed int) {
		t.Helper()
		if st := a.transferStatus(); st.pane != pane || st.going.active != active || st.failed != failed {
			t.Fatalf("%s: pane %d, %d active, %d failed, want %d, %d, %d", what, st.pane, st.going.active, st.failed, pane, active, failed)
		}
	}
	check("idle", 0, 0, 0)

	// A failure shows until something else goes on.
	get := two.fs.transfers.Client
	two.fs.transfers.Client = func(context.Context) (*sftpsvc.Client, error) { return nil, fs.ErrPermission }
	add(two)
	two.fs.transfers.Wait()
	two.fs.transfers.Client = get
	check("failed", two.id, 0, 1)
	add(other)
	check("going in another window", other.id, 1, 1)
	add(one)
	check("and in another tab", one.id, 2, 1)
	a.ws.Activate(two.id)
	add(two)
	check("and in the tab shown", two.id, 3, 1)
	two.fs.transfers.PauseAll()
	check("paused, yet to end", two.id, 3, 1)
	two.fs.transfers.CancelAll()
	check("canceled is no failure", one.id, 2, 1)

	a.openTransfers(one.id)
	if a.focused() != one || !one.fs.queueOpen || two.fs.queueOpen || a.focusWin == w {
		t.Fatal("did not show the pane in the hidden tab with its transfers")
	}
	a.page = pageSettings
	a.openTransfers(other.id)
	if !other.fs.queueOpen || a.focusWin != w || w.page != pageWorkspace {
		t.Fatal("did not go to the other window")
	}
	if a.winState != a.main || a.focused() != one {
		t.Fatal("the main window changed")
	}
	a.openTransfers(999) // closed meanwhile
}
