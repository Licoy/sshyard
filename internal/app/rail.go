package app

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The right edge of the workspace: a rail of IconButtons opening the tool
// panes (the system monitor, the host's details, the snippets and the
// others; see toolpane.go) and actions on the focused session. The user
// hides the items they do not use (settings.RailHidden); what they open
// stays in the menus, the shortcuts and the command palette.

// railItem is an item of the rail: its ID, which the settings keep, the
// group it shows in (a separator falls between two groups), its icon and
// what it is called where the user chooses the items.
type railItem struct {
	id    string
	group int
	icon  *icons.Icon
	name  func(locales.Messages) string
}

// railBottom is the group under the rail's spacer: ways to reach a new
// host.
const railBottom = 3

// railItems are the rail's items in its order: the panels on the host,
// then actions on the focused session, then the tool panes working on the
// sessions, then the bottom group. An ID never changes once released.
var railItems = []railItem{
	{"monitor", 0, icons.Monitor, locales.Messages.SystemMonitor},
	{"usage", 0, icons.Usage, locales.Messages.ProcessUsage},
	{"services", 0, icons.Services, locales.Messages.SystemServices},
	{"host", 0, icons.Info, locales.Messages.HostDetails},
	{"files", 1, icons.Folder, locales.Messages.Sftp},
	{"docker", 1, icons.Docker, locales.Messages.DockerManager},
	{"tmux", 1, icons.Tmux, locales.Messages.TmuxManager},
	{"ai", 1, icons.Robot, locales.Messages.AiSettings},
	{"forward", 1, icons.Forward, locales.Messages.NewForward},
	{"snippets", 2, icons.API, locales.Messages.Snippets},
	{"history", 2, icons.History, locales.Messages.CommandHistory},
	{"broadcast", 2, icons.Broadcast, locales.Messages.Broadcast},
	{"logs", 2, icons.FileText, locales.Messages.SessionLogs},
	{"quick", railBottom, icons.Quick, locales.Messages.QuickConnect},
	{"import", railBottom, icons.Import, locales.Messages.ImportSSHConfig},
}

// railSep stands for a separator in railRows.
const railSep = "-"

// railRows are the IDs of the rail's items not hidden, in its order: top
// above the spacer, with railSep between two groups that both keep an
// item, so an empty group leaves no separator; bottom under it. An ID in
// hidden that names no item is ignored.
func railRows(hidden []string) (top, bottom []string) {
	group := -1
	for _, it := range railItems {
		switch {
		case slices.Contains(hidden, it.id):
		case it.group == railBottom:
			bottom = append(bottom, it.id)
		default:
			if group >= 0 && it.group != group {
				top = append(top, railSep)
			}
			group = it.group
			top = append(top, it.id)
		}
	}
	return top, bottom
}

// railGrip is how wide the handle over the rail's line is: as far past the
// line on each side as the narrowest rail's buttons keep from it.
const railGrip = 7

// railDivider is the line at the rail's left edge, with a handle over it
// that takes no room of its own, and returns the rail's width. A drag only
// previews the width in this window; it is saved once let go.
func (a *App) railDivider(m locales.Messages, tok theme.Tokens) (width func() float32) {
	anew(func() style.Color { return a.chromeFill(tok.Glass) }, func(fill style.Color) {
		a.backgroundSeparator(tok.GlassEdge, fill).Style(style.Width(1), style.Height(style.Fill), style.NoShrink(true))
	})
	// delta is how much wider a drag makes it. It is kept past the limits,
	// so that dragging back moves the line only once the pointer is over it
	// again.
	delta, held := ui.NewSignal(float32(0)), ui.NewSignal(false)
	width = func() float32 {
		return min(max(a.settings.RailWidth+delta.Get(), settings.RailWidthMin), settings.RailWidthMax)
	}
	save := part(func() {
		w := width()
		delta.Set(0)
		if w == a.settings.RailWidth {
			return
		}
		st := a.settings
		st.RailWidth = w
		if err := a.ApplySettings(st); err != nil {
			a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"} })
		}
		changes.Changed()
	})
	grip := ui.Box().Key("rail-divider").Focusable().Role(ui.RoleSplitter).Label(m.RailResize()).Tooltip(m.RailResize()).
		Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Width(railGrip), style.Cursor(style.CursorResizeEW), style.Align(style.Center),
			style.Dynamic(val(func() style.Attr { return style.Right(width() - (railGrip-1)/2) })))
	var from float32
	grip.OnPointer(func(ev ui.PointerEvent) {
		switch {
		case ev.Kind == ui.PointerPress && ev.Button == 0:
			from = ev.Window.X
			held.Set(true)
			if ev.Clicks == 2 {
				held.Set(false)
				delta.Set(settings.RailWidthDefault - a.settings.RailWidth)
				save()
			}
		case !held.Peek():
		case ev.Kind == ui.PointerMove:
			delta.Set(from - ev.Window.X)
		case ev.Kind == ui.PointerRelease:
			held.Set(false)
			save()
		case ev.Kind == ui.PointerCancel:
			held.Set(false)
			delta.Set(0)
		}
	})
	for key, by := range map[ui.Key]float32{ui.KeyLeft: theme.Space(1), ui.KeyRight: -theme.Space(1)} {
		grip.OnShortcut(0, key, func() {
			delta.Set(by)
			save()
		})
	}
	over := hoverOf(grip)
	grip.Children(func() {
		show(func() bool { return held.Get() || over() }, func() {
			ui.Box().Style(style.Width(1), style.Height(style.Fill), style.Background(tok.Accent))
		})
	})
	return width
}

