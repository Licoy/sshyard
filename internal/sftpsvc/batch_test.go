package sftpsvc

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// batches are the batch and the state of each transfer, in order.
func batches(ts *Transfers) (out [][2]int) {
	for _, t := range ts.List() {
		out = append(out, [2]int{t.Batch, int(t.State)})
	}
	return out
}

func wantBatches(t *testing.T, ts *Transfers, what string, want ...[2]int) {
	t.Helper()
	if got := batches(ts); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%s: {batch state} %v, want %v", what, got, want)
	}
}

// The files of one batch, however they are queued, stay in it as they
// are paused, resumed, failed, canceled and retried, and what is done to
// a batch leaves the others alone.
func TestBatchControls(t *testing.T) {
	var fail atomic.Bool
	ts := &Transfers{Logf: func(string, ...any) {}}
	ts.Client = func(ctx context.Context) (*Client, error) {
		if fail.Load() {
			return nil, fs.ErrPermission // not tried again by itself
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	// Failing, so that removing the relay's part does not wait.
	cancel := func() { fail.Store(true); ts.CancelAll(); ts.Wait(); fail.Store(false) }
	defer cancel()
	ts.SetConcurrency(1)
	dir := t.TempDir()
	item := func(name string) Item {
		return Item{Src: "/srv/" + name, Dst: filepath.Join(dir, name), Rel: name, Size: 7}
	}
	one := ts.NewBatch()
	one.Add(Download, item("a"), false)
	two := ts.NewBatch()
	two.Add(Download, item("b"), false)
	one.AddChecked(Download, item("c"), false)
	two.AddRelay(ts.Client, "box", item("d"), true)
	ts.Add(Download, "/srv/e", filepath.Join(dir, "e"), "e")
	ts.AddCheckedBatch([]CheckedItem{{Dir: Download, Item: item("f")}, {Dir: Download, Item: item("g")}})
	q, run, p, x, bad := int(Queued), int(Running), int(Paused), int(Canceled), int(Failed)
	wantBatches(t, ts, "queued", [2]int{1, run}, [2]int{2, q}, [2]int{1, q}, [2]int{2, q}, [2]int{3, q}, [2]int{4, q}, [2]int{4, q})
	for i, tr := range ts.List() {
		if want := int64(7); i != 4 && tr.Total != want {
			t.Errorf("%s: planned size %d, want %d", tr.Name, tr.Total, want)
		}
	}
	if d := ts.List()[3]; d.Dir != Relay || d.From != "box" || !d.allowUnsafeDst {
		t.Errorf("relay queued as %+v", d)
	}

	ts.PauseBatch(2)
	wantBatches(t, ts, "one batch paused", [2]int{1, run}, [2]int{2, p}, [2]int{1, q}, [2]int{2, p}, [2]int{3, q}, [2]int{4, q}, [2]int{4, q})
	ts.ResumeBatch(2)
	ts.CancelBatch(4)
	wantBatches(t, ts, "one resumed, one canceled", [2]int{1, run}, [2]int{2, q}, [2]int{1, q}, [2]int{2, q}, [2]int{3, q}, [2]int{4, x}, [2]int{4, x})
	ts.PauseAll()
	ts.Wait()
	ts.CancelBatch(3)
	ts.Wait()
	wantBatches(t, ts, "all paused", [2]int{1, p}, [2]int{2, p}, [2]int{1, p}, [2]int{2, p}, [2]int{3, x}, [2]int{4, x}, [2]int{4, x})

	fail.Store(true)
	ts.ResumeBatch(1)
	ts.ResumeBatch(2)
	ts.Wait()
	wantBatches(t, ts, "failed", [2]int{1, bad}, [2]int{2, bad}, [2]int{1, bad}, [2]int{2, bad}, [2]int{3, x}, [2]int{4, x}, [2]int{4, x})
	fail.Store(false)
	ts.RetryBatch(1)
	ts.RetryBatch(4)
	wantBatches(t, ts, "two retried", [2]int{1, run}, [2]int{2, bad}, [2]int{1, q}, [2]int{2, bad}, [2]int{3, x}, [2]int{4, q}, [2]int{4, q})
	ts.RetryAll()
	wantBatches(t, ts, "all retried", [2]int{1, run}, [2]int{2, q}, [2]int{1, q}, [2]int{2, q}, [2]int{3, q}, [2]int{4, q}, [2]int{4, q})

	// A later batch is newer, whatever became of those before it.
	cancel()
	ts.ClearFinished()
	ts.Add(Download, "/srv/h", filepath.Join(dir, "h"), "h")
	wantBatches(t, ts, "cleared", [2]int{5, run})
}
