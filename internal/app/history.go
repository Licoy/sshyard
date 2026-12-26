package app

import (
	"context"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/shellhist"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

// The command history panel: the commands the shell kept on the focused
// session's host (or this computer, for a local shell), read from its
// history files, the newest first under the day they ran, each once.
// A command runs or is inserted in the focused terminal, is copied, or
// becomes a snippet. The panel reads the files again every historyEvery
// while it shows; nothing it reads is kept, but in memory for the
// terminals to complete from (sawHistory).

// historyEvery is how often the panel reads the files again; historyTimeout
// bounds one read; historyPage is how many commands the list shows before
// the button showing more.
const (
	historyEvery   = 30 * time.Second
	historyTimeout = 20 * time.Second
	historyPage    = 200
)

// historyState is what the panel read, of which host through which
// session, and how it shows it.
type historyState struct {
	host                string
	conn, connects, gen int
	running             bool
	at                  time.Time
	hist                shellhist.History
	read                bool
	err                 error
	// query and shell filter the list, "" shell for all; selected is the
	// command whose whole text shows
	query, shell, selected string
	limit                  int
	// tipOpen shows the sheet of the tip on bash's history
	tipOpen bool
	// inline shows each command's actions as buttons, the rows being wide
	// enough for them (rowActionsFit); else a More menu holds them.
	inline bool
}

// readLocalHistory reads this computer's history for the local shell sh;
// a variable so that tests can stand in.
var readLocalHistory = func(sh session.Shell) shellhist.History {
	home, _ := os.UserHomeDir()
	return shellhist.ReadLocal(shellhist.LocalCandidates(runtime.GOOS, home, os.Getenv), shellhist.LoginShell(sh.Path))
}

// historySource is the session through which the panel reads the history
// of cn's host: cn itself for a local shell, else a session on the server;
// with a note in place of the list when there is none.
func (a *App) historySource(m locales.Messages, cn *conn) (*conn, string) {
	switch {
	case cn == nil:
		return nil, m.HistoryNoSession()
	case isLocal(cn.host.ID):
		if strings.HasPrefix(a.shell(cn.host.ID).ID, "wsl:") {
			return nil, m.HistoryWSL()
		}
		return cn, ""
	case !cn.host.SSH():
		return nil, m.HistoryStream()
	}
	tc := a.sshConn(cn)
	switch {
	case tc == nil:
		return nil, m.HistoryNoTerminal()
	case tc.s.Status().State != session.Connected:
		return nil, m.MonitorNotConnected()
	}
	return tc, ""
}

// readHistory reads the history through src when it is time, or at once
// for now. Another host starts afresh; another session or a reconnect of
// the same host reads again at once, keeping what shows meanwhile.
func (a *App) readHistory(src *conn, now bool) {
	c := ui.Current()
	d := a.hist
	connects := 0
	if src.s != nil {
		connects = src.s.Status().Connects
	}
	if d.host != src.host.ID {
		d.gen++
		d.host, d.running = src.host.ID, false
		d.hist, d.read, d.err, d.selected, d.shell, d.limit = shellhist.History{}, false, nil, "", "", historyPage
		d.at = time.Time{}
	}
	if d.conn != src.id || d.connects != connects {
		d.conn, d.connects, d.at = src.id, connects, time.Time{}
	}
	if d.running {
		return
	}
	if wait := historyEvery - c.Now().Sub(d.at); !now && !d.at.IsZero() && wait > 0 {
		a.wake(wait)
		return
	}
	local := isLocal(src.host.ID)
	var client *ssh.Client
	var sh session.Shell
	if local {
		sh = a.shell(src.host.ID)
	} else if client = src.s.Client(); client == nil {
		return
	}
	d.running, d.at = true, c.Now()
	gen := d.gen
	go func() {
		var h shellhist.History
		var err error
		if local {
			h = readLocalHistory(sh)
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), historyTimeout)
			h, err = session.ReadHistory(ctx, client)
			cancel()
		}
		a.post(func() { a.historyRead(gen, h, err) })
	}()
}

