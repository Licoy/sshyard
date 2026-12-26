package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var errNotConnected = errors.New("not connected")

// askKind is what a nameAsk asks for.
type askKind int

const (
	askMkdir askKind = iota
	askNewFile
	askRename
	askChmod
)

// nameAsk is the dialog of a files pane asking a name (new folder or
// file, rename) or permissions, on one side.
type nameAsk struct {
	kind   askKind
	remote bool
	// path is the entry renamed or whose permissions change
	path string
	// dir is the folder a new entry goes in, in an editor window's
	// folders
	dir   string
	value string
	err   string
}

// deleteAsk confirms deleting entries of one side: their paths, and, of
// one, its name and whether it is a folder.
type deleteAsk struct {
	remote bool
	paths  []string
	name   string
	isDir  bool
	// quick is set where the server can delete them itself, which the
	// dialog then offers.
	quick *quickDeleteAsk
}

// resolution is what to do with a file a transfer would copy over.
type resolution int

const (
	resOverwrite resolution = iota
	resSkip
	resRename
	resOlder
)

// conflictAsk is a transfer planned, going through the files already at
// their destination, asking about each (or once, for all).
type conflictAsk struct {
	dir    sftpsvc.Direction
	items  []sftpsvc.Item
	choice []resolution
	at     int // the item asked about
	all    bool
	last   resolution
	// smart persists across individual answers to ambiguous conflicts.
	smart bool
	// compared already has explicit choices. Only destination approval
	// is shared with the one-way plan.
	compared *compareAsk
	// from is the server a Relay copies from (its pane's transfer
	// client), fromName its host's name.
	from     func(context.Context) (*sftpsvc.Client, error)
	fromName string
	// allowAllUnsafe and allowUnsafeDirs record remote folders approved
	// for writing despite being world-writable without the sticky bit.
	allowAllUnsafe  bool
	allowUnsafeDirs map[string]bool
}

// unsafeDstAsk confirms a planned upload or relay whose destination includes
// world-writable non-sticky remote folders (such as 0777).
type unsafeDstAsk struct {
	ask      *conflictAsk
	dirs     []string
	remember bool
}

// left is how many files already there are not yet answered for.
func (k *conflictAsk) left() int {
	n := 0
	for _, it := range k.items[k.at:] {
		if !it.IsDir && it.Exists {
			n++
		}
	}
	return n
}

// fileEntries are the context menu of a side: what can be done to the
// entries chosen, then in the folder.
func (a *App) fileEntries(cn *conn, remote bool, m locales.Messages) []menuEntry {
	fs := cn.fs
	sd := fs.side(remote)
	off := fs.remote.client == nil
	var out []menuEntry
	if es := sd.picked(); len(es) > 0 {
		paths := sd.paths(remote, es)
		e, p, one := es[0], paths[0], len(es) == 1
		switch {
		case !one:
		case e.IsDir:
			out = append(out, menuEntry{Icon: icons.OpenFile, Label: m.OpenFolder(), Do: func() { a.goTo(cn, remote, p) }})
			if remote && hasPaths(cn) {
				out = append(out, a.pathEntry(cn, p, m))
			}
		case isImage(e):
			out = append(out, menuEntry{Icon: icons.Image, Label: m.PreviewItem(), Key: ui.KeySpace, Disabled: remote && off,
				Do: func() { a.openPreview(cn, remote, e.Name) }})
		}
		if one && !e.IsDir {
			roff := remote && off
			out = append(out,
				menuEntry{Icon: icons.EditFile, Label: m.EditInEditor(), Disabled: roff, Do: func() { a.editFile(cn, remote, p, e.Size, false) }},
				menuEntry{Icon: icons.OpenWith, Label: m.OpenWithDefault(), Disabled: roff || a.p.OpenPath == nil, Do: func() { a.openWith(cn, remote, p, e.Size, false, m) }},
				menuEntry{Icon: icons.OpenWithApp, Label: m.OpenWithApp(), Disabled: roff || a.p.OpenWith == nil, Do: func() { a.openWith(cn, remote, p, e.Size, true, m) }},
				a.extEditEntry(cn, remote, p, e.Size, roff, m))
		}
		if remote {
			label := m.Download()
			if !a.settings.FilesDual || fs.local.drivesView {
				label = m.DownloadTo()
			}
			out = append(out, menuEntry{Icon: icons.Download, Label: label, Disabled: off, Do: func() { a.downloadTo(cn, paths, m) }})
		} else {
			out = append(out, menuEntry{Icon: icons.Upload, Label: m.Upload(), Disabled: off, Do: func() { a.Upload(cn, paths, fs.remote.dir) }})
		}
		out = append(out, menuSep)
		if one {
			out = append(out, menuEntry{Icon: icons.Rename, Label: m.RenameItem(), Key: ui.KeyF2, Do: func() {
				fs.ask, fs.askOpen = &nameAsk{kind: askRename, remote: remote, path: p, value: e.Name}, true
			}})
			if remote {
				out = append(out, menuEntry{Icon: icons.Chmod, Label: m.Permissions(), Disabled: off, Do: func() {
					fs.ask, fs.askOpen = &nameAsk{kind: askChmod, remote: true, path: p, value: strconv.FormatUint(uint64(e.Mode.Perm()), 8)}, true
				}})
			}
		}
		out = append(out,
			menuEntry{Icon: icons.Copy, Label: m.Copy(), Mods: toggleMods, Key: ui.KeyC, Do: func() { a.copyEntries(cn, remote, paths) }},
			menuEntry{Icon: icons.CopyPath, Label: m.CopyPath(), Do: func() { a.svc.WriteClipboard(strings.Join(paths, "\n")) }},
			menuEntry{Icon: icons.Info, Label: m.GetInfo(), Mods: toggleMods, Key: ui.KeyI, Disabled: remote && off, Do: func() { a.openInfo(cn, remote, es) }},
			menuSep,
			menuEntry{Icon: icons.Compress, Label: m.CompressItem(), Disabled: remote && off || fs.working != nil, Do: func() { a.askCompress(cn, remote, es, m) }})
		if one && !e.IsDir && sftpsvc.IsArchive(e.Name, remote) {
			out = append(out, menuEntry{Icon: icons.Extract, Label: m.ExtractItem(), Disabled: remote && off || fs.working != nil, Do: func() { a.extract(cn, remote, e.Name) }})
		}
		out = append(out, menuSep,
			menuEntry{Icon: icons.Delete, Label: m.DeleteItem(), Mods: deleteMods, Key: deleteKey, Danger: true, Do: func() { a.askDelete(cn, remote, es) }},
			menuSep)
	}
	return append(out, a.folderEntries(cn, remote, m)...)
}

