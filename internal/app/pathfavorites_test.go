package app

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/locales"
)

func TestLineState(t *testing.T) {
	const prompt = "root@box:~# "
	for _, tc := range []struct {
		name, before, prompt string
		typed                int
		want                 lineState
	}{
		{"blank, as under a program", "", "", 0, lineOther},
		{"at the prompt", prompt, "", 0, lineEmpty},
		{"half a command", prompt + "rm -rf ", prompt, 7, lineOther},
		{"half a command ending as a prompt", prompt + "echo $", prompt, 6, lineOther},
		{"typed and erased", prompt, prompt, 9, lineEmpty},
		{"half a command, prompt unknown", prompt + "rm -rf ", "", 7, lineOther},
		{"erased, prompt unknown", prompt, "", 9, lineUnclear},
		{"inserted, not typed", prompt + "rm -rf ", "", 0, lineUnclear},
		{"a prompt of its own kind", "box | ", "", 0, lineUnclear},
		{"a command over lines", "> ", "", 0, lineUnclear},
	} {
		if got := lineStateOf(tc.before, tc.prompt, tc.typed); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}

// Only a shell known to wait at an empty prompt runs the cd.
func TestCdMoveFor(t *testing.T) {
	for _, tc := range []struct {
		idle, known bool
		line        lineState
		want        cdMove
	}{
		{true, true, lineEmpty, cdRun},
		{true, true, lineUnclear, cdFill},
		{true, true, lineOther, cdRefuse},
		{false, true, lineEmpty, cdBusy},
		{false, true, lineOther, cdBusy},
		{false, false, lineEmpty, cdFill},
		{false, false, lineUnclear, cdRefuse},
		{false, false, lineOther, cdRefuse},
	} {
		if got := cdMoveFor(tc.idle, tc.known, tc.line); got != tc.want {
			t.Errorf("idle %v known %v line %d: %d, want %d", tc.idle, tc.known, tc.line, got, tc.want)
		}
	}
}

func TestPathFavoriteCd(t *testing.T) {
	const cd = ` cd '/srv/it'\''s $(here)'`
	for _, tc := range []struct {
		name, screen, typed string
		idle                bool
		err                 error
		want                string
	}{
		{name: "idle", screen: "root@box:~# ", idle: true, want: cd + "\r"},
		{name: "busy", screen: "root@box:~# "},
		{name: "unknown", screen: "root@box:~# ", err: session.ErrNoShellIdle, want: cd},
		{name: "half typed", screen: "root@box:~# ", typed: "rm -rf ", idle: true},
		{name: "full screen", screen: "\x1b[?1049hroot@box:~# ", idle: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, shell := startScript(t, tc.screen)
			a, tt := newTestApp(t)
			c := connected(t, a, tt, srv)
			waitFor(t, tt, "prompt", func() bool { return strings.Contains(c.s.Term.ScreenText(), "root@box") })
			if tc.typed != "" {
				tt.Type(tc.typed)
				shell.out <- tc.typed // as the shell echoes it
				waitFor(t, tt, "echo", func() bool { return strings.Contains(c.s.Term.ScreenText(), "rm -rf") })
			}
			a.cmdProbe = func(context.Context, *conn) (bool, error) { return tc.idle, tc.err }
			shell.take()
			a.goPathFavorite(c, "/srv/it's $(here)")
			a.goPathFavorite(c, "/again") // while the first one asks
			waitFor(t, tt, "asked", func() bool { return !c.changingDir && !c.tv.snippetSending })
			if tc.want == "" {
				if got := shell.take(); got != "" {
					t.Fatalf("typed %q", got)
				}
				return
			}
			var got string
			waitFor(t, tt, "the cd", func() bool { got += shell.take(); return len(got) >= len(tc.want) })
			if got != tc.want {
				t.Fatalf("typed %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPathFavoritesFromFiles(t *testing.T) {
	a, tt, fc, root := filesPane(t)
	m := locales.In("en")
	write(t, filepath.Join(root, "srv", "app", "x"), "x")
	home := fc.fs.remote.dir
	app := sftpsvc.RemoteJoin(home, "srv", "app")
	paths := func() []string {
		h, _ := a.store.Get(fc.host.ID)
		var out []string
		for _, f := range h.PathFavorites {
			out = append(out, f.Path)
		}
		return out
	}

	// Added and taken out again; one kept under "~" is the same folder.
	if !a.togglePathFavorite(fc, app, m) || !slices.Equal(paths(), []string{app}) {
		t.Fatalf("added: %q", paths())
	}
	if a.togglePathFavorite(fc, app, m) || len(paths()) != 0 {
		t.Fatalf("taken out: %q", paths())
	}
	if err := a.store.AddPathFavorite(fc.host.ID, assets.PathFavorite{Path: "~/srv/app"}); err != nil {
		t.Fatal(err)
	}
	if a.togglePathFavorite(fc, app, m) || len(paths()) != 0 {
		t.Fatalf("taken out under ~: %q", paths())
	}

	// Clicked twice in a row, the star is no double click on the path, nor
	// the sidebar's arrow one on the host.
	a.goTo(fc, true, app)
	waitFor(t, tt, "listed", func() bool { return fc.fs.remote.dir == app })
	n := len(a.conns)
	for _, label := range []string{m.PathFavoriteAddHere(), m.PathFavoriteRemoveHere(), m.PathFavoriteAddHere(), m.PathFavoritesHide(), m.PathFavoritesShow()} {
		mustClick(t, tt, label)
		tt.Frame()
	}
	if !slices.Equal(paths(), []string{app}) || fc.fs.remote.typing || len(a.conns) != n || !*a.section(pathSection(fc.host.ID)) {
		t.Fatalf("clicked: %q, typing %v, %d panes", paths(), fc.fs.remote.typing, len(a.conns))
	}
	a.goTo(fc, true, home)
	waitFor(t, tt, "back home", func() bool { return fc.fs.remote.dir == home })

	// The pane goes to one, and a new pane opens on one.
	a.goPathFavorite(fc, "~/srv/app")
	waitFor(t, tt, "gone there", func() bool { return fc.fs.remote.dir == app })
	id, err := a.openPathFiles(fc.host.ID, "~/srv/app")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, "opened there", func() bool { return a.conns[id].fs.remote.client != nil })
	if got := a.conns[id].fs.remote.dir; got != app {
		t.Fatalf("opened on %q", got)
	}
	// One gone since opens the home folder, and says so.
	id, err = a.openPathFiles(fc.host.ID, "/nowhere/at/all")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, "opened at home", func() bool { return a.conns[id].fs.remote.client != nil })
	if s := &a.conns[id].fs.remote; s.dir != home || s.err == "" {
		t.Fatalf("opened on %q, error %q", s.dir, s.err)
	}

	// A temporary host and a container keep none.
	if a.canFavorite(&conn{kind: fc.kind, host: assets.Host{ID: tempPrefix + "1"}}, app) ||
		a.canFavorite(&conn{kind: fc.kind, host: fc.host, dockerTarget: &dockerTarget{}}, app) {
		t.Error("path favorites for a temporary host or a container")
	}
}

// A terminal opened on a path favorite changes to it, not to the host's
// own folder nor its tmux session.
func TestPathFavoriteTerminal(t *testing.T) {
	srv, shell := startScript(t, "root@box:~# ")
	a, tt := newTestApp(t)
	h := addHost(t, a, srv, "box", "secret")
	a.known.Add(srv.Addr, srv.HostKey.PublicKey())
	h.TerminalDir, h.Tmux = "/other", "work"
	if _, err := a.store.Update(h); err != nil {
		t.Fatal(err)
	}
	a.openPathFavorite(h.ID, "~/www")
	var got string
	waitFor(t, tt, "the cd", func() bool { got += shell.take(); return strings.Contains(got, "\r") })
	if got != " cd ~/'www'\r" {
		t.Fatalf("typed %q", got)
	}
	// With the host's terminal focused, the next one changes that.
	c := a.focused()
	a.cmdProbe = func(context.Context, *conn) (bool, error) { return true, nil }
	n := len(a.conns)
	a.openPathFavorite(h.ID, "/srv")
	got = ""
	waitFor(t, tt, "the next cd", func() bool { got += shell.take(); return strings.Contains(got, "\r") })
	if got != " cd '/srv'\r" || len(a.conns) != n || a.focused() != c {
		t.Fatalf("typed %q in %d panes", got, len(a.conns))
	}
}

func TestPathFavoritesEditor(t *testing.T) {
	a, _ := newTestApp(t)
	m := locales.In("en")
	h, err := a.store.Add(assets.Host{Name: "box", Address: "box.test", User: "u", PathFavorites: []assets.PathFavorite{{Path: "/a"}, {Name: "B", Path: "/b"}, {Path: "/c"}}})
	if err != nil {
		t.Fatal(err)
	}
	a.managePathFavorites(h.ID)
	f := a.form
	if !f.pathsOpen || len(f.paths) != 3 {
		t.Fatalf("editor shows %d rows, open %v", len(f.paths), f.pathsOpen)
	}
	ids := []int{f.paths[0].id, f.paths[1].id, f.paths[2].id}
	f.movePath(ids[2], ids[0], false) // c a b
	f.movePath(ids[0], ids[1], true)  // c b a
	f.movePath(ids[1], ids[1], true)
	f.removePath(ids[2]) // b a
	f.addPath("", "")
	f.addPath(" New ", " ~/n/ ")
	if !a.SaveForm(m) {
		t.Fatal(f.err)
	}
	want := []assets.PathFavorite{{Name: "B", Path: "/b"}, {Path: "/a"}, {Name: "New", Path: "~/n"}}
	if h, _ = a.store.Get(h.ID); !slices.Equal(h.PathFavorites, want) {
		t.Fatalf("saved %+v", h.PathFavorites)
	}
	for text, row := range map[string][2]string{m.PathFavoriteInvalid(): {"x", "relative"}, m.PathFavoriteDuplicate(): {"x", "/a/"}} {
		a.openEditor(&h)
		a.form.addPath(row[0], row[1])
		if a.SaveForm(m) || a.form.err != text {
			t.Errorf("row %q: %q, want %q", row, a.form.err, text)
		}
	}
	a.form, a.editing = nil, false
}

// Path favorites folded in the sidebar stay so after a restart, while the
// host has some.
func TestPathFavoritesFoldPersists(t *testing.T) {
	dir := t.TempDir()
	a := startSidebarTestApp(t, dir)
	var ids []string
	for _, fs := range [][]assets.PathFavorite{{{Path: "/a"}}, nil} {
		h, err := a.store.Add(assets.Host{Address: "box.test", User: "u", PathFavorites: fs})
		if err != nil {
			t.Fatal(err)
		}
		*a.section(pathSection(h.ID)) = false
		ids = append(ids, h.ID)
	}
	a.Close()
	if _, err := os.Stat(a.layoutPath()); err != nil {
		t.Fatal(err)
	}
	if got := readSidebarLayout(t, a).Sections; !maps.Equal(got, map[string]bool{pathSection(ids[0]): false}) {
		t.Fatalf("saved %v", got)
	}
	a = startSidebarTestApp(t, dir)
	if *a.section(pathSection(ids[0])) || !*a.section(pathSection(ids[1])) {
		t.Fatal("fold not restored")
	}
}
