package settings

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTabWidth: tabs keep their default width unless told otherwise and
// for any value it does not know; the other widths survive a save.
func TestTabWidth(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	for _, data := range []string{`{}`, `{"tabWidth":""}`, `{"tabWidth":"unknown"}`} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil || got.TabWidth != "" {
			t.Fatalf("%s: got %q, error %v", data, got.TabWidth, err)
		}
	}
	for _, width := range []string{TabWidthCompact, TabWidthIcon} {
		s := Default()
		s.TabWidth = width
		if err := Save(path, s); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil || got.TabWidth != width {
			t.Fatalf("saved %q: got %q, error %v", width, got.TabWidth, err)
		}
	}
}
