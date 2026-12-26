package app

import (
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/fileicons"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// fileTree is the folders of an editor window: what is in the folder at
// its top, root, and in the folders opened inside it, listed as they
// open. Its rows are paths.
type fileTree struct {
	root string
	// open are the folders open, and sel the path chosen, "" for none.
	open *ui.Set[string]
	sel  string
	// dirs are the folders listed, or being listed, by path; ents what
	// they hold, by path.
	dirs map[string]*treeDir
	ents map[string]sftpsvc.Entry
	// want is the path to choose and scroll to once its row shows.
	want string
	// connects is the connection of the SFTP client it last listed with: a
	// new one lists again what shows.
	connects int
}

// treeDir is a folder of a tree: the paths in it once it is listed, and
// the listing under way, the last of which counts.
type treeDir struct {
	kids    []string
	loaded  bool
	loading bool
	lists   int
	err     string
}

// reset makes the tree start over at the folder root.
func (t *fileTree) reset(root string) {
	t.root, t.want, t.sel = root, "", ""
	t.dirs, t.ents = map[string]*treeDir{}, map[string]sftpsvc.Entry{}
	if t.open == nil {
		t.open = ui.NewSet[string]()
	}
	t.open.Clear()
}

// kids are the paths in the folder p, none for one not listed yet, and nil
// for a file.
func (t *fileTree) kids(p string) []string {
	if !t.ents[p].IsDir {
		return nil
	}
	if d := t.dirs[p]; d != nil && d.kids != nil {
		return d.kids
	}
	return []string{}
}

// rows are the paths showing, from the top.
func (t *fileTree) rows() []string {
	var out []string
	var walk func(kids []string)
	walk = func(kids []string) {
		for _, p := range kids {
			out = append(out, p)
			if t.open.Has(p) {
				walk(t.kids(p))
			}
		}
	}
	if d := t.dirs[t.root]; d != nil {
		walk(d.kids)
	}
	return out
}

// treeFill lists the folders of an editor window that show and were not
// listed yet.
func (a *App) treeFill(cn *conn) {
	t := &cn.ed.tree
	load := func(p string) bool {
		if d := t.dirs[p]; d != nil && (d.loaded || d.loading) {
			return false
		}
		a.treeLoad(cn, p)
		d := t.dirs[p]
		return d != nil && d.loaded
	}
	load(t.root)
	for more := true; more; {
		more = false
		for _, p := range t.rows() {
			if t.open.Has(p) && t.ents[p].IsDir && load(p) {
				more = true // what is in it may be open too
			}
		}
	}
}

// listed takes the listing of the folder dir, a path of a side.
func (t *fileTree) listed(remote bool, dir string, d *treeDir, es []sftpsvc.Entry, err error) {
	d.loaded, d.loading = true, false
	if err != nil {
		d.err = err.Error()
		return
	}
	kids := make([]string, len(es))
	for i, e := range es {
		kids[i] = sidePath(remote, dir, e.Name)
		t.ents[kids[i]] = e
	}
	for _, p := range d.kids {
		if !slices.Contains(kids, p) {
			t.forget(remote, p)
		}
	}
	d.kids, d.err = kids, ""
}

// forget forgets the path p, gone, and what was in it.
func (t *fileTree) forget(remote bool, p string) {
	for k := range t.ents {
		if inside(remote, p, k) {
			delete(t.ents, k)
		}
	}
	for k := range t.dirs {
		if inside(remote, p, k) {
			delete(t.dirs, k)
			t.open.Delete(k)
		}
	}
}

// inside reports whether p, a path of a side, is dir or in it.
func inside(remote bool, dir, p string) bool {
	if p == dir {
		return true
	}
	sep := "/"
	if !remote {
		sep = string(filepath.Separator)
	}
	return strings.HasPrefix(p, strings.TrimSuffix(dir, sep)+sep)
}

// treeLoad lists the folder dir of an editor window's folders: a local
// one at once, a remote one off the UI thread once connected.
func (a *App) treeLoad(cn *conn, dir string) {
	t := &cn.ed.tree
	d := t.dirs[dir]
	if d == nil {
		d = &treeDir{}
		t.dirs[dir] = d
	}
	if cn.ed.local {
		es, err := sftpsvc.ListLocal(dir)
		t.listed(false, dir, d, es, err)
		return
	}
	c := cn.fs.remote.client
	if c == nil {
		return // once connected
	}
	d.loading = true
	d.lists++
	n := d.lists
	go func() {
		es, err := c.List(dir)
		a.post(func() {
			if cn.ed == nil || t.dirs[dir] != d || d.lists != n {
				return // forgotten, or listed again since
			}
			t.listed(true, dir, d, es, err)
		})
	}()
}

// treeReload lists again the folders of an editor window that show: its
// top and those open, forgetting the others.
func (a *App) treeReload(cn *conn) {
	if !cn.ed.local && cn.fs.remote.openErr != nil {
		a.listAgain(cn, true)
		return
	}
	t := &cn.ed.tree
	for p := range t.dirs {
		if p != t.root && !t.open.Has(p) {
			delete(t.dirs, p)
		}
	}
	for _, p := range slices.Collect(maps.Keys(t.dirs)) {
		if t.dirs[p] != nil { // not forgotten as its folder was listed
			a.treeLoad(cn, p)
		}
	}
}

// treeUp makes the folder holding the top of an editor window's folders
// their top, with the old one open in it.
func (a *App) treeUp(cn *conn) {
	t := &cn.ed.tree
	up := sideDir(!cn.ed.local, t.root)
	if up == t.root {
		return
	}
	t.open.Add(t.root)
	t.root = up
	a.treeLoad(cn, up)
}

// treeReveal shows the path p in an editor window's folders, chosen: the
// folders holding it open, from the top, which becomes the folder of p
// when p is not in it.
func (a *App) treeReveal(cn *conn, p string) {
	t := &cn.ed.tree
	remote := !cn.ed.local
	dir := sideDir(remote, p)
	if !inside(remote, t.root, dir) {
		t.root = dir
	}
	for d := dir; d != t.root; {
		t.open.Add(d)
		up := sideDir(remote, d)
		if up == d {
			break
		}
		d = up
	}
	t.want = p
}

// treeOpen opens the entry at p of an editor window's folders, as a
// double click or Enter does: a folder opens or closes, an image shows
// in a tab, a file made for another app asks how to open it, and another
// file opens in a tab.
func (a *App) treeOpen(cn *conn, p string) {
	t := &cn.ed.tree
	e, ok := t.ents[p]
	remote := !cn.ed.local
	switch {
	case !ok:
	case e.IsDir && t.open.Has(p):
		t.open.Delete(p)
	case e.IsDir:
		t.open.Add(p)
	case remote && cn.fs.remote.client == nil:
	case isImage(e):
		a.openImageTab(cn, p, e.Size)
	case appFile(e.Name):
		a.askOpenWith(cn, &withAsk{remote: remote, path: p, size: e.Size})
	default:
		a.editFile(cn, remote, p, e.Size, false)
	}
}

// treeView is the folders of an editor window: the folder at the top
// with its buttons, and the tree of what is in it.
func (a *App) treeView(cn *conn, tok theme.Tokens, m locales.Messages) {
	ew, fs := cn.ed, cn.fs
	t := &ew.tree
	remote := !ew.local
	off := func() bool { return remote && fs.remote.client == nil }
	always(func() {
		if cn.ed != ew {
			return
		}
		if remote && !off() && t.connects != fs.remote.connects {
			t.connects = fs.remote.connects
			a.treeReload(cn)
		}
		a.treeFill(cn)
	})
	ui.Column().Key("edtree").Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
		acts := func() []barAction {
			var acts []barAction
			if len(fs.transfers.List()) > 0 {
				acts = append(acts, a.transfersAction(cn, m))
			}
			if len(fs.edits) > 0 {
				acts = append(acts, a.extEditsAction(cn, m))
			}
			return append(acts,
				barAction{Key: "treeup", Button: IconButton{Icon: icons.GoUp, Label: m.EditorUpFolder(), Size: Tiny, Disabled: off() || sideDir(remote, t.root) == t.root},
					Do: func() { a.treeUp(cn) }},
				barAction{Key: "treefile", Button: IconButton{Icon: icons.NewFile, Label: m.NewFileItem(), Size: Tiny, Disabled: off()},
					Do: func() { fs.ask, fs.askOpen = &nameAsk{kind: askNewFile, remote: remote, dir: t.root}, true }},
				barAction{Key: "treedir", Button: IconButton{Icon: icons.NewFolder, Label: m.NewFolderItem(), Size: Tiny, Disabled: off()},
					Do: func() { fs.ask, fs.askOpen = &nameAsk{kind: askMkdir, remote: remote, dir: t.root}, true }},
				barAction{Key: "treerefresh", Button: IconButton{Icon: icons.Refresh, Label: m.Refresh(), Size: Tiny, Disabled: off() && fs.remote.openErr == nil},
					Do: func() { a.treeReload(cn) }})
		}
		name := func() string { return shownName(sideBase(remote, t.root)) }
		bar := ui.Row().Key("edtreebar").Style(s.Height(32), s.NoShrink(true), s.Width(s.Fill), s.Padding(0, theme.Space(1), 0, theme.Space(3)), s.Gap(theme.Space(1)), s.Align(s.Center))
		reserve := func() float32 { return theme.Space(1) + theme.Space(3) + theme.Space(1) + titleRoom(name()) }
		bar.Children(func() {
			ui.Text(val(name)).Style(s.FontSize(theme.Footnote), s.FontWeight(600), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).Tooltip(val(func() string { return shownName(a.editorWhere(cn, t.root)) }))
			ui.Spacer()
			a.actionBar("edtree:"+strconv.Itoa(cn.id), func() float32 { return bar.Size().Get().Width }, reserve, theme.Space(1), acts, nil, m)
		})
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Width(s.Fill), s.Background(tok.Line))
		roots := func() []string {
			if top := t.dirs[t.root]; top != nil {
				return top.kids
			}
			return nil
		}
		run := here()
		ol := ui.Tree(val(roots), func(p string) string { return p }, t.kids, func(p string, r ui.TreeRow) {
			r.Element().OnMenuPress(func(ui.Point) {
				t.sel = p
				changes.Changed()
			})
			run(func() { a.treeRow(cn, p, tok, m) })
		}).Expanded(t.open).Select(bind(&t.sel)).OnActivate(partOf(func(p string) { a.treeOpen(cn, p) })).
			RowLabel(func(p string) string { return sideBase(remote, p) }).
			Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Label(m.EditorFolders())
		a.rowsMenu(ol.Element, ol.Element, ol.ContentHeight, func() { t.sel = "" }, func() {}, func() []menuEntry { return a.treeEntries(cn, t.sel, m) })
		onKeys(ol.Element, func(ev inputEvent) bool {
			is := func(mods ui.Modifiers, key ui.Key) bool { return ev.Mods == mods && ev.Key == key }
			e, ok := t.ents[t.sel]
			switch {
			case !ok || off():
				return false
			case is(0, ui.KeyF2):
				fs.ask, fs.askOpen = &nameAsk{kind: askRename, remote: remote, path: t.sel, value: e.Name}, true
			case is(deleteMods, deleteKey) || is(0, ui.KeyDelete):
				a.treeDelete(cn, t.sel)
			default:
				return false
			}
			return true
		})
		if remote {
			fileDrops(ol.Element, tok, func(files []string) {
				if !off() {
					a.Upload(cn, files, t.root)
				}
			})
		}
		always(func() {
			if t.want == "" {
				return
			}
			d := t.dirs[sideDir(remote, t.want)]
			if at := slices.Index(t.rows(), t.want); at >= 0 {
				t.sel, t.want = t.want, ""
				if first, last := ol.Visible(); at <= first || at >= last-1 {
					ol.ScrollTo(at, s.Center)
				}
			} else if d != nil && d.loaded && !d.loading {
				t.want = ""
			}
		})
		top := func() *treeDir { return t.dirs[t.root] }
		msg := func() string {
			switch {
			case top() != nil && top().err != "":
				return top().err
			case off() && fs.remote.err != "":
				return fs.remote.err
			}
			return ""
		}
		anew(func() int {
			switch {
			case off() && fs.remote.openErr != nil:
				return 1
			case msg() != "":
				return 2
			case top() == nil || !top().loaded:
				return 3
			case len(top().kids) == 0:
				return 4
			}
			return 0
		}, func(v int) {
			switch v {
			case 1: // a container that can't be opened
				title := func() string { v, _ := a.containerFilesText(cn, m, fs.remote.openErr); return v }
				detail := func() string { _, v := a.containerFilesText(cn, m, fs.remote.openErr); return v }
				ui.Text(val(title)).Style(s.FontSize(theme.Footnote), s.TextColor(tok.Danger), s.Padding(theme.Space(2), theme.Space(3)))
				show(func() bool { return detail() != "" }, func() {
					ui.Text(val(detail)).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted), s.Padding(0, theme.Space(3)))
				})
			case 2: // an error
				ui.Text(val(func() string { return m.ErrGeneric(securityText(m, msg())) })).Style(s.FontSize(theme.Footnote), s.TextColor(tok.Danger), s.Padding(theme.Space(2), theme.Space(3)))
			case 3: // being listed
				ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space(2), theme.Space(3))).Children(func() {
					ui.Spinner()
				})
			case 4: // nothing in it
				ui.Text(m.Empty()).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted), s.Padding(theme.Space(2), theme.Space(3)))
			}
		})
	})
}

