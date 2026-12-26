package app

import (
	"context"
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

// The details sheet of a container: what docker inspect says of it, and,
// while it runs, its resource use and its processes, read again every
// dockerEvery while the sheet shows.

// openContainer shows the details sheet of ct.
func (a *App) openContainer(ct session.Container) {
	d := a.docker
	if d.detailRef != ct.ID {
		d.detail, d.detailRead, d.detailErr = session.ContainerDetail{}, false, nil
	}
	d.detailOpen, d.detailRef = true, ct.ID
	d.detailRunning, d.detailAt = false, time.Time{}
}

// readDetail reads the details of the container shown when it is time.
func (a *App) readDetail(tc *conn, now bool) {
	c := ui.Current()
	d := a.docker
	if d.detailRunning {
		return
	}
	if wait := dockerEvery - c.Now().Sub(d.detailAt); !now && !d.detailAt.IsZero() && wait > 0 {
		a.wake(wait)
		return
	}
	client := tc.s.Client()
	if client == nil {
		return
	}
	d.detailRunning, d.detailAt = true, c.Now()
	gen, ref := d.gen, d.detailRef
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
		det, err := session.DockerInspect(ctx, client, ref)
		cancel()
		a.post(func() {
			if d.gen != gen || d.detailRef != ref {
				return
			}
			d.detailRunning, d.detailErr = false, err
			if err == nil {
				d.detail, d.detailRead = det, true
			}
		})
	}()
}

// dockerTime is a time docker inspect gives in the local time, "" for
// none.
func dockerTime(s string) string {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() < 2000 {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

// orDash is s, or the dash for a value there is not.
func orDash(m locales.Messages, s string) string {
	if strings.TrimSpace(s) == "" {
		return m.MetricsDash()
	}
	return s
}

// dockerDetailView is the details sheet of the container chosen.
func (a *App) dockerDetailView(m locales.Messages, tok theme.Tokens, tc *conn) {
	c := ui.Current()
	anew(func() *dockerState { return a.docker }, func(d *dockerState) {
		show(func() bool { return d.detailOpen }, func() {
			i := func() int {
				return slices.IndexFunc(d.info.Containers, func(ct session.Container) bool { return ct.ID == d.detailRef })
			}
			// The container may be removed while its details show.
			when(func() bool { return i() < 0 }, func() { d.detailOpen = false })
			show(func() bool { return i() >= 0 }, func() {
				ct := func() session.Container { return d.info.Containers[i()] }
				always(func() { a.readDetail(tc, false) })
				w := func() float32 { return c.Size().Get().Width }
				h := func() float32 { return c.Size().Get().Height }
				fam := func() string { return a.termFamily() }
				modal(&d.detailOpen, func(panel ui.Element) {
					sheet(panel, tok)
					ui.Column().Style(style.Gap(14), style.Dynamic(val(func() style.Attr {
						return style.Of(style.Width(min(880, w()-theme.Space(20))), style.Height(min(760, h()-theme.Space(24))))
					}))).Children(func() {
						ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
							anew(func() style.Color { return stateTint(tok, ct().State) }, func(v style.Color) {
								tile(icons.Docker, v, 36)
							})
							ui.Column().Style(style.Gap(2), style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
								anew(func() string { return ct().Name }, func(v string) {
									sheetTitle(v)
								})
								ui.Text(val(func() string { return ct().Status + " · " + ct().Image })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
							})
							show(func() bool { return d.detailRunning && !d.detailRead }, func() {
								ui.Spinner()
							})
							IconButton{Icon: icons.Refresh, Label: m.Refresh()}.Show(func() {
								d.detailErr = nil
								a.readDetail(tc, true)
							})
						})
						anew(ct, func(v session.Container) {
							a.containerActions(m, tc, v)
						})
						sheetScroll(ui.ScrollView().Key("ctrdetail").Style(style.Grow(1), style.Shrink(1), style.MinHeight(0))).Children(func() {
							ui.Column().Style(style.Gap(12), style.Width(style.Fill)).Children(func() {
								show(func() bool { return d.detailErr != nil }, func() {
									ui.Row().Key("detailerr").Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Radius(theme.RadiusControl), style.Background(tok.Warning.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(tok.Warning.Alpha(0.3))).Children(func() {
										ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.Warning))
										ui.Text(val(func() string { return dockerErrText(m, d.detailErr) })).Style(style.FontSize(theme.Footnote), style.Shrink(1))
									})
								})
								show(func() bool { return !d.detailRead }, func() {
									show(func() bool { return d.detailErr == nil }, func() {
										panelNote(tok, m.Loading())
									})
								}, func() {
									{
										type made struct {
											a string
											b session.Container
										}
										anew(func() made { return made{fam(), ct()} }, func(v made) {
											a.ctrResources(m, tok, v.a, v.b)
										})
									}
									{
										type made struct {
											a string
											b session.Container
										}
										anew(func() made { return made{fam(), ct()} }, func(v made) {
											a.ctrOverview(m, tok, v.a, v.b)
										})
									}
									anew(fam, func(v string) {
										a.ctrNetworks(m, tok, v)
									})
									anew(fam, func(v string) {
										a.ctrMounts(m, tok, v)
									})
									in := func() session.ContainerInspect { return d.detail.Inspect }
									{
										type made struct {
											a string
											b [][2]string
										}
										anewValue(func() made { return made{fam(), envPairs(in().Config.Env)} }, func(v made) {
											a.ctrPairs(tok, v.a, "env", icons.LocalShell, m.DockerEnv(), v.b, true)
										})
									}
									{
										type made struct {
											a string
											b [][2]string
										}
										anewValue(func() made { return made{fam(), labelPairs(in().Config.Labels)} }, func(v made) {
											a.ctrPairs(tok, v.a, "labels", icons.FileCode, m.DockerLabels(), v.b, false)
										})
									}
									anew(fam, func(v string) {
										a.ctrProcesses(m, tok, v)
									})
								})
							})
						})
						ui.Row().Style(style.Gap(8)).Children(func() {
							ui.Spacer()
							pill(m.Close(), true, false, false, func() {
								d.detailOpen = false
							})
						})
					})
				})
			})
		})
	})
}

