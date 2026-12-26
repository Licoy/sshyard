package app

import (
	"slices"
	"testing"

	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

func TestCompactTitleBarSearch(t *testing.T) {
	m := locales.In("zh-Hans")
	for _, q := range []string{"标题栏", "反馈交流", "compact title bar"} {
		hits := flatHits(settingsMatches(m, q))
		if !slices.ContainsFunc(hits, func(h settingHit) bool {
			return h.page == prefAppearance && h.label == m.CompactTitleBar()
		}) {
			t.Fatalf("%q did not find compact mode in appearance: %+v", q, hits)
		}
	}
}

func TestCompactTitleBarWindows(t *testing.T) {
	a, main := newTestApp(t)
	w := a.NewWindow()
	var target *winState
	other := newTester(t, func() {
		// Ahead of the view: the tester still treats this window as active
		// on later frames.
		ui.Watch(val(func() page { return a.main.page }), func(_, _ page) { target = a.focusWin })
		a.windowView(w)
	}, 900, 600)
	other.SetLocale("en")
	frame(other)
	m := locales.In("en")
	mustClick(t, other, m.Feedback())
	for _, on := range []bool{true, false} {
		s := a.Settings()
		s.CompactTitleBar = on
		if err := a.ApplySettings(s); err != nil {
			t.Fatal(err)
		}
		if !other.FrameRequested() {
			t.Fatalf("compact=%v did not request another window's refresh", on)
		}
		frame(other)
		if w.menu.key != "" {
			t.Fatalf("compact=%v left the previous menu open: %q", on, w.menu.key)
		}
		if on {
			mustClick(t, other, m.SettingsMenu())
			mustClick(t, other, m.Settings())
			if a.main.page != pageSettings || w.page != pageWorkspace || target != a.main {
				t.Fatalf("settings opened outside the main window: main page=%v, other page=%v, targeted main=%v", a.main.page, w.page, target == a.main)
			}
			frame(main)
			mustClick(t, main, m.CloseSettings())
			mustClick(t, other, m.SettingsMenu())
		} else {
			mustClick(t, other, m.GitHubRepo())
			if !slices.Equal(other.OpenedURLs(), []string{repoURL}) {
				t.Fatal("turning off compact mode did not restore the repository action")
			}
		}
	}
}

func TestCompactTitleBarMenu(t *testing.T) {
	srv, sh := startScript(t, "ready")
	a, tt := newTestApp(t)
	connected(t, a, tt, srv)
	a.settings.CompactTitleBar = true
	upd := &fakeUpdates{enabled: true, available: "9.9.9"}
	a.upd = upd
	a.openSettings(prefAppearance)
	frame(tt)
	m := locales.In("en")
	mustClick(t, tt, m.CloseSettings())
	tt.Type("before menu")
	expectRead(t, tt, sh, "before menu")
	mustClick(t, tt, m.SettingsMenu())
	tt.Key(0, ui.KeyEscape)
	frame(tt)
	tt.Type("after dismiss")
	expectRead(t, tt, sh, "after dismiss")

	mustClick(t, tt, m.SettingsMenu())
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	frame(tt)
	if upd.checks != 1 || a.page != pageWorkspace || a.menu.key != "" {
		t.Fatalf("checks %d, page %v, menu %q", upd.checks, a.page, a.menu.key)
	}
	for _, item := range []string{m.GitHubRepo(), m.FeedbackGitHub(), m.FeedbackQQCommunity()} {
		mustClick(t, tt, m.SettingsMenu())
		mustClick(t, tt, item)
	}
	if got := tt.OpenedURLs(); !slices.Equal(got, []string{repoURL, issuesURL, qqGroupURL}) {
		t.Fatalf("opened %q", got)
	}
	tt.Type("after choice")
	expectRead(t, tt, sh, "after choice")

	mustClick(t, tt, m.SettingsMenu())
	mustClick(t, tt, m.Settings())
	if a.menu.key != "" || a.page != pageSettings || a.prefNow() != prefAppearance {
		t.Fatal("settings did not reopen on the last page")
	}
	mustClick(t, tt, m.CloseSettings())
	tt.Type("after settings")
	expectRead(t, tt, sh, "after settings")
}
