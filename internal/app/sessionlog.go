package app

import (
	"errors"
	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/settings"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/termlog"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/internal/vt"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The session logs pane lists the terminals: it starts and stops each
// one's log, a file of what it printed from then on, and saves what a
// terminal holds already; then the logs written last. A log starts on its
// own only for a host set to log its terminals (Host.SessionLog), as one
// connects.

var errLogNoTerminal = errors.New("log: not a terminal pane")

// recentMax is how many logs the pane lists as written last.
const recentMax = 12

// logsState is the session logs pane's: the logs written last, as last
// listed from dir.
type logsState struct {
	recent  []recentLog
	dir     string
	listing bool
}

// recentLog is a log file of the folder.
type recentLog struct {
	Path, Host string
	Size       int64
	Mod        time.Time
}

// recentLogs are the n logs of dir written last, the last first: those of
// its hosts' folders.
func recentLogs(dir string, n int) []recentLog {
	var out []recentLog
	hosts, _ := os.ReadDir(dir)
	for _, h := range hosts {
		if !h.IsDir() {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(dir, h.Name()))
		for _, f := range files {
			if f.IsDir() || filepath.Ext(f.Name()) != ".log" {
				continue
			}
			if info, err := f.Info(); err == nil {
				out = append(out, recentLog{Path: filepath.Join(dir, h.Name(), f.Name()), Host: h.Name(), Size: info.Size(), Mod: info.ModTime()})
			}
		}
	}
	slices.SortFunc(out, func(a, b recentLog) int { return b.Mod.Compare(a.Mod) })
	return out[:min(n, len(out))]
}

// listLogs lists the logs written last again, in the background.
func (a *App) listLogs() {
	if a.logs.listing {
		return
	}
	a.logs.listing = true
	dir := a.logDir()
	go func() {
		recent := recentLogs(dir, recentMax)
		a.post(func() {
			a.logs.recent, a.logs.dir, a.logs.listing = recent, dir, false
		})
	}()
}

// logDir is the folder the session logs go to, a folder of each host's
// in it.
func (a *App) logDir() string {
	if d := a.settings.SessionLog.Dir; d != "" {
		return d
	}
	return filepath.Join(a.localHome(), "SSHYard", "logs")
}

// startLog starts the log of terminal pane c, from what it prints next.
func (a *App) startLog(c *conn) error {
	if c == nil || c.kind != layout.Terminal || c.s == nil {
		return errLogNoTerminal
	}
	if c.log != nil {
		return nil
	}
	h := a.liveHost(c.host)
	st := a.settings.SessionLog
	r, err := termlog.Start(a.logDir(), termlog.Header{Name: h.Label(), Target: h.Target()}, termlog.Options{Raw: st.Raw, Stamps: st.Stamps}, time.Now(), a.invalidate)
	if err != nil {
		return err
	}
	c.log, c.logConns = r, c.s.Status().Connects
	if st.Raw {
		c.s.SetOutputTap(r.Raw)
	} else {
		c.s.Term.SetLineHook(r.Line)
	}
	return nil
}

// watchLogs marks in each log where its session connected again, and
// starts the log of a terminal of a host set to log them as it connects,
// once.
func (a *App) watchLogs(m locales.Messages) {
	for _, c := range a.conns {
		if c.kind != layout.Terminal || c.s == nil {
			continue
		}
		st := c.s.Status()
		if c.log != nil && st.Connects != c.logConns {
			if c.logConns > 0 {
				c.log.Mark(m.LogReconnected(), time.Now())
			}
			c.logConns = st.Connects
		}
		if c.log == nil && !c.autoLog && st.State == session.Connected && a.liveHost(c.host).SessionLog {
			c.autoLog = true
			if err := a.startLog(c); err != nil {
				a.logToast(err)
			}
		}
	}
}

// setHostLog sets whether the terminals of host id are logged as they
// connect.
func (a *App) setHostLog(id string, on bool) {
	h, ok := a.store.Get(id)
	if !ok {
		return
	}
	h.SessionLog = on
	if _, err := a.store.Update(h); err != nil {
		a.logToast(err)
	}
}

// setLogFormat sets how the logs to come are written.
func (a *App) setLogFormat(raw, stamps bool) error {
	st := a.settings
	st.SessionLog.Raw, st.SessionLog.Stamps = raw, stamps
	return a.ApplySettings(st)
}

// stopLog ends the log of c with the line its terminal is on; the file is
// closed in the background, a failure not reported yet told then.
func (a *App) stopLog(c *conn) {
	r := c.log
	if r == nil {
		return
	}
	c.log = nil
	c.s.Term.SetLineHook(nil)
	c.s.SetOutputTap(nil)
	tail, failed := c.s.Term.CursorLine(), r.Err() != nil
	go func() {
		err := r.Close(tail, time.Now())
		a.post(func() {
			if err != nil && !failed {
				a.logToast(err)
			}
			a.listLogs()
		})
	}()
}

// toggleLog starts the log of c, or stops it.
func (a *App) toggleLog(c *conn) {
	if c.log != nil {
		a.stopLog(c)
		return
	}
	if err := a.startLog(c); err != nil {
		a.logToast(err)
	}
}

func (a *App) logToast(err error) {
	a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.LogFailed(err.Error()), Type: "error"} })
}

