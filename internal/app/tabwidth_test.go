package app

import (
	"slices"
	"testing"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

// TestTabWidthShown: in the same room, the narrower the tabs may get the
// more of them show, and the less a touchpad scrolls for one.
func TestTabWidthShown(t *testing.T) {
	const room = 480
	for _, c := range []struct {
		mode string
		want int
	}{
		{"", 3},
		{settings.TabWidthCompact, 5},
		{settings.TabWidthIcon, 9},
	} {
		_, narrowest := tabWidths(c.mode)
		start, k := tabsShown(20, 19, 0, room, narrowest)
		if k != c.want || start+k != 20 {
			t.Errorf("%q: %d from %d, want %d up to the active one", c.mode, k, start, c.want)
		}
		if n, rest := tabWheelStep(0, narrowest, true, narrowest); n != 2 || rest != 0 {
			t.Errorf("%q: scrolled a tab's width: %d tabs, %v left", c.mode, n, rest)
		}
	}
}

// TestTabWidthWindows: a new width reaches the other windows at once, and
// keeps the active tab among those shown.
func TestTabWidthWindows(t *testing.T) {
	a, main := newTestApp(t)
	for range 12 {
		if _, err := a.open(localID, layout.Terminal, openAt{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	w := a.NewWindow()
	other := ui.NewTester(func(c *ui.Context) { a.windowView(c, w) }, 900, 600)
	other.Frame()
	for range 3 {
		main.Frame()
	}
	shown := a.tabRoomShown()
	for _, mode := range []string{settings.TabWidthCompact, settings.TabWidthIcon} {
		s := a.Settings()
		s.TabWidth = mode
		if err := a.ApplySettings(s); err != nil {
			t.Fatal(err)
		}
		if !other.FramePending() {
			t.Fatalf("%q did not request another window's refresh", mode)
		}
		other.Frame()
		main.Frame()
		main.Frame()
		k := a.tabRoomShown()
		if k <= shown || a.ws.Active < a.tabStart || a.ws.Active >= a.tabStart+k {
			t.Fatalf("%q: %d tabs from %d, was %d; active %d", mode, k, a.tabStart, shown, a.ws.Active)
		}
		shown = k
	}
}

// TestTabWidthMarks: what a narrow tab has no room to say, its tip does.
func TestTabWidthMarks(t *testing.T) {
	a, _ := newTestApp(t)
	a.p.Dial = new(dialRecorder).dial
	h, err := a.store.Add(assets.Host{Address: "web.test", User: "demo", Auth: assets.AuthNone})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Connect(h.ID, openAt{}); err != nil {
		t.Fatal(err)
	}
	m := locales.In("en")
	tab := a.ws.ActiveTab()
	if got := a.paneMarks(m, a.conns[tab.Focused().ID]); len(got) != 0 || a.tabSynced(tab) {
		t.Fatalf("marked with nothing on: %q", got)
	}
	a.bc.synced = map[int]bool{tab.Focused().ID: true}
	if got := a.paneMarks(m, a.conns[tab.Focused().ID]); !slices.Equal(got, []string{m.BroadcastLiveOn()}) || !a.tabSynced(tab) {
		t.Fatalf("synced: %q", got)
	}
	// The tab is marked for an AI in any of its panes, the AI's pane in words.
	id, err := a.OpenAI(h.ID, openAt{pane: tab.Focus, edge: layout.Right}, 0)
	if err != nil {
		t.Fatal(err)
	}
	ai := a.conns[id]
	ai.ai.mode, ai.ai.running = "full", true
	if got := a.paneMarks(m, ai); !slices.Equal(got, []string{m.AiTabWarning(), m.AiRunning()}) {
		t.Fatalf("AI: %q", got)
	}
	if running, full := a.tabAI(tab); !running || !full {
		t.Fatalf("tab: running %v, full access %v", running, full)
	}
	ai.ai.running = false
}

func TestTabWidthSearch(t *testing.T) {
	m := locales.In("zh-Hans")
	for _, q := range []string{"标签页宽度", "仅图标", "tab width"} {
		if !slices.ContainsFunc(flatHits(settingsMatches(m, q)), func(h settingHit) bool {
			return h.page == prefAppearance && h.label == m.TabWidth()
		}) {
			t.Fatalf("%q did not find the tab width", q)
		}
	}
}
