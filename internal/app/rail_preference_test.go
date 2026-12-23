package app

import (
	"testing"

	"github.com/Licoy/sshyard/internal/settings"
)

func TestMergeSettingsKeepsLocalRailWidth(t *testing.T) {
	local, incoming := settings.Default(), settings.Default()
	local.RailWidth = 64
	incoming.RailWidth = 56
	if got := mergeSettings(local, incoming); got.RailWidth != local.RailWidth {
		t.Fatalf("restored rail preference = %v, want local %v", got.RailWidth, local.RailWidth)
	}
}
