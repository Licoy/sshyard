package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/locales"
)

func TestDownloadsDir(t *testing.T) {
	home, known, custom := t.TempDir(), t.TempDir(), t.TempDir()
	downloads := filepath.Join(home, "Downloads")
	if err := os.Mkdir(downloads, 0o755); err != nil {
		t.Fatal(err)
	}
	fileHome := t.TempDir()
	file := filepath.Join(fileHome, "Downloads")
	write(t, file, "")
	missing := filepath.Join(home, "missing")
	for _, tt := range []struct{ name, home, known, want string }{
		{"system Downloads", home, known, known},
		{"unavailable system Downloads", home, "", downloads},
		{"missing system Downloads", home, missing, downloads},
		{"system Downloads is a file", home, file, downloads},
		{"missing home Downloads", known, "", known},
		{"home Downloads is a file", fileHome, "", fileHome},
		{"unknown home", "", "", ""},
		{"relative home", ".", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := defaultDownloadsDir(tt.home, tt.known); got != tt.want {
				t.Fatalf("defaultDownloadsDir = %q, want %q", got, tt.want)
			}
		})
	}
	a := &App{winState: testWin(), p: Platform{HomeDir: home}}
	for _, tt := range []struct{ name, custom, want string }{
		{"selected directory", custom, custom},
		{"missing custom directory", missing, downloads},
		{"custom directory is a file", file, downloads},
		{"relative custom directory", ".", downloads},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a.settings.DownloadDir = tt.custom
			if got := a.downloadsDir(); got != tt.want {
				t.Fatalf("downloadsDir = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFilesLocalStartsInDownloads(t *testing.T) {
	home, custom, browsed := t.TempDir(), t.TempDir(), t.TempDir()
	downloads, project := filepath.Join(home, "Downloads"), filepath.Join(home, "project")
	for _, dir := range []string{downloads, project} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{winState: testWin(), p: Platform{HomeDir: home}}
	for _, tt := range []struct{ name, hostDir, custom, want string }{
		{"unconfigured host", "", "", downloads},
		{"configured downloads", "", custom, custom},
		{"host override", "project", custom, project},
		{"invalid host override", "missing", "", downloads},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a.settings.DownloadDir = tt.custom
			cn := &conn{host: assets.Host{LocalDir: tt.hostDir}, fs: newFilesState(nil)}
			a.listLocalFirst(cn)
			if l := &cn.fs.local; !l.loaded || l.dir != tt.want || l.err != "" {
				t.Fatalf("local folder = %q (%v, %q), want %q", l.dir, l.loaded, l.err, tt.want)
			}
			a.goTo(cn, false, browsed)
			a.settings.DownloadDir = custom
			a.listLocalFirst(cn)
			if l := &cn.fs.local; l.dir != browsed || l.err != "" {
				t.Fatalf("local folder after navigation = %q (%q), want %q", l.dir, l.err, browsed)
			}
		})
	}
}

// TestFilesLocalRemembersLastFolder: the folder gone to in one files pane is
// where the next one starts, on any host and after a restart.
func TestFilesLocalRemembersLastFolder(t *testing.T) {
	a, _ := newTestApp(t)
	first, second, project := t.TempDir(), t.TempDir(), t.TempDir()
	open := func(hostDir string) *conn {
		t.Helper()
		cn := &conn{host: assets.Host{LocalDir: hostDir}, fs: newFilesState(nil)}
		a.listLocalFirst(cn)
		if l := &cn.fs.local; !l.loaded || l.err != "" {
			t.Fatalf("not listed: %q", l.err)
		}
		return cn
	}
	saved := func() string {
		t.Helper()
		s, err := settings.Load(filepath.Join(a.p.DataDir, "settings.json"))
		if err != nil {
			t.Fatal(err)
		}
		return s.FilesLocalDir
	}

	// Starting somewhere is not going there.
	one := open("")
	if one.fs.local.dir != a.downloadsDir() || a.settings.FilesLocalDir != "" {
		t.Fatalf("first pane in %q, remembered %q", one.fs.local.dir, a.settings.FilesLocalDir)
	}
	a.goTo(one, false, first)
	two := open("")
	if two.fs.local.dir != first || saved() != first {
		t.Fatalf("next pane in %q, saved %q, want %q", two.fs.local.dir, saved(), first)
	}
	// A host's own folder comes first, and is not remembered for others.
	if cn := open(project); cn.fs.local.dir != project || saved() != first {
		t.Fatalf("host's folder %q, saved %q", cn.fs.local.dir, saved())
	}
	// Listing one pane again leaves what another went to since, and a
	// folder that fails to list is not remembered.
	a.goTo(two, false, second)
	a.refreshLocal(&one.fs.local)
	a.goTo(one, false, filepath.Join(first, "missing"))
	if saved() != second {
		t.Fatalf("saved %q, want %q", saved(), second)
	}
	// One gone since falls back to the download folder.
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	if cn := open(""); cn.fs.local.dir != a.downloadsDir() {
		t.Fatalf("pane in %q, want the download folder", cn.fs.local.dir)
	}
}

