package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Licoy/sshyard/internal/assets"
)

// TestHostLegacyAlgorithms: the editor saves and reloads the legacy
// algorithm switch, and the host's dial, shared connection key and jump
// hosts carry each host's own value.
func TestHostLegacyAlgorithms(t *testing.T) {
	a, _ := newTestApp(t)
	a.openEditor(nil)
	f := a.form
	f.name, f.address, f.user = "switch", "10.0.0.1", "admin"
	f.legacyAlgorithms = true
	if !a.SaveForm(en) {
		t.Fatal(f.err)
	}
	h := a.store.List()[0]
	if !h.LegacyAlgorithms {
		t.Fatal("legacy algorithms were not saved")
	}
	a.openEditor(&h)
	if !a.form.legacyAlgorithms {
		t.Fatal("editor did not show the saved switch")
	}
	a.form.legacyAlgorithms = false
	if !a.SaveForm(en) {
		t.Fatal(a.form.err)
	}
	h, _ = a.store.Get(h.ID)
	if h.LegacyAlgorithms {
		t.Fatal("legacy algorithms were not cleared")
	}

	jump, err := a.store.Add(assets.Host{Name: "jump", Address: "10.0.0.2", User: "admin", Auth: assets.AuthAsk, LegacyAlgorithms: true})
	if err != nil {
		t.Fatal(err)
	}
	h, err = a.store.Update(assets.Host{ID: h.ID, Name: "switch", Address: "10.0.0.1", User: "admin", Auth: assets.AuthAsk,
		LegacyAlgorithms: true, JumpChain: []string{jump.ID}, CwdFollow: true})
	if err != nil {
		t.Fatal(err)
	}
	cfg := a.hostConfig(h, nil, nil)
	if !cfg.LegacyAlgorithms || len(cfg.Jumps) != 1 || !cfg.Jumps[0].LegacyAlgorithms {
		t.Fatalf("host config %+v jumps %+v", cfg, cfg.Jumps)
	}
	withLegacy := a.poolKey(h)
	h.LegacyAlgorithms = false
	if withLegacy == a.poolKey(h) {
		t.Fatal("toggling legacy algorithms did not change the pool key")
	}
}

// TestImportLegacyAlgorithms: importing a config that asks for old SSH
// algorithms turns the host's compatibility switch on.
func TestImportLegacyAlgorithms(t *testing.T) {
	a, _ := newTestApp(t)
	dir := filepath.Join(a.p.HomeDir, ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := `Host oldswitch
  HostName 192.0.2.10
  User admin
  HostKeyAlgorithms +ssh-rsa
  KexAlgorithms +diffie-hellman-group14-sha1
Host modern
  HostName 192.0.2.11
  User admin
  HostKeyAlgorithms ssh-ed25519,rsa-sha2-512
  Ciphers aes128-ctr,aes128-gcm@openssh.com
`
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	a.OpenImport(en, "")
	if a.imp == nil || a.imp.err != "" {
		t.Fatalf("import form %+v", a.imp)
	}
	if res, ok := a.Import(en); !ok || res.added != 2 {
		t.Fatalf("%+v: %s", res, a.imp.err)
	}
	got := map[string]assets.Host{}
	for _, h := range a.store.List() {
		got[h.Name] = h
	}
	if h := got["oldswitch"]; h.ID == "" || !h.LegacyAlgorithms {
		t.Errorf("oldswitch %+v", h)
	}
	if h := got["modern"]; h.ID == "" || h.LegacyAlgorithms {
		t.Errorf("modern %+v", h)
	}
}

// TestServerBoxLegacyAlgorithms: a ServerBox host whose allowLegacyAlgorithms
// was on keeps it when migrated.
func TestServerBoxLegacyAlgorithms(t *testing.T) {
	a, _ := newTestApp(t)
	e := migrationEntry("oldswitch", "192.0.2.20")
	e.LegacyAlgorithms = true
	saveServerBoxDraft(t, a, serverBoxDraft(a, e), 1)
	if h := serverBoxHost(t, a, "oldswitch"); !h.LegacyAlgorithms {
		t.Fatalf("migrated host %+v", h)
	}
	modern := migrationEntry("modern", "192.0.2.21")
	saveServerBoxDraft(t, a, serverBoxDraft(a, modern), 1)
	if h := serverBoxHost(t, a, "modern"); h.LegacyAlgorithms {
		t.Fatalf("modern host %+v", h)
	}
}