// folderEntries are the entries of a side's menu for its folder: what
// makes something in it, and the rows.
func (a *App) folderEntries(cn *conn, remote bool, m locales.Messages) []menuEntry {
	fs := cn.fs
	sd := fs.side(remote)
	off := remote && fs.remote.client == nil
	return []menuEntry{
		{Icon: icons.NewFolder, Label: m.NewFolderItem(), Disabled: off, Do: func() { fs.ask, fs.askOpen = &nameAsk{kind: askMkdir, remote: remote}, true }},
		{Icon: icons.NewFile, Label: m.NewFileItem(), Disabled: off, Do: func() { fs.ask, fs.askOpen = &nameAsk{kind: askNewFile, remote: remote}, true }},
		{Icon: icons.Paste, Label: m.Paste(), Mods: toggleMods, Key: ui.KeyV, Disabled: !a.canPaste(cn, remote), Do: func() { a.paste(cn, remote) }},
		menuSep,
		{Icon: icons.SelectAll, Label: m.SelectAll(), Mods: toggleMods, Key: ui.KeyA, Disabled: len(sd.entries) == 0, Do: func() {
			for _, e := range sd.entries {
				sd.chosen.Add(e.Name)
			}
		}},
		{Icon: icons.Refresh, Label: m.Refresh(), Disabled: off && fs.remote.openErr == nil, Do: func() { a.listAgain(cn, remote) }},
		a.hiddenEntry(remote, m),
	}
}

// fileClip is entries Copy took: their paths on one side of a files
// pane. Paste copies them into the folder of a side, the way dropping
// them there does.
type fileClip struct {
	pane   int
	remote bool
	paths  []string
}

// copyEntries takes the paths of entries of a side of cn, for Paste.
func (a *App) copyEntries(cn *conn, remote bool, paths []string) {
	if len(paths) > 0 {
		a.fileClip = &fileClip{pane: cn.id, remote: remote, paths: slices.Clone(paths)}
	}
}

// pasteFrom is the files pane the copied entries are on, and whether
// they can be pasted on a side of cn: a server's into either side (a
// copy from server to server, or a download), this computer's onto a
// server (an upload), but not onto this computer itself.
func (a *App) pasteFrom(cn *conn, remote bool) (*conn, bool) {
	k := a.fileClip
	if k == nil || !k.remote && !remote || cn.fs == nil {
		return nil, false
	}
	from := a.conns[k.pane]
	switch {
	case remote && cn.fs.remote.client == nil, !remote && (cn.fs.local.drivesView || cn.fs.local.dir == ""):
		return nil, false
	case !k.remote:
		return from, true
	case from == nil || from.fs == nil || from.fs.remote.client == nil:
		return nil, false
	}
	return from, true
}

// canPaste says Paste can copy what was copied into the folder of a side
// of cn.
func (a *App) canPaste(cn *conn, remote bool) bool {
	_, ok := a.pasteFrom(cn, remote)
	return ok
}

