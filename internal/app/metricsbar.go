package app

import (
	"context"
	"fmt"
	"strconv"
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
	"golang.org/x/crypto/ssh"
)

// metricsCompact is the width of the metrics bar under which its items
// show their icons without their words, which their tips still name.
const metricsCompact = 760

// metricsProbe is how often a visible bar times the keepalive.
const metricsProbe = 5 * time.Second

// metricsWanted reports whether this host shows a bar. The global switch
// hides every host. Off hides one host while the global switch is on.
func (a *App) metricsWanted(h assets.Host) bool {
	if !a.settings.MetricsEnabled || h.Metrics == assets.MetricsOff || !hasSSH(h) {
		return false
	}
	return true
}

// commitMetricsMount saves the extra mount after the monitoring settings
// close (or another settings page shows) on a field that still had the
// caret. On the page itself the field saves on Enter and when focus
// leaves it.
func (a *App) commitMetricsMount() {
	if a.main.page != pageSettings || a.prefNow() != prefMonitoring {
		a.saveMetricsMount()
	}
}

// saveMetricsMount saves the extra mount as it was typed.
func (a *App) saveMetricsMount() {
	if a.metMount == a.settings.MetricsMount {
		return
	}
	s := a.settings
	s.MetricsMount = a.metMount
	if err := a.ApplySettings(s); err != nil {
		a.metMount = a.settings.MetricsMount
		a.toast(func(m locales.Messages) ui.Toast {
			return ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"}
		})
	}
}

func (a *App) minimizedNow() bool {
	a.metMu.Lock()
	defer a.metMu.Unlock()
	return a.minimized
}

// SetMinimized pauses every collector while the window is minimised.
// Stop only cancels, so a server that never closes the channel cannot
// stall this caller. Probes reset on the next frame, because sessions
// live on the UI thread.
func (a *App) SetMinimized(min bool) {
	a.metMu.Lock()
	a.minimized = min
	var cols []*session.Collector
	if min {
		for _, c := range a.metrics {
			cols = append(cols, c)
		}
	}
	a.metMu.Unlock()
	if min {
		for _, c := range cols {
			c.Stop()
		}
	}
	a.post(func() { a.syncMetrics() })
}

// stopCollectors ends every collector. It does not touch sessions.
// Each cancel is immediate. The wait is bounded so a server that never
// closes the channel cannot hold the window open.
func (a *App) stopCollectors() {
	a.metMu.Lock()
	cols := a.metrics
	a.metrics = map[string]*session.Collector{}
	a.metMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, c := range cols {
		c.Stop()
	}
	for _, c := range cols {
		c.Wait(ctx)
	}
}

// syncMetrics starts one collector per host that has a visible terminal
// and stops it when none remain visible. The collector does not take a
// pool reference. Call it on the UI thread.
func (a *App) syncMetrics() {
	type want struct {
		client   *ssh.Client
		interval int
		mount    string
		show     bool
	}
	byKey := map[string]*want{}
	var order []string

	active := map[int]bool{}
	// The active tab of each window showing its sessions; the main one
	// shows none while minimized.
	for _, w := range a.wins {
		if w.page != pageWorkspace || w.gone || w == a.main && a.minimizedNow() {
			continue
		}
		if t := w.ws.ActiveTab(); t != nil {
			for _, p := range t.Panes() {
				active[p.Item.ID] = true
			}
		}
	}
	for _, cn := range a.conns {
		if cn == nil || cn.s == nil || cn.fw != nil || cn.kind != layout.Terminal {
			continue
		}
		h := cn.host
		if cur, ok := a.host(cn.host.ID); ok {
			h = cur
		}
		visible := a.metricsWanted(h) && active[cn.id] && cn.s.Status().State == session.Connected
		if visible {
			cn.s.SetProbe(metricsProbe)
		} else {
			cn.s.SetProbe(0)
		}
		key := cn.s.Config().Key
		w := byKey[key]
		if w == nil {
			w = &want{}
			byKey[key] = w
			order = append(order, key)
		}
		if visible {
			if cl := cn.s.Client(); cl != nil {
				w.show = true
				w.client = cl
				w.interval = a.settings.MetricsInterval
				w.mount = a.settings.MetricsMount
			}
		}
	}

	a.metMu.Lock()
	if a.metrics == nil {
		a.metrics = map[string]*session.Collector{}
	}
	var stop []*session.Collector
	type job struct {
		c *session.Collector
		w *want
	}
	var jobs []job
	for k, c := range a.metrics {
		if byKey[k] == nil {
			stop = append(stop, c)
			delete(a.metrics, k)
		}
	}
	for _, k := range order {
		w := byKey[k]
		c := a.metrics[k]
		if !w.show || w.client == nil {
			if c != nil {
				stop = append(stop, c)
			}
			continue
		}
		if c == nil {
			c = session.NewCollector()
			a.metrics[k] = c
		}
		jobs = append(jobs, job{c, w})
	}
	a.metMu.Unlock()

	for _, c := range stop {
		c.Stop()
	}
	for _, j := range jobs {
		// A minimize between the scan and here must not start a command.
		if a.minimizedNow() {
			j.c.Stop()
			continue
		}
		j.c.Start(j.w.client, j.w.interval, j.w.mount)
	}
}

