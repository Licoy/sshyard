package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/sftpsvc"
)

func TestArchiveCancellationState(t *testing.T) {
	for _, tc := range []struct {
		name                                 string
		remote, docker, started, unconfirmed bool
	}{
		{"local", false, false, true, false},
		{"ssh", true, false, true, true},
		{"ssh before the command", true, false, false, false},
		{"docker", true, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := newFilesState(nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			run := &fileWork{remote: tc.remote, docker: tc.docker, started: time.Now(), cancel: cancel}
			fs.working = run
			run.requestCancel()
			if tc.started {
				// Reported just before the cancel, seen after it.
				fs.updateArchive(run, sftpsvc.ArchiveProgress{})
			}
			if !run.canceling || ctx.Err() != context.Canceled || fs.working != run || fs.archiveResult != nil {
				t.Fatal("cancellation must keep job active until worker returns")
			}
			fs.finishArchive(run, ctx.Err(), run.started.Add(3*time.Second))
			r := fs.archiveResult
			if fs.working != nil || r == nil || r.elapsed != 3*time.Second || r.unconfirmed != tc.unconfirmed {
				t.Fatalf("unexpected cancellation result: %+v", r)
			}
		})
	}
}

func TestArchiveIgnoresStaleJob(t *testing.T) {
	fs := newFilesState(nil)
	old, current := &fileWork{started: time.Now()}, &fileWork{started: time.Now()}
	fs.working = current
	fs.updateArchive(current, sftpsvc.ArchiveProgress{Name: "current", Bytes: 3})
	fs.updateArchive(old, sftpsvc.ArchiveProgress{Name: "old", Bytes: 7})
	fs.finishArchive(old, nil, time.Now())
	if fs.working != current || current.progress.Name != "current" || current.progress.Bytes != 3 || fs.archiveResult != nil {
		t.Fatal("stale job affected active work")
	}
	failure := errors.New("disk full")
	fs.finishArchive(current, failure, time.Now())
	if fs.working != nil || fs.archiveResult == nil || !errors.Is(fs.archiveResult.err, failure) {
		t.Fatal("archive failure was not retained")
	}
}

func TestArchiveWorkerLifecycle(t *testing.T) {
	a := &App{}
	fs := newFilesState(nil)
	cn := &conn{fs: fs}
	fs.archiveResult = &archiveResult{name: "old"}
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(3 * time.Second)
		for !done() {
			if time.Now().After(until) {
				t.Fatal("archive worker timed out")
			}
			time.Sleep(time.Millisecond)
			a.drain()
		}
	}
	release := make(chan struct{})
	defer close(release)
	a.startWork(cn, fileWork{name: "test.zip", remote: true}, "/elsewhere", "test.zip", func(ctx context.Context, report func(sftpsvc.ArchiveProgress)) error {
		report(sftpsvc.ArchiveProgress{})
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	run := fs.working
	if run == nil || run.processing || fs.archiveResult != nil {
		t.Fatal("expected preparation with previous result cleared")
	}
	wait(func() bool { return run.processing })
	run.requestCancel()
	wait(func() bool { return fs.working == nil })
	if fs.archiveResult == nil || !fs.archiveResult.unconfirmed {
		t.Fatal("lost remote cancellation result")
	}
	a.startWork(cn, fileWork{name: "next.zip", extract: true}, "/elsewhere", "next", func(context.Context, func(sftpsvc.ArchiveProgress)) error { return nil })
	if fs.archiveResult != nil {
		t.Fatal("previous result survived restart")
	}
	wait(func() bool { return fs.working == nil })
	if r := fs.archiveResult; r == nil || r.name != "next.zip" || !r.extract || r.err != nil {
		t.Fatalf("lost successful result: %+v", r)
	}
	fs.close()
	if fs.archiveResult != nil {
		t.Fatal("closed pane retained archive result")
	}
}