// logCount is how many terminals are being logged, and whether the log of
// any of them failed.
func (a *App) logCount() (n int, failed bool) {
	for _, c := range a.conns {
		if c.log != nil {
			n++
			failed = failed || c.log.Err() != nil
		}
	}
	return n, failed
}

// bufferText is all a terminal holds, its scrollback and its screen, as
// text.
func bufferText(t *vt.Terminal) string {
	text := t.Text(vt.Pos{}, vt.Pos{Line: math.MaxInt32, Col: math.MaxInt32})
	return strings.TrimRight(text, " \n") + "\n"
}

// saveBuffer saves what terminal c holds to a file asked for.
func (a *App) saveBuffer(c *conn, m locales.Messages) {
	if a.p.SaveFile == nil || c.s == nil {
		return
	}
	text := bufferText(c.s.Term)
	dir, title := a.logDir(), m.LogSaveOutput()
	name := termlog.SafeName(a.liveHost(c.host).Label()) + "_" + time.Now().Format("2006-01-02_150405") + ".txt"
	go func() {
		if os.MkdirAll(dir, 0o700) != nil {
			dir = a.localHome()
		}
		path, err := a.p.SaveFile(title, filepath.Join(dir, name))
		if err == nil && path != "" {
			err = os.WriteFile(path, []byte(text), 0o600)
		}
		a.post(func() {
			switch {
			case err != nil:
				a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.LogSaveFailed(err.Error()), Type: "error"} })
			case path != "":
				a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.LogSaved(path)} })
			}
		})
	}()
}

// openLogDir shows the logs folder, made when it is not there yet.
func (a *App) openLogDir() {
	if a.p.OpenPath == nil {
		return
	}
	dir := a.logDir()
	go func() {
		err := os.MkdirAll(dir, 0o700)
		if err == nil {
			err = a.p.OpenPath(dir)
		}
		if err != nil {
			a.post(func() { a.logToast(err) })
		}
	}()
}

// chooseLogDir asks for the folder of the logs to come.
func (a *App) chooseLogDir(m locales.Messages) {
	if a.p.PickFolder == nil {
		return
	}
	title, start := m.LogChooseFolder(), a.logDir()
	go func() {
		dir, err := a.p.PickFolder(title, start)
		a.post(func() {
			if err != nil {
				a.logToast(err)
				return
			}
			if dir != "" {
				a.setLogDir(dir)
			}
		})
	}()
}

// setLogDir makes dir the folder of the logs to come; those being kept
// stay where they are.
func (a *App) setLogDir(dir string) error {
	st := a.settings
	st.SessionLog.Dir = dir
	err := a.ApplySettings(st)
	a.listLogs()
	return err
}