// ctrResources is the resource use of the container shown.
func (a *App) ctrResources(m locales.Messages, tok theme.Tokens, fam string, ct session.Container) {
	anew(func() *session.ContainerStats { return a.docker.detail.Stats }, func(st *session.ContainerStats) {
		a.panelCard(tok, "res", icons.Monitor, tok.TintAt(0), m.DockerResources(), "", func() {
			if !ct.Running() || st == nil {
				panelNote(tok, m.DockerNotRunning())
				return
			}
			ui.Row().Style(style.Gap(theme.Space(6)), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() {
					cpu := func() float64 { return session.Percent(st.CPU) }
					{
						type made struct {
							a float64
							b bool
						}
						anew(func() made { return made{cpu(), cpu() >= 0} }, func(v made) {
							usageRow(tok, fam, "CPU", v.a, v.b, "")
						})
					}
				})
				ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() {
					mem := func() float64 { return session.Percent(st.Mem) }
					{
						type made struct {
							a float64
							b bool
							c string
						}
						anew(func() made { return made{mem(), mem() >= 0, st.MemUsage} }, func(v made) {
							usageRow(tok, fam, m.ColMemory(), v.a, v.b, v.c)
						})
					}
				})
			})
			pid := func() string {
				pid := m.MetricsDash()
				if p := a.docker.detail.Inspect.State.Pid; p > 0 {
					pid = strconv.Itoa(p)
				}
				return pid
			}
			{
				type made struct {
					a string
					b string
					c string
					d string
				}
				anew(func() made { return made{orDash(m, st.PIDs), pid(), orDash(m, st.NetIO), orDash(m, st.BlockIO)} }, func(v made) {
					facts(tok, fam, m.DockerPIDs(), v.a, m.DockerMainPID(), v.b,
						m.DockerNetIO(), v.c, m.DockerBlockIO(), v.d)
				})
			}
		})
	})
}

