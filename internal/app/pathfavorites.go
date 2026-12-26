package app

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A host's path favorites (Host.PathFavorites) are folders of its server to
// go back to: from the status bar and the sidebar, in the focused pane or a
// new one. They are kept in the host's editor, and the Files panes add the
// folder they show, or one of its rows. Only an SSH host has them, for the
// folders of the server itself: not a container's.

// hasPaths reports whether cn is a terminal or Files pane on the folders of
// an SSH server, which path favorites name.
func hasPaths(cn *conn) bool {
	return cn != nil && (cn.kind == layout.Terminal || cn.kind == layout.Files) &&
		hasSSH(cn.host) && !cn.container && cn.dockerTarget == nil
}

// paneDir is the server folder cn is in, "" when it is not known.
func paneDir(cn *conn) string {
	if cn.fs != nil {
		return cn.fs.remote.dir
	}
	return cn.cwd
}

// homeOf is the home folder on the server of host id, as a Files pane on
// it found, "" when none did.
func (a *App) homeOf(id string) string {
	for _, cn := range a.conns {
		if cn.host.ID == id && cn.fs != nil && hasPaths(cn) && cn.fs.remote.home != "" {
			return cn.fs.remote.home
		}
	}
	return ""
}

// favoritePath is the folder a path favorite's path names, "~" under home
// when that is known.
func favoritePath(p, home string) string {
	if home == "" || !strings.HasPrefix(p, "~") {
		return p
	}
	return remoteStart(home, p)
}

// pathFavoriteAt is the path favorite of h for the folder dir.
func pathFavoriteAt(h assets.Host, dir, home string) (assets.PathFavorite, bool) {
	i := slices.IndexFunc(h.PathFavorites, func(f assets.PathFavorite) bool {
		return dir != "" && favoritePath(f.Path, home) == dir
	})
	if i < 0 {
		return assets.PathFavorite{}, false
	}
	return h.PathFavorites[i], true
}

// togglePathFavorite adds the server folder dir to the path favorites of
// cn's host, or takes it out, and reports whether it is one then.
func (a *App) togglePathFavorite(cn *conn, dir string, m locales.Messages) bool {
	h := a.liveHost(cn.host)
	f, on := pathFavoriteAt(h, dir, a.homeOf(h.ID))
	var err error
	if on {
		err = a.store.RemovePathFavorite(h.ID, f.Path)
	} else {
		err = a.store.AddPathFavorite(h.ID, assets.PathFavorite{Path: dir})
	}
	if err != nil {
		a.toastError(fieldError(m, err))
		return on
	}
	return !on
}

// canFavorite reports whether the folder dir can be a path favorite of
// cn's host: a saved one.
func (a *App) canFavorite(cn *conn, dir string) bool {
	_, ok := assets.CleanFavoritePath(dir)
	return ok && hasPaths(cn) && !isTemp(cn.host.ID)
}

// goPathFavorite takes the pane cn to the folder p of its server: a Files
// pane lists it, a terminal's shell changes to it (cdTerminal).
func (a *App) goPathFavorite(cn *conn, p string) {
	if !hasPaths(cn) {
		return
	}
	if cn.fs == nil {
		a.cdTerminal(cn, p)
		return
	}
	s := &cn.fs.remote
	if s.client == nil {
		return
	}
	if s.search != nil {
		s.closeSearch()
	}
	s.typing = false
	a.goTo(cn, true, remoteStart(s.home, p))
	a.focusReq = cn.id
}

// cdMove is what a terminal is given to change to a folder.
type cdMove int

const (
	cdRefuse cdMove = iota // nothing: what it would reach is not an empty prompt
	cdBusy                 // nothing: a program runs
	cdFill                 // the command, for the user to run
	cdRun                  // the command, run
)

// cdMoveFor is what a terminal is given whose cursor's line is line: the
// command runs only where the server says that the shell waits at its
// prompt (idle, known) and nothing is typed there. Anything else typed on
// the line would run with it, and a program would read it as its input.
func cdMoveFor(idle, known bool, line lineState) cdMove {
	switch {
	case known && !idle:
		return cdBusy
	case known && line == lineEmpty:
		return cdRun
	case known && line == lineUnclear, line == lineEmpty:
		return cdFill
	}
	return cdRefuse
}

