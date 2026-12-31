package audit

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestPruneMonthBoundary(t *testing.T) {
	log := New(t.TempDir())
	now := time.Date(2026, 4, 2, 0, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	if err := log.Prune(now, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(log.dir); !os.IsNotExist(err) {
		t.Fatalf("unexpected audit directory: %v", err)
	}
	if err := log.Prepare(now.AddDate(0, 0, -2)); err != nil {
		t.Fatal(err)
	}
	march := filepath.Join(log.dir, "2026-03.jsonl")
	if err := log.Prune(now.Add(-time.Nanosecond), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(march); err != nil {
		t.Fatalf("removed partial month: %v", err)
	}
	if err := log.Prune(now, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(march); !os.IsNotExist(err) {
		t.Fatalf("retained expired month: %v", err)
	}
}

func TestPruneRejectsLinkedDirectory(t *testing.T) {
	log := New(t.TempDir())
	other := t.TempDir()
	month := filepath.Join(other, "2020-01.jsonl")
	if err := os.WriteFile(month, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, log.dir); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create test symlink: %v", err)
		}
		t.Fatal(err)
	}
	if err := log.Prune(time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), 90); err == nil {
		t.Fatal("accepted linked audit directory")
	}
	if _, err := os.Stat(month); err != nil {
		t.Fatalf("removed external file: %v", err)
	}
}
