package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/mcp"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// prefAgents is the MCP / Skill page: the switch for agent access,
// which asks first (mcpSheet), and while on, the open API, the MCP
// endpoint, the skill and the connections agents hold.
func (a *App) prefAgents(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	c := ui.Current()
	on := func() bool { return s.MCPEnabled }
	anew(func() *mcp.Server { return a.mcp.srv }, func(srv *mcp.Server) {
		show(on, func() {
			banner := func() string {
				banner := m.McpOnBanner()
				if s.MCPAllowlist {
					n := len(mcpAllowedSet(a.store.List(), s.MCPAllowedHosts))
					if n == 0 {
						banner = m.McpOnBannerAllowlistEmpty()
					} else {
						banner = m.McpOnBannerAllowlist(strconv.Itoa(n))
					}
				}
				return banner
			}
			anew(banner, func(v string) {
				aiBanner(tok.Warning, icons.Warning, v, nil)
			})
			show(func() bool {
				// Every transfer needs a host the agent may reach.
				return s.MCPFileTransfer && (!s.MCPAllowlist || len(mcpAllowedSet(a.store.List(), s.MCPAllowedHosts)) > 0)
			}, func() {
				aiBanner(tok.Warning, icons.Warning, m.McpFileTransferBanner(), nil)
			})
		})
		offNote := func(g *settingsGroup) {
			ui.Row().Style(style.MinHeight(44), style.Padding(8, 14)).Children(func() {
				ui.Text(m.AgentsOffNote()).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted))
			})
		}
		copyRow := func(g *settingsGroup, label, value, key, copyLabel string) {
			g.row(label, value, func() {
				iconButton(icons.Copy, copyLabel, func() {
					c.WriteClipboard(value)
					c.AddToast(ui.Toast{Title: m.Copied(), Type: "success"})
				})
			})
		}
		a.settingsSection(tok, icons.API, m.ApiSection(), func(g *settingsGroup) {
			g.row(m.McpEnable(), m.McpEnableNote(), func() {
				var sw bool
				linked(&sw, func() bool {
					sw := on()
					return sw
				})
				formSwitch(&sw).Label(m.McpEnable()).OnChange(func() {
					if sw {
						a.mcpAsk = &mcpAsk{open: true}
					} else {
						s.MCPEnabled = false
						*changed = true
					}
				})
			})
			g.row(m.McpFileTransfer(), m.McpFileTransferNote(), func() {
				var files bool
				linked(&files, func() bool { return s.MCPFileTransfer })
				formSwitch(&files).Label(m.McpFileTransfer()).OnChange(func() {
					s.MCPFileTransfer = files
					*changed = true
				})
			})
			show(on, func() {
				g.row(m.FieldPort(), "", func() {
					formNumberInput(&a.mcpPort, 1024, 65535, 1, m.FieldPort(), false, func() {
						s.MCPPort = int(a.mcpPort)
						*changed = true
					})
				})
				show(func() bool { return a.mcp.err != nil }, func() {
					anew(func() string { return m.McpFailed(a.mcp.err.Error()) }, func(v string) {
						g.row(v, "", func() {})
					})
				})
				if srv == nil {
					return
				}
				anew(func() string { return srv.Base() + mcp.APIPath }, func(v string) {
					copyRow(g, m.ApiAddress(), v, "api:url", m.ApiCopyURL())
				})
				g.row(m.McpToken(), m.McpTokenNote(), func() {
					ui.Text("••••••••••••").Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted))
					iconButton(icons.Copy, m.McpCopyToken(), func() {
						a.copySecret(a.mcp.token)
						c.AddToast(ui.Toast{Title: m.Copied(), Type: "success"})
					})
					IconButton{Icon: icons.Refresh, Label: m.McpNewToken(), Danger: true}.Show(func() {
						a.withSecrets(func() {
							if err := a.newMCPToken(); err != nil {
								if a.mcp.err == nil && a.mcp.skillErr != nil {
									a.toastError(m.McpTokenRotatedSkillFailed(skillErrorText(m, a.mcp.skillErr)))
								} else {
									a.toastError(m.ErrGeneric(secretStoreErrorText(m, err)))
								}
							} else {
								a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.McpNewTokenDone(), Type: "success"} })
							}
						})
					})
				})
				g.divider()
				ui.Row().Style(style.Padding(8, 14)).Children(func() {
					pill(m.ApiCopyCurl(), false, false, false, func() {
						c.WriteClipboard(a.apiExample())
						c.AddToast(ui.Toast{Title: m.Copied(), Type: "success"})
					})
				})
			})
		})
		a.settingsSection(tok, icons.AllowedHosts, m.McpHostsSection(), func(g *settingsGroup) {
			g.row(m.McpAllowlist(), m.McpAllowlistNote(), func() {
				var allowlist bool
				linked(&allowlist, func() bool {
					allowlist := s.MCPAllowlist
					return allowlist
				})
				formSwitch(&allowlist).Label(m.McpAllowlist()).OnChange(func() {
					s.MCPAllowlist = allowlist
					*changed = true
				})
			})
			show(func() bool { return s.MCPAllowlist }, func() {
				g.divider()
				a.mcpHostTreeSection(m, tok, s, changed)
			})
		})
		a.settingsSection(tok, icons.MCP, m.McpSection(), func(g *settingsGroup) {
			if srv == nil {
				offNote(g)
				return
			}
			anew(func() string { return srv.URL() }, func(v string) {
				copyRow(g, m.McpAddress(), v, "mcp:url", m.McpCopyURL())
			})
			g.divider()
			ui.Row().Style(style.Padding(8, 14)).Children(func() {
				pill(m.McpCopyConfig(), false, false, false, func() {
					c.WriteClipboard(a.mcpConfig())
					c.AddToast(ui.Toast{Title: m.Copied(), Type: "success"})
				})
			})
		})
		a.skillSettings(m, tok, srv != nil)
		show(on, func() {
			a.settingsSection(tok, icons.Host, m.McpSessions(), func(g *settingsGroup) {
				list := func() []mcpSession { return a.mcpSessionList() }
				show(func() bool { return len(list()) == 0 }, func() {
					ui.Row().Style(style.MinHeight(44), style.Padding(8, 14)).Children(func() {
						ui.Text(m.McpNoSessions()).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted))
					})
				})
				rows(list, func(_ int, ss mcpSession) {
					id := ss.id
					g.liveRow(ss.host.Label(), func() string { return a.pv(ss.host.Address) + " · " + ss.since.Format("15:04:05") }, func() {
						IconButton{Icon: icons.Disconnect, Label: m.McpDisconnect(), Danger: true}.Show(func() {
							a.dropMCPSession(id)
						})
					})
				})
			})
		})
	})
}