// paste copies what was copied into the folder of a side of cn.
func (a *App) paste(cn *conn, remote bool) {
	from, ok := a.pasteFrom(cn, remote)
	if !ok {
		return
	}
	k := a.fileClip
	switch {
	case !k.remote:
		a.Upload(cn, k.paths, cn.fs.remote.dir)
	case remote:
		a.Relay(from, cn, k.paths, cn.fs.remote.dir)
	default:
		// a download goes in the queue of the pane on its server, as when
		// its rows are dropped here
		a.Download(from, k.paths, cn.fs.local.dir)
	}
}

// askDelete asks to delete es, entries of a side.
func (a *App) askDelete(cn *conn, remote bool, es []sftpsvc.Entry) {
	if len(es) == 0 {
		return
	}
	sd := cn.fs.side(remote)
	cn.fs.del = &deleteAsk{remote: remote, paths: sd.paths(remote, es), name: es[0].Name, isDir: es[0].IsDir}
	if remote {
		cn.fs.del.quick = a.quickDeleteFor(cn, es)
	}
	cn.fs.delOpen = true
}

// doAsk does what the name dialog asks, on its side.
func (a *App) doAsk(cn *conn, ask *nameAsk) error {
	if cn.ed != nil {
		return a.doTreeAsk(cn, ask)
	}
	fs := cn.fs
	if ask.kind == askMkdir {
		return a.Mkdir(cn, ask.remote, ask.value)
	}
	c := fs.remote.client
	if ask.remote && c == nil {
		return errNotConnected
	}
	var err error
	switch ask.kind {
	case askNewFile:
		if ask.remote {
			_, err = c.CreateFile(fs.remote.dir, ask.value)
		} else if fs.local.drivesView || fs.local.dir == "" {
			err = errLocalDirNotDir
		} else {
			_, err = sftpsvc.CreateLocalFile(fs.local.dir, ask.value)
		}
	case askRename:
		if ask.remote {
			_, err = c.Rename(ask.path, ask.value)
		} else {
			_, err = sftpsvc.RenameLocal(ask.path, ask.value)
		}
	case askChmod:
		mode, perr := sftpsvc.ParseMode(ask.value)
		if err = perr; err == nil {
			err = c.Chmod(ask.path, mode)
		}
	}
	if err != nil {
		return err
	}
	if ask.remote {
		a.listRemote(&fs.remote, fs.remote.dir)
	} else {
		a.listLocal(&fs.local, fs.local.dir)
	}
	return nil
}

func (a *App) askView(cn *conn, m locales.Messages) {
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		show(func() bool { return !(fs.ask == nil) }, func() {
			anew(func() *nameAsk { return fs.ask }, func(ask *nameAsk) {
				var title, label, button string
				ic := icons.NewFolder
				switch ask.kind {
				case askMkdir:
					title, label, button = m.LocalNewFolder(), m.FolderName(), m.Create()
					if ask.remote {
						title = m.RemoteNewFolder()
					}
				case askNewFile:
					title, label, button, ic = m.NewFileTitle(), m.FileName(), m.Create(), icons.NewFile
				case askRename:
					title, label, button, ic = m.RenameTitle(path.Base(filepath.ToSlash(ask.path))), m.NewName(), m.RenameItem(), icons.Rename
				case askChmod:
					title, label, button, ic = m.PermissionsTitle(path.Base(ask.path)), m.ModeOctal(), m.Save(), icons.Chmod
				}
				tok := currentTokens()
				modal(&fs.askOpen, func(panel ui.Element) {
					sheet(panel, tok)
					ui.Column().Style(style.Gap(14), style.Width(360)).Children(func() {
						ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
							softTile(ic, tok.Accent, 30)
							ui.Text(title).Style(style.FontSize(theme.Title3), style.FontWeight(600), style.Shrink(1))
						})
						submit := func() {
							if err := a.doAsk(cn, ask); err == nil {
								fs.askOpen = false
							} else if ask.kind == askMkdir && errors.Is(err, os.ErrExist) {
								ask.err = m.ErrNameExists(ask.value)
							} else {
								ask.err = err.Error()
							}
						}
						in := formTextInput(&ask.value).Placeholder(label).OnSubmit(submit).AutoFocus().Label(label).Style(style.Width(style.Fill))
						a.mkdirHold.apply(ask, in)
						show(func() bool { return ask.kind == askChmod }, func() {
							ui.Text(m.ModeHint()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
						})
						show(func() bool { return ask.err != "" }, func() {
							ui.Text(val(func() string { return m.ErrGeneric(securityText(m, ask.err)) })).Style(style.TextColor(tok.Danger), style.FontSize(theme.Footnote))
						})
						ui.Row().Style(style.Gap(8), style.Margin(4, 0, 0, 0)).Children(func() {
							ui.Spacer()
							pill(m.Cancel(), false, false, false, func() {
								fs.askOpen = false
							})
							pill(button, true, false, false, submit)
						})
					})
				})
				when(func() bool { return !fs.askOpen }, func() {
					fs.ask = nil
				})
			})
		})
	})
}

