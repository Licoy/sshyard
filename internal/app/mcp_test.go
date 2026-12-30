package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/egoist/mygo/ui"
)

// clickRowControl clicks over the settings row labeled label, right of
// the label and down past its note, until done holds: the row's control
// carries the same accessible label, which Find gives to the row's text
// first.
func clickRowControl(t *testing.T, tt *ui.Tester, label string, done func() bool) {
	t.Helper()
	r := mustFind(t, tt, label)
	for y := r.Y + r.H/2; y < r.Y+48; y += 8 {
		for x := float32(1090); x > r.X+r.W; x -= 6 {
			tt.ClickAt(ui.Point{X: x, Y: y})
			frame(tt)
			if done() {
				return
			}
		}
	}
	t.Fatalf("no control on the row %q", label)
}

// freePort is a port nothing listened on a moment ago.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestMCPAsksBeforeTurningOn(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1100, 2600)
	s := a.Settings()
	if s.MCPEnabled || s.MCPPort != settings.MCPPortDefault {
		t.Fatalf("defaults %v %d", s.MCPEnabled, s.MCPPort)
	}
	s.MCPPort = freePort(t)
	if err := a.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	a.openSettings(prefAgents)
	frame(tt)
	if a.mcp.srv != nil {
		t.Fatalf("off: srv %v", a.mcp.srv)
	}

	// Cancel turns nothing on.
	a.mcpAsk = &mcpAsk{open: true}
	frame(tt)
	mustClick(t, tt, "Cancel")
	frame(tt)
	if a.mcpAsk != nil || a.Settings().MCPEnabled {
		t.Fatal("cancel turned it on")
	}

	clickRowControl(t, tt, "Allow AI agents to connect", func() bool { return a.mcpAsk != nil || a.Settings().MCPEnabled })
	if a.mcpAsk == nil || a.Settings().MCPEnabled {
		t.Fatal("the switch did not ask first")
	}
	mustClick(t, tt, "Turn On (3)")
	frame(tt)
	if a.Settings().MCPEnabled || a.mcpAsk == nil {
		t.Fatal("confirmed before the wait")
	}
	tt.Advance(time.Second)
	frame(tt)
	tt.Advance(2 * time.Second)
	frame(tt)
	mustClick(t, tt, "I Understand, Turn On")
	frame(tt)
	if !a.Settings().MCPEnabled || a.mcp.srv == nil || a.mcp.err != nil {
		t.Fatalf("not on: %v %v", a.mcp.srv, a.mcp.err)
	}
	tok, err := a.kc.Get(keychain.MCPToken)
	if err != nil || string(tok) != a.mcp.token || len(tok) < 40 {
		t.Fatalf("token %q %v", tok, err)
	}

	clickRowControl(t, tt, "Allow AI agents to connect", func() bool { return !a.Settings().MCPEnabled })
	if a.Settings().MCPEnabled || a.mcp.srv != nil || a.mcpAsk != nil {
		t.Fatal("turning off did not stop it")
	}
}

func TestMCPBackupKeepsDeviceSwitch(t *testing.T) {
	cur, in := settings.Default(), settings.Default()
	in.MCPEnabled, in.MCPPort = true, 50000
	in.MCPAllowlist, in.MCPAllowedHosts = true, []string{"foreign-1"}
	in.MCPFileTransfer = true
	out := mergeSettings(cur, in)
	if out.MCPFileTransfer {
		t.Fatal("a backup let agents at this computer's files")
	}
	if out.MCPEnabled || out.MCPPort != cur.MCPPort || out.MCPAllowlist || len(out.MCPAllowedHosts) != 0 {
		t.Fatalf("a backup changed MCP: enabled=%v port=%d allowlist=%v hosts=%v", out.MCPEnabled, out.MCPPort, out.MCPAllowlist, out.MCPAllowedHosts)
	}

	// Restoring an allow-all backup onto a restricted device must not widen MCP access.
	cur.MCPEnabled, cur.MCPPort = true, 51000
	cur.MCPAllowlist, cur.MCPAllowedHosts = true, []string{"local-1", "local-2"}
	cur.MCPFileTransfer = true
	in = settings.Default()
	in.MCPAllowlist, in.MCPAllowedHosts = false, []string{"other"}
	out = mergeSettings(cur, in)
	if !out.MCPFileTransfer || !out.MCPEnabled || out.MCPPort != 51000 || !out.MCPAllowlist || !slices.Equal(out.MCPAllowedHosts, []string{"local-1", "local-2"}) {
		t.Fatalf("backup widened local MCP policy: %+v", out)
	}
	out.MCPAllowedHosts[0] = "mutated"
	if cur.MCPAllowedHosts[0] != "local-1" {
		t.Fatal("mergeSettings aliased MCPAllowedHosts")
	}
}

