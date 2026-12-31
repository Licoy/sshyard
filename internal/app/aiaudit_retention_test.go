package app

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Licoy/sshyard/internal/ai/audit"
	"github.com/Licoy/sshyard/internal/ai/policy"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/settings"
)

func TestAuditRetentionStartupAndSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "settings.json")
		s := settings.Default()
		s.AIAuditRetentionDays = 365
		if err := settings.Save(path, s); err != nil {
			t.Fatal(err)
		}
		store := audit.New(dir)
		for _, r := range []policy.AuditRecord{
			{Time: time.Now().AddDate(-2, 0, 0), Agent: "builtin"},
			{Time: time.Now().AddDate(0, 0, -150), Agent: "mcp"},
			{Time: time.Now(), Agent: "builtin"},
		} {
			if err := store.Record(r); err != nil {
				t.Fatal(err)
			}
		}
		a, err := New(Platform{DataDir: dir, HomeDir: dir, Secrets: keychain.NewMemory()})
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		synctest.Wait()
		if records, err := a.audit.Read(audit.Filter{}); err != nil || len(records) != 2 || records[0].Agent != "mcp" {
			t.Fatalf("startup with 365 days: %+v, %v", records, err)
		}
		s.AIAuditRetentionDays = 0
		if err := a.ApplySettings(s); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if records, err := a.audit.Read(audit.Filter{}); err != nil || len(records) != 1 || records[0].Agent != "builtin" {
			t.Fatalf("switch to default retention: %+v, %v", records, err)
		}
	})
}

func TestAuditRetentionDailyAndFailedSave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		a, err := New(Platform{DataDir: dir, HomeDir: dir, Secrets: keychain.NewMemory()})
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		synctest.Wait()
		expired := policy.AuditRecord{Time: time.Now().AddDate(-1, 0, 0), Agent: "mcp"}
		recent := policy.AuditRecord{Time: time.Now().AddDate(0, 0, -60), Agent: "builtin"}
		if err := a.audit.Record(expired); err != nil {
			t.Fatal(err)
		}
		if err := a.audit.Record(recent); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "settings.json"), 0o700); err != nil {
			t.Fatal(err)
		}
		s := a.Settings()
		s.AIAuditRetentionDays = 1
		if err := a.ApplySettings(s); err == nil {
			t.Fatal("settings save unexpectedly succeeded")
		}
		synctest.Wait()
		if records, err := a.audit.Read(audit.Filter{}); err != nil || len(records) != 2 {
			t.Fatalf("failed settings save triggered cleanup: %+v, %v", records, err)
		}
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		if records, err := a.audit.Read(audit.Filter{}); err != nil || len(records) != 1 || records[0].Agent != "builtin" {
			t.Fatalf("daily cleanup with last saved settings: %+v, %v", records, err)
		}
	})
}

func TestAuditRetentionInvalidSettings(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := audit.New(dir)
	if err := store.Record(policy.AuditRecord{Time: time.Now().AddDate(-1, 0, 0)}); err != nil {
		t.Fatal(err)
	}
	a, err := New(Platform{DataDir: dir, HomeDir: dir, Secrets: keychain.NewMemory()})
	defer a.Close()
	if err == nil || a.ready() || a.audit != nil {
		t.Fatalf("invalid settings started maintenance: %v", err)
	}
	if records, err := store.Read(audit.Filter{}); err != nil || len(records) != 1 {
		t.Fatalf("lost audit on startup failure: %+v, %v", records, err)
	}
}
