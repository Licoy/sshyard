package app

import (
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/fonts"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/keymap"
	"github.com/Licoy/sshyard/internal/rdplaunch"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// languageNames are the languages offered, by their own names.
var languageNames = map[string]string{"en": "English", "zh-Hans": "简体中文", "zh-Hant": "繁體中文", "ko": "한국어", "ja": "日本語"}

// repoURL is where SSHYard's source and issues live.
const repoURL = "https://github.com/Licoy/sshyard"

// issuesURL is where feedback goes on GitHub, qqGroupURL the users' QQ group.
const (
	issuesURL  = repoURL + "/issues"
	qqGroupURL = "https://qm.qq.com/q/OcPq9MNkeO"
)

// prefPage is a page of the settings, chosen in their sidebar.
type prefPage string

const (
	prefGeneral     prefPage = "general"
	prefSecurity    prefPage = "security"
	prefAppearance  prefPage = "appearance"
	prefTerminal    prefPage = "terminal"
	prefMonitoring  prefPage = "monitoring"
	prefFiles       prefPage = "files"
	prefAI          prefPage = "ai"
	prefAgents      prefPage = "agents"
	prefCredentials prefPage = "credentials"
	prefProxies     prefPage = "proxies"
	prefKnownHosts  prefPage = "knownhosts"
	prefMigration   prefPage = "migration"
	prefBackup      prefPage = "backup"
	prefShortcuts   prefPage = "shortcuts"
	prefAbout       prefPage = "about"
)

// prefItem is one page in the settings' sidebar: its icon, title and
// the line under the title on the page.
type prefItem struct {
	page        prefPage
	icon        *icons.Icon
	title, desc string
}

// prefGroup is a titled group of pages in the settings' sidebar.
type prefGroup struct {
	title string
	items []prefItem
}

func prefGroups(m locales.Messages) []prefGroup {
	return []prefGroup{
		{m.SettingsGroupPreferences(), []prefItem{
			{prefGeneral, icons.Settings, m.General(), m.GeneralDesc()},
			{prefSecurity, icons.Lock, m.SecuritySection(), m.SecurityDesc()},
			{prefAppearance, icons.Appearance, m.Appearance(), m.AppearanceDesc()},
			{prefTerminal, icons.Terminal, m.TerminalSection(), m.TerminalDesc()},
			{prefMonitoring, icons.Monitor, m.MonitoringSection(), m.MonitoringDesc()},
			{prefFiles, icons.Folder, m.FilesSection(), m.FilesDesc()},
			{prefAI, icons.Robot, m.AiSettings(), m.AiDesc()},
			{prefAgents, icons.MCP, m.AgentsPage(), m.AgentsDesc()},
		}},
		{m.SettingsGroupManage(), []prefItem{
			{prefCredentials, icons.Key, m.Credentials(), m.CredentialsDesc()},
			{prefProxies, icons.Proxy, m.Proxies(), m.ProxiesDesc()},
			{prefKnownHosts, icons.HostKey, m.KnownHosts(), m.KnownHostsDesc()},
			{prefMigration, icons.Import, m.Migration(), m.MigrationDesc()},
			{prefBackup, icons.Backup, m.BackupSection(), m.BackupDesc()},
		}},
		{m.SettingsGroupHelp(), []prefItem{
			{prefShortcuts, icons.Shortcuts, m.ShortcutsSection(), m.ShortcutsDesc()},
			{prefAbout, icons.Info, m.AboutSection(), m.AboutDesc()},
		}},
	}
}

// prefNow is the settings page showing, the first one when none was
// chosen.
func (a *App) prefNow() prefPage {
	if a.pref == "" {
		return prefGeneral
	}
	return a.pref
}

// openSettings shows the settings on page p.
func (a *App) openSettings(p prefPage) {
	a.clearOutputEncodingMenu("")
	a.main.page, a.pref = pageSettings, p
	// The login item may have changed in the system's settings.
	a.login.known = false
	if a.winState != a.main {
		// Only the main window shows the settings.
		a.focusWindow(a.main)
	}
}

// closeSettings goes back to the sessions, the focused terminal taking
// the keyboard again.
func (a *App) closeSettings() {
	a.setBackgroundPreview(nil)
	a.page = pageWorkspace
	if cn := a.focused(); cn != nil {
		a.focusReq = cn.id
	}
}

// settingsNav is the sidebar while the settings show: the pages in
// groups, as System Settings lists them; the way back is in the title bar.
func (a *App) settingsNav(m locales.Messages, tok theme.Tokens) {
	cur := func() prefPage { return a.prefNow() }
	hits := computed(func() []settingHits { return settingsMatches(m, a.prefSearch.query) })
	searching := func() bool { return a.prefSearch.query != "" }
	found := func(p prefPage) bool {
		return slices.ContainsFunc(hits(), func(h settingHits) bool { return h.item.page == p })
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		a.settingsSearchField(m, tok, hits)
		ui.ScrollView().Key("setnav").Style(style.Grow(1), style.Shrink(1), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(1), theme.Space(2.5), theme.Space(3), theme.Space(2.5)), style.Gap(2)).Children(func() {
				for gi, g := range prefGroups(m) {
					top := theme.Space(4)
					if gi == 0 {
						top = theme.Space(1)
					}
					ui.Text(g.title).Style(style.FontSize(theme.Caption), style.FontWeight(600), style.TextColor(tok.TextMuted), style.Padding(top, theme.Space(2), theme.Space(1), theme.Space(2)), style.SingleLine(true))
					for _, it := range g.items {
						{
							type made struct {
								a bool
								b bool
							}
							anew(func() made { return made{!searching() && it.page == cur(), searching() && !found(it.page)} }, func(v made) {
								a.prefNavItem(tok, it, v.a, v.b)
							})
						}
					}
				}
			})
		})
		v := func() string {
			v := a.p.Version
			if v == "" {
				v = "dev"
			}
			return v
		}
		ui.Row().Style(style.NoShrink(true), style.Padding(theme.Space(2.5), theme.Space(4)), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(m.AppName()).Style(style.FontSize(theme.Caption), style.FontWeight(600), style.TextColor(tok.TextMuted))
			ui.Text(val(func() string { return m.CurrentVersion(v()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
		})
	})
}

// prefNavItem is one page's row in the settings' sidebar: its tile and
// title, filled with a tint of the accent while it shows, muted (dim)
// while the search finds nothing on it.
func (a *App) prefNavItem(tok theme.Tokens, it prefItem, on, dim bool) {
	b := ui.ButtonBase().Key("pref:"+string(it.page)).Label(it.title).Checked(on).Style(style.Width(style.Fill), style.Padding(5, 8), style.Gap(10), style.Radius(theme.RadiusControl), style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer))
	strong := float32(0.12)
	if tok.Dark {
		strong = 0.22
	}
	bDown := pressOf(b)
	bOver := hoverOf(b)
	b.Style(style.Dynamic(val(func() style.Attr {
		switch {
		case on:

			return style.Of(style.Background(tok.Accent.Alpha(strong)))
		case bDown():

			return style.Of(style.Background(tok.Press))
		case bOver():

			return style.Of(style.Background(tok.Hover))
		}
		return style.Of()
	})))
	b.Children(func() {
		col := tok.TextMuted
		if on {
			col = tok.Accent
		}
		glyph(it.icon, col, 22)
		tx := ui.Text(it.title).Style(style.FontSize(theme.Body), style.SingleLine(true), style.Shrink(1))
		tx.Style(style.Dynamic(val(func() style.Attr {
			switch {
			case on:

				return style.Of(style.FontWeight(600), style.TextColor(tok.Accent))
			case dim:

				return style.Of(style.TextColor(tok.TextMuted))
			}
			return style.Of()
		})))
	})
	b.OnClick(func() {
		a.openSetting(it.page, "")
	})
}

