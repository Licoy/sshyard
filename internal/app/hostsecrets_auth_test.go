package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/keys"
)

const (
	authTestStartup             = "echo auth-test-startup"
	authTestPreConnect          = "echo auth-test-preconnect"
	authTestObsoletePrefix      = "obsolete-auth-test-"
	authTestReplacementPassword = "replacement-auth-test-password"
)

func hostWithCommandSecrets(t *testing.T) (*App, assets.Host) {
	t.Helper()
	a, _ := newTestApp(t)
	h, err := a.store.Add(assets.Host{
		Name: "existing", Address: "host.example", User: "root", Auth: assets.AuthKey,
		Startup: true, PreConnect: true, PreConnectTimeout: 45,
	})
	if err != nil {
		t.Fatal(err)
	}
	changes := []keychain.Change{
		{Key: keychain.HostStartup(h.ID), Value: []byte(authTestStartup)},
		{Key: keychain.HostPreConnect(h.ID), Value: []byte(authTestPreConnect)},
	}
	for _, kind := range keychain.Kinds {
		changes = append(changes, keychain.Change{Key: keychain.Host(h.ID, kind), Value: []byte(authTestObsoletePrefix + string(kind))})
	}
	if err := a.kc.Apply(changes); err != nil {
		t.Fatal(err)
	}
	return a, h
}

func reopenHostCommandSecrets(t *testing.T, a *App) {
	t.Helper()
	if err := a.kc.Close(); err != nil {
		t.Fatal(err)
	}
	kc, err := a.openSecrets()
	if err != nil {
		t.Fatal(err)
	}
	a.kc = kc
	if err := kc.Unlock(); err != nil {
		t.Fatal(err)
	}
}

func checkAuthChangeKeptCommands(t *testing.T, a *App, want assets.Host, authSecrets map[keychain.Kind][]byte) {
	t.Helper()
	got, ok := a.store.Get(want.ID)
	if !ok || got.Auth != want.Auth || got.CredentialID != want.CredentialID {
		t.Fatal("host authentication was not updated")
	}
	if got.Startup != want.Startup || got.PreConnect != want.PreConnect || got.PreConnectTimeout != want.PreConnectTimeout {
		t.Error("host command settings changed")
	}
	noSecrets(t, a.p.DataDir, authTestStartup, authTestPreConnect, authTestObsoletePrefix, authTestReplacementPassword)
	reopenHostCommandSecrets(t, a)
	for _, kind := range keychain.Kinds {
		value, err := a.kc.Get(keychain.Host(want.ID, kind))
		if expected, kept := authSecrets[kind]; kept {
			if err != nil || !bytes.Equal(value, expected) {
				t.Errorf("replacement %s was not saved: %v", kind, err)
			}
		} else if !errors.Is(err, keychain.ErrNotFound) {
			t.Errorf("obsolete %s was not removed: %v", kind, err)
		}
	}
	for key, expected := range map[string]string{
		keychain.HostStartup(want.ID): authTestStartup, keychain.HostPreConnect(want.ID): authTestPreConnect,
	} {
		if value, err := a.kc.Get(key); err != nil || string(value) != expected {
			t.Errorf("saved command %s was lost or changed: %v", key, err)
		}
	}
}

func TestSwitchToKeyKeepsHostCommands(t *testing.T) {
	a, h := hostWithCommandSecrets(t)
	cred, err := a.store.SaveCredential(assets.Credential{Name: "replacement key", Kind: assets.CredKey, User: h.User})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SwitchToKey(h.ID, cred.ID, h.User); err != nil {
		t.Fatal(err)
	}
	h.Auth, h.CredentialID = assets.AuthCredential, cred.ID
	checkAuthChangeKeptCommands(t, a, h, nil)
}

func TestOpenSSHImportOverwriteKeepsHostCommands(t *testing.T) {
	a, h := hostWithCommandSecrets(t)
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte("Host imported\n  HostName host.example\n  User root\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a.OpenImport(en, path)
	row := a.imp.row("imported")
	if row == nil || row.conflict != h.ID {
		t.Fatal("import preview did not find the existing host")
	}
	row.action = en.ImportOverwrite()
	if result, ok := a.Import(en); !ok || result.overwritten != 1 || len(result.errs) != 0 {
		t.Fatal("import did not overwrite the existing host")
	}
	h.Auth = assets.AuthAsk
	checkAuthChangeKeptCommands(t, a, h, nil)
}

func TestMigrationOverwriteKeepsHostCommands(t *testing.T) {
	for _, method := range []assets.AuthMethod{assets.AuthAgent, assets.AuthPassword, assets.AuthKey} {
		t.Run(string(method), func(t *testing.T) {
			a, h := hostWithCommandSecrets(t)
			f := migrationDraft(a, migrationEntry("imported", h.Address))
			f.saveSecrets = true
			row := f.rows[0]
			row.action, row.auth = migrationOverwrite, method
			want := map[keychain.Kind][]byte{}
			switch method {
			case assets.AuthPassword:
				row.password = authTestReplacementPassword
				want[keychain.Password] = []byte(row.password)
			case assets.AuthKey:
				key, err := keys.Generate("migration", nil)
				if err != nil {
					t.Fatal(err)
				}
				row.entry.PrivateKey = key.PEM
				want[keychain.PrivateKey] = key.PEM
			}
			if count, err := a.saveMigration(en, f); err != nil || count != 1 {
				t.Fatalf("migration saved %d hosts: %v", count, err)
			}
			h.Auth = method
			checkAuthChangeKeptCommands(t, a, h, want)
		})
	}
}

func TestDeleteHostRemovesAllSecrets(t *testing.T) {
	a, h := hostWithCommandSecrets(t)
	if err := a.DeleteHost(h.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.store.Get(h.ID); ok {
		t.Fatal("deleted host still exists")
	}
	reopenHostCommandSecrets(t, a)
	secretKeys := []string{keychain.HostStartup(h.ID), keychain.HostPreConnect(h.ID)}
	for _, kind := range keychain.Kinds {
		secretKeys = append(secretKeys, keychain.Host(h.ID, kind))
	}
	for _, key := range secretKeys {
		if _, err := a.kc.Get(key); !errors.Is(err, keychain.ErrNotFound) {
			t.Errorf("deleted host secret %s was not removed: %v", key, err)
		}
	}
}