// railIcon is the size of the icons of a rail of width.
func railIcon(width float32) float32 { return Small + (width-settings.RailWidthMin)/2 }

// Keep the controls for a collapsed broadcast reachable even when the
// user hid its button. The preference itself is unchanged.
func (a *App) visibleRailRows() (top, bottom []string) {
	s := a.settings
	if a.bc.hidden != nil && !s.RailShown("broadcast") {
		s.SetRailShown("broadcast", true)
	}
	return railRows(s.RailHidden)
}

// railView is the rail: the items the user did not hide, in their groups,
// which scroll when the window is too short for them, and the bottom ones
// under them. Its menu, and each item's, choose the items.
func (a *App) railView(m locales.Messages, tok theme.Tokens) {
	anew(a.railDivider(m, tok), func(width float32) {
		top := func() []string { v, _ := a.visibleRailRows(); return v }
		bottom := func() []string { _, v := a.visibleRailRows(); return v }
		rail := ui.Column().Key("rail").Style(style.Width(width), style.NoShrink(true), style.Height(style.Fill), style.Padding(theme.Space(2), 0), style.Gap(theme.Space(1)), style.Align(style.Center), style.Dynamic(val(func() style.Attr { return style.Background(a.chromeFill(tok.Glass)) })))
		rail.Children(func() {
			ui.ScrollView().Key("rail-tools").Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Width(style.Fill), style.Align(style.Center), style.Gap(theme.Space(1))).Children(func() {
				rows(top, func(i int, id string) {
					if id == railSep {
						ui.Box().Key("sep"+strconv.Itoa(i)).Style(style.Width(railIcon(width)), style.Height(1), style.NoShrink(true), style.Margin(theme.Space(1), 0, theme.Space(1), 0), style.Background(tok.Line))
						return
					}
					a.railButton(m, id, width)
				})
			})
			rows(bottom, func(_ int, id string) {
				a.railButton(m, id, width)
			})
		})
		a.contextMenu(rail, func() []menuEntry { return a.railEntries(m, "") })
	})
}

// railButton is the rail's button of item id, which runs it on a click;
// its menu hides it.
func (a *App) railButton(m locales.Messages, id string, width float32) {
	size := railIcon(width)
	el := liveIconButton(func() IconButton {
		b, _ := a.railAction(m, id)
		b.Size = size
		return b
	}, part(func() {
		if _, do := a.railAction(m, id); do != nil {
			do()
		}
	}))
	el.Style(style.Padding((width-theme.Space(1.5)-size)/2), style.NoShrink(true))
	a.contextMenu(el, func() []menuEntry { return a.railEntries(m, id) })
}

// railAction is the button of the rail's item id as things are, and what
// it does.
func (a *App) railAction(m locales.Messages, id string) (b IconButton, do func()) {
	t, cn := a.ws.ActiveTab(), a.focused()
	// A tool pane's toggle, lit while it is in this tab.
	tool := func(k layout.Kind, ic, on *icons.Icon, label string) {
		b = IconButton{Icon: ic, On: on, Label: label, Active: a.toolHere(k), Toggle: true}
		do = func() { a.ToggleTool(k) }
	}
	switch id {
	case "monitor":
		tool(layout.Monitor, icons.Monitor, icons.MonitorOn, m.SystemMonitor())
	case "usage":
		tool(layout.Usage, icons.Usage, icons.UsageOn, m.ProcessUsage())
	case "services":
		tool(layout.Services, icons.Services, icons.ServicesOn, m.SystemServices())
	case "host":
		tool(layout.HostInfo, icons.Info, icons.InfoOn, m.HostDetails())
	case "files":
		// The tab's files pane and AI pane, one each: lit while it has
		// one, which a click closes.
		files := a.tabPane(t, layout.Files) != nil
		label := openFilesLabel(m, a.filesEdge())
		if files {
			label = m.CloseFilesPane()
		}
		b = IconButton{Icon: icons.Folder, On: icons.FolderOn, Label: label, Active: files, Toggle: true, Disabled: !files && !remoteOnly(cn)}
		do = a.ToggleFiles
	case "docker":
		tool(layout.Docker, icons.Docker, icons.DockerOn, m.DockerManager())
	case "tmux":
		tool(layout.Tmux, icons.Tmux, icons.TmuxOn, m.TmuxManager())
	case "ai":
		ai := a.tabPane(t, layout.AI) != nil
		label := m.OpenAIRight()
		if ai {
			label = m.CloseAIPane()
		}
		b = IconButton{Icon: icons.Robot, On: icons.RobotOn, Label: label, Active: ai, Toggle: true, Disabled: !ai && !canAI(cn)}
		do = a.ToggleAI
	case "forward":
		b = IconButton{Icon: icons.Forward, Label: m.NewForwardMenu(), Disabled: a.store.Len() == 0}
		do = func() {
			id := a.selectedHost()
			if cn != nil && !isTemp(cn.host.ID) {
				id = cn.host.ID
			}
			a.openFwdForm(m, nil, id)
		}
	case "snippets":
		tool(layout.Snippets, icons.API, nil, m.Snippets())
	case "history":
		tool(layout.History, icons.History, nil, m.CommandHistory())
	case "broadcast":
		tool(layout.Broadcast, icons.Broadcast, icons.BroadcastOn, m.Broadcast())
		if a.bc.hidden != nil {
			b.Active, b.Label = true, m.BroadcastRestore()
		}
		if n := len(a.bc.synced); n > 0 {
			b.Prominent, b.Badge = true, strconv.Itoa(n)
		}
	case "logs":
		tool(layout.Logs, icons.FileText, icons.FileTextOn, m.SessionLogs())
		if logging, failed := a.logCount(); logging > 0 {
			b.Prominent, b.Badge, b.BadgeDanger = true, strconv.Itoa(logging), failed
		}
	case "quick":
		b, do = IconButton{Icon: icons.Quick, Label: m.QuickConnect()}, a.OpenQuickConnect
	case "import":
		b, do = IconButton{Icon: icons.Import, Label: m.ImportSSHConfig()}, func() { a.OpenImport(m, "") }
	}
	return b, do
}

