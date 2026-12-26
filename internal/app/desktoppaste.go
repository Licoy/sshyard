package app

import (
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/rdp"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func desktopPasteKey(ev inputEvent) bool {
	return ev.Key == ui.KeyV && ev.Mods == ui.Ctrl || ev.Key == ui.KeyInsert && ev.Mods == ui.Shift
}

func hasDesktopURLs(formats []transfer.Format) bool {
	return slices.Contains(formats, transfer.FileList) || slices.Contains(formats, transfer.URIList)
}

// offerClipboard only syncs plain text on focus. File managers can also
// supply a text representation containing the full local paths.
func (d *desktop) offerClipboard(svc *window) {
	if rdpOptions(d.h).NoClipboard || d.s.FileClipboardActive() {
		return
	}
	if hasDesktopURLs(svc.ClipboardFormats()) {
		return
	}
	// Read in one snapshot in case the owner changed since Formats.
	data := svc.ReadClipboardData(transfer.FileList, transfer.URIList, transfer.Text)
	if !hasDesktopURLs(data.Formats()) {
		d.offerText(data)
	}
}

func (d *desktop) offerText(data transfer.Data) {
	b, err := data.Read(transfer.Text)
	if err == nil && len(b) > 0 && (string(b) != d.clip || d.s.FileClipboardActive()) {
		d.clip = string(b)
		d.s.SetClipboard(d.clip)
	}
}

// Linux also advertises web links as FileList. Allow their plain text
// through, but never fall back to text for a broken or partial file list.
func desktopFiles(data transfer.Data) ([]string, error) {
	raw, err := data.Read(transfer.FileList)
	if errors.Is(err, transfer.ErrFormat) {
		raw, err = data.Read(transfer.URIList)
	}
	if err != nil {
		return nil, rdp.ErrFileClipboardSource
	}
	count, files := 0, 0
	for line := range strings.SplitSeq(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || !u.IsAbs() {
			return nil, rdp.ErrFileClipboardSource
		}
		count++
		if u.Scheme == "file" {
			files++
			if files > rdp.MaxClipboardFiles || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return nil, rdp.ErrFileClipboardSource
			}
		}
	}
	if count > 0 && files == 0 {
		return nil, nil
	}
	paths, err := data.Files()
	if err != nil || len(paths) == 0 || len(paths) != count {
		return nil, rdp.ErrFileClipboardSource
	}
	return paths, nil
}

// pasteDesktop consumes the paste chord only for files. For ordinary
// text the original keys (including Shift+Insert) still reach the server.
func (a *App) pasteDesktop(d *desktop, svc *window) bool {
	if a.appLocked() || a.rdPaste != nil && a.rdPaste.d == d {
		return true
	}
	w, s := a.focusWin, d.s
	st := s.Status()
	disabled := rdpOptions(d.h).NoClipboard
	offered := hasDesktopURLs(svc.ClipboardFormats())
	var data transfer.Data
	if !disabled {
		data = svc.ReadClipboardData(transfer.FileList, transfer.URIList, transfer.Text)
	} else if offered {
		data = svc.ReadClipboardData(transfer.FileList, transfer.URIList)
	}
	var paths []string
	var err error
	if offered || hasDesktopURLs(data.Formats()) {
		paths, err = desktopFiles(data)
	}
	switch {
	case err == nil && len(paths) == 0:
		if !disabled {
			d.offerText(data)
		}
		return false
	case disabled:
		a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.RdpPasteDisabled(), Type: "error"} })
	case err != nil:
		a.desktopPasteError(err)
	default:
		a.prepareDesktopPaste(&desktopPaste{w: w, d: d, s: s, connects: st.Connects}, paths)
	}
	return true
}

// One explicit action, bound to its original workspace and connection.
// The sheet takes the keyboard from the desktop until submit or cancel.
type desktopPaste struct {
	w              *winState
	d              *desktop
	s              *rdp.Session
	connects       int
	paths          []string
	prepared       *rdp.FilePaste
	shown, sending bool
}

func (a *App) desktopPasteTarget(p *desktopPaste, st rdp.Status) bool {
	w := p.w
	if a.appLocked() || w == nil || a.focusWin != w || w.gone || w.closeAsk || w.page != pageWorkspace ||
		p.d.s != p.s || st.State != rdp.Connected || st.Connects != p.connects || rdpOptions(p.d.h).NoClipboard {
		return false
	}
	t := w.ws.ActiveTab()
	if t == nil {
		return false
	}
	cn := a.conns[t.Focused().ID]
	return cn != nil && cn.rd == p.d && (w.focusReq == 0 || w.focusReq == cn.id)
}

func (a *App) prepareDesktopPaste(p *desktopPaste, paths []string) {
	if !p.d.focused || !a.desktopPasteTarget(p, p.s.Status()) {
		return
	}
	a.cancelDesktopPaste()
	a.rdPaste = p
	a.invalidate()
	go func() {
		prepared, err := p.s.PrepareFilePaste(paths, p.connects)
		a.post(func() {
			if a.rdPaste != p {
				if prepared != nil {
					prepared.Cancel()
				}
				return
			}
			p.prepared, p.paths = prepared, paths
			if !a.desktopPasteTarget(p, p.s.Status()) {
				a.cancelDesktopPaste()
			} else if err != nil {
				a.rdPaste = nil
				a.desktopPasteError(err)
			}
		})
	}()
}

