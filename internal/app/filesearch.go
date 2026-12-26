package app

import (
	"context"
	"errors"
	"path/filepath"

	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The scopes of a side's search: under the folder shown, or the whole
// disk.
const (
	searchHere = iota
	searchWhole
)

// searchSettle is how long typing rests before what is typed is
// searched for; Enter searches at once.
const searchSettle = 400 * time.Millisecond

// fileSearch is a side's search, shown in place of its rows: what is
// typed and where, and what it found, which comes in as it is found.
type fileSearch struct {
	query string
	scope int
	// opens keys the field, hold focuses it as it opens.
	opens int
	hold  focusHold
	// seen is the query of the last frame, typedAt when it changed.
	seen    string
	typedAt time.Time
	// ran, root and client are what the results are of: the query
	// searched for, the folder searched under and, on the server, the
	// SFTP client searched on.
	ran     string
	root    string
	client  *sftpsvc.Client
	results []sftpsvc.Match
	// running is the search under way, stopped one stopped before it was
	// done, capped one that stopped at sftpsvc.SearchLimit.
	running, stopped, capped bool
	err                      string
	cancel                   context.CancelFunc
	// gen counts the searches started, so that what an older one finds
	// late is dropped.
	gen int
	// sel is the path of the match chosen, "" for none.
	sel string
}

// toggleSearch opens the side's search, or closes it.
func (sd *sideList) toggleSearch() {
	if sd.search != nil {
		sd.closeSearch()
		return
	}
	sd.searches++
	sd.search = &fileSearch{opens: sd.searches}
}

// closeSearch stops the side's search and gives its rows back, with the
// keys.
func (sd *sideList) closeSearch() {
	if sd.search == nil {
		return
	}
	sd.search.stop()
	sd.search, sd.refocus = nil, true
}

// stop ends the search under way; what it found stays.
func (sr *fileSearch) stop() {
	if sr.cancel != nil {
		sr.cancel()
		sr.cancel = nil
	}
	sr.gen++
	sr.running = false
}

// clear stops the search and forgets what it found.
func (sr *fileSearch) clear() {
	sr.stop()
	sr.ran, sr.root, sr.client, sr.results = "", "", nil, nil
	sr.stopped, sr.capped, sr.err, sr.sel = false, false, "", ""
}

// due says whether q, typed, is to be searched for under root on client
// now (submit is Enter), or else how long until typing has rested: a
// new query once typing rests, the same one again under another folder
// or on another client (reconnected) at once.
func (sr *fileSearch) due(now time.Time, q, root string, client *sftpsvc.Client, submit bool) (bool, time.Duration) {
	switch {
	case q == "" || root == "":
		return false, 0
	case q == sr.ran:
		return submit || root != sr.root || client != sr.client, 0
	case submit:
		return true, 0
	}
	if wait := searchSettle - now.Sub(sr.typedAt); wait > 0 {
		return false, wait
	}
	return true, 0
}

// searchRoot is the folder a side's search goes under: the folder dir
// shown, or the root of its disk, which on a server is "/" (its drives,
// on Windows).
func searchRoot(remote bool, dir string, whole bool) string {
	switch {
	case dir == "" || !whole:
		return dir
	case remote:
		return "/"
	}
	if v := filepath.VolumeName(dir); v != "" {
		return v + string(filepath.Separator)
	}
	return string(filepath.Separator)
}

// searchPlace is where a search found an entry, its folder dir, as its
// row shows it: under the folder searched (root) from "./", the whole
// path on a whole disk.
func searchPlace(remote bool, root, dir string, whole bool) string {
	if whole {
		return dir
	}
	sep := "/"
	rel := ""
	if remote {
		rel = strings.TrimPrefix(strings.TrimPrefix(dir, root), "/")
		if dir != root && !strings.HasPrefix(dir, strings.TrimSuffix(root, "/")+"/") {
			return dir
		}
	} else {
		sep = string(filepath.Separator)
		r, err := filepath.Rel(root, dir)
		if err != nil || strings.HasPrefix(r, "..") {
			return dir
		}
		if r != "." {
			rel = r
		}
	}
	return "." + sep + rel
}

// searchUpdate starts the side's search as what is typed, its scope,
// the folder shown or the client calls for, and stops it while the
// server is not connected.
func (a *App) searchUpdate(cn *conn, remote bool, sr *fileSearch, submit bool) {
	c := ui.Current()
	sd := cn.fs.side(remote)
	now := c.Now()
	if sr.query != sr.seen {
		sr.seen, sr.typedAt = sr.query, now
	}
	var client *sftpsvc.Client
	if remote {
		if client = cn.fs.remote.client; client == nil {
			if sr.running {
				sr.stop()
			}
			return
		}
	}
	q := strings.TrimSpace(sr.query)
	if q == "" {
		if sr.ran != "" || sr.running {
			sr.clear()
		}
		return
	}
	root := searchRoot(remote, sd.dir, sr.scope == searchWhole)
	start, wait := sr.due(now, q, root, client, submit)
	if wait > 0 {
		a.wake(wait)
	}
	if start {
		a.startSearch(cn, remote, sr, q, root, client)
	}
}

// startSearch searches for q under root, on client on the server, off
// the UI thread, stopping the search before it. What it finds comes in
// as it is found, a frame's worth at a time.
func (a *App) startSearch(cn *conn, remote bool, sr *fileSearch, q, root string, client *sftpsvc.Client) {
	sr.clear()
	ctx, cancel := context.WithCancel(context.Background())
	sr.ran, sr.root, sr.client, sr.running, sr.cancel = q, root, client, true, cancel
	gen := sr.gen
	opt := sftpsvc.SearchOptions{HideHidden: !cn.fs.side(remote).showHidden}
	var mu sync.Mutex
	var found []sftpsvc.Match
	posted := false
	flush := func() {
		mu.Lock()
		got := found
		found, posted = nil, false
		mu.Unlock()
		if sr.gen == gen {
			sr.results = append(sr.results, got...)
		}
	}
	add := func(mt sftpsvc.Match) {
		mu.Lock()
		found = append(found, mt)
		post := !posted
		posted = true
		mu.Unlock()
		if post {
			a.post(flush)
		}
	}
	go func() {
		var capped bool
		var err error
		if remote {
			capped, err = client.Search(ctx, root, q, sftpsvc.SearchLimit, add, opt)
		} else {
			capped, err = sftpsvc.SearchLocal(ctx, root, q, sftpsvc.SearchLimit, add, opt)
		}
		cancel()
		a.post(func() {
			flush()
			if sr.gen != gen {
				return // stopped, or a newer search took its place
			}
			sr.running, sr.capped, sr.cancel = false, capped, nil
			if err != nil && !errors.Is(err, context.Canceled) {
				sr.err = err.Error()
			}
		})
	}()
}

// openMatch opens an entry a search found, as a double click or Enter
// does: the search closes, and a folder lists; a file's folder lists,
// with the file chosen.
func (a *App) openMatch(cn *conn, remote bool, mt sftpsvc.Match) {
	sd := cn.fs.side(remote)
	sd.closeSearch()
	if mt.Entry.IsDir {
		a.goTo(cn, remote, sidePath(remote, mt.Dir, mt.Entry.Name))
		return
	}
	a.reveal(cn, remote, mt.Dir, mt.Entry.Name)
}

// matchEntries are the context menu of an entry a search found.
func (a *App) matchEntries(cn *conn, remote bool, mt sftpsvc.Match, m locales.Messages) []menuEntry {
	fs := cn.fs
	e, p := mt.Entry, sidePath(remote, mt.Dir, mt.Entry.Name)
	off := fs.remote.client == nil
	var out []menuEntry
	if e.IsDir {
		out = append(out, menuEntry{Icon: icons.OpenFile, Label: m.OpenFolder(), Do: func() { a.openMatch(cn, remote, mt) }})
		if remote && hasPaths(cn) {
			out = append(out, a.pathEntry(cn, p, m))
		}
	}
	out = append(out, menuEntry{Icon: icons.Folder, Label: m.FileSearchShowInFolder(), Do: func() {
		fs.side(remote).closeSearch()
		a.reveal(cn, remote, mt.Dir, e.Name)
	}})
	if !e.IsDir {
		out = append(out, menuEntry{Icon: icons.EditFile, Label: m.EditInEditor(), Disabled: remote && off, Do: func() { a.editFile(cn, remote, p, e.Size, false) }},
			a.extEditEntry(cn, remote, p, e.Size, remote && off, m))
	}
	if remote {
		label := m.Download()
		if !a.settings.FilesDual || fs.local.drivesView {
			label = m.DownloadTo()
		}
		out = append(out, menuEntry{Icon: icons.Download, Label: label, Disabled: off, Do: func() { a.downloadTo(cn, []string{p}, m) }})
	} else {
		out = append(out, menuEntry{Icon: icons.Upload, Label: m.Upload(), Disabled: off, Do: func() { a.Upload(cn, []string{p}, fs.remote.dir) }})
	}
	return append(out, menuSep,
		menuEntry{Icon: icons.CopyPath, Label: m.CopyPath(), Do: func() { a.svc.WriteClipboard(p) }})
}

// searchView is a side's search in place of its rows: the field, the
// scope with how the search goes, and what it found, each row its icon,
// its name and where it is. Escape, or the close button, gives the rows
// back.
func (a *App) searchView(cn *conn, remote bool, tok theme.Tokens, m locales.Messages) {
	sd := cn.fs.side(remote)
	key := "lsearch"
	if remote {
		key = "rsearch"
	}
	box := ui.Column().Key(key).Style(s.Gap(2), s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
	box.OnShortcut(0, ui.KeyEscape, part(sd.closeSearch))
	box.Children(func() {
		anew(func() *fileSearch { return sd.search }, func(sr *fileSearch) {
			if sr != nil {
				a.searchBody(cn, remote, sr, key, tok, m)
			}
		})
	})
}

// searchBody is what searchView shows of the search sr, under key.
func (a *App) searchBody(cn *conn, remote bool, sr *fileSearch, key string, tok theme.Tokens, m locales.Messages) {
	sd := cn.fs.side(remote)
	ui.Row().Key(key+":bar").Style(s.Gap(4), s.MinHeight(26), s.NoShrink(true), s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Padding(0, 2)).Children(func() {
		in := formTextInput(&sr.query).Placeholder(m.FileSearchPlaceholder()).OnSubmit(part(func() { a.searchUpdate(cn, remote, sr, true) }))
		in.Label(m.FileSearchLabel()).Style(s.FontSize(theme.Footnote), s.Grow(1), s.MinWidth(0))
		sr.hold.apply(sr.opens, in.AutoFocus())
		IconButton{Icon: icons.Close, Label: m.FileSearchClose(), Size: Small}.Show(sd.closeSearch)
	})
	always(func() {
		if sd.search == sr {
			a.searchUpdate(cn, remote, sr, false)
		}
	})
	ui.Row().Key(key+":status").Style(s.Gap(6), s.MinHeight(24), s.NoShrink(true), s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Padding(0, 2)).Children(func() {
		formSegmented(&sr.scope, false, m.FileSearchHere(), m.FileSearchWholeDisk()).Label(m.FileSearchScope()).Style(s.NoShrink(true))
		searching := func() bool { return sr.err == "" && strings.TrimSpace(sr.query) != "" && sr.running }
		text := val(func() string {
			n := len(sr.results)
			switch {
			case sr.err != "":
				return m.ErrGeneric(securityText(m, sr.err))
			case strings.TrimSpace(sr.query) == "":
				return m.FileSearchHint()
			case sr.running:
				return m.FileSearchSearching(n)
			case sr.ran == "":
				return ""
			case sr.capped:
				return m.FileSearchCapped(n)
			case sr.stopped:
				return m.FileSearchStopped(n)
			case n == 0:
				return m.FileSearchNone()
			}
			return m.FileSearchFound(n)
		})
		show(searching, func() { ui.Spinner() })
		ui.Text(text).Style(s.FontSize(theme.Caption), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Dynamic(val(func() s.Attr {
			if sr.err != "" {
				return s.TextColor(tok.Danger)
			}
			return s.TextColor(tok.TextMuted)
		}))).Tooltip(text)
		show(func() bool { return sr.running }, func() {
			IconButton{Icon: icons.Stop, Label: m.FileSearchStop(), Size: Small}.Show(func() {
				sr.stop()
				sr.stopped = true
			})
		})
	})
	at := func(mt sftpsvc.Match) string { return sidePath(remote, mt.Dir, mt.Entry.Name) }
	a.denseTable(cn.fs, key, func(_, zoom func() float32) {
		z := zoom()
		run := here()
		list := ui.List(val(func() []sftpsvc.Match { return sr.results }), at, func(mt sftpsvc.Match, r ui.ListRow) {
			run(func() {
				p := at(mt)
				choose := func(ui.Point) {
					sr.sel = p
					changes.Changed()
				}
				ui.Row().Style(s.Gap(6), s.Padding(0, 6), s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.MinHeight(22*z)).OnMenuPress(choose).Children(func() {
					fileImage(entryIcon(mt.Entry), 14*z)
					ui.Text(mt.Entry.Name).Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
					ui.Text(val(func() string { return searchPlace(remote, sr.root, mt.Dir, sr.scope == searchWhole) })).Style(s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.FontSize(theme.Caption*z), s.Dynamic(val(func() s.Attr {
						if sr.sel == p {
							return s.TextColor(tok.AccentText) // readable on the choice
						}
						return s.TextColor(tok.TextMuted)
					})))
				})
			})
		}).Select(bind(&sr.sel)).KeepAccent().RowLabel(func(mt sftpsvc.Match) string { return mt.Entry.Name }).OnActivate(partOf(func(mt sftpsvc.Match) { a.openMatch(cn, remote, mt) }))
		list.Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Label(m.FileSearchResults())
		a.rowsMenu(list.Element, list.Element, list.ContentHeight, func() { sr.sel = "" }, func() {}, func() []menuEntry {
			i := slices.IndexFunc(sr.results, func(mt sftpsvc.Match) bool { return at(mt) == sr.sel })
			if i < 0 {
				return nil
			}
			return a.matchEntries(cn, remote, sr.results[i], m)
		})
	})
}