// settingsGroup is one group of settings, as in System Settings: a tinted
// tile and a title over a card of rows split by hairlines.
type settingsGroup struct {
	tok theme.Tokens
	// a scrolls to the row the search found; none outside the pages
	a    *App
	card ui.Element
}

// row adds one setting: its label (and a muted note) on the left, its
// control on the right.
func (g *settingsGroup) row(label, note string, control func(), lead ...func()) {
	g.liveRow(label, func() string { return note }, control, lead...)
}

// liveRow is row with a note that changes, its control staying.
func (g *settingsGroup) liveRow(label string, note func() string, control func(), lead ...func()) {
	tok := g.tok
	g.divider()
	r := ui.Row().Style(style.MinHeight(48), style.Padding(8, 14), style.Gap(16), style.Align(style.Center), style.Width(style.Fill))
	if g.a != nil {
		g.a.revealRow(tok, label, r, r)
	}
	r.Children(func() {
		if len(lead) > 0 {
			lead[0]()
		}
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(2)).Children(func() {
			ui.Text(label).Style(style.FontSize(theme.Body), style.FontWeight(500))
			show(func() bool { return note() != "" }, func() {
				ui.Text(val(note)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
			})
		})
		ui.Row().Style(style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(control)
	})
}

// divider is the hairline between rows, before what is not a row. At the
// top of the card, where rows before it may come and go, it is not drawn.
func (g *settingsGroup) divider() {
	card, line := g.card, g.tok.Line
	ui.Box().Style(style.Height(1), style.Width(style.Fill)).DrawOver(func(p *ui.Painter, r ui.Rect) {
		if r.Y-card.Bounds().Y > 2 {
			p.Fill(ui.Rect{X: r.X + 14, Y: r.Y, W: r.W - 14, H: r.H}, line, 0)
		}
	})
}

// settingsSection is a card of settings under an icon and a title; with
// no title, the card alone.
func (a *App) settingsSection(tok theme.Tokens, ic *icons.Icon, title string, fn func(g *settingsGroup)) {
	sec := ui.Column().Style(style.Gap(8), style.Width(style.Fill))
	sec.Children(func() {
		if title != "" {
			head := ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(0, 4))
			a.revealRow(tok, title, sec, head)
			head.Children(func() {
				glyph(ic, tok.Accent, 20)
				ui.Text(title).Style(style.FontSize(theme.Body), style.FontWeight(600))
			})
		}
		c := a.contentCard(tok).Style(style.Width(style.Fill))
		c.Children(func() {
			fn(&settingsGroup{tok: tok, a: a, card: c})
		})
	})
}

// settingsDraft is the draft of the settings that the settings pages
// change: it is applied as they mark it changed, failed getting the error,
// and then is the settings again.
func (a *App) settingsDraft(failed func(error)) (draft *settings.Settings, changed *bool) {
	draft, changed = new(settings.Settings), new(bool)
	*draft = a.settings
	always(func() {
		if *changed {
			*changed = false
			if err := a.ApplySettings(*draft); err != nil {
				failed(err)
			}
		}
		*draft = a.settings
	})
	return draft, changed
}

func (a *App) settingsPage(m locales.Messages, tok theme.Tokens) {
	c := ui.Current()
	show(func() bool { return !a.unlocked() }, func() {
		a.secretsBanner(m, tok)
	})
	s, changed := a.settingsDraft(func(err error) {
		c.AddToast(ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"})
	})
	when(func() bool { return a.prefNow() != prefAppearance }, func() {
		a.setBackgroundPreview(nil)
	})
	show(func() bool { return a.prefSearch.query != "" }, func() {
		anewValue(func() []settingHits { return settingsMatches(m, a.prefSearch.query) }, func(v []settingHits) {
			a.settingsResults(m, tok, v)
		})
	}, func() {
		anew(a.prefNow, func(page prefPage) {
			item := prefItemOf(prefGroups(m), page)
			ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				ui.Column().Style(style.Padding(theme.Space(7), theme.Space(8), theme.Space(10), theme.Space(8)), style.Gap(theme.Space(6)), style.MaxWidth(720), style.Width(style.Fill)).Children(func() {
					ui.Row().Style(style.Gap(14), style.Align(style.Center)).Children(func() {
						glyph(item.icon, tok.Accent, 40)
						ui.Column().Style(style.Gap(3), style.Shrink(1)).Children(func() {
							ui.Text(item.title).Style(style.FontWeight(700), style.FontSize(theme.Title1))
							ui.Text(item.desc).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted))
						})
					})
					switch page {
					case prefGeneral:
						a.prefGeneral(m, tok, s, changed)
					case prefSecurity:
						a.securityPage(m, tok)
					case prefAppearance:
						a.prefAppearance(m, tok, s, changed)
					case prefTerminal:
						a.prefTerminal(m, tok, s, changed)
					case prefMonitoring:
						a.prefMonitoring(m, tok, s, changed)
					case prefFiles:
						a.prefFiles(m, tok, s, changed)
					case prefAI:
						a.aiSettings(m, tok, s, changed)
					case prefAgents:
						a.prefAgents(m, tok, s, changed)
					case prefCredentials:
						a.credentialsSection(m, tok)
						a.localKeysSection(m, tok, s, changed)
					case prefProxies:
						a.proxiesSection(m, tok)
					case prefKnownHosts:
						a.knownHostsPage(m, tok)
					case prefMigration:
						a.migrationSection(m, tok)
					case prefBackup:
						a.backupSection(m, tok)
					case prefShortcuts:
						a.shortcutsPage(m, tok)
					case prefAbout:
						a.aboutPage(m, tok)
					}
				})
			})
			// a row the search found that the page did not draw is not waited for
			if ps := &a.prefSearch; ps.row != "" {
				ps.row, ps.flash = "", ""
			}
		})
	})
}

// themeSwitch chooses the appearance: a capsule track of the modes, each
// with its icon, the one chosen raised on it.
func (a *App) themeSwitch(m locales.Messages, choose func(theme.Mode)) {
	linked(&a.themeIdx, func() int { return max(slices.Index(theme.Modes[:], a.settings.Theme), 0) })
	icon := []*icons.Icon{icons.LocalDisk, icons.Light, icons.Dark}
	labels := []string{m.ThemeAuto(), m.ThemeLight(), m.ThemeDark()}
	segmentedControl(&a.themeIdx, false, labels, theme.Space(3), func(i int) {
		ui.Icon(icon[i].SVG).Style(style.Width(14), style.Height(14))
		ui.Text(labels[i]).Style(style.FontSize(theme.Footnote), style.FontWeight(500), style.SingleLine(true))
	}).Label(m.Appearance()).OnChange(func() { choose(theme.Modes[a.themeIdx]) })
}