func (a *App) metricsCollector(cn *conn) *session.Collector {
	if cn == nil || cn.s == nil {
		return nil
	}
	a.metMu.Lock()
	defer a.metMu.Unlock()
	return a.metrics[cn.s.Config().Key]
}

// hideMetrics turns the bar off for one host and keeps that choice.
// A failed save leaves the host unchanged and says so.
func (a *App) hideMetrics(id string) {
	h, ok := a.host(id)
	if !ok {
		return
	}
	h.Metrics = assets.MetricsOff
	if isTemp(id) {
		a.temps[id] = h
	} else if _, err := a.store.Update(h); err != nil {
		a.toast(func(m locales.Messages) ui.Toast {
			return ui.Toast{Title: m.MetricsHideFailed(err.Error()), Type: "error"}
		})
		return
	}
	for _, cn := range a.conns {
		if cn.host.ID == id {
			cn.host.Metrics = assets.MetricsOff
		}
	}
}

func metricsIndex(m assets.MetricsMode) int {
	switch m {
	case assets.MetricsOn:
		return 1
	case assets.MetricsOff:
		return 2
	default:
		return 0
	}
}

func metricsMode(i int) assets.MetricsMode {
	switch i {
	case 1:
		return assets.MetricsOn
	case 2:
		return assets.MetricsOff
	default:
		return assets.MetricsFollow
	}
}

func intervalIndex(n int) int {
	switch session.MetricsInterval(n) {
	case 1:
		return 0
	case 5:
		return 2
	case 10:
		return 3
	default:
		return 1
	}
}

// meterColor is the color of a usage at pct: success below 60%, warning
// below 80% and danger from 80%; muted when it is not known.
func meterColor(tok theme.Tokens, pct float64, ok bool) style.Color {
	switch {
	case !ok:
		return tok.TextMuted
	case pct >= 80:
		return tok.Danger
	case pct >= 60:
		return tok.Warning
	}
	return tok.Success
}

// latencyColor is success below 100 ms, warning below 300 ms and danger
// from 300 ms; muted when it is not known.
func latencyColor(tok theme.Tokens, d time.Duration, ok bool) style.Color {
	switch {
	case !ok:
		return tok.TextMuted
	case d >= 300*time.Millisecond:
		return tok.Danger
	case d >= 100*time.Millisecond:
		return tok.Warning
	}
	return tok.Success
}

// loadPct is the one-minute load average as a percentage of the CPU count.
func loadPct(rd session.Reading) (float64, bool) {
	if !rd.LoadOK || rd.CPUCount <= 0 {
		return 0, false
	}
	return rd.Load1 / float64(rd.CPUCount) * 100, true
}

func fmtKB(kb uint64) string {
	const m = 1024
	const g = 1024 * 1024
	if kb >= g {
		return fmt.Sprintf("%.1fG", float64(kb)/float64(g))
	}
	if kb >= m {
		return fmt.Sprintf("%.1fM", float64(kb)/float64(m))
	}
	return fmt.Sprintf("%dK", kb)
}

func fmtPct(p float64) string { return fmt.Sprintf("%.0f%%", p) }

func fmtLoad(v float64) string { return fmt.Sprintf("%.2f", v) }