func (a *App) cancelDesktopPaste() {
	if p := a.rdPaste; p != nil {
		a.rdPaste = nil
		if p.prepared != nil {
			p.prepared.Cancel()
		}
	}
}

func (a *App) submitDesktopPaste(p *desktopPaste) {
	if a.rdPaste != p || p.prepared == nil || p.sending {
		return
	}
	if !a.desktopPasteTarget(p, p.s.Status()) {
		a.cancelDesktopPaste()
		return
	}
	p.sending = true
	// Re-offer even the previous text on the next explicit paste.
	p.d.clip = ""
	go func() {
		err := p.prepared.Paste()
		a.post(func() {
			if a.rdPaste == p {
				a.rdPaste = nil
				if err != nil && a.desktopPasteTarget(p, p.s.Status()) {
					a.desktopPasteError(err)
				}
			}
		})
	}()
}

func (a *App) desktopPasteError(err error) {
	a.toast(func(m locales.Messages) ui.Toast {
		msg := m.RdpPasteFailed()
		switch {
		case errors.Is(err, rdp.ErrFileClipboardUnavailable):
			msg = m.RdpPasteUnavailable()
		case errors.Is(err, rdp.ErrFileClipboardSource):
			msg = m.RdpPasteSource(strconv.Itoa(rdp.MaxClipboardFiles))
		case errors.Is(err, rdp.ErrFileClipboardRejected):
			msg = m.RdpPasteRejected()
		}
		return ui.Toast{Title: msg, Type: "error"}
	})
}

func (a *App) desktopPasteView(m locales.Messages) {
	anew(func() *desktopPaste { return a.rdPaste }, func(p *desktopPaste) {
		if p == nil {
			return
		}
		when(func() bool { return !a.desktopPasteTarget(p, p.s.Status()) }, a.cancelDesktopPaste)
		show(func() bool { return a.winState == p.w && a.rdPaste == p }, func() {
			a.desktopPasteSheet(m, p, func() {
				a.submitDesktopPaste(p)
			})
		})
	})
}

// desktopPasteSheet asks for one confirmation, which confirm takes. The
// buttons own the keyboard while the user reviews the list, including
// during scrolling: as it leaves them, the paste is canceled.
func (a *App) desktopPasteSheet(m locales.Messages, p *desktopPaste, confirm func()) {
	c := ui.Current()
	was := p.d.focused
	when(func() bool { return !c.WindowActive().Get() || c.WindowHidden().Get() || !was }, a.cancelDesktopPaste)
	open := true
	modal(&open, func(panel ui.Element) {
		sheet(panel, currentTokens())
		panel.KeepFocus()
		ui.Column().Style(style.Width(480), style.Gap(theme.Space(3)), style.Shrink(1), style.MinHeight(0)).Children(func() {
			a.desktopPasteReview(m, p)
			// Keep the keyboard on Cancel when the list replaces the spinner.
			ui.Row().Style(style.Gap(theme.Space(2)), style.Align(style.Center)).OnFocusLeave(func() {
				if a.rdPaste == p {
					a.cancelDesktopPaste()
					changes.Changed()
				}
			}).Children(func() {
				cancel := pill(m.Cancel(), false, false, false, func() { open = false }).AutoFocus()
				ui.Spacer()
				show(func() bool { return len(p.paths) == 0 || p.sending }, func() {
					ui.Spinner()
				}, func() {
					pill(m.Paste(), true, false, false, func() {
						cancel.Focus()
						confirm()
					})
				})
			})
		})
	})
	when(func() bool { return !open }, a.cancelDesktopPaste)
	p.shown = true
}

func (a *App) desktopPasteReview(m locales.Messages, p *desktopPaste) {
	title := func() string {
		title := m.Loading()
		if len(p.paths) != 0 {
			title = m.RdpPasteTitle(strconv.Itoa(len(p.paths)))
		}
		return title
	}
	anew(title, func(v string) {
		sheetTitle(v)
	})
	ui.Text(val(func() string { return a.pv(shownName(p.d.h.Label())) })).Style(style.FontSize(theme.Body), style.FontWeight(600))
	ui.Text(val(func() string { return a.pv(shownName(p.d.h.Target())) })).Style(style.FontSize(theme.Footnote), style.TextColor(currentTokens().TextMuted))
	show(func() bool { return len(p.paths) != 0 }, func() {
		sheetScroll(ui.ScrollView().Key("rdp:files").Style(style.MaxHeight(260), style.Shrink(1), style.MinHeight(0))).Children(func() {
			rows(func() []string { return p.paths }, func(_ int, path string) {
				ui.Text(val(func() string { return a.pv(shownName(path)) })).Style(style.FontSize(theme.Body), style.Width(style.Fill))
			})
		})
	})
}
