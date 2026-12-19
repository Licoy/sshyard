//go:build darwin || linux

package session

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh/agent"
)

func testAgentSocket(t *testing.T, withKey bool) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "sy")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "agent socket")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	keys := agent.NewKeyring()
	if withKey {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		if err := keys.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
			t.Fatal(err)
		}
	}
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				agent.ServeAgent(keys, c)
			}()
		}
	}()
	return path
}

func TestAgentSocketChoice(t *testing.T) {
	desktop := testAgentSocket(t, false)
	shell := testAgentSocket(t, true)
	t.Setenv("SSH_AUTH_SOCK", shell)
	signers, closer, err := agentSigners(t.Context(), "")
	if err != nil || len(signers) != 1 {
		t.Fatalf("shell: %d keys, %v", len(signers), err)
	}
	closer.Close()
	t.Setenv("SSH_AUTH_SOCK", desktop)
	if _, _, err := agentSigners(t.Context(), ""); !errors.Is(err, ErrAgentEmpty) {
		t.Fatalf("desktop default: %v", err)
	}
	signers, closer, err = agentSigners(t.Context(), shell)
	if err != nil || len(signers) != 1 {
		t.Fatalf("desktop with explicit socket: %d keys, %v", len(signers), err)
	}
	closer.Close()
	if os.Getenv("SSH_AUTH_SOCK") != desktop {
		t.Fatal("the socket override changed the environment")
	}
	if _, _, err := agentSigners(t.Context(), ""); !errors.Is(err, ErrAgentEmpty) {
		t.Fatalf("clearing the override: %v", err)
	}
}

func TestAgentSocketNoFallback(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", testAgentSocket(t, true))
	empty := testAgentSocket(t, false)
	for _, tc := range []struct {
		path string
		want error
	}{
		{"relative-path", ErrAgentSocketInvalid},
		{"/path\x00suffix", ErrAgentSocketInvalid},
		{empty + "-missing", ErrAgentSocketUnavailable},
		{empty, ErrAgentSocketEmpty},
	} {
		cfg := Config{AgentSocket: tc.path}
		for _, auto := range []bool{false, true} {
			cr := Credentials{Agent: !auto, TryAgent: auto, Password: "test"}
			_, conn, _, err := cfg.authMethods(t.Context(), cr, nil, nil)
			closeAgent(conn)
			if auto && tc.want == ErrAgentSocketEmpty {
				if err != nil {
					t.Errorf("empty keyring in auto mode: %v", err)
				}
				continue
			}
			if !errors.Is(err, tc.want) || Classify(err) != KindAgent {
				t.Fatalf("auto=%t: got %v, want %v", auto, err, tc.want)
			}
			if strings.Contains(err.Error(), tc.path) {
				t.Fatal("socket path leaked in an agent error")
			}
		}
	}
}

func TestAgentSocketAutoWithLocalKey(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", testAgentSocket(t, true))
	srv := server(t)
	file := localKey(t, "", false)
	srv.AuthorizedKey = file.Public
	cfg := Config{
		Addr: srv.Addr, User: "demo", HostKey: trusted(t, srv).Callback(),
		AgentSocket: filepath.Join(t.TempDir(), "missing socket"),
		Credentials: func(context.Context) (Credentials, error) {
			return Credentials{TryAgent: true, LocalKeys: []LocalKey{file}}, nil
		},
	}
	c, err := Dial(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	refusedKey := localKey(t, "", false)
	cfg.Credentials = func(context.Context) (Credentials, error) {
		return Credentials{TryAgent: true, LocalKeys: []LocalKey{refusedKey}}, nil
	}
	_, err = Dial(t.Context(), cfg)
	trace := AuthTrace(err)
	if err == nil || !strings.Contains(trace, "configured SSH agent unavailable") || strings.Contains(trace, cfg.AgentSocket) {
		t.Fatalf("missing or unsafe authentication diagnostic: %v", err)
	}
	var refused *KeysRefusedError
	if !errors.As(err, &refused) || refused.Offered != 1 {
		t.Fatalf("only the key file should be offered: %v", err)
	}
}
