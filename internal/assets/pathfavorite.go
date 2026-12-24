package assets

import (
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// PathFavorite is a folder of an SSH host kept to go back to, as the user
// names it.
type PathFavorite struct {
	Name string `json:"name,omitempty"`
	// Path is absolute, or "~" or "~/…" under the login's home.
	Path string `json:"path"`
}

// PathFavoritesMax is how many path favorites a host keeps.
const PathFavoritesMax = 100

// The longest name, in characters, and path, in bytes, of a path favorite.
const (
	pathFavoriteNameMax = 100
	pathFavoritePathMax = 4096
)

// Label is the name shown for the favorite: its folder's without one.
func (f PathFavorite) Label() string {
	if f.Name != "" {
		return f.Name
	}
	return path.Base(f.Path)
}

// CleanFavoritePath is p as a path favorite keeps it, and false when it
// cannot be one: neither absolute nor under "~", too long, not UTF-8, or
// with a control character, which could run a command typed in a shell.
func CleanFavoritePath(p string) (string, bool) {
	if len(p) > pathFavoritePathMax || !utf8.ValidString(p) || strings.ContainsFunc(p, unicode.IsControl) {
		return "", false
	}
	switch {
	case path.IsAbs(p):
		return path.Clean(p), true
	case p == "~":
		return p, true
	case strings.HasPrefix(p, "~/"):
		rest := path.Clean(strings.TrimLeft(p[1:], "/"))
		if rest == "." {
			return "~", true
		}
		return "~/" + rest, true
	}
	return "", false
}

// normalizePathFavorites tidies the names and paths, and drops the entries
// with neither. A path that cannot be one stays for Validate.
func normalizePathFavorites(in []PathFavorite) []PathFavorite {
	var out []PathFavorite
	for _, f := range in {
		f.Name = strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, f.Name))
		if r := []rune(f.Name); len(r) > pathFavoriteNameMax {
			f.Name = strings.TrimSpace(string(r[:pathFavoriteNameMax]))
		}
		if p, ok := CleanFavoritePath(f.Path); ok {
			f.Path = p
		}
		if f.Name != "" || f.Path != "" {
			out = append(out, f)
		}
	}
	return out
}

func validatePathFavorites(fs []PathFavorite) error {
	if len(fs) > PathFavoritesMax {
		return &FieldError{"pathFavorites", "too many"}
	}
	seen := make(map[string]bool, len(fs))
	for _, f := range fs {
		if _, ok := CleanFavoritePath(f.Path); !ok {
			return &FieldError{"pathFavorites", "invalid"}
		}
		if seen[f.Path] {
			return &FieldError{"pathFavorites", "taken"}
		}
		seen[f.Path] = true
	}
	return nil
}

// AddPathFavorite keeps f last among the path favorites of host id. A path
// it has already stays as it is.
func (s *Store) AddPathFavorite(id string, f PathFavorite) error {
	return s.editPathFavorites(id, func(fs []PathFavorite) []PathFavorite {
		p, _ := CleanFavoritePath(f.Path)
		if slices.ContainsFunc(fs, func(g PathFavorite) bool { return g.Path == p }) {
			return fs
		}
		return append(fs, f)
	})
}

// RemovePathFavorite drops the path favorite of host id at path.
func (s *Store) RemovePathFavorite(id, path string) error {
	return s.editPathFavorites(id, func(fs []PathFavorite) []PathFavorite {
		return slices.DeleteFunc(fs, func(g PathFavorite) bool { return g.Path == path })
	})
}

// editPathFavorites saves what edit makes of a copy of the path favorites
// of host id: the slices handed out by List and Get stay as they were.
func (s *Store) editPathFavorites(id string, edit func([]PathFavorite) []PathFavorite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 {
		return ErrNotFound
	}
	if !s.hosts[i].SSH() {
		return &FieldError{"host", "not ssh"}
	}
	fs := normalizePathFavorites(edit(slices.Clone(s.hosts[i].PathFavorites)))
	if err := validatePathFavorites(fs); err != nil {
		return err
	}
	if slices.Equal(fs, s.hosts[i].PathFavorites) {
		return nil
	}
	return s.commit(func() { s.hosts[i].PathFavorites = fs })
}