func TestMCPPortNormalize(t *testing.T) {
	for _, p := range []int{0, 80, 70000} {
		s := settings.Settings{MCPPort: p}
		s.Normalize()
		if s.MCPPort != settings.MCPPortDefault {
			t.Errorf("port %d kept as %d", p, s.MCPPort)
		}
	}
}

func TestMCPEnableWaitsForExplicitUnlock(t *testing.T) {
	b := &authorizationBackend{Memory: keychain.NewMemory()}
	b.fail.Store(true)
	a, tt := lockedTestApp(t, b)
	a.settings.MCPPort = freePort(t)
	a.openSettings(prefAgents)
	frame(tt)
	if b.calls.Load() != 0 {
		t.Fatal("entering settings requested authorization")
	}
	a.mcpAsk = &mcpAsk{open: true}
	frame(tt)
	tt.Advance(mcpWait)
	frame(tt)
	mustClick(t, tt, "I Understand, Turn On")
	waitFor(t, tt, "MCP unlock failure", func() bool { return a.unlock.modal })
	if a.settings.MCPEnabled || a.mcp.srv != nil {
		t.Fatal("MCP enabled before authorization")
	}
	mustClick(t, tt, "Cancel")
	frame(tt)
	if a.settings.MCPEnabled || a.mcpAsk == nil {
		t.Fatal("cancel changed MCP or lost confirmation")
	}
	b.fail.Store(false)
	mustClick(t, tt, "I Understand, Turn On")
	waitFor(t, tt, "MCP starts after authorization", func() bool { return a.mcp.srv != nil })
	if !a.settings.MCPEnabled || !a.unlocked() || a.mcpAsk != nil {
		t.Fatal("MCP enable did not finish")
	}
}

