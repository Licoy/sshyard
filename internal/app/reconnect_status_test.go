package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/locales"
)

func TestSSHReconnectLossStatus(t *testing.T) {
	a := &App{}
	host := assets.Host{Name: "router"}
	m := locales.In("en")
	open := func(context.Context, int, int, string) (session.Stream, error) {
		stream := newMemStream()
		stream.drop(errors.New("untrusted device text"))
		return stream, nil
	}
	s := session.New(session.Config{}, session.Options{
		AutoReconnect: true, MaxAttempts: 1, Backoff: time.Millisecond, Open: open,
	}, 80, 24)
	defer s.Close()
	s.Start()
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("retry loop did not stop")
	}
	st := s.Status()
	if got := a.statusText(m, host, st, time.Now()); got != m.ErrReconnectLost("router") {
		t.Errorf("lost after SSH reconnect: %q", got)
	}
	telnet := assets.Host{Name: "router", Protocol: assets.ProtoTelnet}
	if got := a.statusText(m, telnet, st, time.Now()); got != a.errText(m, telnet, st.Err) {
		t.Errorf("non-SSH: %q", got)
	}
	st.Err = session.ErrKeepAliveTimeout
	if got := a.statusText(m, host, st, time.Now()); got != m.ErrReconnectTimeout("router") {
		t.Errorf("lost after keepalive timeout: %q", got)
	}
	st.Err = context.DeadlineExceeded
	if got := a.statusText(m, host, st, time.Now()); got != m.ErrTimeout("router") {
		t.Errorf("redial failed: %q", got)
	}
	st.Err, st.Attempt = session.ErrKeepAliveTimeout, 0
	if got := a.statusText(m, host, st, time.Now()); got != a.errText(m, host, st.Err) {
		t.Errorf("automatic reconnect off: %q", got)
	}
}

func TestReconnectStatusSummary(t *testing.T) {
	a := &App{}
	m := locales.In("en")
	now := time.Now()
	for _, tc := range []struct {
		name   string
		status session.Status
		want   string
	}{
		{"host summary", session.Status{State: session.Reconnecting}, m.FwdStateReconnecting()},
		{"scheduled", session.Status{State: session.Reconnecting, Attempt: 4, Retry: now.Add(8 * time.Second)}, m.StateReconnecting("8", "4")},
		{"dialing", session.Status{State: session.Reconnecting, Attempt: 4, Retry: now.Add(-time.Second)}, m.StateReconnecting("0", "4")},
		{"pre-connect", session.Status{State: session.Reconnecting, PreConnect: true}, m.StatePreConnect()},
	} {
		if got := a.statusText(m, assets.Host{}, tc.status, now); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