// logPanel is what the session logs pane shows: the folder and how logs
// are written, then the terminals, each with its log, and the logs
// written last.
func (a *App) logPanel(m locales.Messages, tok theme.Tokens) {
	panes := func() []*conn { return a.terminalPanes(a.allTabs()) }
	n := func() int { v, _ := a.logCount(); return v }
	st := func() settings.SessionLog { return a.settings.SessionLog }
	ui.Column().Key("logs").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Key("log:dir").Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(theme.Space(2), theme.Space(2), theme.Space(1), theme.Space(4)), style.Gap(theme.Space(1.5)), style.Align(style.Center)).Children(func() {
			ui.Icon(icons.Folder.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.TextMuted))
			ui.Text(val(func() string { return a.logDir() })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Grow(1), style.Shrink(1), style.MinWidth(0)).Tooltip(val(func() string { return a.logDir() }))
			liveIconButton(func() IconButton {
				return IconButton{Icon: icons.OpenFile, Label: m.LogOpenFolder(), Disabled: a.p.OpenPath == nil, Size: Small}
			}, func() {
				a.openLogDir()
			})
			liveIconButton(func() IconButton {
				return IconButton{Icon: icons.Edit, Label: m.LogChooseFolder(), Disabled: a.p.PickFolder == nil, Size: Small}
			}, func() {
				a.chooseLogDir(m)
			})
		})
		// How the logs to come are written.
		ui.Row().Key("log:format").Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(theme.Space(1), theme.Space(3), theme.Space(2), theme.Space(4)), style.Gap(theme.Space(3)), style.Align(style.Center)).Children(func() {
			var format int
			linked(&format, func() int {
				format := 0
				if st().Raw {
					format = 1
				}
				return format
			})
			var stamps bool
			linked(&stamps, func() bool { return st().Stamps })
			apply := func() {
				if err := a.setLogFormat(format == 1, stamps); err != nil {
					a.logToast(err)
				}
			}
			formSegmented(&format, false, m.LogFormatText(), m.LogFormatRaw()).Label(m.LogFormat()).Tooltip(m.LogFormatHint()).Style(style.NoShrink(true)).OnChange(apply)
			formDisabled(edit(&stamps, func(sig *ui.Signal[bool]) ui.Element { return ui.Checkbox(sig, m.LogStamps()) }), val(func() bool { return st().Raw })).Style(style.Shrink(1)).OnChange(apply)
		})
		ui.Row().Key("log:all").Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(0, theme.Space(2), theme.Space(2), theme.Space(4)), style.Gap(theme.Space(1)), style.Align(style.Center)).Children(func() {
			ui.Text(val(func() string { return m.LogRecordingCount(n()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Grow(1), style.Shrink(1))
			liveIconButton(func() IconButton {
				return IconButton{Icon: icons.Record, Label: m.LogStartAll(), Disabled: n() == len(panes()), Size: Small}
			}, func() {
				for _, cn := range panes() {
					if err := a.startLog(cn); err != nil {
						a.logToast(err)
						break
					}
				}
			})
			liveIconButton(func() IconButton {
				return IconButton{Icon: icons.Stop, Label: m.LogStopAll(), Disabled: n() == 0, Size: Small}
			}, func() {
				for _, cn := range a.conns {
					a.stopLog(cn)
				}
			})
		})
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
		gutterScroll(ui.ScrollView().Key("log:list").Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Width(style.Fill))).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(2)), style.Gap(theme.Space(0.5))).Children(func() {
				show(func() bool { return len(panes()) == 0 }, func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(6), theme.Space(4)), style.Align(style.Center)).Children(func() {
						panelNote(tok, m.LogNoTerminal())
					})
				})
				rows(panes, func(_ int, cn *conn) {
					a.logRow(m, tok, cn)
				})
				a.recentLogsList(m, tok)
			})
		})
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
		ui.Column().Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(theme.Space(3))).Children(func() {
			panelNote(tok, m.LogNote())
		})
	})
}