// cdProbeTimeout bounds asking the server whether the shell is idle.
const cdProbeTimeout = 3 * time.Second

// cdTerminal changes the shell of the terminal cn to the folder p, as
// cdMoveFor allows once the server told what the shell does.
func (a *App) cdTerminal(cn *conn, p string) {
	if err := inputReady(cn); err != nil {
		a.snippetSendResult(err)
		return
	}
	p, ok := assets.CleanFavoritePath(p)
	if !ok || cn.changingDir {
		return
	}
	cn.changingDir = true
	connects := cn.s.Status().Connects
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), cdProbeTimeout)
		idle, err := a.probeCmdIdle(ctx, cn)
		cancel()
		a.post(func() {
			cn.changingDir = false
			if a.conns[cn.id] != cn || cn.s.Status().Connects != connects {
				return
			}
			a.typeCd(cn, p, cdMoveFor(idle, err == nil, cn.tv.suggest.lineState(cn.s.Term)))
		})
	}()
}

// typeCd gives the terminal cn the command changing to p, as move says, and
// tells the user when it did not run.
func (a *App) typeCd(cn *conn, p string, move cdMove) {
	if move == cdRun && strings.Contains(p, `\`) {
		move = cdFill // fish reads a quoted backslash otherwise
	}
	if move == cdRun || move == cdFill {
		text := " " + session.CdCommand(p)
		err := a.writeInputTo(cn, func() (string, error) { return text, nil }, move == cdRun, func(err error) {
			if err != nil {
				a.snippetSendResult(err)
			}
		})
		if err != nil {
			a.snippetSendResult(err)
			return
		}
		if move == cdRun {
			cn.tv.suggest.reset(cn.s.Term)
			return
		}
		cn.tv.suggest.pasted(cn.s.Term, text)
	}
	a.toast(func(m locales.Messages) ui.Toast {
		switch move {
		case cdFill:
			return ui.Toast{Title: m.PathFavoriteFilled()}
		case cdBusy:
			return ui.Toast{Title: m.PathFavoriteBusy(), Type: "warning"}
		}
		return ui.Toast{Title: m.PathFavoriteNotAtPrompt(), Type: "warning"}
	})
}

// pathPane is the focused pane when it can be taken to a folder of host
// id's server now, else nil.
func (a *App) pathPane(id string) *conn {
	cn := a.focused()
	if !hasPaths(cn) || cn.host.ID != id || cn.s == nil || cn.s.Status().State != session.Connected {
		return nil
	}
	if cn.fs != nil && cn.fs.remote.client == nil {
		return nil
	}
	return cn
}

// openPathFavorite goes to the folder p of host id: in the focused pane
// when it is on the host, else in a new terminal.
func (a *App) openPathFavorite(id, p string) {
	if cn := a.pathPane(id); cn != nil {
		a.page = pageWorkspace
		a.goPathFavorite(cn, p)
		return
	}
	a.openPathTerminal(id, p)
}

// openPathTerminal opens a terminal to host id in a new tab, in the folder
// p of its server.
func (a *App) openPathTerminal(id, p string) (int, error) {
	return a.openIn(id, layout.Terminal, openAt{}, nil, p)
}

// openPathFiles opens a Files pane on host id in a new tab, on the folder p
// of its server.
func (a *App) openPathFiles(id, p string) (int, error) {
	c, err := a.makeConn(id, layout.Files, 0)
	if err != nil {
		return 0, err
	}
	c.fs.remote.start = p
	a.place(c, openAt{})
	return c.id, nil
}

// managePathFavorites opens the editor of host id at its path favorites.
func (a *App) managePathFavorites(id string) {
	h, ok := a.store.Get(id)
	if !ok {
		return
	}
	a.editPaths = id
	a.openEditor(&h)
}

// statusPath is the status bar's folder of the focused pane, which opens
// the menu of its host's path favorites.
func (a *App) statusPath(m locales.Messages, tok theme.Tokens, cn *conn) {
	dir := func() string { return paneDir(cn) }
	content := func(text func() string, fg func() style.Color) {
		col := style.TextColor(val(fg))
		ui.Icon(icons.Folder.SVG).Style(style.Width(12), style.Height(12), style.NoShrink(true), col)
		ui.Text(val(text)).Style(style.FontSize(theme.Caption), col, style.SingleLine(true), style.Shrink(1))
	}
	show(func() bool { return !hasPaths(cn) }, func() {
		show(func() bool { return cn.kind == layout.Terminal && dir() != "" }, func() {
			ui.Row().Style(style.Gap(4), style.Shrink(1), style.MinWidth(0), style.Align(style.Center)).Label(m.StatusWorkingDir()).Tooltip(val(dir)).
				Children(func() { content(dir, func() style.Color { return tok.TextMuted }) })
		})
	}, func() {
		text := func() string { return cmp.Or(dir(), m.PathFavorites()) }
		const key = "pathfavs"
		open := func() bool { return a.menu.key == key }
		b := ui.ButtonBase().Label(m.PathFavorites()).Tooltip(val(text)).Style(style.Gap(4), style.Shrink(1), style.MinWidth(0), style.Align(style.Center), style.Padding(2, 5), style.Margin(0, -5), style.Radius(theme.RadiusSmall), style.Cursor(style.CursorPointer),
			style.Background(val(func() style.Color {
				if open() {
					return tok.Text.Alpha(0.08)
				}
				return style.Transparent
			})), style.Hover(style.Background(tok.Text.Alpha(0.08))), style.Pressed(style.Background(tok.Text.Alpha(0.14))))
		over := hoverOf(b)
		fg := func() style.Color {
			if over() || open() {
				return tok.Text
			}
			return tok.TextMuted
		}
		b.Children(func() {
			content(text, fg)
			ui.Icon(icons.Collapse.SVG).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(val(fg)))
		})
		a.dropDown(key, b, func() []menuEntry { return a.pathEntries(cn, m) })
	})
}

// pathEntries are the menu of the path favorites of cn's host, which take
// cn to them.
func (a *App) pathEntries(cn *conn, m locales.Messages) []menuEntry {
	h := a.liveHost(cn.host)
	home, dir := a.homeOf(h.ID), paneDir(cn)
	here, on := pathFavoriteAt(h, dir, home)
	var out []menuEntry
	for _, f := range h.PathFavorites {
		e := menuEntry{Icon: icons.Folder, Label: f.Label(), Checked: on && f == here, Do: func() { a.goPathFavorite(cn, f.Path) }}
		if f.Path != e.Label {
			e.Note = f.Path
		}
		out = append(out, e)
	}
	if len(out) == 0 {
		out = append(out, menuEntry{Icon: icons.Folder, Label: m.PathFavoritesEmpty(), Disabled: true})
	}
	toggle := menuEntry{Icon: icons.Star, Label: m.PathFavoriteAddHere(), Disabled: !a.canFavorite(cn, dir), Do: func() { a.togglePathFavorite(cn, dir, m) }}
	if on {
		toggle.Icon, toggle.Label = icons.StarOn, m.PathFavoriteRemoveHere()
	}
	if isTemp(h.ID) {
		toggle.Note = m.PathFavoriteSaveHost()
	}
	return append(out, menuSep, toggle,
		menuEntry{Icon: icons.Edit, Label: m.PathFavoritesManage(), Disabled: isTemp(h.ID), Do: func() { a.managePathFavorites(h.ID) }})
}

// pathStar is the button of a Files pane's breadcrumbs that adds the
// server folder shown to the path favorites, or takes it out.
func (a *App) pathStar(cn *conn, m locales.Messages) {
	dir := func() string { return cn.fs.remote.dir }
	on := func() bool { _, v := pathFavoriteAt(a.liveHost(cn.host), dir(), cn.fs.remote.home); return v }
	label := func() string {
		label := m.PathFavoriteAddHere()
		switch {
		case on():
			label = m.PathFavoriteRemoveHere()
		case isTemp(cn.host.ID):
			label = m.PathFavoriteSaveHost()
		}
		return label
	}
	liveIconButton(func() IconButton {
		return IconButton{Icon: icons.Star, On: icons.StarOn, Label: label(), Active: on(), Toggle: true, Disabled: !a.canFavorite(cn, dir()), Size: Tiny}
	}, func() {
		a.togglePathFavorite(cn, dir(), m)
	})
}

// pathEntry is the entry of a Files pane's menus that adds the server
// folder dir, one of its rows, to the path favorites, or takes it out.
func (a *App) pathEntry(cn *conn, dir string, m locales.Messages) menuEntry {
	e := menuEntry{Icon: icons.Star, Label: m.PathFavoriteAdd(), Disabled: !a.canFavorite(cn, dir)}
	if _, on := pathFavoriteAt(a.liveHost(cn.host), dir, cn.fs.remote.home); on {
		e.Icon, e.Label = icons.StarOn, m.PathFavoriteRemove()
	}
	if isTemp(cn.host.ID) {
		e.Note = m.PathFavoriteSaveHost()
	}
	e.Do = func() {
		if a.togglePathFavorite(cn, dir, m) {
			name := path.Base(dir)
			a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.PathFavoriteAdded(name), Type: "success"} })
		}
	}
	return e
}

// pathSection is the key of the section holding whether the path favorites
// of host id show in the sidebar.
func pathSection(id string) string { return "p:" + id }

// hostPaths are the path favorites of the sidebar host h, below it: a
// double click goes there (openPathFavorite).
func (a *App) hostPaths(m locales.Messages, tok theme.Tokens, h assets.Host, prefix string) {
	if len(h.PathFavorites) == 0 {
		return
	}
	show(func() bool { return !a.multi.on && *a.section(pathSection(h.ID)) }, func() {
		for i, f := range h.PathFavorites {
			first, last := i == 0, i == len(h.PathFavorites)-1
			id := "path:" + prefix + h.ID + ":" + f.Path
			ui.Column().Key(id).Style(style.PaddingStart(groupIndent), style.NoShrink(true)).
				DrawOver(func(p *ui.Painter, r ui.Rect) { treeGuide(p, r, tok, theme.Space(2)+10, first, last) }).Children(func() {
				it := ui.SidebarItem(id, icons.Star.SVG, f.Label()).Key("item").Tooltip(f.Path).Description(f.Path)
				it.Style(style.Dynamic(val(func() style.Attr {
					if a.selected == id {
						return style.Of(style.Background(tok.Press), style.TextColor(tok.Text))
					}
					return style.Of()
				})))
				onDoubleClick(it, func() {
					a.openPathFavorite(h.ID, f.Path)
				})
				a.contextMenu(it, func() []menuEntry { return a.sidebarPathEntries(m, h, f) })
			})
		}
	})
}

// sidebarPathEntries are what can be done with the path favorite f of the
// sidebar host h.
func (a *App) sidebarPathEntries(m locales.Messages, h assets.Host, f assets.PathFavorite) []menuEntry {
	pane := a.pathPane(h.ID)
	return []menuEntry{
		{Icon: icons.Run, Label: m.PathFavoriteGo(), Disabled: pane == nil, Do: func() {
			a.page = pageWorkspace
			a.goPathFavorite(pane, f.Path)
		}},
		{Icon: icons.Terminal, Label: m.PathFavoriteTerminal(), Do: func() { a.openPathTerminal(h.ID, f.Path) }},
		{Icon: icons.Folder, Label: m.PathFavoriteFiles(), Do: func() { a.openPathFiles(h.ID, f.Path) }},
		menuSep,
		{Icon: icons.CopyPath, Label: m.CopyPath(), Do: func() { a.svc.WriteClipboard(f.Path) }},
		{Icon: icons.Edit, Label: m.PathFavoritesManage(), Do: func() { a.managePathFavorites(h.ID) }},
		{Icon: icons.StarOn, Label: m.PathFavoriteRemove(), Do: func() {
			if err := a.store.RemovePathFavorite(h.ID, f.Path); err != nil {
				a.toastError(fieldError(m, err))
			}
		}},
	}
}

// pathRow is a path favorite as the host editor edits it; id keys its
// fields as the rows move.
type pathRow struct {
	id         int
	name, path string
}

// pathForm is the host editor's path favorites, pathsOpen showing them;
// pathsShow scrolls to them once, for an editor opened to manage them.
type pathForm struct {
	paths                []*pathRow
	pathSeq              int
	pathsOpen, pathsShow bool
}

func (f *pathForm) loadPaths(fs []assets.PathFavorite) {
	for _, p := range fs {
		f.addPath(p.Name, p.Path)
	}
	f.pathsOpen = len(fs) > 0
}

func (f *pathForm) addPath(name, path string) {
	f.pathSeq++
	f.paths = append(f.paths, &pathRow{id: f.pathSeq, name: name, path: path})
}

func (f *pathForm) removePath(id int) {
	f.paths = slices.DeleteFunc(slices.Clone(f.paths), func(r *pathRow) bool { return r.id == id })
}

// movePath puts row id before or after row target.
func (f *pathForm) movePath(id, target int, after bool) {
	from := slices.IndexFunc(f.paths, func(r *pathRow) bool { return r.id == id })
	to := slices.IndexFunc(f.paths, func(r *pathRow) bool { return r.id == target })
	if from < 0 || to < 0 || from == to {
		return
	}
	if after {
		to++
	}
	f.paths = moveRows(f.paths, []int{from}, to)
}

// pathFavorites are the rows as the host keeps them, those left empty out.
func (f *pathForm) pathFavorites() []assets.PathFavorite {
	var out []assets.PathFavorite
	for _, r := range f.paths {
		if name, p := strings.TrimSpace(r.name), strings.TrimSpace(r.path); name != "" || p != "" {
			out = append(out, assets.PathFavorite{Name: name, Path: p})
		}
	}
	return out
}

// dragPath is a row dragged by its handle to another place in the editor f.
type dragPath struct {
	f  *hostForm
	id int
}

// pathFields are the editor's path favorites: a name and a path a row, the
// rows dragged into order by their handles.
func (a *App) pathFields(m locales.Messages, tok theme.Tokens, f *hostForm) {
	ui.Column().Style(style.Gap(6), style.Width(style.Fill), style.Margin(8, 0, 0, 0)).Children(func() {
		each(func() []*pathRow { return f.paths }, func(r *pathRow) int { return r.id }, func(r *pathRow) {
			el := ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Width(style.Fill))
			el.Children(func() {
				ui.Box().Key("drag").Style(style.Width(16), style.Height(24), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorGrab)).Label(m.PathFavoriteDrag()).Tooltip(m.PathFavoriteDrag()).
					Drag(dragPath{f, r.id}).Children(func() {
					ui.Icon(icons.DragHandle.SVG).Style(style.Width(14), style.Height(14), style.TextColor(tok.TextMuted))
				})
				hint := func() string {
					hint := m.FieldName()
					if p, ok := assets.CleanFavoritePath(strings.TrimSpace(r.path)); ok {
						hint = path.Base(p)
					}
					return hint
				}
				formTextInput(&r.name).Placeholder(val(hint)).Label(m.FieldName()).Style(style.Grow(2), style.Basis(0), style.MinWidth(0))
				formTextInput(&r.path).Placeholder("/srv/app").Label(m.PathFavoritePath()).Style(style.Grow(3), style.Basis(0), style.MinWidth(0))
				IconButton{Icon: icons.Close, Label: m.PathFavoriteRemove(), Size: Small}.Show(func() {
					f.removePath(r.id)
				})
			})
			dropZone(el, func(p *ui.Painter, b ui.Rect, d dragPath, at dropAt) {
				if d.f != f || d.id == r.id {
					return
				}
				if at.Down {
					b.Y += b.H + 2
				} else {
					b.Y -= 4
				}
				b.H = 2
				p.Fill(b, tok.Accent, 1)
			}, func(d dragPath, at dropAt) {
				if d.f == f {
					f.movePath(d.id, r.id, at.Down)
				}
			})
		})
		show(func() bool { return len(f.paths) < assets.PathFavoritesMax }, func() {
			ui.Row().Key("add").Children(func() {
				pill(m.PathFavoriteNewRow(), false, false, false, func() {
					f.addPath("", "")
				})
			})
		})
		ui.Text(m.PathFavoritesHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
	})
}