func fmtRate(b float64) string {
	if b < 0 {
		b = 0
	}
	const k = 1024.0
	switch {
	case b >= k*k*k:
		return fmt.Sprintf("%.1fG/s", b/(k*k*k))
	case b >= k*k:
		return fmt.Sprintf("%.1fM/s", b/(k*k))
	case b >= k:
		return fmt.Sprintf("%.1fK/s", b/k)
	default:
		return fmt.Sprintf("%.0fB/s", b)
	}
}

func metricsReason(m locales.Messages, code string) string {
	switch code {
	case session.ReasonExec:
		return m.MetricsReasonExec()
	case session.ReasonShell:
		return m.MetricsReasonShell()
	case session.ReasonParse:
		return m.MetricsReasonParse()
	case session.ReasonTimeout:
		return m.MetricsReasonTimeout()
	default:
		return ""
	}
}

// metricsDetail is what the server answered when the metrics failed, one
// fact a line, or "" when nothing is known.
func metricsDetail(m locales.Messages, d session.FailDetail) string {
	var out []string
	if d.Server != "" {
		out = append(out, m.MetricsDetailServer(d.Server))
	}
	if d.HasExit {
		out = append(out, m.MetricsDetailExit(strconv.Itoa(d.Exit)))
	}
	if d.Line != "" {
		out = append(out, m.MetricsDetailOutput(d.Line))
	}
	return strings.Join(out, "\n")
}

func memoryText(m locales.Messages, rd session.Reading) string {
	if !rd.MemOK {
		d := m.MetricsDash()
		return m.MetricsMemory(d, d, d, d)
	}
	return m.MetricsMemory(fmtKB(rd.MemUsedKB), fmtKB(rd.MemTotalKB), fmtKB(rd.SwapUsedKB), fmtKB(rd.SwapTotalKB))
}

func loadText(m locales.Messages, rd session.Reading) string {
	if !rd.LoadOK {
		d := m.MetricsDash()
		return m.MetricsLoad(d, d, d)
	}
	return m.MetricsLoad(fmtLoad(rd.Load1), fmtLoad(rd.Load5), fmtLoad(rd.Load15))
}

func latencyText(m locales.Messages, d time.Duration, ok bool) string {
	return m.MetricsLatencyLabel(latencyValue(m, d, ok))
}

// latencyValue is the latency alone, as "12 ms", or a dash.
func latencyValue(m locales.Messages, d time.Duration, ok bool) string {
	if !ok {
		return m.MetricsDash()
	}
	num := "<1"
	if d >= time.Millisecond {
		num = strconv.FormatInt(d.Milliseconds(), 10)
	}
	return m.MetricsLatency(num)
}

func rootVol(vols []session.VolUse) (session.VolUse, bool) {
	for _, v := range vols {
		if v.Mount == "/" {
			return v, true
		}
	}
	if len(vols) > 0 {
		return vols[0], true
	}
	return session.VolUse{}, false
}

func maxGPU(gs []session.GPU) (float64, bool) {
	var pct float64
	ok := false
	for _, g := range gs {
		if !g.UtilOK {
			continue
		}
		u := float64(g.Util)
		if !ok || u > pct {
			pct, ok = u, true
		}
	}
	return pct, ok
}

func (a *App) metricsItemMenu(el ui.Element, cn *conn, m locales.Messages) {
	a.contextMenu(el, func() []menuEntry {
		var out []menuEntry
		if col := a.metricsCollector(cn); col != nil {
			if _, reason := col.View(); reason != "" {
				out = append(out, menuEntry{Icon: icons.Refresh, Label: m.MetricsRetry(), Do: func() { a.retryMetrics(col) }})
			}
		}
		return append(out,
			menuEntry{Icon: icons.Privacy, Label: m.MetricsHide(), Do: func() { a.hideMetrics(cn.host.ID) }},
			menuEntry{Icon: icons.Settings, Label: m.OpenSettings(), Do: func() { a.openSettings(prefMonitoring) }},
		)
	})
}

// retryMetrics runs a failed collector's command again, a timed-out one
// included. Call it on the UI thread.
func (a *App) retryMetrics(col *session.Collector) {
	col.Retry()
	a.syncMetrics()
}

// metricPart is a figure of the metrics bar: its icon, its word (muted)
// and its value, the icon and the value in the color of its level.
type metricPart struct {
	icon        *icons.Icon
	word, value string
	col         style.Color
}

