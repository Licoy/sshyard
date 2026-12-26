package app

import (
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// crumb is a folder of the path a side's breadcrumbs show: its name and
// its path. The first is the root, whose name is its path.
type crumb struct{ name, path string }

// crumbsOf are the folders of dir from its root, on the server (remote)
// or this computer.
func crumbsOf(dir string, remote bool) []crumb {
	if dir == "" {
		return nil
	}
	if remote {
		dir = path.Clean(dir)
		var out []crumb
		p := ""
		if strings.HasPrefix(dir, "/") {
			out, p = append(out, crumb{"/", "/"}), "/"
		}
		for _, part := range strings.Split(dir, "/") {
			if part == "" {
				continue
			}
			p = path.Join(p, part)
			if len(out) == 0 {
				p = part + "/" // a root of its own, as "C:/"
			}
			out = append(out, crumb{part, p})
		}
		return out
	}
	dir = filepath.Clean(dir)
	vol := filepath.VolumeName(dir)
	root := vol + string(filepath.Separator)
	out := []crumb{{root, root}}
	p := root
	for _, part := range strings.Split(dir[len(vol):], string(filepath.Separator)) {
		if part == "" {
			continue
		}
		p = filepath.Join(p, part)
		out = append(out, crumb{part, p})
	}
	return out
}

// crumbFit is which of crumbs, as wide as widths, show in room: all when
// they fit, else the root, the folders nearest the end that fit and the
// end, with the folders between them (hidden) behind an ellipsis, as
// wide as more. room 0 (not laid out yet) shows all.
func crumbFit(widths []float32, room, more float32) (shown []int, hidden []int) {
	n := len(widths)
	var total float32
	for _, w := range widths {
		total += w
	}
	if room <= 0 || total <= room || n <= 2 {
		for i := range n {
			shown = append(shown, i)
		}
		return shown, nil
	}
	budget := room - widths[0] - widths[n-1] - more
	first := n - 1
	for first > 1 && budget >= widths[first-1] {
		first--
		budget -= widths[first]
	}
	shown = []int{0, -1}
	for i := first; i < n; i++ {
		shown = append(shown, i)
	}
	for i := 1; i < first; i++ {
		hidden = append(hidden, i)
	}
	return shown, hidden
}

// The breadcrumbs' measures: the room around a crumb's text, the
// chevron after it, the root's icon, the ellipsis and the max width of
// the Windows drive switcher label.
const (
	crumbPad       = 8
	crumbChevron   = 16
	crumbIcon      = 12
	driveCrumbMaxW = 140
)

// crumbsBar is the path of a side's folder, between its header and its
// rows: each folder a crumb that goes to it, the folder shown last.
// Resting the pointer on a crumb shows what its folder holds, to go to;
// folders that do not fit hide behind an ellipsis, which shows them the
// same way. Its text and icons are as large as the files zoom says, as
// the rows are.
func (a *App) crumbsBar(cn *conn, remote bool, tok theme.Tokens, m locales.Messages) {
	fs := cn.fs
	sd := fs.side(remote)
	localDrives := !remote && supportsLocalDrives()
	atDrives := func() bool { return !remote && fs.local.drivesView }
	key := "lcrumbs"
	if remote {
		key = "rcrumbs"
	}
	// What the bar is made of, but for the room it has.
	type made struct {
		typing, drives bool
		dir            string
		zoom           float32
	}
	anew(func() made {
		v := made{typing: sd.typing, zoom: a.settings.FilesScale()}
		if !v.typing {
			v.drives, v.dir = atDrives(), sd.dir
		}
		return v
	}, func(v made) {
		if v.typing {
			a.pathField(cn, remote, v.zoom, m)
			return
		}
		z := v.zoom
		cs := crumbsOf(v.dir, remote)
		if len(cs) == 0 && !v.drives {
			return
		}
		bar := ui.Row().Key(key).Style(s.NoShrink(true), s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Padding(0, 2), s.Height(22*z)).
			Role(ui.RoleGroup).Label(m.CrumbsLabel())
		// A double click beside the crumbs types a path, as the button does.
		onDoubleClick(bar, part(sd.startTyping))
		bar.Children(func() {
			if v.drives {
				a.driveCrumb(cn, tok, m, "", true, z)
			} else {
				a.crumbRow(cn, remote, cs, bar, key, localDrives, z, tok, m)
			}
			IconButton{Icon: icons.Edit, Label: m.TypePath(), Size: Tiny}.Show(sd.startTyping)
		})
	})
}

// crumbRow is the folders cs in the breadcrumbs bar of a side, under key,
// then how many entries are chosen and the star of a server's folder.
func (a *App) crumbRow(cn *conn, remote bool, cs []crumb, bar ui.Element, key string, localDrives bool, z float32, tok theme.Tokens, m locales.Messages) {
	fs := cn.fs
	sd := fs.side(remote)
	rootIcon := icons.LocalDisk
	if remote {
		rootIcon = icons.Host
	}
	star := func() bool { return remote && hasPaths(cn) }
	icon := crumbIcon * z
	chevron := crumbChevron - crumbIcon + crumbIcon*z
	widths := make([]float32, len(cs))
	for i, cr := range cs {
		w := icon
		switch {
		case i == 0 && localDrives:
			w = icon + 3 + min(textWidth(driveCrumbLabel(sd.dir, false, m), s.FontSize(theme.Footnote*z)), driveCrumbMaxW*z) + 3 + icon
		case i > 0:
			w = textWidth(shownName(cr.name), s.FontSize(theme.Footnote*z))
		}
		widths[i] = w + crumbPad + chevron
	}
	fit := func() (shown, hidden []int) {
		room := bar.Size().Get().Width - 4 - crumbTypeButton
		if star() {
			room -= crumbTypeButton
		}
		if n := sd.chosen.Len(); n > 1 {
			room -= textWidth(m.ItemsSelected(n), s.FontSize(theme.Caption*z)) + theme.Space(3)
		}
		return crumbFit(widths, room, icon+crumbPad+chevron)
	}
	menuKey := "crumb:" + strconv.Itoa(cn.id) + ":" + key + ":"
	rows(func() []int { shown, _ := fit(); return shown }, func(k, i int) {
		if k > 0 {
			ui.Icon(icons.Submenu.SVG).Style(s.NoShrink(true), s.Margin(0, 2), s.TextColor(tok.TextMuted), s.Width(12*z), s.Height(12*z))
		}
		if i < 0 {
			el := crumbButton(tok, "crumbmore", m.CrumbsHidden(), icons.More, false, false, z)
			a.crumbMenu(fs, el, menuKey+"\x00more", func() []menuEntry {
				_, hidden := fit()
				out := make([]menuEntry, len(hidden))
				for j, h := range hidden {
					p := cs[h].path
					out[j] = fileMenuEntry(cs[h].name, true)
					out[j].Do = func() { a.goTo(cn, remote, p) }
				}
				return out
			})
			return
		}
		cr, last := cs[i], i == len(cs)-1
		if i == 0 && localDrives {
			a.driveCrumb(cn, tok, m, cr.path, last, z)
			return
		}
		var ic *icons.Icon
		name := shownName(cr.name)
		if i == 0 {
			ic, name = rootIcon, cr.path
		}
		el := crumbButton(tok, "crumb:"+strconv.Itoa(i), name, ic, last, i > 0, z)
		el.OnClick(part(func() {
			fs.crumbHold, a.menu = menuKey+cr.path, dropMenu{}
			if !last {
				a.goTo(cn, remote, cr.path)
			}
		}))
		next := ""
		if !last {
			next = cs[i+1].name
		}
		a.crumbMenu(fs, el, menuKey+cr.path, func() []menuEntry { return a.crumbEntries(cn, remote, cr.path, next, m) })
	})
	ui.Spacer()
	show(func() bool { return sd.chosen.Len() > 1 }, func() {
		ui.Text(val(func() string { return m.ItemsSelected(sd.chosen.Len()) })).Style(s.TextColor(tok.TextMuted), s.SingleLine(true), s.NoShrink(true), s.MarginStart(theme.Space(3)), s.FontSize(theme.Caption*z))
	})
	show(star, func() {
		a.pathStar(cn, m)
	})
}

// driveCrumb draws the Windows local drive switcher in place of the root
// crumb, as large as z, and opens the drive drop-down menu on click.
func (a *App) driveCrumb(cn *conn, tok theme.Tokens, m locales.Messages, curRoot string, last bool, z float32) {
	l := &cn.fs.local
	key := driveMenuKey(cn)
	open := func() bool { return a.menu.key == key }
	lbl := func() string { return driveCrumbLabel(l.dir, l.drivesView, m) }
	ic := func() *icons.Icon { return l.driveCrumbIcon(curRoot) }
	a.dropDown(key, driveCrumbButton(tok, "crumb:0", lbl, m.SwitchDrive(), ic, last, open, z), func() []menuEntry { return a.driveMenuEntries(cn, m) })
	when(open, func() { a.refreshLocalDrives(l, false) })
}

// crumbLook is how a crumb is lit under the pointer: last, the folder
// shown, is in the text's color.
func crumbLook(tok theme.Tokens, last bool) s.Attr {
	fg := tok.TextMuted
	if last {
		fg = tok.Text
	}
	return s.Of(s.Padding(2, 4), s.Radius(theme.RadiusSmall), s.Align(s.Center), s.MinWidth(0), s.Cursor(s.CursorPointer), s.TextColor(fg),
		s.Hover(s.Background(tok.Text.Alpha(0.08)), s.TextColor(tok.Text)), s.Pressed(s.Background(tok.Text.Alpha(0.14)), s.TextColor(tok.Text)))
}

// crumbText is the text of a crumb, bold in the last.
func crumbText(last bool, z float32) s.Attr {
	if last {
		return s.Of(s.FontSize(theme.Footnote*z), s.SingleLine(true), s.FontWeight(600))
	}
	return s.Of(s.FontSize(theme.Footnote*z), s.SingleLine(true))
}

// driveCrumbButton renders a crumb pill with a drive type icon, a compact
// label ("C:" or "This PC") and a small drop-down chevron, as large as z.
func driveCrumbButton(tok theme.Tokens, key string, label func() string, tip string, ic func() *icons.Icon, last bool, open func() bool, z float32) ui.Element {
	size := s.Of(s.Width(crumbIcon*z), s.Height(crumbIcon*z), s.NoShrink(true))
	return ui.ButtonBase().Key(key).Label(tip).Tooltip(tip).Style(crumbLook(tok, last), s.Gap(3), s.NoShrink(true), s.Dynamic(val(func() s.Attr {
		if open() {
			return s.Of(s.Background(tok.Text.Alpha(0.08)), s.TextColor(tok.Text))
		}
		return s.Of()
	}))).Children(func() {
		ui.Icon(val(func() *ui.SVG { return ic().SVG })).Style(size)
		ui.Text(val(label)).Style(crumbText(last, z), s.MaxWidth(driveCrumbMaxW*z))
		ui.Icon(icons.Collapse.SVG).Style(size)
	})
}

// crumbTypeButton is the room the button that types a path takes, as the
// one that adds it to the path favorites does.
const crumbTypeButton = 20

// startTyping shows the side's path field on the folder shown.
func (sd *sideList) startTyping() {
	sd.typing, sd.typed, sd.typings = true, sd.dir, sd.typings+1
}

// pathField is the field a side's path is typed in, in place of its
// breadcrumbs: it opens on the folder shown, selected, so that a path
// pasted replaces it. Enter goes to the folder typed; Escape, or the
// focus leaving, gives the breadcrumbs back. Its text is as large as z.
func (a *App) pathField(cn *conn, remote bool, z float32, m locales.Messages) {
	sd := cn.fs.side(remote)
	key := "lpath"
	if remote {
		key = "rpath"
	}
	ui.Row().Key(key).Style(s.MinHeight(22*z), s.NoShrink(true), s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Padding(0, 2)).Children(func() {
		leave := func() { sd.typing = false }
		in := formTextInput(&sd.typed).Placeholder(m.PathPlaceholder()).OnSubmit(func() { a.goToTyped(cn, remote, sd.typed) })
		in.Label(m.CrumbsLabel()).Style(s.FontSize(theme.Footnote*z), s.Grow(1), s.MinWidth(0))
		in.OnShortcut(0, ui.KeyEscape, part(leave))
		in.OnFocusLeave(part(func() {
			leave()
			changes.Changed()
		}))
		again := sd.typeHold.key == any(sd.typings) // the zoom made it anew
		sd.typeHold.apply(sd.typings, in.AutoFocus())
		if !again {
			in.SetTextSelection(0, utf8.RuneCountInString(sd.typed))
		}
	})
}

// goToTyped goes to the folder typed in a side's path field, and gives
// the breadcrumbs back.
func (a *App) goToTyped(cn *conn, remote bool, typed string) {
	sd := cn.fs.side(remote)
	sd.typing = false
	home := a.localHome()
	if remote {
		home = cn.fs.remote.home
	}
	if dir := typedPath(typed, sd.dir, home, remote); dir != "" && (dir != sd.dir || (!remote && cn.fs.local.drivesView)) {
		a.goTo(cn, remote, dir)
	}
}

// typedPath is the folder a path typed on a side names: from the root,
// from home with "~", or else from the folder dir. Quotes round a pasted
// path go; on the server, backslashes are slashes. "" is none.
func typedPath(typed, dir, home string, remote bool) string {
	p := strings.TrimSpace(typed)
	if len(p) >= 2 && (p[0] == '"' || p[0] == '\'') && p[len(p)-1] == p[0] {
		p = strings.TrimSpace(p[1 : len(p)-1])
	}
	if p == "" {
		return ""
	}
	if !remote {
		if supportsLocalDrives() {
			if root, ok := sftpsvc.ExpandWindowsDriveShorthand(p); ok {
				return root
			}
		}
		switch {
		case p == "~":
			p = home
		case strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~"+string(filepath.Separator)):
			p = filepath.Join(home, p[2:])
		case !filepath.IsAbs(p):
			if dir == "" {
				return ""
			}
			p = filepath.Join(dir, p)
		}
		return filepath.Clean(p)
	}
	p = strings.ReplaceAll(p, "\\", "/")
	if home == "" {
		home = "/"
	}
	switch {
	case p == "~":
		p = home
	case strings.HasPrefix(p, "~/"):
		p = path.Join(home, p[2:])
	case strings.HasPrefix(p, "/") || len(p) >= 2 && p[1] == ':':
	default:
		p = path.Join(dir, p)
	}
	return path.Clean(p)
}

// crumbButton is a crumb: an icon, or the folder's name (named shows it,
// with the icon as its label), lit under the pointer, as large as z. The
// last, the folder shown, is in the text's color and bold.
func crumbButton(tok theme.Tokens, key, name string, ic *icons.Icon, last, named bool, z float32) ui.Element {
	return ui.ButtonBase().Key(key).Label(name).Style(crumbLook(tok, last), s.NoShrink(!last)).Children(func() {
		if ic != nil && !named {
			ui.Icon(ic.SVG).Style(s.Width(crumbIcon*z), s.Height(crumbIcon*z))
			return
		}
		ui.Text(name).Style(crumbText(last, z), s.Shrink(1), s.MinWidth(0))
	})
}

// crumbRest is how long the pointer rests on a crumb before its menu
// shows, crumbLinger how long the menu stays after the pointer leaves the
// crumb and the menu.
const (
	crumbRest   = 350 * time.Millisecond
	crumbLinger = 300 * time.Millisecond
)

// crumbMenu shows the menu of a crumb el under key, from entries, while
// the pointer is on el or on the menu: once it rests on el (at once when
// another crumb's menu shows), until a moment after it leaves both, a
// press outside, Escape or a choice. A crumb clicked shows no menu until
// the pointer leaves it.
func (a *App) crumbMenu(fs *filesState, el ui.Element, key string, entries func() []menuEntry) {
	c := ui.Current()
	hovered := hoverOf(el)
	over := ui.NewSignal(false) // the pointer is on the menu
	ui.PopoverBase(el, a.menuOpen(key), part2(func(panel ui.Element) {
		panel.OnHover(over.Set).Style(s.MaxWidth(menuMaxWidth))
		ui.OnCleanup(func() { over.Set(false) })
		a.crumbPanel(panel, entries)
	}), ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 4})
	always(func() {
		now, was := c.Now(), a.menu.key
		switch {
		case !hovered():
			if fs.crumbHover == key {
				fs.crumbHover = ""
			}
			if fs.crumbHold == key {
				fs.crumbHold = ""
			}
		case was == key || fs.crumbHold == key:
		case strings.HasPrefix(was, "crumb:"):
			a.openCrumb(fs, key)
		case was == "":
			if fs.crumbHover != key {
				fs.crumbHover, fs.crumbSince = key, now
			}
			if wait := crumbRest - now.Sub(fs.crumbSince); wait > 0 {
				a.wake(wait)
			} else {
				a.openCrumb(fs, key)
			}
		}
		if a.menu.key == key {
			switch {
			case hovered() || over.Get():
				fs.crumbLeft = time.Time{}
			case fs.crumbLeft.IsZero():
				fs.crumbLeft = now
				a.wake(crumbLinger)
			case now.Sub(fs.crumbLeft) >= crumbLinger:
				a.menu, fs.crumbLeft = dropMenu{}, time.Time{}
			default:
				a.wake(crumbLinger - now.Sub(fs.crumbLeft))
			}
		}
		if a.menu.key != was {
			changes.Changed()
		}
	}, func() { hovered(); over.Get() })
	ui.OnCleanup(part(func() {
		if a.menu.key == key {
			a.menu = dropMenu{}
		}
	}))
}