// TestChoosingDownloadDirResetsLastFolder: a download folder just chosen is
// where the next files pane starts.
func TestChoosingDownloadDirResetsLastFolder(t *testing.T) {
	a, tt := newTestApp(t)
	chosen := t.TempDir()
	a.p.PickFolder = func(string, string) (string, error) { return chosen, nil }
	a.goTo(&conn{fs: newFilesState(nil)}, false, t.TempDir())
	if a.settings.FilesLocalDir == "" {
		t.Fatal("folder not remembered")
	}
	a.chooseDownloadDir(locales.In("en"), "")
	waitFor(t, tt, "the download folder", func() bool { return a.settings.DownloadDir == chosen })
	cn := &conn{fs: newFilesState(nil)}
	a.listLocalFirst(cn)
	if cn.fs.local.dir != chosen {
		t.Fatalf("pane in %q, want %q", cn.fs.local.dir, chosen)
	}
}

func TestDownloadPickersUseDefaultDir(t *testing.T) {
	preferred, chosen := t.TempDir(), t.TempDir()
	starts := make(chan string, 1)
	a := &App{winState: testWin(), p: Platform{HomeDir: t.TempDir(), PickFolder: func(_, start string) (string, error) {
		starts <- start
		return chosen, nil
	}}}
	a.settings.DownloadDir = preferred
	m := locales.In("en")
	expectStart := func() {
		t.Helper()
		select {
		case got := <-starts:
			if got != preferred {
				t.Fatalf("picker started in %q, want %q", got, preferred)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("picker did not open")
		}
	}
	a.downloadTo(&conn{fs: newFilesState(nil)}, []string{"/remote.txt"}, m)
	expectStart()

	ask := &xferAsk{mode: xferDownload, open: true, picking: make(chan struct{}), reply: make(chan xferReply, 1)}
	a.xfer.ask = ask
	a.pickXfer(ask, m, true)
	a.settings.DownloadDir = chosen
	expectStart()
	select {
	case got := <-ask.reply:
		if got.dir != chosen {
			t.Fatalf("terminal download destination = %q, want %q", got.dir, chosen)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("terminal download picker did not return")
	}
}

func TestTermXferDownloadsDir(t *testing.T) {
	home, globalDir, termDir := t.TempDir(), t.TempDir(), t.TempDir()
	missing := filepath.Join(home, "missing")
	a := &App{winState: testWin(), p: Platform{HomeDir: home}}
	a.settings.DownloadDir = globalDir
	if got := a.termXferDownloadsDir(); got != globalDir {
		t.Fatalf("unset terminal dir = %q, want %q", got, globalDir)
	}
	a.settings.TerminalTransfer.DownloadDir = termDir
	if got := a.termXferDownloadsDir(); got != termDir {
		t.Fatalf("configured terminal dir = %q, want %q", got, termDir)
	}
	a.settings.TerminalTransfer.DownloadDir = missing
	if got := a.termXferDownloadsDir(); got != globalDir {
		t.Fatalf("missing terminal dir = %q, want fallback %q", got, globalDir)
	}

	starts := make(chan string, 1)
	a.p.PickFolder = func(_, start string) (string, error) {
		starts <- start
		return termDir, nil
	}
	a.settings.TerminalTransfer.DownloadDir = termDir
	ask := &xferAsk{mode: xferDownload, open: true, picking: make(chan struct{}), reply: make(chan xferReply, 1)}
	a.xfer.ask = ask
	a.pickXfer(ask, locales.In("en"), true)
	select {
	case got := <-starts:
		if got != termDir {
			t.Fatalf("picker started in %q, want %q", got, termDir)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("picker did not open")
	}
}
