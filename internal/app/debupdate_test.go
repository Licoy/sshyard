package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/updater"
)

func TestDebUpdateManualOnly(t *testing.T) {
	// A writable package directory (e.g. run as root) must not let the
	// ordinary updater install an archive over the package.
	plugin := &fakeUpdates{enabled: true}
	pump := newDispatchPump()
	p := Platform{
		Post: pump.post, DataDir: t.TempDir(), Secrets: keychain.NewMemory(),
		Updates: plugin, DebUpdates: func(context.Context) (updater.DebRelease, error) {
			return updater.DebRelease{}, updater.ErrDebManifest
		},
	}
	a, err := New(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	a.upd.SetAutomatic(true)
	if a.upd.Enabled() || a.debUpdate != nil || len(plugin.automatic) != 0 {
		t.Fatal("automatic update enabled for a Debian package")
	}
	a.upd.Check()
	pump.next(t)
	if plugin.checks != 0 || a.debUpdate == nil || !errors.Is(a.debUpdate.err, updater.ErrDebManifest) || a.debUpdate.cancel != nil {
		t.Fatalf("plugin checks %d, manual result %+v", plugin.checks, a.debUpdate)
	}
}

func TestDebUpdateCancelAndRecheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &App{cloudCtx: t.Context()}
		a.upd = debUpdates{app: a}
		old := make(chan struct{})
		var first context.Context
		calls := 0
		a.p.DebUpdates = func(ctx context.Context) (updater.DebRelease, error) {
			calls++
			if calls == 1 {
				first = ctx
				<-old
				return updater.DebRelease{Version: "1.0.1"}, nil
			}
			return updater.DebRelease{Version: "1.1.0"}, nil
		}
		a.upd.Check()
		synctest.Wait()
		a.upd.Check()
		synctest.Wait()
		if calls != 1 {
			t.Fatalf("%d checks in flight", calls)
		}
		a.dismissDebUpdate(a.debUpdate)
		if first.Err() != context.Canceled || a.debUpdate != nil {
			t.Fatal("closing did not cancel the check")
		}
		a.upd.Check()
		synctest.Wait()
		a.drain()
		close(old)
		synctest.Wait()
		a.drain()
		if calls != 2 || a.debUpdate == nil || a.debUpdate.release.Version != "1.1.0" || a.debUpdate.cancel != nil {
			t.Fatalf("late reply after %d checks: %+v", calls, a.debUpdate)
		}
	})
}

func TestReleaseLinkPolicy(t *testing.T) {
	id := strings.Repeat("ac", 20)
	if blockReleaseLink(repoURL + "/commit/" + id) {
		t.Fatal("official commit blocked")
	}
	for _, raw := range []string{
		"https://example.org/commit/" + id, "http://github.com/Licoy/sshyard/commit/" + id,
		repoURL + "/commit/" + id + "?redirect=elsewhere", repoURL + "/commit/" + strings.Repeat("/", 40),
		repoURL + "/releases/latest", "file:///tmp/file", "mailto:other@example.org",
	} {
		if !blockReleaseLink(raw) {
			t.Errorf("allowed %s", raw)
		}
	}
}
