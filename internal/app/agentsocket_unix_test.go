//go:build darwin || linux

package app

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/settings"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// The Unix socket name must fit even on macOS, where t.TempDir may
// already exceed the socket path limit.
func serveLocalAgent(t *testing.T, a *App) ssh.PublicKey {
	t.Helper()
	home, err := os.MkdirTemp("", "sy")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	a.p.HomeDir, a.p.LocalUser = home, "demo"
	priv, pub := newKey(t)
	keys := agent.NewKeyring()
	if err := keys.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", filepath.Join(home, "my agent"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			agent.ServeAgent(keys, c)
			c.Close()
		}
	}()
	return pub
}

func setAgentSocket(t *testing.T, a *App, path string) {
	t.Helper()
	s := a.Settings()
	s.AgentSocket = path
	if err := a.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
}

func TestAgentSocketPoolAndReconnect(t *testing.T) {
	srv := startServer(t)
	a, tt := newTestApp(t)
	srv.AuthorizedKey = serveLocalAgent(t, a)
	h := addSrvHost(t, a, srv, "agent", assets.AuthAgent, "")
	setAgentSocket(t, a, "~/my agent")
	a.Connect(h.ID, openAt{})
	first := a.focused()
	waitConnected(t, a, tt, first.id)
	initial := first.s.Config()
	if initial.AgentSocket != filepath.Join(a.homeDir(), "my agent") || strings.Contains(initial.Key, "my agent") {
		t.Fatal("socket was not resolved privately")
	}

	setAgentSocket(t, a, "~/missing")
	a.Connect(h.ID, openAt{})
	next := a.focused()
	waitFor(t, tt, "bad socket", func() bool { return next.s.Status().State == session.Failed })
	if err := next.s.Status().Err; !errors.Is(err, session.ErrAgentSocketUnavailable) || strings.Contains(err.Error(), "missing") {
		t.Fatalf("bad socket: %v", err)
	}
	if first.s.Status().State != session.Connected || srv.Logins() != 1 {
		t.Fatal("changing the socket disrupted a live connection")
	}

	setAgentSocket(t, a, "~/my agent")
	next.s.Reconnect()
	waitFor(t, tt, "reconnected using new socket", func() bool {
		select {
		case <-next.s.Done():
			t.Fatalf("reconnect failed: %v", next.s.Status().Err)
		default:
		}
		return next.s.Status().State == session.Connected
	})
	if next.s.Config().Key != a.poolKey(h) || next.s.Config().Key == initial.Key || first.s.Client() == next.s.Client() {
		t.Fatal("reconnect reused stale socket settings or a stale pool entry")
	}
	if srv.Logins() != 2 {
		t.Fatalf("got %d logins, want two", srv.Logins())
	}
	setAgentSocket(t, a, "")
	cfg := a.hostConfig(h, nil, nil)
	if cfg.AgentSocket != "" || cfg.Key == next.s.Config().Key {
		t.Fatal("clearing the path did not restore the default")
	}
}

func TestAgentSocketMCPAndJumps(t *testing.T) {
	jump, target := startServer(t), startServer(t)
	jump.DirectTCPIP = true
	a, _ := newTestApp(t)
	jump.AuthorizedKey = serveLocalAgent(t, a)
	j := addSrvHost(t, a, jump, "jump", assets.AuthAsk, "")
	h := addSrvHost(t, a, target, "target", assets.AuthCredential, addCred(t, a, "password", "secret").ID)
	h.JumpChain = []string{j.ID}
	h, err := a.store.Update(h)
	if err != nil {
		t.Fatal(err)
	}
	before := a.poolKey(h)
	setAgentSocket(t, a, filepath.Join(a.homeDir(), "my agent"))
	if before == a.poolKey(h) {
		t.Fatal("a jump host using Auto did not change pool key")
	}
	raw := []byte(`{"host_id":"` + h.ID + `"}`)
	if _, err := a.mcpConnect(t.Context(), raw); !errors.Is(err, errMCPNeedsInput) {
		t.Fatalf("MCP used an Auto jump without permission: %v", err)
	}
	s := a.Settings()
	s.LocalKeysMCP = true
	if err := a.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	if _, err := a.mcpConnect(t.Context(), raw); err != nil {
		t.Fatal(err)
	}
	s.LocalKeys = false
	if err := a.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	if _, err := a.mcpConnect(t.Context(), raw); !errors.Is(err, errMCPNeedsInput) {
		t.Fatalf("MCP bypassed the local key switch: %v", err)
	}
	j.Auth = assets.AuthAgent
	if _, err := a.store.Update(j); err != nil {
		t.Fatal(err)
	}
	if _, err := a.mcpConnect(t.Context(), raw); err != nil {
		t.Fatalf("explicit agent jump: %v", err)
	}
}

func TestAgentSocketDeviceOnly(t *testing.T) {
	a, _ := newTestApp(t)
	const local = "~/local agent"
	setAgentSocket(t, a, local)
	p, err := a.collectBackup(false)
	if err != nil || p.Settings.AgentSocket != "" {
		t.Fatalf("socket included in backup data: %v", err)
	}
	p.Settings.AgentSocket = local
	raw, err := a.packBackup(p)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := unpackBackup(raw)
	if err != nil || restored.Settings.AgentSocket != "" {
		t.Fatalf("socket included in archive: %v", err)
	}
	restored.Settings.AgentSocket = "~/foreign"
	if err := a.restoreBackup(en, restored); err != nil {
		t.Fatal(err)
	}
	saved, err := settings.Load(filepath.Join(a.p.DataDir, "settings.json"))
	if err != nil || saved.AgentSocket != local || a.Settings().AgentSocket != local {
		t.Fatalf("restore changed the local socket: %v", err)
	}
}

func TestAgentSocketDraft(t *testing.T) {
	a, _ := newTestApp(t)
	setAgentSocket(t, a, "~/original")
	a.socketEditor = agentSocketEditor{input: "relative", dirty: true, focused: true}
	a.commitAgentSocket()
	a.syncChoices()
	if a.socketEditor.input != "relative" || !a.socketEditor.dirty || a.Settings().AgentSocket != "~/original" {
		t.Fatal("invalid draft was lost or became the active socket")
	}
	a.socketEditor.input = "~/new socket"
	a.socketEditor.focused = true
	a.syncChoices()
	if a.Settings().AgentSocket != "~/original" {
		t.Fatal("a partial edit changed the active socket")
	}
	a.commitAgentSocket()
	if a.Settings().AgentSocket != "~/new socket" || a.socketEditor.dirty {
		t.Fatal("valid draft was not committed on leaving the page")
	}
	a.socketEditor = agentSocketEditor{dirty: true, focused: true}
	a.commitAgentSocket()
	if a.Settings().AgentSocket != "" {
		t.Fatal("clearing the draft failed to restore the default")
	}
}

func TestAgentSocketConcurrentSnapshots(t *testing.T) {
	a := &App{}
	initial, path := a.agentConnection("host")
	if path != "" {
		t.Fatal("zero value changed the default socket")
	}
	start := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-start
		for range 500 {
			a.settings.AgentSocket = "/private/a"
			a.syncAgentSocket()
			a.settings.AgentSocket = "/private/b"
			a.syncAgentSocket()
		}
	}()
	close(start)
	seen := map[string]string{initial: ""}
	for {
		key, path := a.agentConnection("host")
		if prev, found := seen[key]; found && path != prev {
			t.Fatal("the same connection key was paired with different sockets")
		}
		seen[key] = path
		select {
		case <-done:
			return
		default:
		}
	}
}