// treeRow is the row of the path p in an editor window's folders: its
// icon and name, whether its tab is edited, whether it is being listed or
// could not be.
func (a *App) treeRow(cn *conn, p string, tok theme.Tokens, m locales.Messages) {
	ew := cn.ed
	t := &ew.tree
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space(2)), s.Align(s.Center)).Children(func() {
		anew(func() *fileicons.Icon { return entryIcon(t.ents[p]) }, func(v *fileicons.Icon) {
			fileImage(v, 16)
		})
		ui.Text(val(func() string { return shownName(t.ents[p].Name) })).Style(s.FontSize(theme.Footnote), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		ui.Spacer()
		anew(func() int {
			switch d := t.dirs[p]; {
			case d == nil || !t.open.Has(p):
			case d.loading && !d.loaded:
				return 1
			case d.err != "":
				return 2
			}
			return 0
		}, func(v int) {
			switch v {
			case 1: // being listed
				ui.Spinner().Style(s.Width(12), s.Height(12))
			case 2: // could not be
				ui.Icon(icons.Warning.SVG).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(tok.Warning)).Tooltip(val(func() string {
					if d := t.dirs[p]; d != nil && d.err != "" {
						return m.ErrGeneric(securityText(m, d.err))
					}
					return ""
				}))
			}
		})
		show(func() bool {
			return slices.ContainsFunc(ew.tabs, func(ed *editState) bool { return ed.path == p && ed.modified() })
		}, func() {
			dot(tok.Accent).Label(m.EditorModified())
		})
	})
}