// historyRead takes what the read of generation gen found, on the UI
// thread; one of a host no longer shown is dropped.
func (a *App) historyRead(gen int, h shellhist.History, err error) {
	d := a.hist
	if d.gen != gen {
		return
	}
	d.running, d.err = false, err
	if err != nil {
		return
	}
	d.hist, d.read = h, true
	a.sawHistory(d.host, h, d.at)
	if d.shell != "" && !h.Has(d.shell) {
		d.shell = ""
	}
}

// historyFilter is the entries of shell ("" any) holding every word of
// query, without regard to case.
func historyFilter(es []shellhist.Entry, shell, query string) []shellhist.Entry {
	words := strings.Fields(strings.ToLower(query))
	if shell == "" && len(words) == 0 {
		return es
	}
	var out []shellhist.Entry
	for _, e := range es {
		if shell != "" && e.Shell != shell {
			continue
		}
		cmd := strings.ToLower(e.Cmd)
		ok := true
		for _, w := range words {
			if !strings.Contains(cmd, w) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, e)
		}
	}
	return out
}

// historyDay heads the commands that ran on at's day, now being today.
func historyDay(m locales.Messages, at, now time.Time) string {
	if at.IsZero() {
		return m.HistoryUntimed()
	}
	at, now = at.Local(), now.Local()
	y, mo, d := at.Date()
	day := time.Date(y, mo, d, 0, 0, 0, 0, time.Local)
	ny, nm, nd := now.Date()
	today := time.Date(ny, nm, nd, 0, 0, 0, 0, time.Local)
	switch {
	case day.Equal(today):
		return m.HistoryToday()
	case day.Equal(today.AddDate(0, 0, -1)):
		return m.HistoryYesterday()
	}
	return at.Format("2006-01-02")
}

// historySnippetName is the name a snippet made of cmd starts with: its
// first line, its spaces folded, cut to fit.
func historySnippetName(cmd string) string {
	name := strings.Join(strings.Fields(strings.SplitN(cmd, "\n", 2)[0]), " ")
	if r := []rune(name); len(r) > 40 {
		name = string(r[:39]) + "…"
	}
	return name
}

// runHistory writes cmd to the focused terminal, with Enter for enter.
func (a *App) runHistory(m locales.Messages, cmd string, enter bool) {
	if err := a.sendInput(func() (string, error) { return cmd, nil }, enter); err != nil {
		a.toastError(snippetErrorText(m, err))
	}
}

// copyHistory puts cmd on the clipboard.
func (a *App) copyHistory(cmd string) {
	a.svc.WriteClipboard(cmd)
	a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.Copied()} })
}

// historySnippet opens the sheet of a new snippet holding cmd.
func (a *App) historySnippet(m locales.Messages, cmd string) {
	a.openSnippet(m, assets.Snippet{Name: historySnippetName(cmd)}, false)
	if f := a.snippets.form; f != nil {
		f.content = cmd
	}
}

// historyMenu is what can be done with cmd; disabled when there is no
// terminal to write it to.
func (a *App) historyMenu(m locales.Messages, cmd string, disabled bool) []menuEntry {
	return []menuEntry{
		{Icon: icons.Send, Label: m.HistoryRun(), Disabled: disabled, Do: func() { a.runHistory(m, cmd, true) }},
		{Icon: icons.Paste, Label: m.HistoryInsert(), Disabled: disabled, Do: func() { a.runHistory(m, cmd, false) }},
		menuSep,
		{Icon: icons.Copy, Label: m.Copy(), Do: func() { a.copyHistory(cmd) }},
		{Icon: icons.API, Label: m.HistoryAddSnippet(), Do: func() { a.historySnippet(m, cmd) }},
	}
}