// railEntries are the rail's menu: hiding item id, when it is the menu of
// one, and the settings choosing the items.
func (a *App) railEntries(m locales.Messages, id string) []menuEntry {
	var out []menuEntry
	if id == "broadcast" && a.bc.live {
		out = append(out, menuEntry{Icon: icons.Stop, Label: m.BroadcastStop(), Do: a.stopBroadcastSync}, menuSep)
	}
	if id != "" && (id != "broadcast" || a.bc.hidden == nil) {
		out = append(out, menuEntry{Icon: icons.Privacy, Label: m.RailHide(), Do: func() { a.setRailShown(id, false) }}, menuSep)
	}
	return append(out, menuEntry{Icon: icons.Settings, Label: m.RailCustomize(), Do: func() { a.openSetting(prefGeneral, m.RailSection()) }})
}

// setRailShown shows or hides the rail's item id, saving the settings; a
// pane it opened stays open.
func (a *App) setRailShown(id string, on bool) {
	s := a.settings
	s.SetRailShown(id, on)
	if err := a.ApplySettings(s); err != nil {
		a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"} })
	}
}

// hostToolPanel is the body of tool pane k on the focused session's host:
// the monitor and the host's details as cards scrolling, the usage,
// Docker and tmux as tables (the tmux list) that scroll themselves.
func (a *App) hostToolPanel(m locales.Messages, tok theme.Tokens, k layout.Kind) {
	switch k {
	case layout.Usage, layout.Docker, layout.Tmux, layout.Services:
		ui.Column().Key("panel").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), style.Padding(theme.Space(3)), style.Gap(theme.Space(2.5))).Children(func() {
			switch k {
			case layout.Usage:
				a.usagePanel(m, tok)
			case layout.Services:
				a.servicesPanel(m, tok)
			case layout.Tmux:
				a.tmuxPanel(m, tok)
			default:
				a.dockerPanel(m, tok)
			}
		})
		return
	}
	ui.ScrollView().Key("panel").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(3)), style.Gap(theme.Space(2.5))).Children(func() {
			if k == layout.Monitor {
				a.monitorPanel(m, tok)
			} else {
				a.hostPanel(m, tok)
			}
		})
	})
}

// panelCard is a card of a panel: a tile, a title and a muted note on
// the right, over what fn builds.
func (a *App) panelCard(tok theme.Tokens, key string, ic *icons.Icon, tint style.Color, title, note string, fn func()) {
	a.contentCard(tok).Style(style.Width(style.Fill), style.Padding(theme.Space(3)), style.Gap(theme.Space(2.5))).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
			softTile(ic, tint, 22)
			ui.Text(title).Style(style.FontSize(theme.Body), style.FontWeight(600), style.Grow(1), style.Shrink(1), style.SingleLine(true))
			if note != "" {
				ui.Text(note).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
			}
		})
		fn()
	})
}

// panelNote is a quiet line in place of a panel's content.
func panelNote(tok theme.Tokens, s string) {
	ui.Text(s).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
}

// barColor is the fill of a meter at pct: the accent, warning above 80%
// and danger above 95%.
func barColor(tok theme.Tokens, pct float64) style.Color {
	switch {
	case pct > 95:
		return tok.Danger
	case pct > 80:
		return tok.Warning
	}
	return tok.Accent
}

// meterBar is a capsule track filled to pct percent.
func meterBar(tok theme.Tokens, pct float64) {
	p := float32(min(max(pct, 0), 100))
	ui.Row().Style(style.Width(style.Fill), style.Height(6), style.NoShrink(true), style.Radius(3), style.Background(tok.Fill), style.Overflow(style.Clip)).Children(func() {
		if p > 0 {
			ui.Box().Style(style.Width(style.Percent(p)), style.MinWidth(6), style.Height(style.Fill), style.Radius(3), style.Background(barColor(tok, pct)))
		}
	})
}

// fact is a muted label over its value, a cell of a panel's grid.
func fact(tok theme.Tokens, label, value, fam string) {
	ui.Column().Style(style.Gap(2), style.Grow(1), style.Basis(0), style.Shrink(1), style.MinWidth(0)).Children(func() {
		ui.Text(label).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
		v := ui.Text(value).Style(style.FontSize(theme.Footnote), style.SingleLine(true))
		v.Style(style.Dynamic(val(func() style.Attr {
			if fam != "" {
				return style.Of(style.Font(fam))
			}
			return style.Of()
		})))
	})
}

