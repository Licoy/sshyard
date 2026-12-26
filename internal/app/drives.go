package app

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Local drive hooks so tests can exercise Windows drive navigation on any OS.
var (
	supportsLocalDrives = sftpsvc.SupportsLocalDrives
	localDrivesFast     = sftpsvc.LocalDrivesFast
	localDrivesDetail   = sftpsvc.LocalDrives
)

// driveCacheTTL is how long cached drive volume labels and free space are
// reused before the path bar dropdown refreshes them in the background.
const driveCacheTTL = 5 * time.Second

// The columns of the local "This PC" drives table, by ID.
const (
	colDriveSpace = "space"
	colDriveKind  = "kind"
)

var driveColumnWidths = map[string]float32{
	colDriveSpace: 145,
	colDriveKind:  110,
}

// driveIcon returns the Remix Icon representing a drive's type.
func driveIcon(k sftpsvc.DriveKind) *icons.Icon {
	switch k {
	case sftpsvc.DriveRemovable:
		return icons.RemovableDrive
	case sftpsvc.DriveRemote:
		return icons.NetworkDrive
	default:
		return icons.Disk
	}
}

// driveKindLabel returns the localized type name of a drive.
func driveKindLabel(k sftpsvc.DriveKind, m locales.Messages) string {
	switch k {
	case sftpsvc.DriveFixed:
		return m.DriveLocal()
	case sftpsvc.DriveRemovable:
		return m.DriveRemovable()
	case sftpsvc.DriveRemote:
		return m.DriveNetwork()
	case sftpsvc.DriveOptical:
		return m.DriveOptical()
	case sftpsvc.DriveRAM:
		return m.DriveRAM()
	default:
		return m.DriveUnknown()
	}
}

// driveTitle formats a drive for list rows and menus: "Windows (C:)" when a
// volume label is available, else "Local Disk (C:)".
func driveTitle(d sftpsvc.Drive, m locales.Messages) string {
	name := d.Name
	if name == "" {
		name = sftpsvc.DriveDisplayName(d.Root)
	}
	label := strings.TrimSpace(d.Label)
	if label == "" {
		label = driveKindLabel(d.Kind, m)
	}
	return shownName(label) + " (" + shownName(name) + ")"
}

// stopDrives cancels any in-flight background drive probe for this side.
func (l *localSide) stopDrives() {
	if l.driveCancel != nil {
		l.driveCancel()
		l.driveCancel = nil
	}
	l.driveSeq++
	l.drivesLoading = false
}

// localParentDir resolves the target of the local "Up One Folder" action.
// At a volume root on Windows, toDrives is true so the pane enters "This PC".
func localParentDir(dir string, hasDrives bool) (parent string, toDrives bool) {
	if dir == "" {
		return "", hasDrives
	}
	clean := filepath.Clean(dir)
	parent = filepath.Dir(clean)
	if parent == clean {
		if hasDrives {
			return "", true
		}
		return clean, false
	}
	return parent, false
}

// localUp navigates one folder up on the local side, or to "This PC" when at a
// Windows volume root.
func (a *App) localUp(l *localSide) {
	if l.drivesView {
		return
	}
	parent, toDrives := localParentDir(l.dir, supportsLocalDrives())
	if toDrives {
		a.openLocalDrives(l)
		return
	}
	a.listLocal(l, parent)
}

// refreshLocal reloads the current local folder, or re-enumerates local drives
// while in the "This PC" view.
func (a *App) refreshLocal(l *localSide) {
	if l.drivesView {
		a.refreshLocalDrives(l, true)
		return
	}
	a.listLocal(l, l.dir)
}

// openLocalDrives switches the local side to the Windows "This PC" drives view.
func (a *App) openLocalDrives(l *localSide) {
	if !supportsLocalDrives() {
		return
	}
	l.closeSearch()
	l.dropSizes()
	l.unchoose()
	l.entries = nil
	l.listed = nil
	l.dir = ""
	l.loaded = true
	l.drivesView = true
	l.driveSel = ""
	if l.listErr {
		l.err, l.listErr = "", false
	}
	a.refreshLocalDrives(l, true)
}