// history is the history pane's state, made on first use.
func (a *App) history() *historyState {
	if a.hist == nil {
		a.hist = &historyState{limit: historyPage}
	}
	return a.hist
}

// historyHead is what the history pane's header holds after its name,
// how many commands there are, and its actions: the read going on, the
// tip on bash and the button reading them again.
func (a *App) historyHead(m locales.Messages, tok theme.Tokens) (lead func(), acts []barAction) {
	d := a.history()
	src, _ := a.historySource(m, a.focused())
	lead = func() {
		show(func() bool {
			src, _ := a.historySource(m, a.focused())
			return src != nil && d.read && len(d.hist.Entries) > 0
		}, func() {
			ui.Text(val(func() string { return strconv.Itoa(len(d.hist.Entries)) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.NoShrink(true))
		})
	}
	if src != nil && d.running {
		acts = append(acts, barAction{Key: "hist:reading", Show: func() ui.Element {
			return ui.Spinner()
		}})
	}
	if src != nil && d.read && historyTipShows(d.hist) {
		acts = append(acts, barAction{Key: "hist:tip", Button: IconButton{Icon: icons.Warning, Label: m.HistoryBashTipTitle(), Prominent: true, Size: Tiny},
			Do: func() { d.tipOpen = true }})
	}
	acts = append(acts, barAction{Key: "hist:refresh", Button: IconButton{Icon: icons.Refresh, Label: m.Refresh(), Disabled: src == nil || d.running, Size: Tiny},
		Do: func() {
			d.err = nil
			a.readHistory(src, true)
		}})
	return lead, acts
}

// historyPanel is the command history pane under its header: the search
// and the shells over the list, and at the foot the terminal commands go
// to.
func (a *App) historyPanel(m locales.Messages, tok theme.Tokens) {
	always(func() {
		a.history()
		if src, _ := a.historySource(m, a.focused()); src != nil {
			a.readHistory(src, false)
		}
	})
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		show(func() bool { src, _ := a.historySource(m, a.focused()); return src == nil }, func() {
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(0, theme.Space(4))).Children(func() {
				on(func() string { _, note := a.historySource(m, a.focused()); return note }, func(note string) { panelNote(tok, note) })
			})
		}, func() {
			a.historyBody(m, tok)
		})
		a.snippetFoot(m, tok)
	})
}

