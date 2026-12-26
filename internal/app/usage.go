package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The usage panel: the processes of the focused session's server and what
// each takes of the CPU, the memory and the disk, read again every
// usageEvery while the panel shows, in a table sorted by any column.

// usageEvery is how often the processes are read; the second reading
// comes sooner, as the CPU and the disk take two.
const (
	usageEvery = 2 * time.Second
	usageFirst = time.Second
)

// usageState is what the usage panel read, of which session.
type usageState struct {
	// conn and connects are the session read, and its connection; gen
	// counts the readings started, so that a late one for another
	// session is dropped.
	conn, connects, gen int
	running             bool
	at                  time.Time
	prev                session.ProcSample
	procs               []session.Proc
	read                bool
	err                 error
	sort                ui.SortOrder
	filter              string
}

// sshConn is the session of the focused pane's host that holds an SSH
// connection: the pane's own, else one of its tab on that host.
func (a *App) sshConn(cn *conn) *conn {
	if cn == nil || !hasSSH(cn.host) {
		return nil
	}
	if cn.s != nil {
		return cn
	}
	if t := a.ws.ActiveTab(); t != nil {
		for _, p := range t.Panes() {
			if o := a.conns[p.Item.ID]; o != nil && o.s != nil && o.host.ID == cn.host.ID {
				return o
			}
		}
	}
	return nil
}

// usageNote says why the panel cannot read the server, "" when it can:
// tc is the session it would read.
func (a *App) usageNote(m locales.Messages, cn, tc *conn) string {
	switch {
	case cn == nil:
		return m.InspectorEmpty()
	case isLocal(cn.host.ID):
		return m.MonitorLocal()
	case !cn.host.SSH():
		return m.MonitorStream()
	case tc == nil:
		return m.MonitorNoTerminal()
	case tc.s.Status().State != session.Connected:
		return m.MonitorNotConnected()
	}
	return ""
}

// readUsage reads the processes of tc's server when it is time, and asks
// for the frame of the next reading.
func (a *App) readUsage(tc *conn) {
	c := ui.Current()
	u := a.usage
	connects := tc.s.Status().Connects
	if u.conn != tc.id || u.connects != connects {
		u.gen++
		u.conn, u.connects, u.running, u.at = tc.id, connects, false, time.Time{}
		u.prev, u.procs, u.read, u.err = session.ProcSample{}, nil, false, nil
	}
	if u.running {
		return
	}
	every := usageEvery
	if u.prev.CPUTotal > 0 && !u.read {
		every = usageFirst
	}
	now := c.Now()
	if wait := every - now.Sub(u.at); !u.at.IsZero() && wait > 0 {
		a.wake(wait)
		return
	}
	if errors.Is(u.err, session.ErrNoProcs) {
		return // not Linux: no use asking again
	}
	client := tc.s.Client()
	if client == nil {
		return
	}
	u.running, u.at = true, now
	gen := u.gen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		s, err := session.ReadProcs(ctx, client)
		cancel()
		a.post(func() {
			if u.gen != gen {
				return
			}
			u.running, u.err = false, err
			if err != nil {
				return
			}
			u.read = u.prev.CPUTotal > 0
			u.procs, u.prev = session.ProcDelta(u.prev, s), s
		})
	}()
}

// usageCols are the columns of the usage table, by the IDs it sorts by.
func usageCols(m locales.Messages) []ui.TableColumn {
	return []ui.TableColumn{
		{Title: m.ColProcess(), ID: "name", Sortable: true, MinWidth: 80},
		{Title: "PID", ID: "pid", Width: 64, Align: style.End, Sortable: true},
		{Title: "CPU", ID: "cpu", Width: 72, Align: style.End, Sortable: true},
		{Title: m.ColMemory(), ID: "mem", Width: 80, Align: style.End, Sortable: true},
		{Title: m.ColDisk(), ID: "disk", Width: 88, Align: style.End, Sortable: true},
	}
}

// sortProcs sorts ps by the column o names, the pid breaking ties.
func sortProcs(ps []session.Proc, o ui.SortOrder) {
	by := func(a, b session.Proc) int {
		switch o.Column {
		case "name":
			return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		case "pid":
			return cmp.Compare(a.PID, b.PID)
		case "mem":
			return cmp.Compare(a.MemKB, b.MemKB)
		case "disk":
			return cmp.Compare(a.Disk, b.Disk)
		}
		return cmp.Compare(a.CPU, b.CPU)
	}
	slices.SortStableFunc(ps, func(a, b session.Proc) int {
		r := by(a, b)
		if o.Descending {
			r = -r
		}
		return cmp.Or(r, cmp.Compare(a.PID, b.PID))
	})
}

