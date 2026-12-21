package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCompactTitleBarPreference(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"uiZoom":125}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil || Default().CompactTitleBar || s.CompactTitleBar {
		t.Fatalf("compact mode must default off, legacy=%v, err=%v", s.CompactTitleBar, err)
	}
	for _, on := range []bool{true, false} {
		s.CompactTitleBar = on
		if err := Save(path, s); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil || got.CompactTitleBar != on || got.UIZoom != 125 {
			t.Fatalf("saved compact=%v: got %v, zoom %d, err=%v", on, got.CompactTitleBar, got.UIZoom, err)
		}
	}
}