// skillSettings is the skill's section: a prompt to install it from the
// server, and for each agent found, where it stands with a button to
// inject, update or remove it. Injecting needs the server on; removing
// does not.
func (a *App) skillSettings(m locales.Messages, tok theme.Tokens, serving bool) {
	c := ui.Current()
	always(a.clearResolvedSkillErrors)
	a.settingsSection(tok, icons.Skill, m.SkillSection(), func(g *settingsGroup) {
		show(func() bool { return a.mcp.skillErr != nil }, func() {
			anew(func() string { return m.SkillRefreshFailed(skillErrorText(m, a.mcp.skillErr)) }, func(v string) {
				g.row(v, "", func() {})
			})
		})
		g.row(m.SkillAbout(), m.SkillAboutNote(), func() {
			IconButton{Icon: icons.Copy, Label: m.SkillCopyPrompt(), Disabled: !serving}.Show(func() {
				c.WriteClipboard(a.skillPrompt())
				c.AddToast(ui.Toast{Title: m.Copied(), Type: "success"})
			})
		})
		found := func() bool {
			return slices.ContainsFunc(a.skillTargets(), func(t skillTarget) bool { return a.skillStateOf(t) != skillNoAgent })
		}
		rows(func() []skillTarget { return a.skillTargets() }, func(_ int, t skillTarget) {
			st := func() skillState { return a.skillStateOf(t) }
			note := func() string {
				return map[skillState]string{skillNoAgent: m.SkillNoAgent(), skillMissing: m.SkillMissing(),
					skillCurrent: m.SkillCurrent(), skillStale: m.SkillStale(), skillConflict: m.SkillConflict(), skillUnavailable: m.SkillUnavailable()}[st()]
			}
			g.liveRow(t.name, func() string { return a.homePath(filepath.Dir(t.file())) + " · " + note() }, func() {
				in := func() IconButton {
					in := IconButton{Icon: icons.Download, Label: m.SkillInstallTo(t.name), Size: Small,
						Disabled: !serving || st() == skillNoAgent || st() == skillCurrent || st() == skillConflict || st() == skillUnavailable}
					if st() == skillStale {
						in.Icon, in.Label = icons.Refresh, m.SkillUpdateIn(t.name)
					}
					return in
				}
				liveIconButton(in, func() {
					if err := a.installSkill(t); err != nil {
						c.AddToast(ui.Toast{Title: skillErrorText(m, skillTargetError{target: t.name, cause: err}), Type: "error"})
					} else {
						c.AddToast(ui.Toast{Title: m.SkillInstalled(t.name), Type: "success"})
					}
				})
				rm := func() IconButton {
					return IconButton{Icon: icons.Delete, Label: m.SkillRemoveFrom(t.name), Size: Small, Danger: true,
						Disabled: st() != skillCurrent && st() != skillStale}
				}
				liveIconButton(rm, func() {
					if err := a.removeSkill(t); err != nil {
						c.AddToast(ui.Toast{Title: skillErrorText(m, skillTargetError{target: t.name, cause: err}), Type: "error"})
					} else {
						c.AddToast(ui.Toast{Title: m.SkillRemoved(t.name), Type: "success"})
					}
				})
			})
		})
		g.divider()
		ui.Row().Style(style.Padding(8, 14)).Children(func() {
			pill(m.SkillInstallAll(), true, false, func() bool { return !serving || !found() }, func() {
				n, err := a.installSkills()
				if err != nil {
					c.AddToast(ui.Toast{Title: skillErrorText(m, err), Type: "error"})
				} else {
					c.AddToast(ui.Toast{Title: m.SkillInstalledAll(strconv.Itoa(n)), Type: "success"})
				}
			})
		})
	})
}