// prefGeneral is what applies to all of SSHYard rather than to how it
// looks: the language, the window and the tray, reminders and updates.
func (a *App) prefGeneral(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	a.settingsSection(tok, nil, "", func(g *settingsGroup) {
		g.row(m.Language(), "", func() {
			opts := []string{m.LanguageAuto()}
			for _, l := range settings.Languages {
				opts = append(opts, languageNames[l])
			}
			var cur string
			linked(&cur, func() string {
				cur := opts[0]
				if n, ok := languageNames[s.Language]; ok {
					cur = n
				}
				return cur
			})
			formSelect(&cur, opts).Label(m.Language()).Style(style.Width(180)).OnChange(func() {
				s.Language = ""
				for _, l := range settings.Languages {
					if languageNames[l] == cur {
						s.Language = l
					}
				}
				*changed = true
			})
		})
		g.row(m.RememberLayout(), m.RememberLayoutNote(), func() {
			formSwitch(&s.RememberLayout).Label(m.RememberLayout()).OnChange(func() {
				*changed = true
			})
		})
		g.row(m.ToolPanes(), m.ToolPanesNote(), func() {
			modes := []string{"", settings.ToolPanesSplit}
			linked(&a.toolPanesChoice, func() int { return max(slices.Index(modes, s.ToolPanes), 0) })
			formSegmented(&a.toolPanesChoice, false, m.ToolPanesTabs(), m.ToolPanesSplit()).Label(m.ToolPanes()).OnChange(func() {
				if a.toolPanesChoice < len(modes) {
					s.ToolPanes, *changed = modes[a.toolPanesChoice], true
				}
			})
		})
		g.row(m.RenewalNotify(), m.RenewalNotifyNote(), func() {
			formSwitch(&s.RenewalNotify).Label(m.RenewalNotify()).OnChange(func() {
				*changed = true
			})
		})
		g.row(m.NotificationTest(), m.NotificationTestNote(), func() {
			pill(m.SendTestNotification(), false, false, false, func() {
				a.testNotification(m)
			})
		})
	})
	a.settingsSection(tok, icons.AppWindow, m.WindowTraySection(), func(g *settingsGroup) {
		a.loginPreferences(m, g, s, changed)
		g.row(m.CloseBehavior(), m.CloseBehaviorNote(), func() {
			var cur string
			linked(&cur, func() string {
				cur := m.CloseToTray()
				if s.CloseBehavior == settings.CloseQuit {
					cur = m.CloseQuit()
				}
				return cur
			})
			formSelect(&cur, []string{m.CloseToTray(), m.CloseQuit()}).Label(m.CloseBehavior()).Style(style.Width(180)).OnChange(func() {
				s.CloseBehavior = settings.CloseToTray
				if cur == m.CloseQuit() {
					s.CloseBehavior = settings.CloseQuit
				}
				*changed = true
			})
		})
		g.row(m.TrayIconStyle(), m.TrayIconStyleNote(), func() {
			var cur string
			linked(&cur, func() string {
				cur := m.TrayIconMono()
				if s.TrayIcon == settings.TrayIconColor {
					cur = m.TrayIconColor()
				}
				return cur
			})
			formSelect(&cur, []string{m.TrayIconMono(), m.TrayIconColor()}).Label(m.TrayIconStyle()).Style(style.Width(180)).OnChange(func() {
				s.TrayIcon = settings.TrayIconMono
				if cur == m.TrayIconColor() {
					s.TrayIcon = settings.TrayIconColor
				}
				*changed = true
			})
		})
		a.trayPreferences(m, g, s, changed)
	})
	a.updatesSection(m, tok, s, changed)
	a.railSection(m, tok, s, changed)
}

// railSection chooses the items the right rail shows, in its order, each
// with its icon. Hiding one keeps its pane open and its other ways in.
func (a *App) railSection(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	a.settingsSection(tok, icons.Rail, m.RailSection(), func(g *settingsGroup) {
		for _, it := range railItems {
			name := it.name(m)
			g.row(name, "", func() {
				var on bool
				linked(&on, func() bool {
					on := s.RailShown(it.id)
					return on
				})
				formSwitch(&on).Label(name).OnChange(func() {
					s.SetRailShown(it.id, on)
					*changed = true
				})
			}, func() {
				glyph(it.icon, tok.TextMuted, 20)
			})
		}
	})
}

func (a *App) prefAppearance(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	a.settingsSection(tok, nil, "", func(g *settingsGroup) {
		g.row(m.Theme(), "", func() {
			a.themeSwitch(m, func(md theme.Mode) {
				s.Theme, *changed = md, true
			})
		})
		g.row(m.UiZoom(), m.UiZoomDesc(), func() {
			opts := []string{m.ZoomSystem()}
			for _, z := range settings.UIZooms {
				opts = append(opts, zoomLabel(m, z))
			}
			var cur string
			linked(&cur, func() string {
				cur := zoomLabel(m, s.UIZoom)
				return cur
			})
			formSelect(&cur, opts).Label(m.UiZoom()).Style(style.Width(180)).OnChange(func() {
				s.UIZoom = 0
				for _, z := range settings.UIZooms {
					if zoomLabel(m, z) == cur {
						s.UIZoom = z
					}
				}
				*changed = true
			})
		})
		g.row(m.CompactTitleBar(), m.CompactTitleBarDesc(), func() {
			formSwitch(&s.CompactTitleBar).Label(m.CompactTitleBar()).OnChange(func() {
				*changed = true
			})
		})
		g.row(m.TabWidth(), m.TabWidthNote(), func() {
			codes := []string{"", settings.TabWidthCompact, settings.TabWidthIcon}
			names := []string{m.TabWidthStandard(), m.TabWidthCompact(), m.TabWidthIcon()}
			var cur string
			linked(&cur, func() string {
				cur := names[max(slices.Index(codes, s.TabWidth), 0)]
				return cur
			})
			formSelect(&cur, names).Label(m.TabWidth()).Style(style.Width(180)).OnChange(func() {
				s.TabWidth, *changed = codes[max(slices.Index(names, cur), 0)], true
			})
		})
	})
	a.backgroundSection(m, tok, s, changed)
	show(func() bool { return !a.hasBackground() }, func() {
		a.materialSection(m, tok, s, changed)
	})
	a.settingsSection(tok, icons.Edit, m.FontsSection(), func(g *settingsGroup) {
		g.row(m.InterfaceFont(), "", func() {
			a.fontPicker(m.InterfaceFont(), m.SystemDefault(), &a.fonts.uiSel, func() string { return s.UIFont }, func() []fonts.Family { return a.fonts.list }, func(f string) {
				s.UIFont, *changed = f, true
			})
		})
		g.divider()
		a.uiFontPreview(m, tok)
	})
}

// materials are the materials a part of the window may have, as the
// segments of its choice show them.
var materials = []string{settings.MaterialTranslucent, settings.MaterialOpaque}

// materialSection chooses how the sidebar with the title bar, and the
// content, show the window's material: translucent or opaque, each on its
// own. Without a material (Linux, Windows) the choice cannot be made.
func (a *App) materialSection(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	off := !ui.Current().Vibrancy().Get()
	a.settingsSection(tok, icons.Appearance, m.MaterialSection(), func(g *settingsGroup) {
		choose := func(key, label, note string, idx *int, cur *string) {
			linked(idx, func() int { return max(slices.Index(materials, *cur), 0) })
			if off {
				note = m.MaterialUnsupported()
			}
			g.row(label, note, func() {
				seg := formSegmented(idx, off, m.MaterialTranslucent(), m.MaterialOpaque()).Label(label)
				seg.OnChange(func() {
					if !off {
						*cur, *changed = materials[*idx], true
					}
				})
			})
		}
		choose("matchrome", m.MaterialChrome(), "", &a.chromeMat, &s.ChromeMaterial)
		choose("matcontent", m.MaterialContent(), m.MaterialContentNote(), &a.contentMat, &s.ContentMaterial)
	})
}

