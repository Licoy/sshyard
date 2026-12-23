package settings

import (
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