// treeEntries are the context menu of the path p in an editor window's
// folders, "" for their top: what can be done to it, then in the folder
// it is, or is in.
func (a *App) treeEntries(cn *conn, p string, m locales.Messages) []menuEntry {
	ew := cn.ed
	if ew == nil {
		return nil
	}
	t := &ew.tree
	fs := cn.fs
	remote := !ew.local
	off := remote && fs.remote.client == nil
	dir := t.root
	e := t.ents[p]
	var out []menuEntry
	if p != "" {
		dir = sideDir(remote, p)
		if e.IsDir {
			dir = p
		} else {
			out = append(out,
				menuEntry{Icon: icons.EditFile, Label: m.EditorOpenFile(), Disabled: off, Do: func() { a.treeOpen(cn, p) }},
				menuEntry{Icon: icons.OpenWith, Label: m.OpenWithDefault(), Disabled: off || a.p.OpenPath == nil, Do: func() { a.openWith(cn, remote, p, e.Size, false, m) }},
				menuEntry{Icon: icons.OpenWithApp, Label: m.OpenWithApp(), Disabled: off || a.p.OpenWith == nil, Do: func() { a.openWith(cn, remote, p, e.Size, true, m) }},
				a.extEditEntry(cn, remote, p, e.Size, off, m))
		}
		if remote {
			out = append(out, menuEntry{Icon: icons.Download, Label: m.DownloadTo(), Disabled: off || a.p.PickFolder == nil, Do: func() { a.downloadTo(cn, []string{p}, m) }})
		}
		out = append(out, menuSep)
	}
	out = append(out,
		menuEntry{Icon: icons.NewFile, Label: m.NewFileItem(), Disabled: off, Do: func() {
			fs.ask, fs.askOpen = &nameAsk{kind: askNewFile, remote: remote, dir: dir}, true
		}},
		menuEntry{Icon: icons.NewFolder, Label: m.NewFolderItem(), Disabled: off, Do: func() {
			fs.ask, fs.askOpen = &nameAsk{kind: askMkdir, remote: remote, dir: dir}, true
		}})
	if remote {
		out = append(out,
			menuEntry{Icon: icons.Upload, Label: m.UploadFiles(), Disabled: off || a.p.PickFiles == nil, Do: func() { a.pickUpload(cn, dir, false, m) }},
			menuEntry{Icon: icons.UploadFolder, Label: m.UploadFolder(), Disabled: off || a.p.PickFolder == nil, Do: func() { a.pickUpload(cn, dir, true, m) }})
	}
	out = append(out, menuSep)
	if p != "" {
		out = append(out,
			menuEntry{Icon: icons.Rename, Label: m.RenameItem(), Key: ui.KeyF2, Disabled: off, Do: func() {
				fs.ask, fs.askOpen = &nameAsk{kind: askRename, remote: remote, path: p, value: e.Name}, true
			}},
			menuEntry{Icon: icons.CopyPath, Label: m.CopyPath(), Do: func() { a.svc.WriteClipboard(p) }},
			menuSep,
			menuEntry{Icon: icons.Delete, Label: m.DeleteItem(), Mods: deleteMods, Key: deleteKey, Danger: true, Disabled: off, Do: func() { a.treeDelete(cn, p) }},
			menuSep)
	}
	return append(out, menuEntry{Icon: icons.Refresh, Label: m.Refresh(), Disabled: off && fs.remote.openErr == nil, Do: func() { a.treeReload(cn) }})
}