// ctrOverview is what the container is and how it runs.
func (a *App) ctrOverview(m locales.Messages, tok theme.Tokens, fam string, ct session.Container) {
	in := func() session.ContainerInspect { return a.docker.detail.Inspect }
	a.panelCard(tok, "overview", icons.Info, tok.TintAt(1), m.DockerOverview(), "", func() {
		kv := func() []string {
			in := in()
			state := in.State.Status
			if h := in.State.Health; h != nil && h.Status != "" {
				state += " · " + m.DockerHealth() + " " + h.Status
			}
			kv := []string{
				"ID", shortID(in.ID),
				m.DockerColImage(), orDash(m, in.Config.Image),
				m.DockerColStatus(), orDash(m, state),
				m.DockerColCreated(), orDash(m, dockerTime(in.Created)),
				m.DockerStarted(), orDash(m, dockerTime(in.State.StartedAt)),
			}
			if !ct.Running() {
				code := strconv.Itoa(in.State.ExitCode)
				if in.State.OOMKilled {
					code += " · OOM"
				}
				kv = append(kv, m.DockerFinished(), orDash(m, dockerTime(in.State.FinishedAt)), m.DockerExitCode(), code)
			}
			policy := in.HostConfig.RestartPolicy.Name
			if policy == "on-failure" && in.HostConfig.RestartPolicy.Count > 0 {
				policy += ":" + strconv.Itoa(in.HostConfig.RestartPolicy.Count)
			}
			memLimit, cpuLimit, privileged := m.DockerUnlimited(), m.DockerUnlimited(), m.DockerNo()
			if in.HostConfig.Memory > 0 {
				memLimit = fmtKB(uint64(in.HostConfig.Memory) / 1024)
			}
			if in.HostConfig.NanoCpus > 0 {
				cpuLimit = m.DockerCPUs(strconv.FormatFloat(float64(in.HostConfig.NanoCpus)/1e9, 'f', -1, 64))
			}
			if in.HostConfig.Privileged {
				privileged = m.DockerYes()
			}
			return append(kv,
				m.DockerRestartPolicy(), orDash(m, policy), m.DockerRestartCount(), strconv.Itoa(in.Restart),
				m.DockerUser(), orDash(m, in.Config.User), m.DockerHostname(), orDash(m, a.pv(in.Config.Hostname)),
				m.DockerNetworkMode(), orDash(m, in.HostConfig.NetworkMode), m.DockerPrivileged(), privileged,
				m.DockerMemLimit(), memLimit, m.DockerCPULimit(), cpuLimit,
			)
		}
		anewValue(kv, func(kv []string) { facts(tok, fam, kv...) })
		anew(func() string { return orDash(m, in().Command()) }, func(v string) {
			wideFact(tok, fam, m.DockerCommand(), v)
		})
		anew(func() string { return orDash(m, in().Config.WorkingDir) }, func(v string) {
			wideFact(tok, fam, m.DockerWorkDir(), v)
		})
		anew(func() string { return orDash(m, a.pv(ct.Ports)) }, func(v string) {
			wideFact(tok, fam, m.DockerPorts(), v)
		})
	})
}

// wideFact is a muted label over a value that may be long: it wraps, and
// can be selected to be copied.
func wideFact(tok theme.Tokens, fam, label, value string) {
	ui.Column().Style(style.Gap(2), style.Width(style.Fill)).Children(func() {
		ui.Text(label).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
		ui.Text(value).Style(style.Font(fam), style.FontSize(theme.Footnote)).Selectable()
	})
}

// ctrNetworks are the networks the container is on.
func (a *App) ctrNetworks(m locales.Messages, tok theme.Tokens, fam string) {
	ns := func() []session.ContainerNet { return a.docker.detail.Inspect.Nets() }
	show(func() bool { return !(len(ns()) == 0) }, func() {
		anew(func() string { return strconv.Itoa(len(ns())) }, func(v string) {
			a.panelCard(tok, "nets", icons.Proxy, tok.TintAt(2), m.DockerNetworks(), v, func() {
				rows(ns, func(i int, n session.ContainerNet) {
					if i > 0 {
						ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(tok.Line))
					}
					ui.Text(n.Name).Style(style.FontSize(theme.Footnote), style.FontWeight(600), style.SingleLine(true))
					kv := func() []string {
						kv := []string{"IP", orDash(m, a.pv(n.IP)), m.DockerGateway(), orDash(m, a.pv(n.Gateway)), "MAC", orDash(m, a.pv(n.MAC))}
						if n.IPv6 != "" {
							kv = append(kv, "IPv6", a.pv(n.IPv6))
						}
						return kv
					}
					anewValue(kv, func(v []string) {
						facts(tok, fam, v...)
					})
				})
			})
		})
	})
}