// refreshLocalDrives updates l.drives immediately via the fast kernel listing
// (merging cached labels/space to prevent flicker) and kicks off an async
// probe for labels and capacity when forced or stale.
func (a *App) refreshLocalDrives(l *localSide, force bool) {
	if !supportsLocalDrives() {
		return
	}
	fast := localDrivesFast()
	same := sameDriveSet(l.drives, fast)
	l.drives = sftpsvc.MergeDriveDetails(fast, l.drives)
	if !l.hasDrive(l.driveSel) {
		l.driveSel = ""
	}
	if !force && same && !l.drivesAt.IsZero() && time.Since(l.drivesAt) < driveCacheTTL {
		return
	}
	if l.drivesLoading && !force {
		return
	}
	if l.driveCancel != nil {
		l.driveCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.driveCancel = cancel
	l.driveSeq++
	l.drivesLoading = true
	seq := l.driveSeq
	probe := localDrivesDetail
	go func() {
		defer cancel()
		detailed := probe(ctx)
		a.post(func() {
			if l.driveSeq != seq {
				return
			}
			l.drivesLoading = false
			l.driveCancel = nil
			l.drivesAt = time.Now()
			if detailed != nil {
				l.drives = detailed
			}
			if !l.hasDrive(l.driveSel) {
				l.driveSel = ""
			}
		})
	}()
}

func sameDriveSet(a, b []sftpsvc.Drive) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !strings.EqualFold(a[i].Root, b[i].Root) || a[i].Kind != b[i].Kind {
			return false
		}
	}
	return true
}

// driveMenuEntries builds the path-bar dropdown menu listing all local drives
// plus a "This PC" entry at the bottom.
func (a *App) driveMenuEntries(cn *conn, m locales.Messages) []menuEntry {
	l := &cn.fs.local
	curRoot := ""
	if !l.drivesView && l.dir != "" {
		if cs := crumbsOf(l.dir, false); len(cs) > 0 {
			curRoot = cs[0].path
		}
	}
	var out []menuEntry
	if len(l.drives) == 0 {
		label := m.NoDrives()
		if l.drivesLoading {
			label = m.Loading()
		}
		out = append(out, menuEntry{Label: label, Disabled: true})
	} else {
		out = make([]menuEntry, 0, len(l.drives)+2)
		for _, d := range l.drives {
			root := d.Root
			en := menuEntry{
				Icon:    driveIcon(d.Kind),
				Label:   driveTitle(d, m),
				Checked: curRoot != "" && strings.EqualFold(curRoot, root),
				Do:      func() { a.listLocal(l, root) },
			}
			if d.HasSpace {
				en.InlineNote = m.DriveFree(humanSize(d.Free))
			}
			out = append(out, en)
		}
	}
	out = append(out, menuSep, menuEntry{
		Icon:    icons.LocalDisk,
		Label:   m.ThisPC(),
		Checked: l.drivesView,
		Do:      func() { a.openLocalDrives(l) },
	})
	return out
}

// hasDrive reports whether root is one of the drives listed.
func (l *localSide) hasDrive(root string) bool {
	return slices.ContainsFunc(l.drives, func(d sftpsvc.Drive) bool { return d.Root == root })
}

// driveContextEntries builds the safe context menu for the "This PC" view:
// Open, Copy Path (when a drive is selected) and Refresh only.
func (a *App) driveContextEntries(cn *conn, m locales.Messages) []menuEntry {
	l := &cn.fs.local
	var out []menuEntry
	if root := l.driveSel; l.hasDrive(root) {
		out = append(out,
			menuEntry{Icon: icons.OpenFile, Label: m.OpenFolder(), Do: func() { a.listLocal(l, root) }},
			menuEntry{Icon: icons.CopyPath, Label: m.CopyPath(), Do: func() { a.svc.WriteClipboard(root) }},
			menuSep,
		)
	}
	return append(out, menuEntry{
		Icon:  icons.Refresh,
		Label: m.Refresh(),
		Do:    func() { a.refreshLocalDrives(l, true) },
	})
}

func driveTableColumns(w, zoom float32, widths map[string]float32, shown []string) []string {
	ids := []string{colName}
	if w == 0 {
		return append(ids, colDriveSpace)
	}
	used := nameLeast * zoom
	for _, id := range []string{colDriveSpace, colDriveKind} {
		cw := driveColumnWidths[id] * zoom
		if u, ok := widths[id]; ok && u > 0 && u < cw {
			cw = u
		}
		room := w
		if slices.Contains(shown, id) {
			room += columnSlack * zoom
		}
		if used+cw > room {
			break
		}
		used += cw
		ids = append(ids, id)
	}
	return ids
}