// treeDelete asks to delete the entry at p of an editor window's folders.
func (a *App) treeDelete(cn *conn, p string) {
	e := cn.ed.tree.ents[p]
	cn.fs.del = &deleteAsk{remote: !cn.ed.local, paths: []string{p}, name: e.Name, isDir: e.IsDir}
	cn.fs.delOpen = true
}

// treeDeleted closes the tabs of the files at or in the paths deleted
// from an editor window's folders, but those with unsaved changes, which
// may still be saved again.
func (a *App) treeDeleted(cn *conn, paths []string) {
	remote := !cn.ed.local
	for _, ed := range slices.Clone(cn.ed.tabs) {
		for _, p := range paths {
			if inside(remote, p, ed.path) && !ed.modified() {
				a.dropTab(cn, ed)
				break
			}
		}
	}
}

// doTreeAsk does what the name dialog of an editor window asks, in its
// folders: a new file opens in a tab, and the tabs of what is renamed
// follow it.
func (a *App) doTreeAsk(cn *conn, ask *nameAsk) error {
	c := cn.fs.remote.client
	if ask.remote && c == nil {
		return errNotConnected
	}
	var p string
	var err error
	switch {
	case ask.kind == askMkdir && ask.remote:
		p, err = c.MkdirPath(ask.dir, ask.value)
	case ask.kind == askMkdir:
		p, err = sftpsvc.MkdirPathLocal(ask.dir, ask.value)
	case ask.kind == askNewFile && ask.remote:
		p, err = c.CreateFile(ask.dir, ask.value)
	case ask.kind == askNewFile:
		p, err = sftpsvc.CreateLocalFile(ask.dir, ask.value)
	case ask.kind == askRename && ask.remote:
		p, err = c.Rename(ask.path, ask.value)
	case ask.kind == askRename:
		p, err = sftpsvc.RenameLocal(ask.path, ask.value)
	default:
		err = errors.New("not in an editor window")
	}
	if err != nil {
		return err
	}
	if ask.kind == askRename {
		a.tabsRenamed(cn, ask.path, p)
	}
	a.treeReload(cn)
	a.treeReveal(cn, p)
	if ask.kind == askNewFile {
		a.editFile(cn, ask.remote, p, 0, true)
	}
	return nil
}

// tabsRenamed moves the tabs of the files at or in from, renamed to to,
// and the folders open there, along with it.
func (a *App) tabsRenamed(cn *conn, from, to string) {
	t := &cn.ed.tree
	remote := !cn.ed.local
	for _, ed := range cn.ed.tabs {
		if inside(remote, from, ed.path) {
			ed.path = to + strings.TrimPrefix(ed.path, from)
			ed.name = sideBase(remote, ed.path)
		}
	}
	for _, k := range t.open.Keys() {
		if inside(remote, from, k) {
			t.open.Delete(k)
			t.open.Add(to + strings.TrimPrefix(k, from))
		}
	}
	t.forget(remote, from)
}