func (a *App) deleteView(cn *conn, m locales.Messages) {
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		show(func() bool { return !(fs.del == nil) }, func() {
			anew(func() *deleteAsk { return fs.del }, func(del *deleteAsk) {
				msg := func() string {
					msg := m.DeleteFileConfirm(del.name)
					switch {
					case len(del.paths) > 1:
						msg = m.DeleteItemsConfirm(len(del.paths))
					case del.isDir:
						msg = m.DeleteFolderConfirm(del.name)
					}
					return msg
				}
				remove := func() { a.deleteConfirmed(cn, del, m) }
				if del.quick != nil {
					quickDeleteSheet(&fs.delOpen, del.quick, msg(), m, remove)
				} else {
					confirm(&fs.delOpen, func() string { return m.DeleteItem() }, msg, m.Cancel(), m.Delete(), remove)
				}
				when(func() bool { return !fs.delOpen }, func() {
					fs.del = nil
				})
			})
		})
	})
}

// deleteConfirmed deletes what del names: the server itself when the user
// chose so, else one entry after another.
func (a *App) deleteConfirmed(cn *conn, del *deleteAsk, m locales.Messages) {
	if del.quick != nil && del.quick.on {
		a.startQuickDelete(cn, del.quick, m)
		return
	}
	client := cn.fs.remote.client
	go func() {
		var err error
		var gone []string
		for _, p := range del.paths {
			var perr error
			switch {
			case !del.remote:
				perr = sftpsvc.RemoveLocal(p)
			case client == nil:
				perr = errNotConnected
			default:
				perr = client.Remove(p)
			}
			if perr == nil {
				gone = append(gone, p)
			}
			err = cmp.Or(err, perr) // the first failure; the others go on
		}
		a.post(func() {
			if cn.ed != nil {
				a.treeDeleted(cn, gone)
			}
			// Success clears a previous failure; a failure stays
			// through the refresh below.
			a.filesErr(cn, del.remote, err)
			a.refreshSides(cn)
		})
	}()
}

func (a *App) approveUnsafeDst(cn *conn, u *unsafeDstAsk) {
	fs := cn.fs
	next := u.ask
	fs.unsafeDst, fs.unsafeDstOpen = nil, false
	if next.compared != nil && !a.compareCurrent(cn, next.compared) {
		a.filesErr(cn, true, sftpsvc.ErrPlanChanged)
		return
	}
	if next.allowUnsafeDirs == nil {
		next.allowUnsafeDirs = map[string]bool{}
	}
	if u.remember && fs.trustedUnsafeDirs == nil {
		fs.trustedUnsafeDirs = map[string]bool{}
	}
	for _, d := range u.dirs {
		next.allowUnsafeDirs[d] = true
		if u.remember {
			fs.trustedUnsafeDirs[d] = true
		}
	}
	a.finishPlan(cn, next)
}

func (a *App) unsafeDstView(cn *conn, m locales.Messages) {
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		anew(func() *unsafeDstAsk { return fs.unsafeDst }, func(u *unsafeDstAsk) {
			if u == nil {
				return
			}
			tok := currentTokens()
			confirmed := false
			modal(&fs.unsafeDstOpen, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Gap(14), style.Width(440)).Children(func() {
					ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
						softTile(icons.Warning, tok.Warning, 30)
						ui.Text(m.UnsafeUploadTitle()).Style(style.FontSize(theme.Title3), style.FontWeight(600), style.Shrink(1))
					})
					msg := m.UnsafeUploadMessage(shownName(u.dirs[0]))
					rememberLabel := m.UnsafeUploadRememberOne()
					if len(u.dirs) > 1 {
						msg = m.UnsafeUploadMessageMany(shownName(u.dirs[0]), strconv.Itoa(len(u.dirs)-1))
						rememberLabel = m.UnsafeUploadRememberMany()
					}
					ui.Text(msg)
					ui.Text(m.UnsafeUploadAdvice()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
					formCheckbox(&u.remember, rememberLabel)
					proceed := func() string {
						proceed := m.UnsafeUploadProceed()
						if u.ask.dir == sftpsvc.Relay {
							proceed = m.UnsafeCopyProceed()
						}
						return proceed
					}
					ui.Row().Style(style.Gap(8), style.Margin(4, 0, 0, 0)).Children(func() {
						ui.Spacer()
						pill(m.Cancel(), false, false, false, func() {
							fs.unsafeDstOpen = false
						})
						pill(proceed, true, false, false, func() {
							confirmed = true
							a.approveUnsafeDst(cn, u)
						})
					})
				})
			})
			when(func() bool { return !fs.unsafeDstOpen && !confirmed }, func() {
				fs.unsafeDst = nil
				fs.clearPlanSkips(u.ask)
			})
		})
	})
}