// historyBody is the search, the tip on bash, the shells' tabs and the
// commands matching.
func (a *App) historyBody(m locales.Messages, tok theme.Tokens) {
	anew(func() *historyState { return a.hist }, func(d *historyState) {
		h := func() shellhist.History { return d.hist }
		empty := func() bool { return d.read && len(h().Entries) == 0 }
		ui.Column().Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(0, theme.Space(3), theme.Space(2), theme.Space(3)), style.Gap(theme.Space(2))).Children(func() {
			show(func() bool { return !empty() }, func() {
				searchField(m, tok, &d.query, m.HistorySearch())
			})
			show(func() bool { return d.err != nil }, func() {
				ui.Row().Key("hist:err").Style(style.Width(style.Fill), style.Padding(theme.Space(2), theme.Space(2.5)), style.Gap(theme.Space(2)), style.Radius(theme.RadiusControl), style.Background(tok.Warning.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(tok.Warning.Alpha(0.3))).Children(func() {
					ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.Warning))
					ui.Text(val(func() string { return m.HistoryFailed(a.pv(d.err.Error())) })).Style(style.FontSize(theme.Footnote), style.Grow(1), style.Shrink(1))
				})
			})
		})
		show(func() bool { return len(h().Shells) > 1 }, func() {
			hits := computed(func() []shellhist.Entry { return historyFilter(h().Entries, "", d.query) })
			ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.NoShrink(true)).Key("hist:shells").Role(ui.RoleTabList).Label(m.HistoryFilterShell()).Children(func() {
				ui.Row().Style(style.Gap(theme.Space(1.5)), style.Padding(0, theme.Space(3), theme.Space(2), theme.Space(3))).Children(func() {
					a.snippetTab(tok, m.HistoryAll(), func() int { return len(hits()) }, func() bool { return d.shell == "" }, func() { d.shell = "" })
					rows(func() []string { return h().Shells }, func(_ int, sh string) {
						a.snippetTab(tok, sh, func() int {
							n := 0
							for _, e := range hits() {
								if e.Shell == sh {
									n++
								}
							}
							return n
						}, func() bool { return d.shell == sh }, func() { d.shell = sh })
					})
				})
			})
		})
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
		anew(func() int {
			switch {
			case !d.read:
				return 1
			case empty():
				return 2
			default:
				return 3
			}
		}, func(v int) {
			switch v {
			case 1: // !d.read
				ui.Column().Key("hist:wait").Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(theme.Space(3), theme.Space(4))).Children(func() {
					show(func() bool { return d.err == nil }, func() {
						ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
							ui.Spinner()
							panelNote(tok, m.HistoryReading())
						})
					})
				})
			case 2: // empty()
				ui.Column().Key("hist:intro").Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Overflow(style.Clip), style.Width(style.Fill), style.Padding(theme.Space(4), theme.Space(8)), style.Gap(theme.Space(3)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					softTile(icons.History, tok.Accent, 44)
					ui.Column().Style(style.Width(style.Fill), style.Gap(theme.Space(1)), style.Align(style.Center)).Children(func() {
						ui.Text(m.HistoryNoneTitle()).Style(style.FontSize(theme.Title3), style.FontWeight(600), style.TextAlign(style.Center))
						ui.Text(m.HistoryNoneHint()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.TextAlign(style.Center))
					})
				})
			case 3: //
				a.historyList(m, tok, d, computed(func() []shellhist.Entry { return historyFilter(h().Entries, d.shell, d.query) }))
			}
		})
		a.historyTip(m, tok)
	})
}

// historyTipShows reports whether the tip on bash's history applies: the
// user's shell is bash (or unknown, with bash's history alone), whose
// history keeps no times.
func historyTipShows(h shellhist.History) bool {
	bash := h.Login == shellhist.Bash || h.Login == "" && len(h.Shells) == 1
	return bash && h.Has(shellhist.Bash) && !h.Timed(shellhist.Bash)
}

// historyTipLines are what the tip on bash suggests for ~/.bashrc.
const historyTipLines = "export HISTTIMEFORMAT='%F %T '\nPROMPT_COMMAND=\"history -a${PROMPT_COMMAND:+; $PROMPT_COMMAND}\""

// historyTip is the sheet saying why bash's history shows neither times
// nor the commands of the open shells, and what makes it.
func (a *App) historyTip(m locales.Messages, tok theme.Tokens) {
	anew(func() *historyState { return a.hist }, func(d *historyState) {
		show(func() bool { return d.tipOpen }, func() {
			modal(&d.tipOpen, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Width(440), style.Gap(theme.Space(3))).Children(func() {
					ui.Row().Style(style.Gap(theme.Space(2.5)), style.Align(style.Center)).Children(func() {
						softTile(icons.Warning, tok.Warning, 28)
						sheetTitle(m.HistoryBashTipTitle())
					})
					ui.Text(m.HistoryBashTip()).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted))
					ui.ScrollView().Key("hist:tip:code").Style(style.Width(style.Fill), style.Radius(theme.RadiusSmall), style.BorderWidth(1), style.BorderColor(tok.Line), style.Dynamic(val(func() style.Attr { return style.Background(a.contentSurfaceFill(tok.Inset)) }))).Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(2.5), theme.Space(3))).Children(func() {
							ui.Text(historyTipLines).Style(style.FontSize(theme.Footnote), style.Dynamic(val(func() style.Attr { return style.Font(a.termFamily()) })))
						})
					})
					ui.Row().Style(style.Gap(theme.Space(2))).Children(func() {
						ui.Spacer()
						pill(m.HistoryTipCopy(), false, false, false, func() {
							a.copyHistory(historyTipLines)
						})
						pill(m.Close(), true, false, false, func() {
							d.tipOpen = false
						})
					})
				})
			})
		})
	})
}