func TestMCPAllowlistFilteringAndDelete(t *testing.T) {
	a, _ := newTestApp(t)
	add := func(h assets.Host) assets.Host {
		t.Helper()
		got, err := a.Store().Add(h)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if err := a.Store().AddGroup("EmptyGroup"); err != nil {
		t.Fatal(err)
	}
	staging := add(assets.Host{Name: "staging", Address: "10.0.1.1", User: "ops", Group: "Work/Staging"})
	secret := add(assets.Host{Name: "secret", Address: "10.0.2.1", User: "ops", Group: "Work/Secret"})
	prod := add(assets.Host{Name: "prod", Address: "10.0.3.1", User: "ops", Group: "Prod"})
	telnet := add(assets.Host{Name: "switch", Address: "10.0.4.1", Protocol: assets.ProtoTelnet, Group: "Network"})
	ungroupedAllowed := add(assets.Host{Name: "sandbox", Address: "10.0.5.1", User: "ops"})
	ungroupedHidden := add(assets.Host{Name: "private", Address: "10.0.6.1", User: "ops"})

	type groupsReply struct {
		Groups []struct {
			Name  string `json:"name"`
			Hosts int    `json:"hosts"`
		} `json:"groups"`
		Ungrouped int `json:"ungrouped_hosts"`
	}
	decodeGroups := func() groupsReply {
		t.Helper()
		var out groupsReply
		if err := json.Unmarshal([]byte(a.mcpGroups()), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	decodeHosts := func(raw string) []mcpHostInfo {
		t.Helper()
		text, err := a.mcpHosts(context.Background(), json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Hosts []mcpHostInfo `json:"hosts"`
		}
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatal(err)
		}
		return out.Hosts
	}

	// Default (allowlist off): preserves full group & host listing including empty groups.
	g := decodeGroups()
	if len(g.Groups) != 6 || g.Ungrouped != 2 {
		t.Fatalf("allow-all groups = %+v", g)
	}
	if hs := decodeHosts(`{}`); len(hs) != 6 {
		t.Fatalf("allow-all hosts = %d, want 6", len(hs))
	}

	// Allowlist on: only allowed hosts and their non-empty groups are visible; stale IDs are ignored.
	s := a.Settings()
	s.MCPAllowlist = true
	s.MCPAllowedHosts = []string{staging.ID, ungroupedAllowed.ID, "stale-missing-id"}
	if err := a.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	g = decodeGroups()
	if len(g.Groups) != 1 || g.Groups[0].Name != "Work/Staging" || g.Groups[0].Hosts != 1 || g.Ungrouped != 1 {
		t.Fatalf("allowlist groups leaked or wrong: %+v", g)
	}
	hs := decodeHosts(`{}`)
	if len(hs) != 2 {
		t.Fatalf("allowlist hosts = %+v", hs)
	}
	gotIDs := []string{hs[0].ID, hs[1].ID}
	slices.Sort(gotIDs)
	wantIDs := []string{staging.ID, ungroupedAllowed.ID}
	slices.Sort(wantIDs)
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("allowlist host IDs = %v, want %v", gotIDs, wantIDs)
	}
	if got := decodeHosts(`{"group":"Work/Secret"}`); len(got) != 0 {
		t.Fatalf("hidden group returned hosts: %+v", got)
	}
	if got := decodeHosts(`{"group":""}`); len(got) != 1 || got[0].ID != ungroupedAllowed.ID {
		t.Fatalf("ungrouped filter = %+v", got)
	}

	// Anti-oracle: disallowed SSH, disallowed non-SSH, and missing IDs return the exact same error.
	for _, id := range []string{secret.ID, prod.ID, telnet.ID, ungroupedHidden.ID, "does-not-exist", ""} {
		raw, _ := json.Marshal(map[string]string{"host_id": id})
		_, err := a.mcpConnect(context.Background(), raw)
		want := fmt.Sprintf("no host %q; see list_hosts", id)
		if err == nil || err.Error() != want {
			t.Fatalf("connect(%q) err = %v, want %q", id, err, want)
		}
	}

	// Empty allowlist: clean deny-all.
	s = a.Settings()
	s.MCPAllowedHosts = nil
	if err := a.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	g = decodeGroups()
	if len(g.Groups) != 0 || g.Ungrouped != 0 {
		t.Fatalf("empty allowlist groups = %+v", g)
	}
	if got := decodeHosts(`{}`); len(got) != 0 {
		t.Fatalf("empty allowlist hosts = %+v", got)
	}
	rawStaging, _ := json.Marshal(map[string]string{"host_id": staging.ID})
	if _, err := a.mcpConnect(context.Background(), rawStaging); err == nil || err.Error() != fmt.Sprintf("no host %q; see list_hosts", staging.ID) {
		t.Fatalf("empty allowlist connect = %v", err)
	}

	// DeleteHost prunes deleted IDs from MCPAllowedHosts and persists settings.
	s = a.Settings()
	s.MCPAllowedHosts = []string{staging.ID, ungroupedAllowed.ID}
	if err := a.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteHost(staging.ID); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.Settings().MCPAllowedHosts, []string{ungroupedAllowed.ID}) || a.mcpHostAllowed(staging.ID) {
		t.Fatalf("DeleteHost did not prune allowlist: %v", a.Settings().MCPAllowedHosts)
	}
	loaded, err := settings.Load(filepath.Join(a.p.DataDir, "settings.json"))
	if err != nil || !slices.Equal(loaded.MCPAllowedHosts, []string{ungroupedAllowed.ID}) {
		t.Fatalf("saved settings after DeleteHost: %v %v", loaded.MCPAllowedHosts, err)
	}

	// Settings write failure during DeleteHost must not fail host deletion and still updates live policy.
	settingsPath := filepath.Join(a.p.DataDir, "settings.json")
	if err := os.Remove(settingsPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(settingsPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteHost(ungroupedAllowed.ID); err != nil {
		t.Fatalf("DeleteHost failed on settings write error: %v", err)
	}
	if a.Settings().MCPAllowedHosts != nil || !a.Settings().MCPAllowlist || a.mcpHostAllowed(ungroupedAllowed.ID) {
		t.Fatalf("fallback prune failed: allowlist=%v hosts=%v", a.Settings().MCPAllowlist, a.Settings().MCPAllowedHosts)
	}
}