// transferLabel is what a transfer's row says of its state.
func transferLabel(m locales.Messages, t sftpsvc.Transfer) string {
	switch t.State {
	case sftpsvc.Queued:
		if t.Attempt > 0 {
			return m.TransferRetrying(strconv.Itoa(t.Attempt), strconv.Itoa(sftpsvc.MaxRetries))
		}
		return m.TransferQueued()
	case sftpsvc.Running:
		if t.Attempt > 0 && t.Err != nil {
			return m.TransferRetrying(strconv.Itoa(t.Attempt), strconv.Itoa(sftpsvc.MaxRetries))
		}
		s := strconv.Itoa(t.Percent()) + "%"
		if t.Speed > 0 {
			s += " · " + humanSize(int64(t.Speed)) + "/s"
		}
		if eta := t.ETA(); eta > 0 {
			s += " · " + m.TransferETA(shortDuration(eta))
		}
		return s
	case sftpsvc.Paused:
		return m.TransferPaused(strconv.Itoa(t.Percent()))
	case sftpsvc.Done:
		return m.TransferDoneShort()
	case sftpsvc.Failed:
		return m.TransferFailed(securityErrorText(m, t.Err))
	case sftpsvc.Canceled:
		return m.TransferCanceled()
	}
	return ""
}

// transferTip is the tooltip of a transfer's name: where it went, once
// done, and for a copy from another server, which one and what it copies.
func (a *App) transferTip(m locales.Messages, t sftpsvc.Transfer) string {
	var lines []string
	if t.Dir == sftpsvc.Relay {
		lines = append(lines, m.TransferFromHost(a.pv(t.From), shownName(t.Src)))
	}
	if t.Destination != "" {
		lines = append(lines, t.Destination)
	}
	return strings.Join(lines, "\n")
}