func fmtCPU(p float64) string { return fmt.Sprintf("%.1f%%", p) }

// usagePanel is the usage panel's body.
func (a *App) usagePanel(m locales.Messages, tok theme.Tokens) {
	when(func() bool { return a.usage == nil }, func() {
		a.usage = &usageState{sort: ui.SortOrder{Column: "cpu", Descending: true}}
	})
	anew(func() *usageState { return a.usage }, func(u *usageState) {
		anew(func() *conn { return a.focused() }, func(cn *conn) {
			anew(func() *conn { return a.sshConn(cn) }, func(tc *conn) {
				show(func() bool {
					note := a.usageNote(m, cn, tc)
					return note != ""
				}, func() {
					note := func() string { return a.usageNote(m, cn, tc) }
					anew(note, func(v string) {
						panelNote(tok, v)
					})
				}, func() {
					always(func() { a.readUsage(tc) })
					anew(func() int {
						switch {
						case errors.Is(u.err, session.ErrNoProcs):
							return 1
						case u.err != nil && u.prev.CPUTotal == 0:
							return 2
						case u.prev.CPUTotal == 0:
							return 3
						}
						return 0
					}, func(v int) {
						switch v {
						case 1:
							panelNote(tok, m.UsageLinuxOnly())
							return
						case 2:
							anew(func() string {
								if u.err == nil {
									return ""
								}
								return m.UsageFailed(u.err.Error())
							}, func(v string) { panelNote(tok, v) })
							return
						case 3:
							ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
								ui.Spinner()
								panelNote(tok, m.MonitorWaiting())
							})
							return
						}
						a.usageTable(m, tok, u)
					})
				})
			})
		})
	})
}

// usageTable is the processes read, those the filter finds, sorted.
func (a *App) usageTable(m locales.Messages, tok theme.Tokens, u *usageState) {
	ps := computed(func() []session.Proc {
		ps := slices.Clone(u.procs)
		if q := strings.ToLower(strings.TrimSpace(u.filter)); q != "" {
			ps = slices.DeleteFunc(ps, func(p session.Proc) bool {
				return !strings.Contains(strings.ToLower(p.Name), q) && !strings.Contains(strings.ToLower(p.User), q) && strconv.Itoa(p.PID) != q
			})
		}
		sortProcs(ps, u.sort)
		return ps
	})
	ui.Row().Key("usagetools").Style(style.Gap(8), style.Width(style.Fill), style.Align(style.Center)).Children(func() {
		ui.Row().Key("usageq").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(28), style.Padding(0, 10), style.Gap(6), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Background(tok.Fill)).Children(func() {
			ui.Icon(icons.Search.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.TextMuted))
			ui.TextInputBase(bind(&u.filter)).Placeholder(m.FilterProcesses()).Key("q").Label(m.FilterProcesses()).Style(style.Grow(1), style.Shrink(1), style.MinWidth(40))
		})
		ui.Text(val(func() string { return m.ProcessCount(len(ps())) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
	})
	ui.Table(val(ps), func(p session.Proc) int { return p.PID }, usageCols(m), func(p session.Proc, col int) {
		num := func(s string, ok bool) {
			t := ui.Text(s).Style(style.FontSize(theme.Footnote), style.SingleLine(true), style.Dynamic(val(func() style.Attr { return style.Font(a.termFamily()) })))
			if !ok {
				t.Style(style.TextColor(tok.TextMuted))
			}
		}
		switch col {
		case 0:
			tip := p.Name + " · PID " + strconv.Itoa(p.PID) + " · " + p.User
			ui.Text(p.Name).Style(style.FontSize(theme.Footnote), style.SingleLine(true)).Tooltip(tip)
		case 1:
			num(strconv.Itoa(p.PID), false)
		case 2:
			if p.CPUOK {
				t := ui.Text(fmtCPU(p.CPU)).Style(style.FontSize(theme.Footnote), style.SingleLine(true), style.Dynamic(val(func() style.Attr { return style.Font(a.termFamily()) })))
				if p.CPU >= 50 {
					t.Style(style.TextColor(barColor(tok, min(p.CPU, 100))))
				}
			} else {
				num(m.MetricsDash(), false)
			}
		case 3:
			num(fmtKB(p.MemKB), true)
		case 4:
			if p.DiskOK {
				num(fmtRate(p.Disk), p.Disk > 0)
			} else {
				num(m.MetricsDash(), false)
			}
		}
	}).Sort(bind(&u.sort)).RoundRows().Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Width(style.Fill))
}
