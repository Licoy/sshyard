package app

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/locales"
	"golang.org/x/crypto/ssh"
)

func TestSSHNegotiationErrorText(t *testing.T) {
	h := assets.Host{Name: "router", User: "demo"}
	m := locales.In("en")
	for _, tc := range []struct {
		what string
		want func(string) string
	}{
		{"host key", m.ErrHandshakeHostKey},
		{"key exchange", m.ErrHandshakeKeyExchange},
		{"client to server cipher", m.ErrHandshakeCipher},
		{"server to client cipher", m.ErrHandshakeCipher},
		{"client to server MAC", m.ErrHandshakeMac},
		{"server to client MAC", m.ErrHandshakeMac},
		{"client to server compression", m.ErrHandshakeCompression},
		{"server to client compression", m.ErrHandshakeCompression},
		{"unknown\ncategory", m.ErrHandshakeAlgorithm},
	} {
		mismatch := &ssh.AlgorithmNegotiationError{
			What: tc.what, RequestedAlgorithms: []string{"unable to authenticate", "\x1b[2Jdevice-text"},
			SupportedAlgorithms: []string{"local-text"},
		}
		err := fmt.Errorf("ssh: handshake failed: %w", mismatch)
		if errText(m, h, err) != tc.want(h.Name) {
			t.Errorf("wrong category or raw negotiation details for %q", tc.what)
		}
	}
	auth := fmt.Errorf("ssh: handshake failed: %w", errors.New("ssh: unable to authenticate"))
	if errText(m, h, auth) != m.ErrAuth(h.User, h.Name) || session.Classify(auth) != session.KindAuth {
		t.Fatal("authentication failure presented as an algorithm mismatch")
	}
}