// ctrMounts are the container's volumes and binds.
func (a *App) ctrMounts(m locales.Messages, tok theme.Tokens, fam string) {
	ms := func() []session.Mount { return a.docker.detail.Inspect.Mounts }
	show(func() bool { return !(len(ms()) == 0) }, func() {
		anew(func() string { return strconv.Itoa(len(ms())) }, func(v string) {
			a.panelCard(tok, "mounts", icons.Disk, tok.TintAt(3), m.DockerMounts(), v, func() {
				rows(ms, func(i int, mt session.Mount) {
					src := mt.Source
					if mt.Type == "volume" && mt.Name != "" {
						src = mt.Name
					}
					mode := m.DockerReadWrite()
					if !mt.RW {
						mode = m.DockerReadOnly()
					}
					ui.Row().Key(i).Style(style.Gap(10), style.Width(style.Fill), style.Align(style.Start)).Children(func() {
						ui.Text(mt.Type).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Width(52), style.NoShrink(true), style.SingleLine(true))
						ui.Column().Style(style.Gap(2), style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
							ui.Text(mt.Destination).Style(style.Font(fam), style.FontSize(theme.Footnote)).Selectable()
							ui.Text("← "+src).Style(style.Font(fam), style.FontSize(theme.Caption), style.TextColor(tok.TextMuted)).Selectable()
						})
						ui.Text(mode).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.NoShrink(true), style.SingleLine(true))
					})
				})
			})
		})
	})
}

// envPairs splits KEY=value lines.
func envPairs(env []string) [][2]string {
	ps := make([][2]string, 0, len(env))
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		ps = append(ps, [2]string{k, v})
	}
	return ps
}

// labelPairs are labels sorted by key.
func labelPairs(ls map[string]string) [][2]string {
	ps := make([][2]string, 0, len(ls))
	for k, v := range ls {
		ps = append(ps, [2]string{k, v})
	}
	slices.SortFunc(ps, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	return ps
}

// ctrPairs is a card of keys and their values, an environment or
// labels; values that may hold secrets are masked in privacy mode.
func (a *App) ctrPairs(tok theme.Tokens, fam, key string, ic *icons.Icon, title string, ps [][2]string, private bool) {
	if len(ps) == 0 {
		return
	}
	a.panelCard(tok, key, ic, tok.TintAt(4), title, strconv.Itoa(len(ps)), func() {
		for i, p := range ps {
			v := func() string {
				v := p[1]
				if private {
					v = a.pv(v)
				}
				return v
			}
			ui.Row().Key(i).Style(style.Gap(12), style.Width(style.Fill), style.Align(style.Start)).Children(func() {
				ui.Text(p[0]).Style(style.Font(fam), style.FontSize(theme.Caption), style.FontWeight(600), style.Width(220), style.NoShrink(true)).Selectable()
				ui.Text(val(v)).Style(style.Font(fam), style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Grow(1), style.Shrink(1), style.MinWidth(0)).Selectable()
			})
		}
	})
}

// ctrProcesses are the processes in the container, as docker top lists
// them.
func (a *App) ctrProcesses(m locales.Messages, tok theme.Tokens, fam string) {
	top := func() session.Top { return a.docker.detail.Top }
	show(func() bool { return !(len(top().Titles) == 0) }, func() {
		last := func() int { return len(top().Titles) - 1 }
		row := func(cells []string, head bool) {
			ui.Row().Style(style.Gap(8), style.Width(style.Fill), style.Align(style.Center)).Children(func() {
				rows(func() []string { return top().Titles }, func(i int, _ string) {
					v := ""
					if i < len(cells) {
						v = cells[i]
					}
					t := ui.Text(v).Style(style.Font(fam), style.FontSize(theme.Caption), style.SingleLine(true))
					if head {
						t.Style(style.TextColor(tok.TextMuted), style.FontWeight(500))
					}
					if i == last() {
						t.Style(style.Grow(1), style.Shrink(1), style.MinWidth(0)).Tooltip(v)
					} else {
						t.Style(style.Width(64), style.Shrink(0))
					}
				})
			})
		}
		anew(func() string { return m.ProcessCount(len(top().Rows)) }, func(v string) {
			a.panelCard(tok, "procs", icons.Usage, tok.TintAt(5), m.DockerProcesses(), v, func() {
				anewValue(func() []string { return top().Titles }, func(v []string) {
					row(v, true)
				})
				ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(tok.Line))
				rows(func() [][]string { return top().Rows }, func(i int, r []string) {
					ui.Column().Key(i).Style(style.Width(style.Fill)).Children(func() {
						row(r, false)
					})
				})
			})
		})
	})
}
