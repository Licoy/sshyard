package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCommandDoneDefaultsAndLegacyLoad(t *testing.T) {
	d := Default()
	if !d.CommandDoneNotify || d.CommandDoneMinSeconds != CommandDoneMinDefault || CommandDoneMinDefault != 3 {
		t.Fatalf("defaults = (%v, %d), want (true, 3)", d.CommandDoneNotify, d.CommandDoneMinSeconds)
	}

	path := filepath.Join(t.TempDir(), "settings.json")
	for _, body := range []string{`{}`, `{"theme":"dark","terminalFontSize":14}`} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil {
			t.Fatalf("%s: Load error: %v", body, err)
		}
		if !got.CommandDoneNotify || got.CommandDoneMinSeconds != CommandDoneMinDefault {
			t.Fatalf("%s: got (%v, %d), want (true, %d)", body, got.CommandDoneNotify, got.CommandDoneMinSeconds, CommandDoneMinDefault)
		}
	}
}

func TestCommandDonePersistExplicitFalseAndZero(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")

	// Explicit false and 0 must survive Save -> Load round-trip.
	s := Default()
	s.CommandDoneNotify = false
	s.CommandDoneMinSeconds = 0
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.CommandDoneNotify || got.CommandDoneMinSeconds != 0 {
		t.Fatalf("saved (false, 0): got (%v, %d)", got.CommandDoneNotify, got.CommandDoneMinSeconds)
	}

	// Every valid duration option must persist cleanly.
	for _, sec := range CommandDoneMinOptions {
		for _, on := range []bool{false, true} {
			s := Default()
			s.CommandDoneNotify = on
			s.CommandDoneMinSeconds = sec
			if err := Save(path, s); err != nil {
				t.Fatal(err)
			}
			got, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if got.CommandDoneNotify != on || got.CommandDoneMinSeconds != sec {
				t.Fatalf("saved (%v, %d): got (%v, %d)", on, sec, got.CommandDoneNotify, got.CommandDoneMinSeconds)
			}
		}
	}
}

func TestCommandDoneNormalizeInvalidMinSeconds(t *testing.T) {
	for _, invalid := range []int{-10, -1, 1, 4, 6, 9, 15, 60} {
		s := Default()
		s.CommandDoneMinSeconds = invalid
		s.Normalize()
		if s.CommandDoneMinSeconds != CommandDoneMinDefault {
			t.Errorf("Normalize(%d) = %d, want %d", invalid, s.CommandDoneMinSeconds, CommandDoneMinDefault)
		}
	}

	for _, valid := range CommandDoneMinOptions {
		s := Default()
		s.CommandDoneMinSeconds = valid
		s.Normalize()
		if s.CommandDoneMinSeconds != valid {
			t.Errorf("Normalize(%d) = %d, want %d", valid, s.CommandDoneMinSeconds, valid)
		}
	}

	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"commandDoneNotify":false,"commandDoneMinSeconds":7}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.CommandDoneNotify || got.CommandDoneMinSeconds != CommandDoneMinDefault {
		t.Fatalf("invalid json value: got (%v, %d), want (false, %d)", got.CommandDoneNotify, got.CommandDoneMinSeconds, CommandDoneMinDefault)
	}
}