// metric is an item of the metrics bar: its figures, its whole text for
// assistive technology and the tip, and, with open, the popover it opens.
type metric struct {
	key, label, tip string
	parts           []metricPart
	open            *bool
	pop             func()
}

// metricItem shows the item get gives, its menu that of the bar; one that
// opens a popover lights in a rounded shape under the pointer and while
// open. It keeps the width the item is laid out in.
func (a *App) metricItem(cn *conn, m locales.Messages, tok theme.Tokens, get func() metric) {
	it := ui.Untrack(get)
	var el ui.Element
	if it.open != nil {
		el = ui.ButtonBase()
		down, over := pressOf(el), hoverOf(el)
		el.Style(style.Cursor(style.CursorPointer), style.Dynamic(val(func() style.Attr {
			switch {
			case *it.open || down():
				return style.Background(tok.Press)
			case over():
				return style.Background(tok.Hover)
			}
			return style.Of()
		}))).OnClick(func() {
			was := *it.open
			closeMetricPops(cn)
			*it.open = !was
		})
	} else {
		el = ui.Row()
	}
	el.Label(func() string { return get().label }).Tooltip(func() string { return get().tip }).
		Style(style.Height(18), style.Padding(0, 5), style.Gap(8), style.Align(style.Center), style.Radius(theme.RadiusSmall), style.NoShrink(true))
	a.metricsItemMenu(el, cn, m)
	el.Children(func() {
		on(func() bool { return cn.metCompact }, func(compact bool) {
			a.metricParts(tok, func() []metricPart { return get().parts }, compact)
		})
	})
	if it.open != nil {
		ui.Popover(el, bind(it.open), func(ui.Element) {
			ui.Column().Style(style.Padding(8, 10), style.Gap(6)).Children(func() { get().pop() })
		})
	}
	ui.Watch(el.Size().Get, func(size, _ ui.Size) {
		if size.Width > 0 && size.Width != cn.metW[it.key] {
			if cn.metW == nil {
				cn.metW = map[string]float32{}
			}
			cn.metW[it.key] = size.Width
			changes.Changed()
		}
	})
}

func closeMetricPops(cn *conn) {
	cn.metCPU, cn.metDisk, cn.metNet, cn.metGPU, cn.metLoad, cn.metMore = false, false, false, false, false, false
}

// metricParts shows the figures of an item; compact drops the words of
// those with an icon.
func (a *App) metricParts(tok theme.Tokens, parts func() []metricPart, compact bool) {
	rows(parts, func(_ int, p metricPart) {
		ui.Row().Style(style.Gap(4), style.Align(style.Center)).PassThrough(true).Children(func() {
			if p.icon != nil {
				ui.Icon(p.icon.SVG).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(p.col))
			}
			if p.word != "" && (!compact || p.icon == nil) {
				ui.Text(p.word).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
			}
			ui.Text(p.value).Style(style.FontSize(theme.Caption), style.FontWeight(500), style.TextColor(p.col), style.SingleLine(true), style.Dynamic(val(func() style.Attr { return style.Font(a.termFamily()) })))
		})
	})
}

// metricsMoreW is the width of the more button of the metrics bar.
const metricsMoreW = 20

// metricsFit is how many items of widths ws, in order, the bar shows in
// avail: all of them when they fit, otherwise those that fit beside the
// more button. An item not measured yet (0) is shown, to be measured.
func metricsFit(ws []float32, avail, gap float32) int {
	var total float32
	for i, w := range ws {
		if i > 0 {
			total += gap
		}
		total += w
	}
	if total <= avail {
		return len(ws)
	}
	room := avail - metricsMoreW - gap
	var used float32
	for i, w := range ws {
		if i > 0 {
			used += gap
		}
		used += w
		if used > room {
			return i
		}
	}
	return len(ws)
}