// crumbPanel lays out the menu of a crumb, which leaves the keys where
// they are: a menu of its own rather than menuPanel's.
func (a *App) crumbPanel(panel ui.Element, entries func() []menuEntry) {
	tok := currentTokens()
	menuLook(panel, tok, menuWidth)
	gutterScroll(ui.ScrollView().Style(s.MaxHeight(menuHeight), s.Width(s.Fill))).Children(func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			anew(func() string { return menuShape(entries()) }, func(string) {
				for _, e := range ui.Untrack(entries) {
					if e.Sep {
						ui.Box().Style(s.Height(1), s.Margin(4, 8), s.Background(tok.Line))
						continue
					}
					row := ui.ButtonBase().KeepFocus()
					menuRowLook(row, tok, e, false)
					row.OnClick(part(func() {
						a.menu = dropMenu{}
						if e.Do != nil {
							e.Do()
						}
					}))
				}
			})
		})
	})
}

// openCrumb shows the menu of a crumb, listing its folder anew. It takes
// no focus, so the keys stay where they are.
func (a *App) openCrumb(fs *filesState, key string) {
	a.menu = dropMenu{key: key}
	fs.peek, fs.crumbLeft = peekList{}, time.Time{}
}

// peekList is a folder listed for a crumb's menu, on one side.
type peekList struct {
	remote  bool
	dir     string
	entries []sftpsvc.Entry
	err     string
	loading bool
}

