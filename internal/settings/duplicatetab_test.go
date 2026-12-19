package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDuplicateTabPosition(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"tabTitle":"cwd"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil || s.DuplicateTabRight {
		t.Fatalf("legacy settings: right=%v, err=%v", s.DuplicateTabRight, err)
	}
	for _, right := range []bool{true, false} {
		s.DuplicateTabRight = right
		if err := Save(path, s); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil || got.DuplicateTabRight != right {
			t.Fatalf("saved right=%v: got %v, err=%v", right, got.DuplicateTabRight, err)
		}
	}
}