func (a *App) prefTerminal(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	a.schemeSection(m, tok, s, changed)
	a.settingsSection(tok, icons.Edit, m.FontsSection(), func(g *settingsGroup) {
		g.row(m.CursorShape(), m.CursorShapeNote(), func() {
			codes := []string{settings.CursorBlock, settings.CursorBar, settings.CursorUnderline}
			names := []string{m.CursorBlock(), m.CursorBar(), m.CursorUnderline()}
			var cur string
			linked(&cur, func() string {
				cur := names[max(slices.Index(codes, s.TerminalCursorStyle), 0)]
				return cur
			})
			formSelect(&cur, names).Label(m.CursorShape()).Style(style.Width(180)).OnChange(func() {
				s.TerminalCursorStyle, *changed = codes[slices.Index(names, cur)], true
			})
		})
		g.row(m.TerminalCursorBlink(), m.TerminalCursorBlinkNote(), func() {
			formSwitch(&s.TerminalCursorBlink).Label(m.TerminalCursorBlink()).OnChange(func() {
				*changed = true
			})
		})
		g.row(m.TerminalLineNumbers(), m.TerminalLineNumbersNote(), func() {
			formSwitch(&s.TerminalLineNumbers).Label(m.TerminalLineNumbers()).OnChange(func() {
				*changed = true
			})
		})
		g.row(m.TerminalTimestamps(), m.TerminalTimestampsNote(), func() {
			formSwitch(&s.TerminalTimestamps).Label(m.TerminalTimestamps()).OnChange(func() {
				*changed = true
			})
		})
		g.row(m.TerminalScrollOnKey(), m.TerminalScrollOnKeyNote(), func() {
			formSwitch(&s.TerminalScrollOnKey).Label(m.TerminalScrollOnKey()).OnChange(func() {
				*changed = true
			})
		})
		g.row(m.TabTitleSource(), m.TabTitleSourceNote(), func() {
			codes := []string{"", settings.TabTitleProgram, settings.TabTitleCwd}
			names := []string{m.TabTitleHost(), m.TabTitleProgram(), m.TabTitleCwd()}
			var cur string
			linked(&cur, func() string {
				cur := names[max(slices.Index(codes, s.TabTitle), 0)]
				return cur
			})
			formSelect(&cur, names).Label(m.TabTitleSource()).Style(style.Width(180)).OnChange(func() {
				s.TabTitle, *changed = codes[max(slices.Index(names, cur), 0)], true
			})
		})
		g.row(m.DuplicateTabPosition(), "", func() {
			names := []string{m.DuplicateTabEnd(), m.DuplicateTabRight()}
			var cur string
			linked(&cur, func() string {
				cur := names[0]
				if s.DuplicateTabRight {
					cur = names[1]
				}
				return cur
			})
			formSelect(&cur, names).Label(m.DuplicateTabPosition()).Style(style.Width(180)).OnChange(func() {
				s.DuplicateTabRight, *changed = cur == names[1], true
			})
		})
		g.row(m.CommandDoneNotify(), m.CommandDoneNotifyNote(), func() {
			formSwitch(&s.CommandDoneNotify).Label(m.CommandDoneNotify()).OnChange(func() {
				*changed = true
			})
		})
		show(func() bool { return s.CommandDoneNotify }, func() {
			g.row(m.CommandDoneMinTime(), m.CommandDoneMinTimeNote(), func() {
				linked(&a.cmdDoneMin, func() int { return max(slices.Index(settings.CommandDoneMinOptions, s.CommandDoneMinSeconds), 0) })
				labels := make([]string, len(settings.CommandDoneMinOptions))
				for i, sec := range settings.CommandDoneMinOptions {
					if sec == 0 {
						labels[i] = m.CommandDoneAlways()
					} else {
						labels[i] = m.Seconds(strconv.Itoa(sec))
					}
				}
				formSegmented(&a.cmdDoneMin, false, labels...).Label(m.CommandDoneMinTime()).OnChange(func() {
					if a.cmdDoneMin >= 0 && a.cmdDoneMin < len(settings.CommandDoneMinOptions) {
						s.CommandDoneMinSeconds, *changed = settings.CommandDoneMinOptions[a.cmdDoneMin], true
					}
				})
			})
		})
		g.row(m.TerminalFont(), "", func() {
			a.fontPicker(m.TerminalFont(), m.SystemDefault(), &a.fonts.termSel, func() string { return s.TerminalFont }, func() []fonts.Family { return fonts.ForTerminal(a.fonts.list, s.MonospacedOnly) }, func(f string) {
				s.TerminalFont, *changed = f, true
			})
		})
		g.row(m.TerminalFallbackFont(), m.TerminalFallbackFontNote(), func() {
			a.fontPicker(m.TerminalFallbackFont(), m.SystemDefault(), &a.fonts.fallbackSel, func() string { return s.TerminalFallbackFont }, func() []fonts.Family { return a.fonts.list }, func(f string) {
				s.TerminalFallbackFont, *changed = f, true
			})
		})
		g.row(m.MonospacedOnly(), m.MonospacedOnlyNote(), func() {
			var mono bool
			linked(&mono, func() bool {
				mono := s.MonospacedOnly
				return mono
			})
			formSwitch(&mono).Label(m.MonospacedOnly()).OnChange(func() {
				s.MonospacedOnly, *changed = mono, true
			})
		})
		g.row(m.FontSize(), m.FontSizeNote(), func() {
			formNumberInput(&a.fontChoice, settings.MinFontSize, settings.MaxFontSize, 1, m.FontSize(), false, func() {
				s.TerminalFontSize = int(a.fontChoice)
				*changed = true
			})
		})
		g.row(m.TerminalLineHeight(), m.TerminalLineHeightNote(), func() {
			formNumberInput(&a.lineChoice, settings.MinLineHeight, settings.MaxLineHeight, 5, m.TerminalLineHeight(), false, func() {
				s.TerminalLineHeight, *changed = int(a.lineChoice), true
			})
		})
		g.row(m.TerminalCharWidth(), m.TerminalCharWidthNote(), func() {
			formNumberInput(&a.widthChoice, settings.MinCharWidth, settings.MaxCharWidth, 5, m.TerminalCharWidth(), false, func() {
				s.TerminalCharWidth, *changed = int(a.widthChoice), true
			})
		})
		a.termFontPreview(tok)
	})
	a.highlightSection(m, tok, s, changed)
	a.settingsSection(tok, icons.Completion, m.CompletionSection(), func(g *settingsGroup) {
		note := func() string {
			return m.TerminalCompletionNote() + "\n" + m.TerminalCompletionShortcut(a.suggestionKeyText(m))
		}
		g.liveRow(m.TerminalCompletion(), note, func() {
			codes := []string{settings.CompletionOff, settings.CompletionInline, settings.CompletionAuto}
			linked(&a.completionChoice, func() int { return max(slices.Index(codes, s.TerminalCompletion), 0) })
			formSegmented(&a.completionChoice, false, m.CompletionOff(), m.CompletionInline(), m.CompletionAuto()).Label(m.TerminalCompletion()).OnChange(func() {
				if a.completionChoice >= 0 && a.completionChoice < len(codes) {
					s.TerminalCompletion, *changed = codes[a.completionChoice], true
				}
			})
		})
	})
	a.settingsSection(tok, icons.LocalShell, m.LocalTerminal(), func(g *settingsGroup) {
		g.row(m.OpenLocalOnStart(), m.OpenLocalOnStartNote(), func() {
			var on bool
			linked(&on, func() bool {
				on := s.OpenLocalOnStart
				return on
			})
			formSwitch(&on).Label(m.OpenLocalOnStart()).OnChange(func() {
				s.OpenLocalOnStart, *changed = on, true
			})
		})
		show(func() bool { return !(len(a.shells) < 2) }, func() {
			g.row(m.DefaultShell(), m.DefaultShellNote(), func() {
				anewValue(func() []string {
					names := make([]string, len(a.shells))
					for i, sh := range a.shells {
						names[i] = sh.Name
					}
					return names
				}, func(names []string) {
					var cur string
					linked(&cur, func() string {
						for _, sh := range a.shells {
							if sh.ID == s.LocalShell {
								return sh.Name
							}
						}
						if len(names) == 0 {
							return ""
						}
						return names[0]
					})
					formSelect(&cur, names).Label(m.DefaultShell()).Style(style.Width(220)).OnChange(func() {
						if i := slices.Index(names, cur); i >= 0 && i < len(a.shells) {
							s.LocalShell, *changed = a.shells[i].ID, true
						}
					})
				})
			})
		})
	})
	a.settingsSection(tok, icons.Reconnect, m.ConnectionSection(), func(g *settingsGroup) {
		g.row(m.KeepAlive(), m.KeepAliveNote(), func() {
			formNumberInput(&a.keepChoice, 0, 600, 5, m.KeepAlive(), false, func() {
				s.KeepAliveSeconds = int(a.keepChoice)
				*changed = true
			})
		})
		a.antiIdleRows(m, g, s, changed)
		g.row(m.AutoReconnect(), "", func() {
			linked(&a.autoRecon, func() bool { return s.AutoReconnect })
			formSwitch(&a.autoRecon).Label(m.AutoReconnect()).OnChange(func() {
				s.AutoReconnect = a.autoRecon
				*changed = true
			})
		})
		g.row(m.ExitClose(), m.ExitCloseNote(), func() {
			a.exitCloseRow(m, s, changed)
		})
		if rdplaunch.Supported {
			g.row(m.RdpClient(), m.RdpClientNote(), func() {
				var choice int
				linked(&choice, func() int {
					choice := 0
					if s.RDPClient == settings.RDPClientSystem {
						choice = 1
					}
					return choice
				})
				formSegmented(&choice, false, m.RdpClientBuiltIn(), m.RdpClientSystem()).Label(m.RdpClient()).OnChange(func() {
					s.RDPClient = ""
					if choice == 1 {
						s.RDPClient = settings.RDPClientSystem
					}
					*changed = true
				})
			})
		}
		g.row(m.ReturnToFolder(), m.ReturnToFolderNote(), func() {
			var on bool
			linked(&on, func() bool {
				on := s.ReturnToFolder
				return on
			})
			formSwitch(&on).Label(m.ReturnToFolder()).OnChange(func() {
				s.ReturnToFolder, *changed = on, true
			})
		})
		g.row(m.SplitDirectory(), m.SplitDirectoryNote(), func() {
			names := []string{m.SplitHostDirectory(), m.SplitCurrentDirectory()}
			var cur string
			linked(&cur, func() string {
				if s.SplitCurrentDir {
					return names[1]
				}
				return names[0]
			})
			formSelect(&cur, names).Label(m.SplitDirectory()).Style(style.Width(220)).OnChange(func() {
				s.SplitCurrentDir, *changed = cur == names[1], true
			})
		})
		g.row(m.TermType(), m.TermTypeNote(), func() {
			a.termTypeRow(m, tok, s, changed)
		})
	})
	a.settingsSection(tok, icons.Paste, m.ClipboardSection(), func(g *settingsGroup) {
		g.row(m.RightClick(), m.RightClickNote(), func() {
			codes := []string{settings.RightClickMenu, settings.RightClickPaste, settings.RightClickCopyPaste}
			linked(&a.rightClickChoice, func() int { return max(slices.Index(codes, s.TerminalRightClick), 0) })
			formSegmented(&a.rightClickChoice, false, m.RightClickMenu(), m.Paste(), m.RightClickCopyPaste()).Label(m.RightClick()).OnChange(func() {
				if a.rightClickChoice >= 0 && a.rightClickChoice < len(codes) {
					s.TerminalRightClick, *changed = codes[a.rightClickChoice], true
				}
			})
		})
		g.row(m.CopyOnSelect(), m.CopyOnSelectNote(), func() {
			var on bool
			linked(&on, func() bool {
				on := s.CopyOnSelect
				return on
			})
			formSwitch(&on).Label(m.CopyOnSelect()).OnChange(func() {
				s.CopyOnSelect, *changed = on, true
			})
		})
		g.row(m.Osc52Title(), m.Osc52Note(), func() {
			codes := []string{settings.OSC52Allow, settings.OSC52Ask, settings.OSC52Deny}
			linked(&a.osc52Choice, func() int { return max(slices.Index(codes, s.OSC52Write), 0) })
			formSegmented(&a.osc52Choice, false, m.Osc52Allow(), m.Osc52Ask(), m.Osc52Deny()).Label(m.Osc52Title()).OnChange(func() {
				if a.osc52Choice >= 0 && a.osc52Choice < len(codes) {
					s.OSC52Write = codes[a.osc52Choice]
					*changed = true
				}
			})
		})
		g.row(m.Osc52Limit(), m.Osc52LimitHint(), func() {
			formNumberInput(&a.osc52KiB, 64, 8192, 64, m.Osc52Limit(), false, func() {
				s.OSC52MaxBytes = int(a.osc52KiB) << 10
				*changed = true
			})
		})
		g.row(m.Osc52Notify(), m.Osc52NotifyNote(), func() {
			var on bool
			linked(&on, func() bool {
				on := s.OSC52Notify
				return on
			})
			formSwitch(&on).Label(m.Osc52Notify()).OnChange(func() {
				s.OSC52Notify, *changed = on, true
			})
		})
	})
	a.prefTerminalTransfers(m, tok, s, changed)
}

