package assets

import "testing"

// TestLegacyAlgorithmsNormalize: only SSH hosts keep the legacy
// algorithm switch.
func TestLegacyAlgorithmsNormalize(t *testing.T) {
	ssh := Host{Name: "switch", Address: "10.0.0.1", User: "admin", LegacyAlgorithms: true}
	ssh.Normalize()
	if !ssh.LegacyAlgorithms {
		t.Fatal("SSH host lost its legacy algorithms")
	}
	for _, h := range []Host{
		{Name: "telnet", Protocol: ProtoTelnet, Address: "10.0.0.1", LegacyAlgorithms: true},
		{Name: "rdp", Protocol: ProtoRDP, Address: "10.0.0.1", LegacyAlgorithms: true},
		{Name: "serial", Protocol: ProtoSerial, LegacyAlgorithms: true},
	} {
		h.Normalize()
		if h.LegacyAlgorithms {
			t.Fatalf("%s kept legacy algorithms", h.Protocol)
		}
	}
}