// metricsMore is the more button of the metrics bar, its popover the
// items the bar has no room for, with their words, each tip its own. One
// with details opens them under it, one at a time, as its own popover
// does on the bar.
func (a *App) metricsMore(cn *conn, m locales.Messages, tok theme.Tokens, hidden func() []metric) {
	el := liveIconButton(func() IconButton {
		return IconButton{Icon: icons.More, Label: m.MetricsMore(), Size: Tiny, Active: cn.metMore}
	}, func() {
		was := cn.metMore
		closeMetricPops(cn)
		cn.metMore = !was
		cn.metMoreItem = ""
	})
	el.Style(style.NoShrink(true))
	a.metricsItemMenu(el, cn, m)
	ui.Popover(el, bind(&cn.metMore), func(ui.Element) {
		ui.Column().Style(style.Padding(8, 10), style.Gap(6)).Children(func() {
			eachMetric(hidden, func(get func() metric) {
				it := ui.Untrack(get)
				open := func() bool { return it.pop != nil && cn.metMoreItem == it.key }
				var row ui.Element
				if it.pop != nil {
					row = ui.ButtonBase().Expanded(val(open))
					down, over := pressOf(row), hoverOf(row)
					row.Style(style.Cursor(style.CursorPointer), style.Dynamic(val(func() style.Attr {
						switch {
						case open() || down():
							return style.Background(tok.Press)
						case over():
							return style.Background(tok.Hover)
						}
						return style.Of()
					}))).OnClick(func() {
						if open() {
							cn.metMoreItem = ""
						} else {
							cn.metMoreItem = it.key
						}
					})
				} else {
					row = ui.Row()
				}
				row.Label(func() string { return get().label }).Tooltip(func() string { return get().tip }).
					Style(style.Height(18), style.Padding(0, 5), style.Gap(8), style.Align(style.Center), style.Radius(theme.RadiusSmall))
				row.Children(func() {
					a.metricParts(tok, func() []metricPart { return get().parts }, false)
				})
				show(open, func() {
					ui.Column().Style(style.Padding(2, 5, 4, 5), style.Gap(6)).Children(func() { get().pop() })
				})
			})
		})
	})
}

// eachMetric makes an item for each of the metrics, kept while its figures
// change: get is the metric as it is now.
func eachMetric(items func() []metric, item func(get func() metric)) {
	each(func() []string {
		var keys []string
		for _, it := range items() {
			keys = append(keys, it.key)
		}
		return keys
	}, func(key string) string { return key }, func(key string) {
		var last metric
		item(val(func() metric {
			for _, it := range items() {
				if it.key == key {
					last = it
				}
			}
			return last
		}))
	})
}

// metricsView is what the bar shows of a host's collector.
type metricsView struct {
	rd     session.Reading
	reason string
	detail session.FailDetail
}

func (a *App) metricsBar(cn *conn, tok theme.Tokens, m locales.Messages) {
	view := computed(func() (v metricsView) {
		if col := a.metricsCollector(cn); col != nil {
			v.rd, v.reason = col.View()
			v.detail = col.Detail()
		}
		return v
	})
	items := computed(func() []metric { return a.metricItems(cn, m, tok, view) })
	ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
	row := ui.Row().Style(style.MinHeight(24), style.NoShrink(true), style.Width(style.Fill), style.Padding(2, 6, 2, 6), style.Gap(2), style.Align(style.Center), style.FontSize(theme.Caption), style.Overflow(style.ClipX)).Label(m.MetricsBar())
	size := row.Size()
	// As many items as the bar has room for, beside the latency at its
	// end and its padding; the rest in the more popover.
	const gap = 2
	fits := computed(func() int {
		all := items()
		w := size.Get().Width
		if w <= 0 {
			return len(all)
		}
		ws := make([]float32, len(all))
		for i, it := range all {
			ws[i] = cn.metW[it.key]
		}
		return metricsFit(ws, w-12-cn.metW["mlat"]-2*gap, gap)
	})
	ui.Watch(size.Get, func(size, _ ui.Size) {
		w := size.Width
		if w <= 0 {
			return
		}
		if compact := w < metricsCompact; compact != cn.metCompact {
			// The items are laid out again with or without words; those
			// not shown are shown to be measured again.
			for _, it := range items()[fits():] {
				delete(cn.metW, it.key)
			}
			cn.metCompact = compact
		}
		changes.Changed()
	})
	a.metricsItemMenu(row, cn, m)
	row.Children(func() {
		show(func() bool { return view().reason != "" }, func() {
			label := func() string {
				if why := metricsReason(m, view().reason); why != "" {
					return m.MetricsUnavailableReason(m.MetricsUnavailable(), why)
				}
				return m.MetricsUnavailable()
			}
			tip := func() string {
				if more := metricsDetail(m, view().detail); more != "" {
					return label() + "\n" + more
				}
				return label()
			}
			ui.Icon(icons.Warning.SVG).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(tok.Warning), style.Margin(0, 4, 0, 4))
			tx := ui.Text(val(label)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Shrink(1)).Label(val(tip)).Tooltip(val(tip))
			a.metricsItemMenu(tx, cn, m)
			IconButton{Icon: icons.Refresh, Label: m.MetricsRetry(), Size: Tiny}.Show(func() {
				if col := a.metricsCollector(cn); col != nil {
					a.retryMetrics(col)
				}
			})
		}, func() {
			shown := func() []metric { all := items(); return all[:min(fits(), len(all))] }
			hidden := func() []metric { all := items(); return all[min(fits(), len(all)):] }
			eachMetric(shown, func(get func() metric) { a.metricItem(cn, m, tok, get) })
			always(func() {
				rest := hidden()
				for _, it := range rest {
					if it.open != nil {
						*it.open = false
					}
				}
				if len(rest) == 0 {
					cn.metMore = false
				}
			})
			show(func() bool { return len(hidden()) > 0 }, func() {
				a.metricsMore(cn, m, tok, hidden)
			})
		})
		ui.Spacer()
		a.latencyItem(cn, tok, m)
	})
}