func (a *App) prefTerminalTransfers(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	a.settingsSection(tok, icons.MoveTo, m.TermXferSection(), func(g *settingsGroup) {
		g.row(m.TermXferZmodem(), m.TermXferZmodemNote(), func() {
			var on bool
			linked(&on, func() bool {
				on := s.ZmodemEnabled()
				return on
			})
			formSwitch(&on).Label(m.TermXferZmodem()).OnChange(func() {
				s.SetZmodemEnabled(on)
				*changed = true
			})
		})
		show(func() bool { return s.ZmodemEnabled() }, func() {
			g.row(m.TermXferRzArgs(), m.TermXferRzArgsNote(), func() {
				a.transferArgsField(m, tok, "rz", settings.DefaultRzArgs,
					&a.rzArgs, &s.TerminalTransfer.RzArgs,
					m.TermXferRzArgs(), m.TermXferRzArgsPlaceholder(), m.TermXferRzArgsReset(), changed)
			})
		})
		g.row(m.TermXferTrzsz(), m.TermXferTrzszNote(), func() {
			var on bool
			linked(&on, func() bool {
				on := s.TrzszEnabled()
				return on
			})
			formSwitch(&on).Label(m.TermXferTrzsz()).OnChange(func() {
				s.SetTrzszEnabled(on)
				*changed = true
			})
		})
		show(func() bool { return s.TrzszEnabled() }, func() {
			g.row(m.TermXferTrzArgs(), m.TermXferTrzArgsNote(), func() {
				a.transferArgsField(m, tok, "trz", "",
					&a.trzArgs, &s.TerminalTransfer.TrzArgs,
					m.TermXferTrzArgs(), m.TermXferTrzArgsPlaceholder(), m.TermXferTrzArgsReset(), changed)
			})
		})
		show(func() bool { return s.AnyTerminalTransferEnabled() }, func() {
			g.row(m.TermXferDropProtocol(), m.TermXferDropProtocolNote(), func() {
				type protocols struct{ zmodem, trzsz bool }
				on(func() protocols { return protocols{s.ZmodemEnabled(), s.TrzszEnabled()} }, func(p protocols) {
					codes := []string{settings.TermDropAsk}
					labels := []string{m.TermXferDropAsk()}
					if p.zmodem {
						codes = append(codes, settings.TermDropZmodem)
						labels = append(labels, m.TermXferDropProtoRz())
					}
					if p.trzsz {
						codes = append(codes, settings.TermDropTrzsz)
						labels = append(labels, m.TermXferDropProtoTrz())
					}
					linked(&a.termDropChoice, func() int { return max(slices.Index(codes, s.EffectiveDropProtocol()), 0) })
					formSegmented(&a.termDropChoice, false, labels...).Label(m.TermXferDropProtocol()).OnChange(func() {
						if a.termDropChoice >= 0 && a.termDropChoice < len(codes) {
							s.TerminalTransfer.DropProtocol, *changed = codes[a.termDropChoice], true
						}
					})
				})
			})
			g.row(m.TermXferDownloadFolder(), m.TermXferDownloadFolderNote(), func() {
				var ask int
				linked(&ask, func() int {
					ask := 0
					if s.TerminalTransfer.DownloadAsk == settings.TermDownloadDefault {
						ask = 1
					}
					return ask
				})
				formSegmented(&ask, false, m.TermXferDropAsk(), m.TermXferDownloadUseDefault()).Label(m.TermXferDownloadFolder()).OnChange(func() {
					s.TerminalTransfer.DownloadAsk, *changed = settings.TermDownloadAsk, true
					if ask == 1 {
						s.TerminalTransfer.DownloadAsk = settings.TermDownloadDefault
					}
				})
				dir := func() string { return a.termXferDownloadsDir() }
				ui.Text(val(dir)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true), style.MaxWidth(140)).Tooltip(val(dir))
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Edit, Label: m.TermXferChangeDownloadFolder(), Disabled: a.p.PickFolder == nil, Size: Small}
				}, func() {
					a.chooseTermXferDownloadDir(m, dir())
				})
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Reset, Label: m.TermXferResetDownloadFolder(), Disabled: s.TerminalTransfer.DownloadDir == "", Size: Small}
				}, func() {
					s.TerminalTransfer.DownloadDir, *changed = "", true
				})
			})
		})
	})
}

