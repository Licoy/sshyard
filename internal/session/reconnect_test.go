package session

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// A working SSH handshake alone must not restart the retry budget.
func TestReconnectShortSSHConnections(t *testing.T) {
	for _, tc := range []struct {
		name    string
		noShell bool
	}{{"shell", false}, {"files", true}} {
		t.Run(tc.name, func(t *testing.T) {
			srv := server(t)
			opts := Options{AutoReconnect: true, MaxAttempts: 2, Backoff: time.Millisecond, NoShell: tc.noShell}
			s := New(Config{Addr: srv.Addr, User: "demo", Credentials: password("secret"), HostKey: trusted(t, srv).Callback()}, opts, 80, 24)
			defer s.Close()
			s.Start()
			for i := 1; i <= 1+opts.MaxAttempts; i++ {
				waitFor(t, "SSH connection", func() bool {
					st := s.Status()
					return st.State == Connected && st.Connects == i
				})
				srv.Drop()
			}
			waitFor(t, "reconnect limit", func() bool {
				st := s.Status()
				return st.State == Disconnected || st.Connects > 1+opts.MaxAttempts
			})
			if st := s.Status(); st.State != Disconnected || st.Connects != 1+opts.MaxAttempts || st.Attempt != opts.MaxAttempts ||
				!errors.Is(st.Err, errConnectionLost) || !st.LostAfterReconnect() {
				t.Fatalf("after %d retries: %+v", opts.MaxAttempts, st)
			}
			<-s.Done()
			s.Reconnect()
			waitState(t, s, Connected)
			srv.Drop()
			waitFor(t, "new retry budget", func() bool {
				st := s.Status()
				return st.State == Connected && st.Connects == 3+opts.MaxAttempts
			})
		})
	}
}

func TestReconnectStableResetsBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var stream *fakeStream
		open := func(context.Context, int, int, string) (Stream, error) {
			stream = newFakeStream()
			return stream, nil
		}
		s := New(Config{}, Options{Open: open, AutoReconnect: true, MaxAttempts: 2}, 80, 24)
		defer s.Close()
		s.Start()
		for _, tc := range []struct {
			uptime  time.Duration
			attempt int
			delay   time.Duration
		}{{0, 1, time.Second}, {29 * time.Second, 2, 2 * time.Second}, {30 * time.Second, 1, time.Second}} {
			synctest.Wait()
			if st := s.Status(); st.State != Connected {
				t.Fatalf("before drop: %+v", st)
			}
			time.Sleep(tc.uptime)
			stream.w.CloseWithError(errors.New("stream lost"))
			synctest.Wait()
			st := s.Status()
			if st.State != Reconnecting || st.Attempt != tc.attempt || time.Until(st.Retry) != tc.delay {
				t.Fatalf("after %s: got %+v, want attempt %d after %s", tc.uptime, st, tc.attempt, tc.delay)
			}
			time.Sleep(tc.delay)
		}
	})
}

func TestReconnectFirstNetworkFailureStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		open := func(context.Context, int, int, string) (Stream, error) {
			calls++
			return nil, context.DeadlineExceeded
		}
		s := New(Config{}, Options{Open: open, AutoReconnect: true}, 80, 24)
		defer s.Close()
		s.Start()
		synctest.Wait()
		if st := s.Status(); st.State != Failed || !errors.Is(st.Err, context.DeadlineExceeded) || calls != 1 {
			t.Fatalf("first failure after %d opens: %+v", calls, st)
		}
	})
}

func TestReconnectBackoffCap(t *testing.T) {
	for _, tc := range []struct {
		attempt int
		want    time.Duration
	}{{1, time.Second}, {5, 16 * time.Second}, {6, 30 * time.Second}, {1 << 30, 30 * time.Second}} {
		opts := Options{Backoff: time.Second, MaxBackoff: 30 * time.Second}
		if got := opts.retryDelay(tc.attempt); got != tc.want {
			t.Errorf("attempt %d: got %v, want %v", tc.attempt, got, tc.want)
		}
	}
	// A left shift before the cap would wrap to a small positive duration.
	opts := Options{Backoff: 1<<30 + 1, MaxBackoff: 30 * time.Second}
	if got := opts.retryDelay(35); got != opts.MaxBackoff {
		t.Errorf("long-running forward: got %v, want %v", got, opts.MaxBackoff)
	}
}
