package app

import (
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) serviceSheet(m locales.Messages, tok theme.Tokens, tc *conn, s *servicesState, d *serviceDetail) {
	c := ui.Current()
	modal(&d.open, func(panel ui.Element) {
		sheet(panel, tok)
		always(func() { a.readServiceDetail(tc, s, d) })
		ui.Column().Style(style.Gap(theme.Space(3)), style.Width(660)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
				softTile(icons.Services, tok.Accent, 32)
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
					anew(func() string { return a.pv(d.unit.Name) }, func(v string) {
						sheetTitle(v)
					})
					ui.Text(val(func() string { return serviceGroup(m, d.unit) + " · " + a.pv(tc.host.Label()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
				})
				show(func() bool { return d.running }, func() {
					ui.Spinner()
				})
				liveIconButton(func() IconButton { return IconButton{Icon: icons.Refresh, Label: m.Refresh(), Disabled: d.running} }, func() {
					d.at = time.Time{}
				})
				iconButton(icons.Close, m.Close(), func() {
					d.open = false
				})
			})
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(theme.Space(2))).Children(func() {
				changed := func() {
					d.gen++
					d.text, d.partial, d.err, d.at, d.running = "", false, nil, time.Time{}, false
				}
				formSegmented(&d.tab, false, m.ServiceStatus(), m.ServiceLogs()).Label(m.ServiceDetails()).OnChange(changed)
				ui.Spacer()
				show(func() bool { return d.tab == 1 }, func() {
					formSegmented(&d.lines, false, "50", "100", "200", "500").Label(m.ServiceLines()).OnChange(changed)
				})
			})
			ui.ScrollView().Style(style.Height(360), style.Width(style.Fill), style.Radius(theme.RadiusControl), style.Background(tok.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(3)), style.Gap(theme.Space(2))).Children(func() {
					anew(func() int {
						switch {
						case d.err != nil:
							return 1
						case d.text == "" && d.running:
							return 2
						case d.tab == 0:
							return 3
						case strings.TrimSpace(d.text) == "" && !d.partial:
							return 4
						default:
							return 5
						}
					}, func(v int) {
						switch v {
						case 1: // d.err != nil
							anew(func() string { return a.pv(serviceError(m, d.err)) }, func(v string) {
								panelNote(tok, v)
							})
						case 2: // d.text == "" && d.running
							panelNote(tok, m.MonitorWaiting())
						case 3: // d.tab == 0
							show(func() bool { return strings.HasSuffix(d.unit.Name, "@.service") }, func() {
								panelNote(tok, m.ServiceTemplate())
							})
							anew(func() string { return d.text }, func(v string) {
								a.serviceProperties(m, tok, v)
							})
						case 4: // strings.TrimSpace(d.text) == "" && !d.partial
							panelNote(tok, m.ServiceNoLogs())
						case 5: //
							show(func() bool { return d.partial }, func() {
								panelNote(tok, m.ServiceLogsPartial())
							})
							ui.Text(val(func() string { return a.pv(d.text) })).Style(style.FontSize(theme.Caption), style.Dynamic(val(func() style.Attr { return style.Font(a.termFamily()) }))).Selectable()
						}
					})
				})
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
				formSwitch(&d.auto).Label(m.ServiceAuto())
				ui.Text(m.ServiceAuto()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
				ui.Spacer()
				show(func() bool { return d.tab == 1 }, func() {
					liveIconButton(func() IconButton {
						return IconButton{Icon: icons.Terminal, Label: m.ServiceFollow(), Disabled: a.snippetTarget() != tc}
					}, func() {
						d.open = false
						a.insertServiceCommand(s, tc, d.unit, "follow")
					})
				})
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Copy, Label: m.Copy(), Disabled: d.text == "" || a.settings.Privacy}
				}, func() {
					c.WriteClipboard(d.text)
					c.AddToast(ui.Toast{Title: m.Copied(), Type: "success"})
				})
				pill(m.Close(), true, false, false, func() {
					d.open = false
				})
			})
		})
	})
}

func (a *App) serviceProperties(m locales.Messages, tok theme.Tokens, text string) {
	props := map[string]string{}
	for line := range strings.Lines(text) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			props[k] = v
		}
	}
	if desc := props["Description"]; desc != "" {
		ui.Text(val(func() string { return a.pv(desc) })).Style(style.FontSize(theme.Body), style.FontWeight(600)).Selectable()
	}
	for _, p := range []struct{ key, label string }{
		{"LoadState", m.ServiceColLoad()}, {"ActiveState", m.ServiceColActive()}, {"UnitFileState", m.ServiceColBoot()},
		{"MainPID", m.ServiceColPID()}, {"MemoryCurrent", m.ServiceColMemory()}, {"TasksCurrent", m.ServiceColTasks()},
		{"NRestarts", m.ServiceColRestarts()}, {"ExecMainStatus", m.ServiceColExit()}, {"ActiveEnterTimestamp", m.ServiceColStarted()},
		{"InactiveEnterTimestamp", m.ServiceColStoppedAt()}, {"FragmentPath", m.ServiceColFile()},
	} {
		v := props[p.key]
		if v == "" || v == "[not set]" || v == "18446744073709551615" {
			continue
		}
		switch p.key {
		case "MemoryCurrent":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				v = humanSize(n)
			}
		case "ActiveState":
			v = serviceStateName(m, v)
			if sub := serviceStateName(m, props["SubState"]); sub != "" && sub != v {
				v += " · " + sub
			}
		case "UnitFileState":
			v = serviceStateName(m, v)
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(theme.Space(2))).Children(func() {
			ui.Text(p.label).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.Width(140))
			ui.Text(val(func() string { return a.pv(v) })).Style(style.FontSize(theme.Body), style.Grow(1), style.Shrink(1)).Selectable()
		})
	}
}