func (a *App) transferArgsField(m locales.Messages, tok theme.Tokens, cmd, def string, buf, target *string, label, placeholder, resetLabel string, changed *bool) {
	ui.Text(cmd).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true))
	in := formTextInput(buf).Placeholder(placeholder)
	in.Label(label).Style(style.Width(120))
	settled(in, func() {
		clean, ok := settings.ParseTransferArgs(cmd, *buf)
		if !ok {
			*buf = *target
			a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.TermXferArgsInvalid(), Type: "error"} })
			return
		}
		*buf = clean
		if clean != *target {
			*target, *changed = clean, true
		}
	}, func() bool { return *buf != *target }, func() { *buf = *target })
	liveIconButton(func() IconButton {
		return IconButton{Icon: icons.Reset, Label: resetLabel, Disabled: *target == def && *buf == def, Size: Small}
	}, func() {
		*buf, *target, *changed = def, def, true
	})
}

func (a *App) prefMonitoring(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	a.settingsSection(tok, nil, "", func(g *settingsGroup) {
		g.row(m.MetricsBar(), m.MetricsBarNote(), func() {
			linked(&a.metOn, func() bool { return s.MetricsEnabled })
			formSwitch(&a.metOn).Label(m.MetricsBar()).OnChange(func() {
				s.MetricsEnabled = a.metOn
				*changed = true
			})
		})
		g.row(m.MetricsInterval(), "", func() {
			linked(&a.metEvery, func() int { return intervalIndex(s.MetricsInterval) })
			formSegmented(&a.metEvery, false, m.Seconds("1"), m.Seconds("2"), m.Seconds("5"), m.Seconds("10")).Label(m.MetricsInterval()).OnChange(func() {
				s.MetricsInterval = []int{1, 2, 5, 10}[a.metEvery]
				*changed = true
			})
		})
		g.row(m.MetricsMount(), m.MetricsMountNote(), func() {
			in := formTextInput(&a.metMount)
			in.Label(m.MetricsMount())
			// Enter, or the caret leaving the field. Typing restarts
			// the remote command, so it waits for one of those.
			settled(in, a.saveMetricsMount, func() bool { return a.metMount != s.MetricsMount }, func() { a.metMount = s.MetricsMount })
		})
	})
}

func (a *App) prefFiles(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	a.settingsSection(tok, nil, "", func(g *settingsGroup) {
		g.row(m.DefaultDownloadFolder(), m.DefaultDownloadFolderNote(), func() {
			dir := func() string { return a.downloadsDir() }
			ui.Text(val(dir)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true), style.MaxWidth(180)).Tooltip(val(dir))
			liveIconButton(func() IconButton {
				return IconButton{Icon: icons.Edit, Label: m.ChangeDownloadFolder(), Disabled: a.p.PickFolder == nil, Size: Small}
			}, func() {
				a.chooseDownloadDir(m, dir())
			})
			liveIconButton(func() IconButton {
				return IconButton{Icon: icons.Reset, Label: m.ResetDownloadFolder(), Disabled: s.DownloadDir == "", Size: Small}
			}, func() {
				s.DownloadDir, s.FilesLocalDir, *changed = "", "", true
			})
		})
		g.row(m.TransferConcurrency(), m.TransferConcurrencyHint(), func() {
			formNumberInput(&a.concChoice, 1, 10, 1, m.TransferConcurrency(), false, func() {
				s.TransferConcurrency = int(a.concChoice)
				*changed = true
			})
		})
		g.row(m.KeepAwake(), m.KeepAwakeNote(), func() {
			var on bool
			linked(&on, func() bool {
				on := s.KeepAwake
				return on
			})
			formSwitch(&on).Label(m.KeepAwake()).OnChange(func() {
				s.KeepAwake, *changed = on, true
			})
		})
		g.row(m.OpenConfirmMB(), m.OpenConfirmHint(), func() {
			formNumberInput(&a.openMBChoice, 1, 1024, 1, m.OpenConfirmMB(), false, func() {
				s.OpenConfirmMB = int(a.openMBChoice)
				*changed = true
			})
		})
		g.row(m.FilesEdge(), m.FilesEdgeNote(), func() {
			edges := []string{settings.FilesRight, settings.FilesBelow}
			linked(&a.filesEdgeChoice, func() int { return max(slices.Index(edges, s.FilesEdge), 0) })
			formSegmented(&a.filesEdgeChoice, false, m.FilesEdgeRight(), m.FilesEdgeBelow()).Label(m.FilesEdge()).OnChange(func() {
				if a.filesEdgeChoice >= 0 && a.filesEdgeChoice < len(edges) {
					s.FilesEdge, *changed = edges[a.filesEdgeChoice], true
				}
			})
		})
		a.prefFilesMore(g, m, s, changed)
		g.row(m.FilesZoom(), m.FilesZoomNote(), func() {
			opts := make([]string, len(settings.FilesZooms))
			for i, z := range settings.FilesZooms {
				opts[i] = zoomLabel(m, z)
			}
			var cur string
			linked(&cur, func() string {
				cur := zoomLabel(m, int(s.FilesScale()*100+0.5))
				return cur
			})
			formSelect(&cur, opts).Label(m.FilesZoom()).Style(style.Width(180)).OnChange(func() {
				if i := slices.Index(opts, cur); i >= 0 {
					s.FilesZoom, *changed = settings.FilesZooms[i], true
				}
			})
		})
	})
	a.prefExternal(m, tok, s, changed)
}

func (a *App) chooseDownloadDir(m locales.Messages, start string) {
	title := m.ChangeDownloadFolder()
	go func() {
		dir, err := a.p.PickFolder(title, start)
		a.post(func() {
			if err != nil {
				a.toastError(m.ErrGeneric(err.Error()))
				return
			}
			if dir != "" {
				s := a.settings
				s.DownloadDir, s.FilesLocalDir = dir, ""
				if err := a.ApplySettings(s); err != nil {
					a.toastError(m.ErrGeneric(err.Error()))
				}
			}
		})
	}()
}

func (a *App) chooseTermXferDownloadDir(m locales.Messages, start string) {
	title := m.TermXferChangeDownloadFolder()
	go func() {
		dir, err := a.p.PickFolder(title, start)
		a.post(func() {
			if err != nil {
				a.toastError(m.ErrGeneric(err.Error()))
				return
			}
			if dir != "" {
				s := a.settings
				s.TerminalTransfer.DownloadDir = dir
				if err := a.ApplySettings(s); err != nil {
					a.toastError(m.ErrGeneric(err.Error()))
				}
			}
		})
	}()
}