// facts lays out label, value pairs two to a row; an odd last pair
// takes the whole row, for a long value.
func facts(tok theme.Tokens, fam string, kv ...string) {
	ui.Column().Style(style.Gap(theme.Space(2.5)), style.Width(style.Fill)).Children(func() {
		for i := 0; i+1 < len(kv); i += 4 {
			ui.Row().Style(style.Gap(theme.Space(3)), style.Width(style.Fill)).Children(func() {
				fact(tok, kv[i], kv[i+1], fam)
				if i+3 < len(kv) {
					fact(tok, kv[i+2], kv[i+3], fam)
				}
			})
		}
	})
}

// fmtDur is a duration as the status bar and the monitor show it: the
// two largest units.
func fmtDur(m locales.Messages, d time.Duration) string {
	if d < 0 {
		d = 0
	}
	n := func(v time.Duration) string { return strconv.FormatInt(int64(v), 10) }
	switch {
	case d < time.Minute:
		return m.DurSeconds(n(d / time.Second))
	case d < time.Hour:
		return m.DurMinutes(n(d / time.Minute))
	case d < 24*time.Hour:
		return m.DurHours(n(d/time.Hour), n(d%time.Hour/time.Minute))
	}
	return m.DurDays(n(d/(24*time.Hour)), n(d%(24*time.Hour)/time.Hour))
}

// tickDur has a duration since then that fmtDur shows read again when it
// next changes, while get tells one over 0.
func tickDur(get func() time.Duration) {
	tick(func() time.Duration {
		if d := get(); d > 0 {
			return durWait(d)
		}
		return 0
	})
}

// durWait is how long until d, growing, reads otherwise in fmtDur.
func durWait(d time.Duration) time.Duration {
	step := time.Minute
	if d < time.Minute {
		step = time.Second
	}
	return step - d%step + 50*time.Millisecond
}

// liveHost is h as saved now, or as the pane opened it when it is gone.
func (a *App) liveHost(h assets.Host) assets.Host {
	if cur, ok := a.host(h.ID); ok {
		return cur
	}
	return h
}

// monitorConn is the terminal whose host the monitor reads: the focused
// pane when it is a terminal, else a terminal of its tab on its host.
func (a *App) monitorConn(cn *conn) *conn {
	if cn == nil {
		return nil
	}
	if cn.kind == layout.Terminal && cn.s != nil {
		return cn
	}
	if t := a.ws.ActiveTab(); t != nil {
		for _, p := range t.Panes() {
			if o := a.conns[p.Item.ID]; o != nil && o.kind == layout.Terminal && o.s != nil && o.host.ID == cn.host.ID {
				return o
			}
		}
	}
	return nil
}

// monitorPanel is the focused session's host as its metrics read: the
// system, then a card each for CPU, memory, network, disks, GPUs and
// who is logged in.
func (a *App) monitorPanel(m locales.Messages, tok theme.Tokens) {
	type made struct{ cn, tc *conn }
	anew(func() made {
		cn := a.focused()
		return made{cn, a.monitorConn(cn)}
	}, func(v made) {
		if v.cn == nil {
			panelNote(tok, m.InspectorEmpty())
			return
		}
		h := func() assets.Host { return a.liveHost(v.cn.host) }
		anew(func() string {
			switch h := h(); {
			case isLocal(h.ID):
				return m.MonitorLocal()
			case !h.SSH():
				return m.MonitorStream()
			}
			return ""
		}, func(note string) {
			if note != "" {
				panelNote(tok, note)
				return
			}
			a.monitorCards(m, tok, h, v.tc)
		})
	})
}

