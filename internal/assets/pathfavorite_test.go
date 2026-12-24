package assets

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCleanFavoritePath(t *testing.T) {
	for in, want := range map[string]string{
		"/": "/", "/srv//app/": "/srv/app", "/srv/it's a $(dir) ": "/srv/it's a $(dir) ",
		"~": "~", "~/": "~", "~//www/": "~/www", "~/../other": "~/../other",
	} {
		if got, ok := CleanFavoritePath(in); !ok || got != want {
			t.Errorf("CleanFavoritePath(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "srv/app", "~root/x", "/srv\rrm -rf /", "/a\nb", "/a\x00", "/a\x1b[201~", "/a\u0085b", "/\xff", "/" + strings.Repeat("a", 5000)} {
		if got, ok := CleanFavoritePath(in); ok {
			t.Errorf("CleanFavoritePath(%q) took %q", in, got)
		}
	}
}

func TestHostPathFavorites(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hosts.json")
	s, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.Add(Host{Address: "a", User: "u", PathFavorites: []PathFavorite{{Name: " App\n", Path: "/srv//app/"}, {}, {Path: "~/www/"}}})
	want := []PathFavorite{{Name: "App", Path: "/srv/app"}, {Path: "~/www"}}
	if err != nil || !slices.Equal(h.PathFavorites, want) {
		t.Fatalf("added %+v, %v", h.PathFavorites, err)
	}
	if want[0].Label() != "App" || want[1].Label() != "www" || (PathFavorite{Path: "/"}).Label() != "/" {
		t.Error("labels")
	}

	// Another path goes last; one there already keeps its name.
	before, _ := s.Get(h.ID)
	for _, p := range []string{"/var/log", "/srv/app/"} {
		if err := s.AddPathFavorite(h.ID, PathFavorite{Path: p}); err != nil {
			t.Fatal(err)
		}
	}
	want = append(want, PathFavorite{Path: "/var/log"})
	if got, _ := s.Get(h.ID); !slices.Equal(got.PathFavorites, want) {
		t.Fatalf("after adding: %+v", got.PathFavorites)
	}
	if err := s.RemovePathFavorite(h.ID, "/srv/app"); err != nil {
		t.Fatal(err)
	}
	if len(before.PathFavorites) != 2 || before.PathFavorites[0].Path != "/srv/app" {
		t.Fatalf("a host handed out changed: %+v", before.PathFavorites)
	}
	// Saved, in order.
	re, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := re.Get(h.ID); !slices.Equal(got.PathFavorites, want[1:]) {
		t.Fatalf("reopened with %+v", got.PathFavorites)
	}

	// What cannot be kept is refused, and nothing changes.
	many := make([]PathFavorite, PathFavoritesMax+1)
	for i := range many {
		many[i].Path = "/" + strings.Repeat("d", i+1)
	}
	for reason, fs := range map[string][]PathFavorite{
		"invalid": {{Name: "no path"}}, "taken": {{Path: "/a"}, {Name: "again", Path: "/a/"}}, "too many": many,
	} {
		bad, _ := s.Get(h.ID)
		bad.PathFavorites = fs
		var fe *FieldError
		if _, err := s.Update(bad); !errors.As(err, &fe) || fe.Field != "pathFavorites" || fe.Reason != reason {
			t.Errorf("%s: %v", reason, err)
		}
	}
	if err := s.AddPathFavorite(h.ID, PathFavorite{Path: "relative"}); err == nil {
		t.Error("a relative path was kept")
	}
	if err := s.AddPathFavorite("none", PathFavorite{Path: "/a"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown host: %v", err)
	}
	if got, _ := s.Get(h.ID); !slices.Equal(got.PathFavorites, want[1:]) {
		t.Fatalf("a refused change was kept: %+v", got.PathFavorites)
	}

	// They go with a backup's snapshot, and not with another protocol.
	to, err := Open(filepath.Join(t.TempDir(), "hosts.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := to.Restore(s.Snapshot()); err != nil {
		t.Fatal(err)
	}
	got, _ := to.Get(h.ID)
	if !slices.Equal(got.PathFavorites, want[1:]) {
		t.Fatalf("restored %+v", got.PathFavorites)
	}
	got.Protocol = ProtoTelnet
	if got.Normalize(); got.PathFavorites != nil {
		t.Error("a Telnet host keeps path favorites")
	}
}