// keyCaps are the caps of a shortcut: the modifiers as macOS draws them
// there, by name elsewhere, then the key.
func keyCaps(goos string, mods ui.Modifiers, key ui.Key) []string {
	var out []string
	mac := goos == "darwin"
	for _, md := range []struct {
		mod       ui.Modifiers
		mac, name string
	}{{ui.Ctrl, "⌃", "Ctrl"}, {ui.Alt, "⌥", "Alt"}, {ui.Shift, "⇧", "Shift"}, {ui.Super, "⌘", "Super"}} {
		if mods&md.mod == 0 {
			continue
		}
		if mac {
			out = append(out, md.mac)
		} else {
			out = append(out, md.name)
		}
	}
	switch {
	case key >= ui.KeyA && key <= ui.KeyZ:
		out = append(out, string(rune('A'+key-ui.KeyA)))
	case key >= ui.Key0 && key <= ui.Key9:
		out = append(out, string(rune('0'+key-ui.Key0)))
	case key >= ui.KeyF1 && key <= ui.KeyF12:
		out = append(out, "F"+strconv.Itoa(int(key-ui.KeyF1)+1))
	case key == ui.KeySpace:
		out = append(out, "Space")
	case key == ui.KeyEnter && mac:
		out = append(out, "↩")
	case key == ui.KeyEnter:
		out = append(out, "Enter")
	case printable[key][0] != 0:
		out = append(out, string(printable[key][0]))
	case key == ui.KeyDelete && mac:
		out = append(out, "⌦")
	case key == ui.KeyDelete:
		out = append(out, "Del")
	case key == ui.KeyBackspace && mac:
		out = append(out, "⌫")
	case key == ui.KeyBackspace:
		out = append(out, "Backspace")
	case key == ui.KeyInsert:
		out = append(out, "Insert")
	case key == ui.KeyRight:
		out = append(out, "→")
	case key == ui.KeyEnd:
		out = append(out, "End")
	case key == ui.KeyTab:
		out = append(out, "Tab")
	}
	return out
}

// shortcutKeys lists the keys to show in settings. Super+Right is the
// usual End key on Mac keyboards without a dedicated one.
func (a *App) shortcutKeys(id string) ([]keymap.Combo, bool) {
	k, custom := shortcutFor(runtime.GOOS, a.settings.Shortcuts, id)
	if id == actTermSuggest && !custom {
		if runtime.GOOS == "darwin" {
			return suggestionDefaults[:], false
		}
		return suggestionDefaults[:2], false
	}
	return []keymap.Combo{k}, custom
}

func (a *App) suggestionKeyText(m locales.Messages) string {
	keys, _ := a.shortcutKeys(actTermSuggest)
	var names []string
	for _, k := range keys {
		names = append(names, shortcutText(runtime.GOOS, k.Mods, k.Key))
	}
	return strings.Join(names, " "+m.ShortcutOr()+" ")
}

func shortcutCaps(m locales.Messages, keys []keymap.Combo) {
	tok := currentTokens()
	for i, k := range keys {
		if i > 0 {
			ui.Text(m.ShortcutOr()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true))
		}
		for _, cap := range keyCaps(runtime.GOOS, k.Mods, k.Key) {
			keyCap(tok, cap)
		}
	}
}

// shortcutsPage lists the actions with their shortcuts: each records a
// new one, or goes back to its own.
func (a *App) shortcutsPage(m locales.Messages, tok theme.Tokens) {
	a.settingsSection(tok, nil, "", func(g *settingsGroup) {
		for _, ac := range actions {
			keys := func() []keymap.Combo { v, _ := a.shortcutKeys(ac.id); return v }
			changed := func() bool { _, v := a.shortcutKeys(ac.id); return v }
			label := ac.label(m)
			recording := func() bool { return a.recording == ac.id }
			note := func() string {
				note := ""
				switch {
				case recording():
					note = m.ShortcutRecordHint()
				case ac.id == actTermSuggest:
					note = m.ShortcutSuggestionNote()
				case ac.id == actTermCopy && keys()[0] == (keymap.Combo{Mods: ui.Ctrl, Key: ui.KeyC}):
					note = m.ShortcutTerminalCopyCtrlCNote()
				}
				return note
			}
			g.liveRow(label, note, func() {
				show(recording, func() {
					a.shortcutRecorder(m, tok, label)
				}, func() {
					anewValue(keys, func(v []keymap.Combo) {
						shortcutCaps(m, v)
					})
					IconButton{Icon: icons.Record, Label: m.ShortcutRecord(label), Size: Small}.Show(func() {
						a.recording, a.recordErr = ac.id, ""
					})
					show(changed, func() {
						IconButton{Icon: icons.Reset, Label: m.ShortcutReset(label), Size: Small}.Show(func() {
							if err := a.setShortcut(m, ac.id, keymap.Combo{}); err != nil {
								a.toastError(m.ErrGeneric(err.Error()))
							}
						})
					})
				})
			})
		}
	})
	custom := func() bool {
		return slices.ContainsFunc(actions, func(ac action) bool { _, custom := a.shortcutKeys(ac.id); return custom })
	}
	show(custom, func() {
		ui.Row().Style(style.Width(style.Fill)).Children(func() {
			ui.Spacer()
			pill(m.ShortcutsResetAll(), false, false, false, func() {
				s := a.settings
				s.Shortcuts = nil
				a.recording, a.recordErr = "", ""
				if err := a.ApplySettings(s); err != nil {
					a.toastError(m.ErrGeneric(err.Error()))
				}
			})
		})
	})
}

// shortcutRecorder takes the keys while a shortcut is recorded: the next
// one pressed with its modifiers becomes it, Esc gives up.
func (a *App) shortcutRecorder(m locales.Messages, tok theme.Tokens, label string) {
	show(func() bool { return a.recordErr != "" }, func() {
		ui.Text(val(func() string { return a.recordErr })).Style(style.FontSize(theme.Caption), style.TextColor(tok.Danger), style.MaxWidth(260))
	})
	box := ui.Box().Key("sc:recorder").Focusable().Label(m.ShortcutRecord(label)).Style(style.MinWidth(120), style.Height(24), style.Padding(0, 10), style.Radius(theme.RadiusSmall), style.Background(tok.Accent.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(tok.Accent), style.Align(style.Center), style.Justify(style.Center))
	box.Focus()
	onInput(box, func() ui.Rect { return ui.Rect{} }, func(ev inputEvent) bool {
		switch {
		case ev.Kind == inputCommand && runtime.GOOS == "darwin":
			if _, ok := darwinCommandCombo(ev.Text); !ok {
				return false
			}
		case ev.Kind != inputKeyDown:
			return false
		}
		a.recordKey(m, ev)
		return true
	})
	box.Children(func() {
		ui.Text(m.ShortcutPressKeys()).Style(style.FontSize(theme.Footnote), style.FontWeight(500), style.TextColor(tok.Accent), style.SingleLine(true))
	})
	IconButton{Icon: icons.Close, Label: m.Cancel(), Size: Small}.Show(func() {
		a.recording, a.recordErr = "", ""
	})
}

// darwinCommandCombo maps an Edit menu command back to its macOS shortcut
// so the shortcut recorder can capture ⌘C, ⌘V and the other Edit keys.
func darwinCommandCombo(cmd string) (keymap.Combo, bool) {
	switch cmd {
	case "copy":
		return keymap.Combo{Mods: ui.Super, Key: ui.KeyC}, true
	case "cut":
		return keymap.Combo{Mods: ui.Super, Key: ui.KeyX}, true
	case "paste", "pasteAndMatchStyle":
		return keymap.Combo{Mods: ui.Super, Key: ui.KeyV}, true
	case "selectAll":
		return keymap.Combo{Mods: ui.Super, Key: ui.KeyA}, true
	case "undo":
		return keymap.Combo{Mods: ui.Super, Key: ui.KeyZ}, true
	case "redo":
		return keymap.Combo{Mods: ui.Super | ui.Shift, Key: ui.KeyZ}, true
	}
	return keymap.Combo{}, false
}

// recordKey takes a key (or macOS Edit menu command) pressed while a
// shortcut is recorded.
func (a *App) recordKey(m locales.Messages, ev inputEvent) {
	var k keymap.Combo
	if ev.Kind == inputCommand {
		var ok bool
		if k, ok = darwinCommandCombo(ev.Text); !ok {
			return
		}
	} else {
		key := ev.Key
		if key == ui.KeyUnknown {
			key = ev.PhysicalKey
		}
		if key == ui.KeyUnknown {
			return // a modifier on its own, or Caps Lock: the key comes next
		}
		if key == ui.KeyEscape && ev.Mods == 0 {
			a.recording, a.recordErr = "", ""
			return
		}
		k = keymap.Combo{Mods: ev.Mods, Key: key}
	}
	if err := a.setShortcut(m, a.recording, k); err != nil {
		a.recordErr = m.ErrGeneric(err.Error())
		return
	}
	a.recording, a.recordErr = "", ""
}

// keyCap is one key of a shortcut, drawn as a key.
func keyCap(tok theme.Tokens, s string) {
	ui.Box().Style(style.MinWidth(24), style.Height(22), style.Padding(0, 7), style.Radius(theme.RadiusSmall), style.Background(tok.Inset), style.BorderWidth(1), style.BorderColor(tok.Border), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Text(s).Style(style.FontSize(theme.Footnote), style.FontWeight(500), style.SingleLine(true))
	})
}

