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
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func desktopPasteKey(ev ui.InputEvent) bool {
	return ev.Key == ui.KeyV && ev.Mods == ui.Ctrl || ev.Key == ui.KeyInsert && ev.Mods == ui.Shift
}

func hasDesktopURLs(formats []transfer.Format) bool {
	return slices.Contains(formats, transfer.FileList) || slices.Contains(formats, transfer.URIList)
}

// offerClipboard only syncs plain text on focus. File managers can also
// supply a text representation containing the full local paths.
func (d *desktop) offerClipboard(svc ui.Services) {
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
func (a *App) pasteDesktop(d *desktop, svc ui.Services) bool {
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

func (a *App) desktopPasteView(c *ui.Context, m locales.Messages) {
	p := a.rdPaste
	if p == nil {
		return
	}
	if !a.desktopPasteTarget(p, p.s.Status()) {
		a.cancelDesktopPaste()
		return
	}
	if a.winState == p.w && a.desktopPasteSheet(c, m, p) {
		a.submitDesktopPaste(p)
	}
}

// desktopPasteSheet reports one confirmation. The buttons own the
// keyboard while the user reviews the list, including during scrolling.
func (a *App) desktopPasteSheet(c *ui.Context, m locales.Messages, p *desktopPaste) bool {
	if !c.WindowActive() || c.WindowHidden() || !p.shown && !p.d.focused {
		a.cancelDesktopPaste()
		return false
	}
	open, confirm, focused := true, false, false
	sheet(ui.Modal(c.Key("rdp:paste"), &open, func() {
		ui.Column(c).Width(480).Gap(theme.Space(3)).Shrink(1).MinHeight(0).Children(func() {
			a.desktopPasteReview(c, m, p)
			// Keep the keyboard on Cancel when the list replaces the spinner.
			ui.Row(c.Key("rdp:actions")).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
				cancel, clicked := pillEl(c, m.Cancel(), false, false, false)
				focused = cancel.Focused()
				open = open && !clicked
				ui.Spacer(c)
				if len(p.paths) == 0 || p.sending {
					ui.Spinner(c)
				} else {
					paste, clicked := pillEl(c, m.Paste(), true, false, false)
					focused = focused || paste.Focused()
					confirm = clicked
					if confirm {
						cancel.Focus()
					}
				}
			})
		})
	}), currentTokens(c)).KeepFocus()
	if !open || p.shown && !focused {
		a.cancelDesktopPaste()
		return false
	}
	p.shown = true
	return confirm
}

func (a *App) desktopPasteReview(c *ui.Context, m locales.Messages, p *desktopPaste) {
	title := m.Loading()
	if len(p.paths) != 0 {
		title = m.RdpPasteTitle(strconv.Itoa(len(p.paths)))
	}
	sheetTitle(c, title)
	ui.Text(c, a.pv(shownName(p.d.h.Label()))).FontSize(theme.Body).FontWeight(600)
	ui.Text(c, a.pv(shownName(p.d.h.Target()))).FontSize(theme.Footnote).TextColor(currentTokens(c).TextMuted)
	if len(p.paths) != 0 {
		sheetScroll(ui.Scroll(c.Key("rdp:files")).MaxHeight(260).Shrink(1).MinHeight(0)).Children(func() {
			for _, path := range p.paths {
				ui.Text(c, a.pv(shownName(path))).FontSize(theme.Body).FillWidth()
			}
		})
	}
}