func skillErrorText(m locales.Messages, err error) string {
	var lines []string
	for _, item := range skillErrorList(err) {
		var failure skillTargetError
		if !errors.As(item, &failure) {
			lines = append(lines, m.SkillWriteFailed())
			continue
		}
		reason := m.SkillWriteFailed()
		switch {
		case errors.Is(failure.cause, errSkillConflict):
			reason = m.SkillConflict()
		case errors.Is(failure.cause, os.ErrPermission):
			reason = m.SkillPermissionDenied()
		case failure.read:
			reason = m.SkillReadFailed()
		}
		lines = append(lines, failure.target+": "+reason)
	}
	return strings.Join(lines, "; ")
}

// homePath is p with the home folder written ~.
func (a *App) homePath(p string) string {
	home := a.p.HomeDir
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if rel, err := filepath.Rel(home, p); err == nil && home != "" && !strings.HasPrefix(rel, "..") {
		return filepath.Join("~", rel)
	}
	return p
}

// mcpSheet lays out the risks of the endpoint before it is turned on.
// The confirm button stays disabled for mcpWait after the sheet shows,
// counting down, so it cannot be clicked through unread.
func (a *App) mcpSheet(m locales.Messages, tok theme.Tokens) {
	c := ui.Current()
	anew(func() *mcpAsk { return a.mcpAsk }, func(ask *mcpAsk) {
		show(func() bool { return !(ask == nil || a.unlock.modal) }, func() {
			now := func() time.Time { return c.Now() }
			when(func() bool { return ask.at.IsZero() }, func() {
				ask.at = now()
			})
			left := func() time.Duration { return mcpWait - now().Sub(ask.at) }
			secs := func() int { return int((left() + time.Second - 1) / time.Second) }
			tick(func() time.Duration {
				if left() > 0 {
					return left() - time.Duration(secs()-1)*time.Second
				}
				return 0
			})
			modal(&ask.open, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Gap(14), style.Width(500)).Children(func() {
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						tile(icons.Warning, tok.Danger, 36)
						sheetTitle(m.McpRiskTitle())
					})
					ui.Text(m.McpRiskIntro()).Style(style.FontSize(theme.Body), style.Width(style.Fill))
					ui.Column().Style(style.Gap(10), style.Width(style.Fill), style.Padding(12, 14), style.Radius(theme.RadiusControl), style.Background(tok.Danger.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(tok.Danger.Alpha(0.22))).Children(func() {
						risks := []string{m.McpRiskCommands(), m.McpRiskNoAsk(), m.McpRiskInjection(), m.McpRiskSkill(), m.McpRiskSecrets(), m.McpRiskLocal()}
						if a.settings.MCPFileTransfer {
							risks = slices.Insert(risks, 1, m.McpRiskFiles())
						}
						for _, risk := range risks {
							ui.Row().Style(style.Gap(theme.Space(2)), style.Width(style.Fill)).Children(func() {
								ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.Danger), style.Margin(2, 0, 0, 0))
								ui.Text(risk).Style(style.FontSize(theme.Footnote), style.Grow(1), style.Shrink(1))
							})
						}
					})
					ui.Row().Style(style.Gap(8)).Children(func() {
						ui.Spacer()
						el := pill(m.Cancel(), false, false, false, func() {
							ask.open = false
						})
						a.mcpHold.apply(ask, el)
						label := func() string {
							label := m.McpConfirm()
							if secs() > 0 {
								label = m.McpConfirmWait(strconv.Itoa(secs()))
							}
							return label
						}
						pill(label, false, true, func() bool { return secs() > 0 }, func() {
							a.withSecrets(func() {
								if a.mcpAsk != ask || !ask.open {
									return
								}
								if err := a.setMCP(true); err != nil {
									a.toastError(m.ErrGeneric(secretStoreErrorText(m, err)))
									return
								}
								ask.open = false
								a.mcpAsk = nil
							})
						})
					})
				})
			})
			when(func() bool { return a.mcpAsk == ask && !ask.open }, func() {
				a.mcpAsk = nil
			})
		})
	})
}
