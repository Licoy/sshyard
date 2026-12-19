package app

import (
	"bytes"
	"os"
	"slices"
	"testing"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/locales"
)

func TestDuplicateTabPosition(t *testing.T) {
	a, _ := newTestApp(t)
	a.p.Dial = new(dialRecorder).dial
	h, err := a.store.Add(assets.Host{Address: "web.test", User: "demo", Auth: assets.AuthNone})
	if err != nil {
		t.Fatal(err)
	}
	m := locales.In("en")
	if _, err := a.Connect(h.ID, openAt{}); err != nil {
		t.Fatal(err)
	}
	term := a.ws.ActiveTab()
	if _, err := a.OpenFiles(h.ID, openAt{}, nil); err != nil {
		t.Fatal(err)
	}
	files := a.ws.ActiveTab()
	a.duplicateTab(m, term)
	last := a.ws.ActiveTab()
	if len(a.ws.Tabs) != 3 || a.ws.Active != 2 || last.Focused().Kind != layout.Terminal {
		t.Fatal("duplicate did not open at the end by default")
	}

	a.settings.DuplicateTabRight = true
	a.settings.RememberLayout = true
	a.duplicateTab(m, files)
	copyFiles := a.ws.ActiveTab()
	if !slices.Equal(a.ws.Tabs, []*layout.Tab{term, files, copyFiles, last}) || copyFiles.Focused().Kind != layout.Files {
		t.Fatal("files duplicate did not open immediately after the source")
	}
	a.duplicateTab(m, term)
	copyTerm := a.ws.ActiveTab()
	if !slices.Equal(a.ws.Tabs, []*layout.Tab{term, copyTerm, files, copyFiles, last}) || copyTerm.Focused().Kind != layout.Terminal {
		t.Fatal("terminal duplicate did not open immediately after the source")
	}
	saved, err := os.ReadFile(a.layoutPath())
	if err != nil {
		t.Fatal(err)
	}
	if current, err := a.layoutBytes(true); err != nil || !bytes.Equal(saved, current) {
		t.Fatalf("layout did not save the final order and active tab: %v", err)
	}
	if _, err := a.Connect(h.ID, openAt{}); err != nil || a.ws.Active != 5 || a.ws.Tabs[4] != last {
		t.Fatalf("plain connection did not append: %v", err)
	}
}

func TestDuplicateTabWindow(t *testing.T) {
	a, _ := newTestApp(t)
	a.p.Dial = new(dialRecorder).dial
	a.settings.DuplicateTabRight = true
	h, err := a.store.Add(assets.Host{Address: "web.test", User: "demo", Auth: assets.AuthNone})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Connect(h.ID, openAt{}); err != nil {
		t.Fatal(err)
	}
	source := a.ws.ActiveTab()
	defer a.enter(a.NewWindow())()
	a.duplicateTab(locales.In("en"), source)
	if len(a.ws.Tabs) != 0 || len(a.main.ws.Tabs) != 1 || a.main.ws.ActiveTab() != source {
		t.Fatal("an old menu entry duplicated a tab across windows")
	}
}

func TestDuplicateTabReusesSerial(t *testing.T) {
	a, _ := newTestApp(t)
	a.settings.DuplicateTabRight = true
	h, err := a.store.Add(assets.Host{Protocol: assets.ProtoSerial, Serial: &assets.SerialLine{Device: "/dev/sshyard-test-missing"}})
	if err != nil {
		t.Fatal(err)
	}
	// Register the terminal without starting a serial connection. Duplicating
	// an assistant on its host must show that terminal in its original tab.
	for _, kind := range []layout.Kind{layout.Terminal, layout.AI, layout.AI} {
		cn, err := a.makeConn(h.ID, kind, 0)
		if err != nil {
			t.Fatal(err)
		}
		a.ws.Open(cn.item())
	}
	before := slices.Clone(a.ws.Tabs)
	a.duplicateTab(locales.In("en"), before[1])
	if !slices.Equal(a.ws.Tabs, before) || a.ws.ActiveTab() != before[0] {
		t.Fatal("reusing a serial terminal moved or duplicated a tab")
	}
}

func TestDuplicateTabPositionSearch(t *testing.T) {
	m := locales.In("en")
	hits := flatHits(settingsMatches(m, m.DuplicateSession()))
	if !slices.ContainsFunc(hits, func(h settingHit) bool {
		return h.page == prefTerminal && h.label == m.DuplicateTabPosition()
	}) {
		t.Fatal("Duplicate Session did not find its tab position setting")
	}
}