// metricItems are the items of the bar for what view gives.
func (a *App) metricItems(cn *conn, m locales.Messages, tok theme.Tokens, view func() metricsView) []metric {
	rd := view().rd
	// pop follows the reading while it is open.
	pop := func(show func(fam string, rd session.Reading)) func() {
		type made struct {
			fam string
			rd  session.Reading
		}
		return func() {
			anewValue(func() made { return made{a.termFamily(), view().rd} }, func(v made) { show(v.fam, v.rd) })
		}
	}
	dash := m.MetricsDash()
	cpuPct := dash
	if rd.CPUOK {
		cpuPct = fmtPct(rd.CPU)
	}
	cpu := m.MetricsCPU(cpuPct)
	var items []metric
	items = append(items, metric{key: "mcpu", label: cpu, tip: cpu, open: &cn.metCPU,
		parts: []metricPart{{icons.CPU, m.BarCPU(), cpuPct, meterColor(tok, rd.CPU, rd.CPUOK)}},
		pop:   func() { a.cpuPop(m, tok, func() session.Reading { return view().rd }) }})
	mem := memoryText(m, rd)
	used, swap := dash, ""
	if rd.MemOK {
		used = fmtKB(rd.MemUsedKB) + "/" + fmtKB(rd.MemTotalKB)
		if rd.SwapTotalKB > 0 {
			swap = fmtKB(rd.SwapUsedKB) + "/" + fmtKB(rd.SwapTotalKB)
		}
	}
	parts := []metricPart{{icons.Memory, m.BarMemory(), used, meterColor(tok, rd.MemPct, rd.MemOK)}}
	if swap != "" {
		parts = append(parts, metricPart{nil, m.BarSwap(), swap, meterColor(tok, rd.SwapPct, true)})
	}
	items = append(items, metric{key: "mmem", label: mem, tip: mem, parts: parts})
	diskPct := dash
	diskOK := false
	var diskHot float64
	if v, ok := rootVol(rd.Vols); ok {
		diskPct = fmtPct(v.Pct)
		diskHot, diskOK = v.Pct, true
	}
	disk := m.MetricsDisk(diskPct)
	items = append(items, metric{key: "mdisk", label: disk, tip: disk, open: &cn.metDisk,
		parts: []metricPart{{icons.Disk, m.BarDisk(), diskPct, meterColor(tok, diskHot, diskOK)}},
		pop:   pop(func(fam string, rd session.Reading) { a.diskPop(m, fam, rd) })})
	up, down := dash, dash
	netCol := tok.TextMuted
	if rd.NetOK {
		up, down, netCol = fmtRate(rd.NetUp), fmtRate(rd.NetDown), tok.Accent
	}
	netLabel := m.MetricsNetLabel(up, down)
	items = append(items, metric{key: "mnet", label: netLabel, tip: a.netTip(m, rd, netLabel), open: &cn.metNet,
		parts: []metricPart{{icons.Sent, "", up, netCol}, {icons.Received, "", down, netCol}},
		pop:   pop(func(fam string, rd session.Reading) { a.netPop(m, fam, rd) })})
	loadValue, loadCol := dash, tok.TextMuted
	if rd.LoadOK {
		loadValue, loadCol = m.BarLoadPoints(fmtLoad(rd.Load1)), tok.Text
	}
	if pct, ok := loadPct(rd); ok {
		loadCol = meterColor(tok, pct, true)
	}
	loadWord := m.BarLoad()
	items = append(items, metric{key: "mload", label: loadWord + " " + loadValue, tip: loadText(m, rd), open: &cn.metLoad,
		parts: []metricPart{{nil, loadWord, loadValue, loadCol}},
		pop:   pop(func(fam string, rd session.Reading) { a.loadPop(m, fam, rd) })})
	if len(rd.GPUs) > 0 {
		gp := dash
		gok := false
		var gpct float64
		if p, ok := maxGPU(rd.GPUs); ok {
			gp = fmtPct(p)
			gpct, gok = p, true
		}
		gpu := m.MetricsGPU(gp)
		items = append(items, metric{key: "mgpu", label: gpu, tip: gpu, open: &cn.metGPU,
			parts: []metricPart{{icons.GPU, m.BarGPU(), gp, meterColor(tok, gpct, gok)}},
			pop:   pop(func(fam string, rd session.Reading) { a.gpuPop(m, fam, rd) })})
	}
	return items
}