// monitorCards are what monitorPanel shows of the host h, read through the
// terminal tc, nil for none.
func (a *App) monitorCards(m locales.Messages, tok theme.Tokens, h func() assets.Host, tc *conn) {
	c := ui.Current()
	dash := m.MetricsDash()
	connected := func() bool { return tc != nil && tc.s.Status().State == session.Connected }
	view := func() (session.Reading, string) {
		if tc != nil {
			if col := a.metricsCollector(tc); col != nil {
				return col.View()
			}
		}
		return session.Reading{}, ""
	}
	reading := computed(func() session.Reading { rd, _ := view(); return rd })
	reason := func() string { _, why := view(); return why }
	up := func() time.Duration {
		if !connected() || tc.up.IsZero() {
			return 0
		}
		return c.Now().Sub(tc.up)
	}
	anew(func() style.Color { return hostTint(tok, h()) }, func(tint style.Color) {
		a.panelCard(tok, "sys", icons.Host, tint, m.SysSection(), "", func() {
			tickDur(up)
			type made struct {
				fam string
				kv  []string
			}
			anewValue(func() made {
				rd := reading()
				osName, lat, since := cmp.Or(rd.OSName, rd.OS, dash), dash, dash
				if connected() {
					d, ok := tc.s.Latency()
					lat = latencyValue(m, d, ok)
					if !tc.up.IsZero() {
						since = fmtDur(m, up())
					}
				}
				kv := []string{m.FieldHost(), a.pv(h().Label()), m.SysOS(), osName, m.SysLatency(), lat, m.SysConnectedFor(), since}
				// A BSD release already names its kernel.
				if rd.Kernel != "" && !strings.Contains(osName, rd.Kernel) {
					kv = append(kv, m.SysKernel(), rd.Kernel)
				}
				return made{a.termFamily(), append(kv, m.SysAddress(), a.pv(h().Target()))}
			}, func(v made) {
				facts(tok, v.fam, v.kv...)
			})
		})
	})
	anew(func() int {
		rd := reading()
		switch {
		case tc == nil:
			return 1
		case !a.metricsWanted(h()):
			return 2
		case !connected():
			return 3
		case reason() != "":
			return 4
		case !rd.CPUOK && !rd.MemOK && !rd.NetOK && len(rd.Vols) == 0:
			return 5
		}
		return 0
	}, func(v int) {
		switch v {
		case 1: // no terminal on it
			panelNote(tok, m.MonitorNoTerminal())
		case 2: // turned off
			ui.Column().Style(style.Gap(8)).Children(func() {
				panelNote(tok, m.MonitorOff())
				pill(m.OpenSettings(), false, false, false, func() {
					a.openSettings(prefMonitoring)
				})
			})
		case 3: // not connected
			panelNote(tok, m.MonitorNotConnected())
		case 4: // could not be read
			ui.Column().Style(style.Gap(8)).Children(func() {
				anew(func() string { return cmp.Or(metricsReason(m, reason()), m.MetricsUnavailable()) }, func(why string) {
					panelNote(tok, why)
				})
				anew(func() string {
					if col := a.metricsCollector(tc); col != nil {
						return metricsDetail(m, col.Detail())
					}
					return ""
				}, func(more string) {
					if more != "" {
						panelNote(tok, more)
					}
				})
				pill(m.MetricsRetry(), false, false, false, func() {
					if col := a.metricsCollector(tc); col != nil {
						a.retryMetrics(col)
					}
				})
			})
		case 5: // no reading yet
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Spinner()
				panelNote(tok, m.MonitorWaiting())
			})
		case 0:
			anewValue(func() (v struct {
				fam string
				rd  session.Reading
			}) {
				v.fam, v.rd = a.termFamily(), reading()
				return v
			}, func(v struct {
				fam string
				rd  session.Reading
			}) {
				a.cpuCard(m, tok, v.fam, v.rd)
				a.memCard(m, tok, v.fam, v.rd)
				a.netCard(m, tok, v.fam, v.rd)
				a.diskCard(m, tok, v.fam, v.rd)
				if len(v.rd.GPUs) > 0 {
					a.gpuCard(m, tok, v.fam, v.rd)
				}
				if v.rd.LoginsOK {
					a.loginCard(m, tok, v.fam, v.rd)
				}
			})
		}
	})
}

func (a *App) cpuCard(m locales.Messages, tok theme.Tokens, fam string, rd session.Reading) {
	note := ""
	if n := len(rd.Cores); n > 0 && rd.CPUCount > n {
		note = m.CpuCoresShown(strconv.Itoa(n), strconv.Itoa(rd.CPUCount))
	} else if n > 0 {
		note = m.CpuCores(n)
	}
	a.panelCard(tok, "cpu", icons.CPU, tok.TintAt(0), "CPU", note, func() {
		pct := m.MetricsDash()
		if rd.CPUOK {
			pct = fmtPct(rd.CPU)
		}
		ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
			big := ui.Text(pct).Style(style.Font(fam), style.FontSize(theme.Title1), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
			big.Style(style.Dynamic(val(func() style.Attr {
				if rd.CPUOK {
					return style.Of(style.TextColor(barColor(tok, rd.CPU)))
				}
				return style.Of()
			})))
			ui.Column().Style(style.Gap(6), style.Grow(1), style.Shrink(1)).Children(func() {
				ui.Text(m.CpuUsage()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
				meterBar(tok, rd.CPU)
			})
		})
		if len(rd.Cores) > 0 {
			// One bar per core, filled from the bottom; past 32 cores
			// they split into up to eight lower rows so each bar keeps
			// some width.
			lines := min(8, (len(rd.Cores)+31)/32)
			per := (len(rd.Cores) + lines - 1) / lines
			h := max(12, 32-8*float32(lines-1))
			ui.Column().Key("cores").Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				for l := 0; l < lines; l++ {
					ui.Row().Style(style.Height(h), style.Width(style.Fill), style.Gap(2)).Children(func() {
						for i := l * per; i < min((l+1)*per, len(rd.Cores)); i++ {
							coreBar(m, tok, i, rd.Cores[i])
						}
					})
				}
			})
		}
		load := m.MetricsDash()
		if rd.LoadOK {
			load = fmtLoad(rd.Load1) + "  " + fmtLoad(rd.Load5) + "  " + fmtLoad(rd.Load15)
		}
		ui.Row().Style(style.Gap(8), style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			ui.Text(m.LoadAverage()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Grow(1), style.Shrink(1), style.SingleLine(true))
			ui.Text(load).Style(style.Font(fam), style.FontSize(theme.Footnote), style.SingleLine(true))
		})
	})
}