func (a *App) aboutPage(m locales.Messages, tok theme.Tokens) {
	c := ui.Current()
	v := func() string {
		v := a.p.Version
		if v == "" {
			v = "dev"
		}
		return v
	}
	// The app itself: its tile, name, version and what it is.
	a.contentCard(tok).Style(style.Width(style.Fill), style.Padding(theme.Space(5))).Children(func() {
		ui.Row().Style(style.Gap(16), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
			ui.Image(a.logo).Style(style.Width(60), style.Height(60), style.NoShrink(true), style.Radius(theme.RadiusSheet)).Label(m.AppName())
			ui.Column().Style(style.Gap(3), style.Grow(1), style.Shrink(1)).Children(func() {
				ui.Text(m.AppName()).Style(style.FontSize(theme.Title2), style.FontWeight(700))
				ui.Text(val(func() string { return m.CurrentVersion(v()) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
				ui.Text(m.AboutTagline()).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted))
			})
			pill(m.CheckForUpdates(), true, false, false, func() {
				a.upd.Check()
			})
		})
	})
	a.settingsSection(tok, icons.Info, m.AboutInfo(), func(g *settingsGroup) {
		value := func(s string) func() {
			return func() {
				ui.Text(s).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted), style.SingleLine(true))
			}
		}
		g.row(m.AboutVersion(), "", value(v()))
		g.row(m.AboutPlatform(), "", value(runtime.GOOS+" / "+runtime.GOARCH))
		dir := func() string { return a.p.DataDir }
		note := func() string {
			note := dir()
			if dir() == "" {
				note = m.AboutDataInMemory()
			}
			return note
		}
		g.liveRow(m.AboutDataFolder(), note, func() {
			show(func() bool { return dir() != "" && a.p.OpenPath != nil }, func() {
				iconButton(icons.OpenFile, m.OpenDataFolder(), func() {
					if err := a.p.OpenPath(dir()); err != nil {
						c.AddToast(ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"})
					}
				})
			})
		})
		logDir := func() string { return a.p.LogsDir }
		logNote := func() string {
			logNote := logDir()
			if logDir() == "" {
				logNote = m.AboutDataInMemory()
			}
			return logNote
		}
		g.liveRow(m.AboutLogsFolder(), logNote, func() {
			show(func() bool { return logDir() != "" && a.p.OpenPath != nil }, func() {
				iconButton(icons.OpenFile, m.OpenLogsFolder(), func() {
					if err := os.MkdirAll(logDir(), 0o700); err != nil {
						c.AddToast(ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"})
						return
					}
					if err := a.p.OpenPath(logDir()); err != nil {
						c.AddToast(ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"})
					}
				})
			})
		})
		a.storageRow(m, g)
		show(func() bool { return !a.kc.PasswordProtected() }, func() {
			g.row(m.AboutSecrets(), "", value(m.SecretsKeychain()))
		}, func() {
			g.row(m.AboutSecrets(), m.SecretsMasterPassword(), func() {
				pill(m.UseSystemKeychainEllipsis(), false, false, false, func() {
					a.withSecrets(func() { a.openMasterPassword(masterPwSystem) })
				})
				pill(m.ChangePasswordEllipsis(), false, false, false, func() {
					a.withSecrets(func() { a.openMasterPassword(masterPwChange) })
				})
			})
		})
	})
	a.settingsSection(tok, icons.OpenWith, m.AboutLinks(), func(g *settingsGroup) {
		link := func(key, url string) func() {
			return func() {
				ui.Link(url[len("https://"):], url).Key(key).Style(style.FontSize(theme.Body))
			}
		}
		g.row(m.SourceCode(), "", link("repo", repoURL))
		g.row(m.License(), "", link("license", repoURL+"/blob/main/LICENSE"))
		g.row(m.ReportIssue(), "", link("issues", repoURL+"/issues"))
	})
}

// updatesSection is how SSHYard looks for updates: on its own or not, how
// often and through which proxy, with the update found.
func (a *App) updatesSection(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	a.settingsSection(tok, icons.Download, m.Updates(), func(g *settingsGroup) {
		if a.p.DebUpdates != nil {
			g.row(m.Updates(), m.UpdateDebNote(), func() {
				pill(m.CheckForUpdates(), true, false, false, a.upd.Check)
			})
		} else {
			g.row(m.CheckAutomatically(), "", func() {
				linked(&a.updateCheck, func() bool { return s.CheckUpdates })
				formSwitch(&a.updateCheck).Label(m.CheckAutomatically()).OnChange(func() {
					s.CheckUpdates = a.updateCheck
					*changed = true
				})
			})
			// The updater reads the interval at launch.
			g.row(m.UpdateInterval(), m.UpdateIntervalNote(), func() {
				linked(&a.updEvery, func() int { return max(slices.Index(settings.UpdateIntervals, s.UpdateIntervalHours), 0) })
				labels := make([]string, len(settings.UpdateIntervals))
				for i, h := range settings.UpdateIntervals {
					labels[i] = m.Hours(strconv.Itoa(h))
				}
				formSegmented(&a.updEvery, false, labels...).Label(m.UpdateInterval()).OnChange(func() {
					s.UpdateIntervalHours = settings.UpdateIntervals[a.updEvery]
					*changed = true
				})
			})
		}
		// Checks and downloads go the way chosen, from the next request.
		g.row(m.FieldProxy(), m.ProxySystemNote(), func() {
			a.proxySelect(m, &a.updProxy, proxyPick{system: true, back: func(id string) {
				if id == "" {
					return
				}
				ns := a.settings
				ns.UpdateProxy = id
				if err := a.ApplySettings(ns); err != nil {
					a.toastError(m.ErrGeneric(err.Error()))
				}
			}, changed: func() {
				if a.updProxy != s.UpdateProxy {
					s.UpdateProxy = a.updProxy
					*changed = true
				}
			}})
		})
		if a.p.DebUpdates != nil {
			return
		}
		show(func() bool { return !a.upd.Enabled() }, func() {
			g.row(m.UpdatesDisabled(), "", func() {})
		}, func() {
			on(a.upd.Available, func(nv string) {
				if nv == "" {
					return
				}
				g.row(m.UpdateAvailable(nv), "", func() {
					pill(m.ViewUpdate(), true, false, false, func() {
						a.upd.Check()
					})
				})
			})
		})
	})
}