func (a *App) latencyItem(cn *conn, tok theme.Tokens, m locales.Messages) {
	a.metricItem(cn, m, tok, val(func() metric {
		d, ok := cn.s.Latency()
		text := latencyText(m, d, ok)
		return metric{key: "mlat", label: text, tip: text,
			parts: []metricPart{{icons.Monitor, "", latencyValue(m, d, ok), latencyColor(tok, d, ok)}}}
	}))
}

func (a *App) cpuPop(m locales.Messages, tok theme.Tokens, rd func() session.Reading) {
	type made struct {
		fam          string
		cores, count int
	}
	on(func() made { return made{a.termFamily(), len(rd().Cores), rd().CPUCount} }, func(v made) {
		fam := v.fam
		ui.Text(m.MetricsCores()).Style(style.Font(fam), style.FontSize(theme.Caption), style.FontWeight(600))
		if v.cores == 0 {
			ui.Text(m.MetricsNoCores()).Style(style.Font(fam), style.FontSize(theme.Caption)).Label(m.MetricsNoCores())
			return
		}
		if v.count > v.cores {
			note := m.MetricsCoresShown(strconv.Itoa(v.cores), strconv.Itoa(v.count))
			ui.Text(note).Style(style.Font(fam), style.FontSize(theme.Caption), style.TextColor(tok.TextMuted)).Label(note)
		}
		// Many cores go in up to four columns of 16, scrolling past that, so
		// the popover stays inside the window.
		cols := min(4, (v.cores+15)/16)
		rows := (v.cores + cols - 1) / cols
		barW := float32(76)
		if cols > 1 {
			barW = 40
		}
		gutterScroll(ui.ScrollView().Style(style.MaxHeight(menuHeight))).Children(func() {
			ui.Row().Style(style.Gap(16)).Children(func() {
				for col := range cols {
					ui.Column().Style(style.Gap(6)).Children(func() {
						for i := col * rows; i < min((col+1)*rows, v.cores); i++ {
							cpuPopCore(m, tok, fam, i, func() session.Core {
								if all := rd().Cores; i < len(all) {
									return all[i]
								}
								return session.Core{}
							}, barW)
						}
					})
				}
			})
		})
	})
}

// cpuPopCore is one core's line in the CPU popover: its label and a bar
// up to barW wide.
func cpuPopCore(m locales.Messages, tok theme.Tokens, fam string, i int, core func() session.Core, barW float32) {
	label := val(func() string {
		pct := m.MetricsDash()
		if c := core(); c.OK {
			pct = fmtPct(c.Pct)
		}
		return m.MetricsCore(strconv.Itoa(i), pct)
	})
	col := func() style.Color { c := core(); return meterColor(tok, c.Pct, c.OK) }
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.Font(fam), style.FontSize(theme.Caption), style.SingleLine(true), style.Dynamic(val(func() style.Attr { return style.TextColor(col()) }))).Label(label)
		ui.Box().Style(style.Height(6), style.Radius(3), style.Dynamic(val(func() style.Attr {
			w := float32(4)
			if c := core(); c.OK && c.Pct > 0 {
				w = 4 + barW*float32(min(c.Pct, 100))/100
			}
			return style.Of(style.Width(w), style.Background(col()))
		})))
	})
}