// historyList is the commands hits, under the day they ran, as many as the
// list shows so far.
func (a *App) historyList(m locales.Messages, tok theme.Tokens, d *historyState, hits func() []shellhist.Entry) {
	c := ui.Current()
	type line struct {
		e     shellhist.Entry
		day   string // set on the first of a day
		first bool
	}
	lines := computed(func() []line {
		all := hits()
		out := make([]line, 0, min(len(all), d.limit))
		now, last := c.Now(), "\x00"
		for _, e := range all[:min(len(all), d.limit)] {
			l := line{e: e, first: len(out) == 0}
			if day := historyDay(m, e.At, now); day != last {
				l.day, last = day, day
			}
			out = append(out, l)
		}
		return out
	})
	gutterScroll(ui.ScrollView().Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Width(style.Fill))).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(2)), style.Gap(theme.Space(0.5))).Children(func() {
			rows(lines, func(i int, l line) {
				if l.day != "" || l.first {
					a.historySection(tok, l.day, l.first)
				}
				a.historyRow(m, tok, d, i, l.e)
			})
			show(func() bool { return len(hits()) > d.limit }, func() {
				ui.Row().Style(style.Width(style.Fill), style.Padding(theme.Space(2)), style.Justify(style.Center)).Children(func() {
					on(func() int { return len(hits()) - d.limit }, func(more int) {
						pill(m.HistoryShowMore(more), false, false, false, func() { d.limit += historyPage })
					})
				})
			})
			show(func() bool { return len(hits()) == 0 }, func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(8), theme.Space(4)), style.Align(style.Center)).Children(func() {
					panelNote(tok, m.HistoryNoMatch())
				})
			})
		})
	})
}

// historySection heads the commands of a day in the list.
func (a *App) historySection(tok theme.Tokens, day string, first bool) {
	top := theme.Space(3)
	if first {
		top = theme.Space(1)
	}
	ui.Row().Key("hist:sec:"+day).Style(style.Width(style.Fill), style.Padding(top, theme.Space(2), theme.Space(1), theme.Space(2)), style.Gap(theme.Space(1.5)), style.Align(style.Center)).Children(func() {
		ui.Icon(icons.History.SVG).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(tok.TextMuted))
		ui.Text(day).Style(style.FontSize(theme.Caption), style.FontWeight(600), style.TextColor(tok.TextMuted), style.Shrink(1), style.SingleLine(true))
	})
}

// historyMeta is the line under a command: when it ran, its shell, how
// many times it ran and how many lines it has.
func historyMeta(m locales.Messages, e shellhist.Entry) string {
	var parts []string
	if !e.At.IsZero() {
		parts = append(parts, e.At.Local().Format("15:04"))
	}
	parts = append(parts, e.Shell)
	if e.Count > 1 {
		parts = append(parts, m.HistoryRuns(e.Count))
	}
	if n := strings.Count(e.Cmd, "\n") + 1; n > 1 {
		parts = append(parts, m.HistoryLines(n))
	}
	return strings.Join(parts, " · ")
}