// coreBar is core i's bar in the CPU card, filled from the bottom.
func coreBar(m locales.Messages, tok theme.Tokens, i int, core session.Core) {
	p := m.MetricsDash()
	if core.OK {
		p = fmtPct(core.Pct)
	}
	tip := m.MetricsCore(strconv.Itoa(i), p)
	ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(2), style.Height(style.Fill), style.Radius(2), style.Background(tok.Fill), style.Overflow(style.Clip), style.Justify(style.End)).
		Label(tip).Tooltip(tip).Children(func() {
		if core.OK && core.Pct > 0 {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Percent(float32(min(core.Pct, 100)))), style.Background(barColor(tok, core.Pct)))
		}
	})
}

// usageRow is a meter with its label, its percent and what is used of
// how much under it.
func usageRow(tok theme.Tokens, fam, label string, pct float64, ok bool, detail string) {
	ui.Column().Style(style.Gap(5), style.Width(style.Fill)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			ui.Text(label).Style(style.Font(fam), style.FontSize(theme.Footnote), style.FontWeight(500), style.Grow(1), style.Shrink(1), style.SingleLine(true))
			p := "—"
			col := tok.TextMuted
			if ok {
				p, col = fmtPct(pct), barColor(tok, pct)
			}
			ui.Text(p).Style(style.Font(fam), style.FontSize(theme.Footnote), style.FontWeight(600), style.TextColor(col), style.SingleLine(true))
		})
		meterBar(tok, pct)
		if detail != "" {
			ui.Text(detail).Style(style.Font(fam), style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
		}
	})
}

func (a *App) memCard(m locales.Messages, tok theme.Tokens, fam string, rd session.Reading) {
	a.panelCard(tok, "mem", icons.Memory, tok.TintAt(3), m.MemorySection(), "", func() {
		if !rd.MemOK {
			panelNote(tok, m.NoData())
			return
		}
		usageRow(tok, fam, m.MemRAM(), rd.MemPct, true, fmtKB(rd.MemUsedKB)+" / "+fmtKB(rd.MemTotalKB))
		if rd.SwapTotalKB > 0 {
			usageRow(tok, fam, m.MemSwap(), rd.SwapPct, true, fmtKB(rd.SwapUsedKB)+" / "+fmtKB(rd.SwapTotalKB))
		}
	})
}

// rates is a sent and a received rate, each after its arrow.
func rates(tok theme.Tokens, fam string, up, down string) {
	ui.Row().Style(style.Gap(10), style.NoShrink(true), style.Align(style.Center)).Children(func() {
		ui.Row().Style(style.Gap(2), style.Align(style.Center)).Children(func() {
			ui.Icon(icons.Sent.SVG).Style(style.Width(12), style.Height(12), style.TextColor(tok.Success))
			ui.Text(up).Style(style.Font(fam), style.FontSize(theme.Footnote), style.TextColor(tok.Success), style.SingleLine(true))
		})
		ui.Row().Style(style.Gap(2), style.Align(style.Center)).Children(func() {
			ui.Icon(icons.Received.SVG).Style(style.Width(12), style.Height(12), style.TextColor(tok.Accent))
			ui.Text(down).Style(style.Font(fam), style.FontSize(theme.Footnote), style.TextColor(tok.Accent), style.SingleLine(true))
		})
	})
}

func (a *App) netCard(m locales.Messages, tok theme.Tokens, fam string, rd session.Reading) {
	a.panelCard(tok, "net", icons.Network, tok.TintAt(2), m.NetworkSection(), "", func() {
		if len(rd.NICs) == 0 {
			panelNote(tok, m.NoData())
			return
		}
		ui.Column().Style(style.Gap(2), style.Width(style.Fill)).Children(func() {
			for _, n := range rd.NICs {
				up, down := m.MetricsDash(), m.MetricsDash()
				if n.OK {
					up, down = fmtRate(n.Up), fmtRate(n.Down)
				}
				line := nicLine(m, n)
				ui.Row().Style(style.Gap(8), style.Width(style.Fill), style.Padding(5, 8), style.Radius(theme.RadiusSmall), style.Background(tok.Fill), style.Align(style.Center)).Label(line).Children(func() {
					ui.Text(n.Name).Style(style.Font(fam), style.FontSize(theme.Footnote), style.Grow(1), style.Shrink(1), style.SingleLine(true))
					rates(tok, fam, up, down)
				})
			}
		})
	})
}

func (a *App) diskCard(m locales.Messages, tok theme.Tokens, fam string, rd session.Reading) {
	a.panelCard(tok, "disk", icons.Disk, tok.TintAt(1), m.DisksSection(), "", func() {
		if len(rd.Vols) == 0 {
			panelNote(tok, m.NoData())
			return
		}
		for _, v := range rd.Vols {
			usageRow(tok, fam, v.Mount, v.Pct, true, fmtKB(v.UsedKB)+" / "+fmtKB(v.TotalKB))
		}
	})
}

func (a *App) gpuCard(m locales.Messages, tok theme.Tokens, fam string, rd session.Reading) {
	a.panelCard(tok, "gpu", icons.GPU, tok.TintAt(4), m.GpuSection(), "", func() {
		for i, g := range rd.GPUs {
			_, mem, temp := gpuBits(m, g)
			usageRow(tok, fam, "GPU "+strconv.Itoa(i), float64(g.Util), g.UtilOK, mem+" · "+temp)
		}
		if rd.GPUProcsOK {
			gpuProcs(m, tok, fam, rd)
		}
	})
}