// crumbShown is how many entries a crumb's menu shows.
const crumbShown = 300

// crumbEntries are the menu of the crumb of the folder dir on a side:
// what it holds, folders first, the one the path goes on into (next)
// checked. A folder goes there; a file goes to dir and is chosen there.
func (a *App) crumbEntries(cn *conn, remote bool, dir, next string, m locales.Messages) []menuEntry {
	fs := cn.fs
	sd := fs.side(remote)
	es, failed, loading := sd.entries, "", false
	if dir != sd.dir {
		pk := &fs.peek
		if pk.dir != dir || pk.remote != remote {
			a.peekAt(cn, remote, dir)
		}
		es, failed, loading = visibleEntries(pk.entries, sd.showHidden), pk.err, pk.loading
	}
	switch {
	case loading:
		return []menuEntry{{Label: m.Loading(), Disabled: true}}
	case failed != "":
		return []menuEntry{{Icon: icons.Warning, Label: securityText(m, failed), Disabled: true}}
	case len(es) == 0:
		return []menuEntry{{Label: m.Empty(), Disabled: true}}
	}
	out := make([]menuEntry, 0, min(len(es), crumbShown+1))
	for i, e := range es {
		if i == crumbShown {
			out = append(out, menuEntry{Label: m.SkippedMore(strconv.Itoa(len(es) - i)), Disabled: true})
			break
		}
		p, name := sidePath(remote, dir, e.Name), e.Name
		en := fileMenuEntry(name, e.IsDir)
		en.Checked = e.IsDir && name == next
		if e.IsDir {
			en.Do = func() { a.goTo(cn, remote, p) }
		} else {
			en.Do = func() { a.reveal(cn, remote, dir, name) }
		}
		out = append(out, en)
	}
	return out
}

// reveal goes to the folder dir of a side and chooses name there.
func (a *App) reveal(cn *conn, remote bool, dir, name string) {
	sd := cn.fs.side(remote)
	sd.reveal = name
	if dir == sd.dir {
		sd.show(dir, sd.listed)
		return
	}
	a.goTo(cn, remote, dir)
}

// peekAt lists the folder dir of a side for a crumb's menu: the local
// side at once, the remote side off the UI thread.
func (a *App) peekAt(cn *conn, remote bool, dir string) {
	fs := cn.fs
	if !remote {
		es, err := sftpsvc.ListLocal(dir)
		fs.peek = peekList{dir: dir, entries: es, err: errString(err)}
		return
	}
	c := fs.remote.client
	if c == nil {
		fs.peek = peekList{remote: true, dir: dir, err: errNotConnected.Error()}
		return
	}
	fs.peek = peekList{remote: true, dir: dir, loading: true}
	go func() {
		es, err := c.List(dir)
		a.post(func() {
			if pk := &fs.peek; pk.remote && pk.dir == dir {
				*pk = peekList{remote: true, dir: dir, entries: es, err: errString(err)}
			}
		})
	}()
}
