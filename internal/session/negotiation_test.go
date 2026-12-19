package session

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// Inject the typed error through NewClientConn without changing SSH algorithms.
type negotiationFailureConn struct {
	net.Conn
	err error
}

func (c negotiationFailureConn) Write([]byte) (int, error) { return 0, c.err }

func TestNegotiationFailureStopsReconnect(t *testing.T) {
	srv := server(t)
	mismatch := &ssh.AlgorithmNegotiationError{What: "host key", RequestedAlgorithms: []string{"device-text-EOF"}}
	dials := 0
	cfg := Config{Addr: srv.Addr, User: "demo", Credentials: password("secret"), HostKey: trusted(t, srv).Callback()}
	cfg.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials++
		if dials == 1 {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}
		client, peer := net.Pipe()
		peer.Close()
		return negotiationFailureConn{client, mismatch}, nil
	}
	s := New(cfg, Options{AutoReconnect: true, MaxAttempts: 3, Backoff: time.Millisecond}, 80, 24)
	defer s.Close()
	s.Start()
	waitState(t, s, Connected)
	srv.Drop()
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("negotiation failure did not stop retries")
	}
	st := s.Status()
	if st.State != Failed || dials != 2 || !errors.Is(st.Err, mismatch) {
		t.Fatalf("state %v after %d dials, cause preserved: %v", st.State, dials, errors.Is(st.Err, mismatch))
	}
	if strings.Contains(st.Err.Error(), "device-text") || AuthTrace(st.Err) != "" {
		t.Fatal("algorithm list exposed or login trace started before authentication")
	}
}

func TestNegotiationClassification(t *testing.T) {
	mismatch := &ssh.AlgorithmNegotiationError{
		What: "key exchange", RequestedAlgorithms: []string{"unable to authenticate", "connection reset"},
	}
	err := &HopError{Jump: true, Err: fmt.Errorf("ssh: handshake failed: %w", mismatch)}
	if kind := Classify(err); kind != KindNegotiation || kind.Retryable() {
		t.Fatalf("algorithm mismatch classified as %v", kind)
	}
	auth := fmt.Errorf("ssh: handshake failed: %w", errors.New("ssh: unable to authenticate"))
	if Classify(auth) != KindAuth || Classify(auth).Retryable() {
		t.Fatal("authentication refusal misclassified")
	}
}