// gpuProcs is the processes holding GPU memory: each with its GPU, its
// pid and how much it holds.
func gpuProcs(m locales.Messages, tok theme.Tokens, fam string, rd session.Reading) {
	if rd.GPUProcCount == 0 {
		panelNote(tok, m.GpuProcsNone())
		return
	}
	ui.Text(m.GpuProcesses(rd.GPUProcCount)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
	ui.Column().Style(style.Gap(2), style.Width(style.Fill)).Children(func() {
		for _, p := range rd.GPUProcs {
			name, mem := m.MetricsDash(), m.MetricsDash()
			if p.Name != "" {
				name = p.Name
			}
			if p.MemOK {
				mem = fmtKB(uint64(p.MemMiB) * 1024)
			}
			meta := m.GpuProcPid(strconv.FormatUint(p.PID, 10))
			if p.GPU >= 0 {
				meta = "GPU " + strconv.Itoa(p.GPU) + " · " + meta
			}
			ui.Row().Style(style.Gap(8), style.Width(style.Fill), style.Padding(5, 8), style.Radius(theme.RadiusSmall), style.Background(tok.Fill), style.Align(style.Center)).Children(func() {
				ui.Column().Style(style.Gap(1), style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
					ui.Text(name).Style(style.Font(fam), style.FontSize(theme.Footnote), style.SingleLine(true))
					ui.Text(meta).Style(style.Font(fam), style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
				})
				ui.Text(mem).Style(style.Font(fam), style.FontSize(theme.Footnote), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
			})
		}
	})
}

// loginCard is who is logged in on the host: each session's user and
// line, where it came from and since when, as the server says.
func (a *App) loginCard(m locales.Messages, tok theme.Tokens, fam string, rd session.Reading) {
	a.panelCard(tok, "logins", icons.Logins, tok.TintAt(5), m.LoginSection(), m.LoginCount(rd.LoginCount), func() {
		if len(rd.Logins) == 0 {
			panelNote(tok, m.LoginsNone())
			return
		}
		ui.Column().Style(style.Gap(2), style.Width(style.Fill)).Children(func() {
			for _, l := range rd.Logins {
				detail := func() []string {
					var detail []string
					if l.From != "" {
						detail = append(detail, a.pv(l.From))
					}
					if l.When != "" {
						detail = append(detail, l.When)
					}
					return detail
				}
				ui.Row().Style(style.Gap(8), style.Width(style.Fill), style.Padding(5, 8), style.Radius(theme.RadiusSmall), style.Background(tok.Fill), style.Align(style.Center)).Children(func() {
					ui.Column().Style(style.Gap(1), style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
						ui.Text(val(func() string { return a.pv(l.User) })).Style(style.FontSize(theme.Footnote), style.FontWeight(500), style.SingleLine(true))
						show(func() bool { return len(detail()) > 0 }, func() {
							ui.Text(val(func() string { return strings.Join(detail(), " · ") })).Style(style.Font(fam), style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
						})
					})
					ui.Text(l.Line).Style(style.Font(fam), style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.NoShrink(true))
				})
			}
		})
	})
}

// authText says how h logs in.
func (a *App) authText(m locales.Messages, h assets.Host) string {
	switch h.Auth {
	case assets.AuthPassword:
		return m.CredKindPassword()
	case assets.AuthKey:
		return m.CredKindKey()
	case assets.AuthAgent:
		return m.AuthAgent()
	case assets.AuthAsk:
		if !h.SSH() {
			return m.AuthAsk()
		}
		return a.askLabel(m)
	case assets.AuthCredential:
		if cr, ok := a.store.Credential(h.CredentialID); ok {
			return m.AuthLabelCredential(cr.Name)
		}
	case assets.AuthNone:
		if h.SSH() {
			return m.AuthNone()
		}
		return m.AuthManual()
	}
	return m.MetricsDash()
}

// hostPanel is the host of the focused session (or the one chosen in the
// sidebar): who it is, how it is reached, and what to do with it.
func (a *App) hostPanel(m locales.Messages, tok theme.Tokens) {
	type made struct {
		h  assets.Host
		ok bool
	}
	anewValue(func() (v made) {
		if cn := a.focused(); cn != nil {
			return made{a.liveHost(cn.host), true}
		}
		if id := a.selectedHost(); id != "" {
			v.h, v.ok = a.store.Get(id)
		}
		return v
	}, func(v made) {
		if !v.ok {
			panelNote(tok, m.InspectorEmpty())
			return
		}
		a.hostDetails(m, tok, v.h)
	})
}

// hostDetails is hostPanel's host h.
func (a *App) hostDetails(m locales.Messages, tok theme.Tokens, h assets.Host) {
	temp, local := isTemp(h.ID), isLocal(h.ID)
	a.contentCard(tok).Style(style.Width(style.Fill), style.Padding(theme.Space(3)), style.Gap(theme.Space(3))).Children(func() {
		ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
			hostAvatar(tok, h, 36)
			ui.Column().Style(style.Gap(2), style.Grow(1), style.Shrink(1)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Text(val(func() string { return a.pv(h.Label()) })).Style(style.FontSize(theme.Title3), style.FontWeight(600), style.SingleLine(true), style.Shrink(1))
					if temp {
						tempBadge(m, tok)
					}
				})
				ui.Text(val(func() string { return a.pv(h.Target()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
			})
		})
		ui.Row().Style(style.Gap(2), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
			pill(m.Connect(), true, false, false, func() {
				a.Connect(h.ID, openAt{})
			})
			ui.Spacer()
			IconButton{Icon: icons.Folder, Label: m.OpenFiles(), Disabled: local || !h.SSH()}.Show(func() {
				a.OpenFiles(h.ID, openAt{}, nil)
			})
			fav := m.AddFavorite()
			if h.Favorite {
				fav = m.RemoveFavorite()
			}
			IconButton{Icon: icons.Star, On: icons.StarOn, Label: fav, Active: h.Favorite, Toggle: true, Disabled: temp || local}.Show(func() {
				a.store.SetFavorite(h.ID, !h.Favorite)
			})
			IconButton{Icon: icons.Edit, Label: m.EditHost(), Disabled: temp || local}.Show(func() {
				hh := h
				a.openEditor(&hh)
			})
		})
	})
	if local {
		panelNote(tok, m.LocalTerminalNote())
		return
	}
	dash := m.MetricsDash()
	or := func(s string) string {
		if s == "" {
			return dash
		}
		return s
	}
	proxy := func() string {
		proxy := m.ProxyNone()
		if px, ok := a.proxyOf(h); ok {
			proxy = px.Name
		}
		return proxy
	}
	jumps := func() string {
		var names []string
		path, _ := a.store.JumpPath(h.ID)
		for _, j := range path {
			names = append(names, a.hostLabel(j.ID))
		}
		return strings.Join(names, " → ")
	}
	panes := func() int {
		panes := a.sysDesktops[h.ID]
		for _, o := range a.conns {
			if o.fw == nil && o.host.ID == h.ID {
				panes++
			}
		}
		return panes
	}
	a.panelCard(tok, "hostinfo", icons.Proxy, tok.TintAt(7), m.ConnectionSection(), "", func() {
		if h.IsRDP() {
			{
				type made struct {
					a string
					b int
					c string
				}
				anew(func() made { return made{proxy(), panes(), jumps()} }, func(v made) {
					a.desktopFacts(m, tok, h, v.a, v.c, v.b, or)
				})
			}
			return
		}
		if !h.SSH() {
			{
				type made struct {
					a string
					b int
				}
				anew(func() made { return made{proxy(), panes()} }, func(v made) {
					a.streamFacts(m, tok, h, v.a, v.b, or)
				})
			}
			a.antiIdleFact(m, tok, h)
			return
		}
		{
			type made struct {
				a string
				b string
				c string
			}
			anew(func() made { return made{a.pv(h.Address), proxy(), strconv.Itoa(panes())} }, func(v made) {
				facts(tok, "",
					m.SysAddress(), v.a, m.FieldPort(), strconv.Itoa(h.Port),
					m.FieldUser(), or(h.User), m.FieldGroup(), or(h.Group),
					m.FieldProxy(), v.b, m.OpenPanes(), v.c)
			})
		}
		ui.Column().Style(style.Gap(2), style.Width(style.Fill)).Children(func() {
			ui.Text(m.FieldAuth()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
			ui.Text(val(func() string { return a.authText(m, h) })).Style(style.FontSize(theme.Footnote))
		})
		ui.Column().Style(style.Gap(2), style.Width(style.Fill)).Children(func() {
			ui.Text(m.JumpHosts()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
			ui.Text(val(func() string { return or(jumps()) })).Style(style.FontSize(theme.Footnote))
		})
		a.antiIdleFact(m, tok, h)
	})
	a.renewalPanel(m, tok, h)
}

// renewalPanel is the card of the host's provider, subscription and note,
// shown while it keeps any of them.
func (a *App) renewalPanel(m locales.Messages, tok theme.Tokens, h assets.Host) {
	c := ui.Current()
	if h.Provider == "" && !h.Renewal.On() && h.Note == "" {
		return
	}
	a.panelCard(tok, "hostrenewal", icons.Renewal, tok.TintAt(2), m.RenewalSection(), "", func() {
		item := func(label, value string, col style.Color) {
			ui.Column().Style(style.Gap(2), style.Width(style.Fill)).Children(func() {
				ui.Text(label).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
				t := ui.Text(value).Style(style.FontSize(theme.Footnote))
				t.Style(style.Dynamic(val(func() style.Attr {
					if col != (style.Color{}) {
						return style.Of(style.TextColor(col))
					}
					return style.Of()
				})))
			})
		}
		if h.Provider != "" {
			item(m.FieldProvider(), h.Provider, style.Color{})
		}
		show(func() bool {
			_, _, ok := renewalLine(m, tok, h.Renewal, c.Now())
			return ok
		}, func() {
			line := func() string { v, _, _ := renewalLine(m, tok, h.Renewal, c.Now()); return v }
			col := func() style.Color { _, v, _ := renewalLine(m, tok, h.Renewal, c.Now()); return v }
			{
				type made struct {
					a string
					b style.Color
				}
				anew(func() made { return made{line(), col()} }, func(v made) {
					item(m.RenewalNext(), v.a, v.b)
				})
			}
			item(m.RenewalRemind(), remindLabel(m, h.Renewal.Remind), style.Color{})
		})
		if h.Note != "" {
			anew(func() string { return a.pv(h.Note) }, func(v string) {
				item(m.FieldNote(), v, style.Color{})
			})
		}
	})
}