// logRow is a terminal of the logs pane: its log, kept or not, how long
// and big it is so far, and whether its host's terminals are logged as
// they connect.
func (a *App) logRow(m locales.Messages, tok theme.Tokens, cn *conn) {
	anew(func() *termlog.Recorder { return cn.log }, func(r *termlog.Recorder) {
		ui.Column().Key("log:row:"+strconv.Itoa(cn.id)).Style(style.Width(style.Fill), style.Padding(theme.Space(1), theme.Space(2)), style.Gap(theme.Space(0.5)), style.Radius(theme.RadiusControl)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.MinHeight(24), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
				anew(func() style.Color { return stateColor(tok, cn.s.Status().State) }, func(v style.Color) {
					dot(v)
				})
				ui.Text(val(func() string { return a.paneName(cn) })).Style(style.FontSize(theme.Footnote), style.SingleLine(true), style.Grow(1), style.Shrink(1), style.MinWidth(0))
				show(func() bool { return r != nil && r.Err() == nil }, func() {
					d := func() time.Duration { return time.Since(r.Started()) }
					tickDur(d)
					ui.Text(val(func() string { return fmtDur(m, d()) + " · " + humanSize(r.Size()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.NoShrink(true))
				})
				label := m.LogStart()
				if r != nil {
					label = m.LogStop()
				}
				IconButton{Icon: icons.Record, On: icons.RecordOn, Label: label, Active: r != nil, Toggle: true, Size: Small}.Show(func() {
					a.toggleLog(cn)
				})
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Save, Label: m.LogSaveOutput(), Disabled: a.p.SaveFile == nil, Size: Small}
				}, func() {
					a.saveBuffer(cn, m)
				})
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.FileText, Label: m.LogOpenFile(), Disabled: r == nil || a.p.OpenPath == nil, Size: Small}
				}, func() {
					if r != nil {
						a.openLogFile(r.Path())
					}
				})
			})
			show(func() bool {
				_, ok := a.store.Get(cn.host.ID)
				return ok
			}, func() {
				h := func() assets.Host { v, _ := a.store.Get(cn.host.ID); return v }
				var auto bool
				linked(&auto, func() bool {
					auto := h().SessionLog
					return auto
				})
				formCheckbox(&auto, m.LogAuto()).Style(style.MarginStart(theme.Space(3.5))).OnChange(func() {
					a.setHostLog(h().ID, auto)
				})
			})
			show(func() bool { return r != nil && r.Err() != nil }, func() {
				ui.Text(val(func() string { return m.LogFailed(r.Err().Error()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.Danger), style.Width(style.Fill))
			})
		})
	})
}

// openLogFile opens the log at path with its app.
func (a *App) openLogFile(path string) {
	if a.p.OpenPath == nil {
		return
	}
	go func() {
		if err := a.p.OpenPath(path); err != nil {
			a.post(func() { a.logToast(err) })
		}
	}()
}

// recentLogsList is the logs of the folder written last, each opened as
// it is clicked.
func (a *App) recentLogsList(m locales.Messages, tok theme.Tokens) {
	when(func() bool { return a.logs.dir != a.logDir() }, func() {
		a.listLogs()
	})
	ui.Row().Key("log:recent").Style(style.Width(style.Fill), style.Padding(theme.Space(3), theme.Space(2), theme.Space(1), theme.Space(2)), style.Gap(theme.Space(1)), style.Align(style.Center)).Children(func() {
		ui.Text(m.LogRecent()).Style(style.FontSize(theme.Caption), style.FontWeight(600), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Grow(1))
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.Refresh, Label: m.Refresh(), Disabled: a.logs.listing, Size: Small}
		}, func() {
			a.listLogs()
		})
	})
	show(func() bool { return len(a.logs.recent) == 0 }, func() {
		ui.Text(m.LogRecentNone()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Padding(0, theme.Space(2)))
	}, func() {
		rows(func() []recentLog { return a.logs.recent }, func(_ int, l recentLog) {
			row := ui.Row().Key("log:file:"+l.Path).Style(style.Width(style.Fill), style.MinHeight(28), style.Padding(theme.Space(1), theme.Space(2)), style.Gap(theme.Space(2)), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Cursor(style.CursorPointer)).Label(m.LogOpenFile() + " " + filepath.Base(l.Path)).Tooltip(l.Path)
			rowOver := hoverOf(row)
			row.Style(style.Dynamic(val(func() style.Attr {
				if rowOver() {
					return style.Of(style.Background(tok.Hover))
				}
				return style.Of()
			})))
			row.Children(func() {
				ui.Icon(icons.FileText.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.TextMuted))
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(1)).Children(func() {
					ui.Text(val(func() string { return a.pv(l.Host) })).Style(style.FontSize(theme.Footnote), style.SingleLine(true))
					ui.Text(l.Mod.Format("2006-01-02 15:04")+" · "+humanSize(l.Size)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
				})
			})
			row.OnClick(func() {
				a.openLogFile(l.Path)
			})
		})
	})
}