func (a *App) diskPop(m locales.Messages, fam string, rd session.Reading) {
	ui.Text(m.MetricsDiskTitle()).Style(style.Font(fam), style.FontSize(theme.Caption), style.FontWeight(600))
	if len(rd.Vols) == 0 {
		ui.Text(m.MetricsDash()).Style(style.Font(fam), style.FontSize(theme.Caption))
		return
	}
	for _, v := range rd.Vols {
		line := m.MetricsVol(v.Mount, fmtKB(v.UsedKB), fmtKB(v.TotalKB), fmtPct(v.Pct))
		ui.Text(line).Style(style.Font(fam), style.FontSize(theme.Caption)).Label(line)
	}
}

// loadPop lists the load averages over 1, 5 and 15 minutes, and how many
// CPUs share them.
func (a *App) loadPop(m locales.Messages, fam string, rd session.Reading) {
	ui.Text(m.MetricsLoadTitle()).Style(style.Font(fam), style.FontSize(theme.Caption), style.FontWeight(600))
	if !rd.LoadOK {
		ui.Text(m.MetricsDash()).Style(style.Font(fam), style.FontSize(theme.Caption))
		return
	}
	for _, l := range []struct {
		min int
		v   float64
	}{{1, rd.Load1}, {5, rd.Load5}, {15, rd.Load15}} {
		line := m.MetricsLoadLine(l.min, fmtLoad(l.v))
		ui.Text(line).Style(style.Font(fam), style.FontSize(theme.Caption)).Label(line)
	}
	if rd.CPUCount > 0 {
		line := m.MetricsLoadCPUs(rd.CPUCount)
		ui.Text(line).Style(style.Font(fam), style.FontSize(theme.Caption), style.TextColor(currentTokens().TextMuted)).Label(line)
	}
}

func (a *App) netTip(m locales.Messages, rd session.Reading, label string) string {
	if len(rd.NICs) == 0 {
		return label
	}
	tip := ""
	for i, n := range rd.NICs {
		if i > 0 {
			tip += "\n"
		}
		tip += nicLine(m, n)
	}
	return tip
}

func nicLine(m locales.Messages, n session.NICRate) string {
	up, down := m.MetricsDash(), m.MetricsDash()
	if n.OK {
		up, down = fmtRate(n.Up), fmtRate(n.Down)
	}
	return m.MetricsNIC(n.Name, up, down)
}

func (a *App) netPop(m locales.Messages, fam string, rd session.Reading) {
	ui.Text(m.MetricsNetTitle()).Style(style.Font(fam), style.FontSize(theme.Caption), style.FontWeight(600))
	if len(rd.NICs) == 0 {
		ui.Text(m.MetricsDash()).Style(style.Font(fam), style.FontSize(theme.Caption))
		return
	}
	for _, n := range rd.NICs {
		line := nicLine(m, n)
		ui.Text(line).Style(style.Font(fam), style.FontSize(theme.Caption)).Label(line)
	}
}

func gpuBits(m locales.Messages, g session.GPU) (util, mem, temp string) {
	util, mem, temp = m.MetricsDash(), m.MetricsDash(), m.MetricsDash()
	if g.UtilOK {
		util = fmtPct(float64(g.Util))
	}
	if g.MemOK {
		mem = strconv.FormatInt(g.MemUsed, 10) + "/" + strconv.FormatInt(g.MemTotal, 10) + " MiB"
	}
	if g.TempOK {
		temp = strconv.FormatInt(g.Temp, 10) + "°C"
	}
	return util, mem, temp
}

func (a *App) gpuPop(m locales.Messages, fam string, rd session.Reading) {
	ui.Text(m.MetricsGPUTitle()).Style(style.Font(fam), style.FontSize(theme.Caption), style.FontWeight(600))
	for _, g := range rd.GPUs {
		util, mem, temp := gpuBits(m, g)
		line := m.MetricsGPULine(util, mem, temp)
		ui.Text(line).Style(style.Font(fam), style.FontSize(theme.Caption)).Label(line)
	}
}
