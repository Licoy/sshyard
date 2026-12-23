package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRailWidthPreferenceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s := Default()
	for _, width := range []float32{64, 56} {
		s.RailWidth = width
		if err := Save(path, s); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if got.RailWidth != width {
			t.Fatalf("reloaded rail preference = %v, want %v", got.RailWidth, width)
		}
	}
}

// TestRailWidthDefault: settings saved before the rail could be resized,
// and a width out of range, keep the rail as wide as it always was.
func TestRailWidthDefault(t *testing.T) {
	for _, data := range []string{`{}`, `{"railWidth": 0}`, `{"railWidth": 500}`} {
		path := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if got.RailWidth != 30 {
			t.Errorf("%s: rail width %v, want 30", data, got.RailWidth)
		}
	}
}