func shortDuration(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Second {
		d = time.Second
	}
	h, mn, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	if h > 0 {
		return strconv.Itoa(h) + ":" + pad2(mn) + ":" + pad2(s)
	}
	return strconv.Itoa(mn) + ":" + pad2(s)
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// transferCounts is how many of ts are in each state, and how fast the
// running ones go together.
type transferCounts struct {
	active, running, paused, failed, done int
	speed                                 float64
}

func countTransfers(ts []sftpsvc.Transfer) transferCounts {
	var n transferCounts
	for _, t := range ts {
		switch t.State {
		case sftpsvc.Running:
			n.running++
			n.speed += t.Speed
		case sftpsvc.Paused:
			n.paused++
		case sftpsvc.Failed, sftpsvc.Canceled:
			n.failed++
		case sftpsvc.Done:
			n.done++
		}
		if t.Active() {
			n.active++
		}
	}
	return n
}

// transfersAction is the Files pane header's button for its transfer
// queue, with how many are still to go on it.
func (a *App) transfersAction(cn *conn, m locales.Messages) barAction {
	n := countTransfers(cn.fs.transfers.List())
	b := IconButton{Icon: icons.Transfers, Label: m.Transfers(), Active: cn.fs.queueOpen, Size: Tiny}
	if n.active > 0 {
		b.Badge = strconv.Itoa(n.active)
	} else if n.failed > 0 {
		b.Badge, b.BadgeDanger = strconv.Itoa(n.failed), true
	}
	if n.running > 0 {
		a.wake(250 * time.Millisecond)
	}
	return barAction{Key: "transfers", Button: b, Do: func() { cn.fs.queueOpen = true }}
}

// transfersSheet is the transfer queue of a files pane: what is going
// on, buttons for all, and a row for each transfer.
func (a *App) transfersSheet(cn *conn, tok theme.Tokens, m locales.Messages) {
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		show(func() bool { return fs.queueOpen }, func() {
			anew(func() *sftpsvc.Transfers { return fs.transfers }, func(trs *sftpsvc.Transfers) {
				ts := computed(trs.List)
				n := func() transferCounts { return countTransfers(ts()) }
				active := func() int { return n().active }
				paused := func() int { return n().paused }
				failed := func() int { return n().failed }
				modal(&fs.queueOpen, func(panel ui.Element) {
					sheet(panel, tok)
					ui.Column().Key("transfers").Style(style.Gap(14), style.Width(720)).Children(func() {
						ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
							tile(icons.Transfers, theme.Brand, 36)
							ui.Column().Style(style.Gap(2), style.Grow(1), style.Shrink(1)).Children(func() {
								sheetTitle(m.Transfers())
								summary := func() string {
									summary := m.TransferSummary(strconv.Itoa(active()), strconv.Itoa(n().done), strconv.Itoa(len(ts())))
									if n().speed > 0 {
										summary += " · " + humanSize(int64(n().speed)) + "/s"
									}
									return summary
								}
								show(func() bool { return len(ts()) > 0 }, func() {
									ui.Text(val(summary)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true))
								})
							})
							liveIconButton(func() IconButton {
								return IconButton{Icon: icons.Pause, Label: m.PauseAll(), Disabled: active() == paused(), Size: Small}
							}, func() {
								trs.PauseAll()
							})
							liveIconButton(func() IconButton {
								return IconButton{Icon: icons.Resume, Label: m.ResumeAll(), Disabled: paused() == 0, Size: Small}
							}, func() {
								trs.ResumeAll()
							})
							liveIconButton(func() IconButton {
								return IconButton{Icon: icons.Reconnect, Label: m.RetryAll(), Disabled: failed() == 0, Size: Small}
							}, func() {
								for _, t := range ts() {
									if t.State == sftpsvc.Failed || t.State == sftpsvc.Canceled {
										trs.Retry(t.ID)
									}
								}
							})
							liveIconButton(func() IconButton {
								return IconButton{Icon: icons.Close, Label: m.CancelAll(), Disabled: active() == 0, Size: Small}
							}, func() {
								trs.CancelAll()
							})
							liveIconButton(func() IconButton {
								return IconButton{Icon: icons.Clear, Label: m.ClearFinished(), Disabled: len(ts()) == active(), Size: Small}
							}, func() {
								trs.ClearFinished()
							})
						})
						box := ui.Column().Style(style.Height(320), style.Width(style.Fill), style.Padding(6), style.Radius(theme.RadiusCard-2), style.Background(tok.Fill))
						box.Children(func() {
							show(func() bool { return len(ts()) == 0 }, func() {
								ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
									ui.Text(m.NoTransfers()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
								})
							}, func() {
								// Rows past the box's height scroll, the buttons clear of
								// the bar; a failed row's reason may take a second line.
								end := func() float32 {
									end := float32(2)
									if len(ts())*26+failed()*10 > 320-2*6 {
										end += scrollGutter
									}
									return end
								}
								ids := func() []int {
									var ids []int
									for _, t := range ts() {
										ids = append(ids, t.ID)
									}
									return ids
								}
								ui.List(val(ids), func(id int) int { return id }, func(id int, _ ui.ListRow) {
									var last sftpsvc.Transfer
									t := func() sftpsvc.Transfer {
										if i := slices.IndexFunc(ts(), func(t sftpsvc.Transfer) bool { return t.ID == id }); i >= 0 {
											last = ts()[i]
										}
										return last
									}
									// A failed row shows its whole reason where the progress
									// was, wrapping, rather than cut to the status column.
									broke := func() bool { return t().State == sftpsvc.Failed }
									row := ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Width(style.Fill), style.Dynamic(val(func() style.Attr {
										if broke() {
											return style.Of(style.MinHeight(26), style.Padding(4, end(), 4, 2))
										}
										return style.Of(style.Height(26), style.Padding(0, end(), 0, 2))
									})))
									row.Children(func() {
										ic := func() *icons.Icon {
											ic := icons.Upload
											switch t().Dir {
											case sftpsvc.Download:
												ic = icons.Download
											case sftpsvc.Relay:
												ic = icons.Relay
											}
											return ic
										}
										ui.Icon(val(func() *ui.SVG { return ic().SVG })).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.TextMuted))
										ui.Text(val(func() string { return t().Name })).Tooltip(val(func() string { return a.transferTip(m, t()) })).Style(style.FontSize(theme.Footnote), style.SingleLine(true), style.Width(200), style.NoShrink(true))
										show(broke, func() {
											ui.Text(val(func() string { return transferLabel(m, t()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.Danger), style.Grow(1), style.Shrink(1), style.MinWidth(0))
										}, func() {
											ui.ProgressBar(val(func() float64 { return float64(t().Percent()) / 100 })).Style(style.Grow(1))
											ui.Text(val(func() string { return transferLabel(m, t()) })).Tooltip(val(func() string {
												if t().Err == nil {
													return ""
												}
												return securityErrorText(m, t().Err)
											})).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Width(190))
										})
										ui.Row().Style(style.Gap(2), style.Width(52), style.Justify(style.End)).Children(func() {
											anew(func() int {
												switch t().State {
												case sftpsvc.Queued, sftpsvc.Running:
													return 1
												case sftpsvc.Paused:
													return 2
												case sftpsvc.Failed, sftpsvc.Canceled:
													return 3
												}
												return 0
											}, func(v int) {
												switch v {
												case 1: // sftpsvc.Queued, sftpsvc.Running
													liveIconButton(func() IconButton { return IconButton{Icon: icons.Pause, Label: m.PauseTransfer(t().Name), Size: Small} }, func() {
														trs.Pause(id)
													})
												case 2: // sftpsvc.Paused
													liveIconButton(func() IconButton {
														return IconButton{Icon: icons.Resume, Label: m.ResumeTransfer(t().Name), Size: Small}
													}, func() {
														trs.Resume(id)
													})
												case 3: // sftpsvc.Failed, sftpsvc.Canceled
													liveIconButton(func() IconButton {
														return IconButton{Icon: icons.Reconnect, Label: m.RetryTransfer(t().Name), Size: Small}
													}, func() {
														trs.Retry(id)
													})
												}
											})
											show(func() bool { return t().Active() }, func() {
												liveIconButton(func() IconButton {
													return IconButton{Icon: icons.Close, Label: m.CancelTransfer(t().Name), Size: Small}
												}, func() {
													trs.Cancel(id)
												})
											})
										})
									})
								}).Key("queue").Style(style.Grow(1), style.Width(style.Fill))
							})
						})
						ui.Row().Style(style.Gap(8)).Children(func() {
							ui.Spacer()
							pill(m.Close(), true, false, false, func() {
								fs.queueOpen = false
							})
						})
					})
				})
			})
		})
	})
}

