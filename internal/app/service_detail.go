package app

import (
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

func (a *App) serviceSheet(c *ui.Context, m locales.Messages, tok theme.Tokens, tc *conn, s *servicesState, d *serviceDetail) {
	sheet(ui.Modal(c, &d.open, func() {
		ui.Column(c).Gap(theme.Space(3)).Width(660).Children(func() {
			ui.Row(c).FillWidth().Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
				softTile(c, icons.Services, tok.Accent, 32)
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					sheetTitle(c, a.pv(d.unit.Name))
					ui.Text(c, serviceGroup(m, d.unit)+" · "+a.pv(tc.host.Label())).FontSize(theme.Caption).TextColor(tok.TextMuted).SingleLine()
				})
				if d.running {
					ui.Spinner(c)
				}
				if (IconButton{Icon: icons.Refresh, Label: m.Refresh(), Disabled: d.running}).Clicked(c, "refresh") {
					d.at = time.Time{}
				}
				if iconButton(c, "close", icons.Close, m.Close()) {
					d.open = false
				}
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space(2)).Children(func() {
				changed := formSegmented(c.Key("view"), &d.tab, false, m.ServiceStatus(), m.ServiceLogs()).Label(m.ServiceDetails()).Changed()
				ui.Spacer(c)
				if d.tab == 1 {
					changed = formSegmented(c.Key("lines"), &d.lines, false, "50", "100", "200", "500").Label(m.ServiceLines()).Changed() || changed
				}
				if changed {
					d.gen++
					d.text, d.partial, d.err, d.at, d.running = "", false, nil, time.Time{}, false
				}
			})
			a.readServiceDetail(c, tc, s, d)
			ui.Scroll(c.Key("body" + strconv.Itoa(d.tab))).Height(360).FillWidth().Radius(theme.RadiusControl).Background(tok.Fill).Children(func() {
				ui.Column(c).FillWidth().Padding(theme.Space(3)).Gap(theme.Space(2)).Children(func() {
					switch {
					case d.err != nil:
						panelNote(c, tok, a.pv(serviceError(m, d.err)))
					case d.text == "" && d.running:
						panelNote(c, tok, m.MonitorWaiting())
					case d.tab == 0:
						if strings.HasSuffix(d.unit.Name, "@.service") {
							panelNote(c, tok, m.ServiceTemplate())
						}
						a.serviceProperties(c, m, tok, d.text)
					case strings.TrimSpace(d.text) == "" && !d.partial:
						panelNote(c, tok, m.ServiceNoLogs())
					default:
						if d.partial {
							panelNote(c, tok, m.ServiceLogsPartial())
						}
						ui.Text(c, a.pv(d.text)).Font(a.termFamily()).FontSize(theme.Caption).Selectable()
					}
				})
			})
			ui.Row(c).FillWidth().Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
				formSwitch(c.Key("auto"), &d.auto).Label(m.ServiceAuto())
				ui.Text(c, m.ServiceAuto()).FontSize(theme.Footnote).TextColor(tok.TextMuted)
				ui.Spacer(c)
				if d.tab == 1 {
					if (IconButton{Icon: icons.Terminal, Label: m.ServiceFollow(), Disabled: a.snippetTarget() != tc}).Clicked(c, "follow") {
						d.open = false
						a.insertServiceCommand(s, tc, d.unit, "follow")
					}
				}
				if (IconButton{Icon: icons.Copy, Label: m.Copy(), Disabled: d.text == "" || a.settings.Privacy}).Clicked(c, "copy") {
					c.WriteClipboard(d.text)
					c.AddToast(ui.Toast{Title: m.Copied(), Type: "success"})
				}
				if pill(c, m.Close(), true, false, false) {
					d.open = false
				}
			})
		})
	}), tok)
}

func (a *App) serviceProperties(c *ui.Context, m locales.Messages, tok theme.Tokens, text string) {
	props := map[string]string{}
	for line := range strings.Lines(text) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			props[k] = v
		}
	}
	if desc := props["Description"]; desc != "" {
		ui.Text(c, a.pv(desc)).FontSize(theme.Body).FontWeight(600).Selectable()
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
		ui.Row(c).FillWidth().Gap(theme.Space(2)).Children(func() {
			ui.Text(c, p.label).FontSize(theme.Footnote).TextColor(tok.TextMuted).Width(140)
			ui.Text(c, a.pv(v)).FontSize(theme.Body).Selectable().Grow(1).Shrink(1)
		})
	}
}