// driveTable renders the local "This PC" drive list in place of fileTable.
// Drives can only be opened or copied as paths; destructive or transfer file
// actions are intentionally absent.
func (a *App) driveTable(cn *conn, m locales.Messages, tok theme.Tokens) {
	l := &cn.fs.local
	show(func() bool { return len(l.drives) == 0 }, func() {
		ui.Column().Key("ldrives:empty").Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(val(func() string {
				if l.drivesLoading {
					return m.Loading()
				}
				return m.NoDrives()
			})).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted))
		})
	}, func() {
		var tb *ui.TableElement[sftpsvc.Drive, string]
		a.denseTable(cn.fs, "ldrives", func(width, zoom func() float32) {
			type made struct {
				ids  []string
				zoom float32
			}
			anewValue(func() made {
				l.driveCols = driveTableColumns(width(), zoom(), l.driveColumns.Get().Widths, l.driveCols)
				return made{l.driveCols, zoom()}
			}, func(v made) {
				cols := make([]ui.TableColumn, len(v.ids))
				for i, id := range v.ids {
					cols[i] = ui.TableColumn{ID: id, Width: driveColumnWidths[id] * v.zoom}
					switch id {
					case colName:
						cols[i].Title = m.ColName()
					case colDriveSpace:
						cols[i].Title, cols[i].Align = m.ColFreeSpace(), s.End
					case colDriveKind:
						cols[i].Title = m.InfoKind()
					}
				}
				tb = ui.Table(val(func() []sftpsvc.Drive { return l.drives }), func(d sftpsvc.Drive) string { return d.Root }, cols, cellOf(func(d sftpsvc.Drive, col int) {
					cell := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.AlignSelf(s.Stretch)).Children(func() {
						driveCell(d, v.ids[col], v.zoom, func() bool { return l.driveSel == d.Root }, tok, m)
					})
					cell.OnMenuPress(func(ui.Point) {
						l.driveSel = d.Root
						changes.Changed()
					})
				}))
				tb.Rows.KeepAccent()
				tb.Select(bind(&l.driveSel)).Columns(l.driveColumns).RoundRows()
				tb.RowLabel(func(d sftpsvc.Drive) string { return driveTitle(d, m) })
				tb.OnActivate(partOf(func(d sftpsvc.Drive) { a.listLocal(l, d.Root) }))
				tb.Style(s.Grow(1), s.Width(s.Fill)).Label(m.ThisPC())
				none := func() { l.driveSel = "" }
				a.rowsMenu(tb.Element, tb.Rows.Element, tb.Rows.ContentHeight, none, func() { l.refocus = true }, func() []menuEntry { return a.driveContextEntries(cn, m) })
				tb.OnShortcut(0, ui.KeyEscape, part(none))
			})
		})
		when(func() bool { return l.refocus && !a.contextOpen() }, func() {
			l.refocus = false
			tb.Rows.Focus()
		})
	})
}

// driveCell is the cell of d in the drives' column id; on says whether its
// row is chosen.
func driveCell(d sftpsvc.Drive, id string, zoom float32, on func() bool, tok theme.Tokens, m locales.Messages) {
	muted := s.Dynamic(val(func() s.Attr {
		if on() {
			return s.TextColor(tok.AccentText)
		}
		return s.TextColor(tok.TextMuted)
	}))
	switch id {
	case colName:
		ui.Row().Style(s.Gap(6), s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
			ui.Icon(driveIcon(d.Kind).SVG).Style(s.NoShrink(true), s.Width(14*zoom), s.Height(14*zoom), muted)
			ui.Text(driveTitle(d, m)).Style(s.SingleLine(true), s.Shrink(1))
		})
	case colDriveSpace:
		ui.Row().Style(s.Grow(1), s.Justify(s.End), s.Align(s.Center)).Children(func() {
			if d.HasSpace {
				ui.Text(humanSize(d.Free)+" / "+humanSize(d.Total)).Style(s.SingleLine(true), muted)
			}
		})
	case colDriveKind:
		ui.Text(driveKindLabel(d.Kind, m)).Style(s.SingleLine(true), s.Grow(1), muted)
	}
}

// driveMenuKey is the drop-down menu key for a pane's local drive switcher.
func driveMenuKey(cn *conn) string {
	return "drives:" + strconv.Itoa(cn.id)
}

// driveCrumbLabel is the compact label shown in the local drive switcher button.
func driveCrumbLabel(dir string, drivesView bool, m locales.Messages) string {
	if drivesView {
		return m.ThisPC()
	}
	if cs := crumbsOf(dir, false); len(cs) > 0 {
		return shownName(sftpsvc.DriveDisplayName(cs[0].path))
	}
	return m.ThisPC()
}

// driveCrumbIcon returns the icon for the current local drive switcher button.
func (l *localSide) driveCrumbIcon(curRoot string) *icons.Icon {
	if l.drivesView {
		return icons.LocalDisk
	}
	for _, d := range l.drives {
		if strings.EqualFold(d.Root, curRoot) {
			return driveIcon(d.Kind)
		}
	}
	return icons.Disk
}