// skippedShown is how many skipped items the notice names.
const skippedShown = 8

// planningView shows that a transfer is being planned (folders listed
// to the bottom, which a slow or silent server can make long), with a
// way to cancel it.
func (a *App) planningView(cn *conn, tok theme.Tokens, m locales.Messages) {
	anew(func() *planRun { return cn.fs.planning }, func(run *planRun) {
		if run == nil {
			return
		}
		col, icon, text := tok.Accent, icons.Download, m.PlanningDownload()
		switch run.dir {
		case sftpsvc.Upload:
			icon, text = icons.Upload, m.PlanningUpload()
		case sftpsvc.Relay:
			icon, text = icons.Relay, m.PlanningCopy()
		}
		ui.Row().Key("planning").Style(style.Width(style.Fill), style.Padding(6, 8, 6, 12), style.Gap(8), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Background(col.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(col.Alpha(0.22))).Children(func() {
			ui.Icon(icon.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(col))
			ui.Text(text).Style(style.FontSize(theme.Footnote), style.Grow(1), style.Shrink(1))
			pill(m.CancelPlanning(), false, false, false, func() {
				run.cancel()
				cn.fs.planning = nil
				if run.dir != sftpsvc.Upload {
					cn.fs.skipped = nil // as when its question is canceled
				} else {
					cn.fs.uploadSkipped = nil
				}
			})
		})
	})
}

// unfinishedView is the notice of a save in the remote folder that a cut
// left undone: the file is missing and its last version at a backup. It
// offers the first such file to restore or discard (the next shows once
// that is done); nothing is put back unless asked.
func (a *App) unfinishedView(cn *conn, tok theme.Tokens, m locales.Messages) {
	s := &cn.fs.remote
	show(func() bool { return !(len(s.unfinished) == 0 || s.client == nil) }, func() {
		u := func() sftpsvc.Unfinished { return s.unfinished[0] }
		col := tok.Warning
		ui.Row().Key("unfinished").Style(style.Width(style.Fill), style.Padding(6, 8, 6, 12), style.Gap(8), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Background(col.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(col.Alpha(0.22))).Children(func() {
			ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(col))
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(2)).Children(func() {
				ui.Text(val(func() string { return m.UnfinishedSave(shownName(u().Name)) })).Style(style.FontSize(theme.Footnote)).Selectable()
				show(func() bool {
					n := len(s.unfinished) - 1
					return n > 0
				}, func() {
					n := func() int { return len(s.unfinished) - 1 }
					ui.Text(val(func() string { return m.SkippedMore(strconv.Itoa(n())) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
				})
			})
			fixing := func() bool { return s.fixing }
			pill(m.RestoreUnfinished(), true, false, fixing, func() { a.fixUnfinished(cn, u(), true) })
			pill(m.DiscardUnfinished(), false, false, fixing, func() { a.fixUnfinished(cn, u(), false) })
		})
	})
}

// fixUnfinished restores u, or discards its backup, then lists the
// folder again.
func (a *App) fixUnfinished(cn *conn, u sftpsvc.Unfinished, restore bool) {
	s := &cn.fs.remote
	c, dir := s.client, s.dir
	s.fixing = true
	go func() {
		var err error
		if restore {
			err = c.Restore(dir, u)
		} else {
			err = c.Discard(dir, u)
		}
		a.post(func() {
			s.fixing = false
			if s.client != c || s.dir != dir {
				return
			}
			if err != nil {
				a.filesErr(cn, true, err)
				return
			}
			a.listRemote(s, dir)
		})
	}()
}

// skippedView is the notice of what the last download left out: each
// with why, the first skippedShown of them, and how many more.
func (a *App) skippedView(cn *conn, tok theme.Tokens, m locales.Messages) {
	sk := func() []sftpsvc.Skip { return cn.fs.skipped }
	show(func() bool { return !(len(sk()) == 0) }, func() {
		col := tok.Warning
		ui.Row().Key("skipped").Style(style.Width(style.Fill), style.Padding(6, 8, 6, 12), style.Gap(8), style.Align(style.Start), style.Radius(theme.RadiusControl), style.Background(col.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(col.Alpha(0.22))).Children(func() {
			ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(col), style.Margin(3, 0, 0, 0))
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(2)).Children(func() {
				head := func() string {
					head := m.DownloadSkipped(strconv.Itoa(len(sk())))
					if cn.fs.skippedCopy {
						head = m.CopySkipped(strconv.Itoa(len(sk())))
					}
					return head
				}
				ui.Text(val(head)).Style(style.FontSize(theme.Footnote))
				rows(func() []sftpsvc.Skip { all := sk(); return all[:min(len(all), skippedShown)] }, func(_ int, s sftpsvc.Skip) {
					ui.Text(skipText(m, s)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted)).Selectable()
				})
				show(func() bool { return len(sk()) > skippedShown }, func() {
					ui.Text(val(func() string { return m.SkippedMore(strconv.Itoa(len(sk()) - skippedShown)) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
				})
			})
			IconButton{Icon: icons.Close, Label: m.DismissSkipped(), Size: Small}.Show(func() {
				cn.fs.skipped = nil
			})
		})
	})
}

// uploadSkippedView is the notice of what the last folder upload left
// out by the upload filters (system files, .gitignore): how many, and the
// paths when opened.
func (a *App) uploadSkippedView(cn *conn, tok theme.Tokens, m locales.Messages) {
	sk := func() []string { return cn.fs.uploadSkipped }
	show(func() bool { return !(len(sk()) == 0) }, func() {
		col := tok.Accent
		ui.Row().Key("uploadskipped").Style(style.Width(style.Fill), style.Padding(6, 8, 6, 12), style.Gap(8), style.Align(style.Start), style.Radius(theme.RadiusControl), style.Background(col.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(col.Alpha(0.22))).Children(func() {
			ui.Icon(icons.Info.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(col), style.Margin(3, 0, 0, 0))
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(2)).Children(func() {
				ui.Text(val(func() string { return m.UploadSkipped(strconv.Itoa(len(sk()))) })).Style(style.FontSize(theme.Footnote))
				show(func() bool { return cn.fs.uploadSkippedOpen }, func() {
					gutterScroll(ui.ScrollView().Key("uploadskippedlist").Style(style.MaxHeight(theme.Space(30)), style.Width(style.Fill))).Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
							rows(sk, func(_ int, s string) {
								ui.Text(shownName(s)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted)).Selectable()
							})
						})
					})
				})
			})
			liveIconButton(func() IconButton {
				ic, label := icons.Collapse, m.ShowUploadSkipped()
				if cn.fs.uploadSkippedOpen {
					ic, label = icons.Expand, m.HideUploadSkipped()
				}
				return IconButton{Icon: ic, Label: label, Size: Small, Active: cn.fs.uploadSkippedOpen}
			}, func() {
				cn.fs.uploadSkippedOpen = !cn.fs.uploadSkippedOpen
			})
			IconButton{Icon: icons.Close, Label: m.DismissSkipped(), Size: Small}.Show(func() {
				cn.fs.uploadSkipped, cn.fs.uploadSkippedOpen = nil, false
			})
		})
	})
}

// skipText says what was skipped and why, the name shown as shownName.
func skipText(m locales.Messages, s sftpsvc.Skip) string {
	name := shownName(s.Rel)
	switch s.Reason {
	case sftpsvc.SkipLinkedFolder:
		return m.SkipLinkedFolder(name)
	case sftpsvc.SkipBrokenLink:
		return m.SkipBrokenLink(name)
	}
	return m.SkipName(name)
}

// shownName is a name from the server as text that shows all of it on
// one line, and nothing but it: newlines, other control characters and
// those that reorder text (bidi controls) are written as escapes (\n,
// \u202e), as are bytes that are not UTF-8 (\xff).
func shownName(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case r == utf8.RuneError:
			if _, n := utf8.DecodeRuneInString(s[i:]); n == 1 {
				fmt.Fprintf(&b, `\x%02x`, s[i])
			} else {
				b.WriteRune(r)
			}
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r <= 0xff && unicode.IsControl(r):
			fmt.Fprintf(&b, `\x%02x`, r)
		case unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029':
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