// historyRow is a command: its first line and what is known of it, with
// the button running it and, as wide as the panel allows, an IconButton
// for each of its other actions or a More menu of them, which a right
// click lists too. Chosen, it opens on its whole text.
func (a *App) historyRow(m locales.Messages, tok theme.Tokens, d *historyState, i int, e shellhist.Entry) {
	disabled := func() bool { cn := a.snippetTarget(); return cn == nil || cn.tv.snippetSending }
	key := strconv.Itoa(i)
	sel := func() bool { return d.selected == e.Cmd }
	fam := func() string { return a.termFamily() }
	more := "hist:more:" + key
	box := ui.Column().Key("hist:row:"+key).Style(style.Width(style.Fill), style.Radius(theme.RadiusControl))
	ui.Watch(box.Size().Get, func(size, _ ui.Size) {
		if fit := rowActionsFit(size.Width, theme.Space(1)+theme.Space(4), 4); fit != d.inline {
			d.inline = fit
			changes.Changed()
		}
	})
	boxOver := hoverOf(box)
	box.Style(style.Dynamic(val(func() style.Attr {
		switch {
		case sel():

			return style.Of(style.Background(tok.Accent.Alpha(accentWash(tok))))
		case boxOver() || a.menu.key == more:

			return style.Of(style.Background(tok.Hover))
		}
		return style.Of()
	})))
	box.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(0, theme.Space(1), 0, 0), style.Gap(theme.Space(0.5)), style.Align(style.Center)).Children(func() {
			row := ui.ButtonBase().Key("hist:select:"+key).Label(m.HistoryShowWhole()).Checked(val(sel)).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Padding(theme.Space(1.5), theme.Space(2)), style.Gap(theme.Space(0.5)), style.Align(style.Start), style.Justify(style.Start), style.Cursor(style.CursorPointer))
			row.Style(style.Background(tok.Accent.Alpha(0)), style.TextColor(tok.Text))
			row.Children(func() {
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(theme.Space(0.5))).Children(func() {
					show(func() bool { return !sel() }, func() {
						ui.Text(val(func() string { return a.pv(strings.SplitN(e.Cmd, "\n", 2)[0]) })).Style(style.FontSize(theme.Footnote), style.SingleLine(true), style.Dynamic(val(func() style.Attr { return style.Font(fam()) })))
					})
					ui.Text(historyMeta(m, e)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
				})
			})
			row.OnClick(func() {
				if sel() {
					d.selected = ""
				} else {
					d.selected = e.Cmd
				}
			})
			liveIconButton(func() IconButton {
				return IconButton{Icon: icons.Send, Label: m.HistoryRun(), Disabled: disabled(), Size: Small}
			}, func() {
				a.runHistory(m, e.Cmd, true)
			})
			show(func() bool { return !d.inline }, func() {
				a.menuButton(more, func() IconButton { return IconButton{Icon: icons.More, Label: m.MoreActions(), Size: Small} }, func() []menuEntry { return a.historyMenu(m, e.Cmd, disabled()) })
			}, func() {
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Paste, Label: m.HistoryInsert(), Disabled: disabled(), Size: Small}
				}, func() {
					a.runHistory(m, e.Cmd, false)
				})
				IconButton{Icon: icons.Copy, Label: m.Copy(), Size: Small}.Show(func() {
					a.copyHistory(e.Cmd)
				})
				IconButton{Icon: icons.API, Label: m.HistoryAddSnippet(), Size: Small}.Show(func() {
					a.historySnippet(m, e.Cmd)
				})
			})
		})
		show(sel, func() {
			ui.Column().Key("hist:detail").Style(style.Width(style.Fill), style.Padding(0, theme.Space(2), theme.Space(2), theme.Space(2))).Children(func() {
				ui.ScrollView().Key("hist:body").Style(style.Width(style.Fill), style.MaxHeight(theme.Space(40)), style.Radius(theme.RadiusSmall), style.BorderWidth(1), style.BorderColor(tok.Line), style.Dynamic(val(func() style.Attr { return style.Background(a.contentSurfaceFill(tok.Inset)) }))).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(2), theme.Space(2.5))).Children(func() {
						ui.Text(val(func() string { return a.pv(e.Cmd) })).Style(style.FontSize(theme.Footnote), style.Dynamic(val(func() style.Attr { return style.Font(fam()) })))
					})
				})
			})
		})
	})
	a.contextMenu(box, func() []menuEntry { return a.historyMenu(m, e.Cmd, disabled()) })
}
