package app

import (
	"strconv"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// mcpAllowedSet returns the set of allowed host IDs that still exist in hosts.
func mcpAllowedSet(hosts []assets.Host, allowedIDs []string) map[string]bool {
	if len(hosts) == 0 || len(allowedIDs) == 0 {
		return map[string]bool{}
	}
	existing := make(map[string]struct{}, len(hosts))
	for _, h := range hosts {
		existing[h.ID] = struct{}{}
	}
	out := make(map[string]bool, len(allowedIDs))
	for _, id := range allowedIDs {
		if _, ok := existing[id]; ok {
			out[id] = true
		}
	}
	return out
}

// mcpOrderedAllowedIDs returns the IDs in selected that exist in hosts,
// deduplicated and in hosts' deterministic order, pruning stale IDs.
func mcpOrderedAllowedIDs(hosts []assets.Host, selected map[string]bool) []string {
	if len(selected) == 0 {
		return nil
	}
	var out []string
	for _, h := range hosts {
		if selected[h.ID] {
			out = append(out, h.ID)
		}
	}
	return out
}

// mcpPickState reports how many of hosts are in selected and the matching
// tri-state checkbox state.
func mcpPickState(hosts []assets.Host, selected map[string]bool) (state pickState, selCount, total int) {
	total = len(hosts)
	for _, h := range hosts {
		if selected[h.ID] {
			selCount++
		}
	}
	switch {
	case total == 0 || selCount == 0:
		return pickNone, selCount, total
	case selCount == total:
		return pickFull, selCount, total
	default:
		return pickSome, selCount, total
	}
}

// mcpVisibleGroups returns groups in tree order that contain at least one host
// directly or in a descendant subgroup.
func mcpVisibleGroups(groups []string, byGroup map[string][]assets.Host) []string {
	hasHost := map[string]bool{}
	for g, hs := range byGroup {
		if g == "" || len(hs) == 0 {
			continue
		}
		for cur := g; cur != "" && !hasHost[cur]; cur = assets.GroupParent(cur) {
			hasHost[cur] = true
		}
	}
	if len(hasHost) == 0 {
		return nil
	}
	out := make([]string, 0, len(hasHost))
	for _, g := range groups {
		if hasHost[g] {
			out = append(out, g)
		}
	}
	return out
}

// mcpGroupDescendantHosts collects all hosts in group g and its descendant
// subgroups in tree order.
func mcpGroupDescendantHosts(g string, groups []string, byGroup map[string][]assets.Host) []assets.Host {
	var out []assets.Host
	for _, sub := range groups {
		if assets.InGroupTree(sub, g) {
			out = append(out, byGroup[sub]...)
		}
	}
	return out
}

// mcpVisibleHosts collects every visible host across visGroups and ungrouped
// hosts once, in display order.
func mcpVisibleHosts(visGroups []string, byGroup map[string][]assets.Host) []assets.Host {
	var out []assets.Host
	for _, g := range visGroups {
		out = append(out, byGroup[g]...)
	}
	out = append(out, byGroup[""]...)
	return out
}

// mcpToggleHost returns an updated ordered list of allowed host IDs after
// setting hostID to on, pruning stale IDs.
func mcpToggleHost(allHosts []assets.Host, currentAllowed []string, hostID string, on bool) []string {
	sel := mcpAllowedSet(allHosts, currentAllowed)
	if on {
		sel[hostID] = true
	} else {
		delete(sel, hostID)
	}
	return mcpOrderedAllowedIDs(allHosts, sel)
}

// mcpToggleHosts returns an updated ordered list of allowed host IDs after
// setting all targets to on, keeping non-target selections intact and pruning
// stale IDs.
func mcpToggleHosts(allHosts []assets.Host, currentAllowed []string, targets []assets.Host, on bool) []string {
	sel := mcpAllowedSet(allHosts, currentAllowed)
	for _, h := range targets {
		if on {
			sel[h.ID] = true
		} else {
			delete(sel, h.ID)
		}
	}
	return mcpOrderedAllowedIDs(allHosts, sel)
}

// mcpGroupSectionKeys lists the collapsible section keys shown in the MCP host
// tree: one per visible group plus "none" for ungrouped hosts when groups exist.
func mcpGroupSectionKeys(visGroups []string, hasUngrouped bool) []string {
	if len(visGroups) == 0 {
		return nil
	}
	keys := make([]string, 0, len(visGroups)+1)
	for _, g := range visGroups {
		keys = append(keys, "g:"+g)
	}
	if hasUngrouped {
		keys = append(keys, "none")
	}
	return keys
}

func (a *App) mcpGroupOpen(key string) bool {
	return a.mcpTreeCollapsed == nil || !a.mcpTreeCollapsed[key]
}

func (a *App) setMCPGroupOpen(key string, open bool) {
	if open {
		delete(a.mcpTreeCollapsed, key)
		return
	}
	if a.mcpTreeCollapsed == nil {
		a.mcpTreeCollapsed = map[string]bool{}
	}
	a.mcpTreeCollapsed[key] = true
}

func (a *App) mcpAnyGroupOpen(keys []string) bool {
	for _, key := range keys {
		if a.mcpGroupOpen(key) {
			return true
		}
	}
	return false
}

func (a *App) setAllMCPGroupsOpen(keys []string, open bool) {
	for _, key := range keys {
		a.setMCPGroupOpen(key, open)
	}
}

// mcpHostTreeSection renders the sidebar-style host allowlist tree inside the
// Allowed hosts settings card while s.MCPAllowlist is enabled.
func (a *App) mcpHostTreeSection(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	allHosts := func() []assets.Host { return a.store.List() }
	show(func() bool { return len(allHosts()) == 0 }, func() {
		ui.Row().Style(style.MinHeight(44), style.Padding(8, 14), style.Align(style.Center)).Children(func() {
			ui.Text(m.NoHosts()).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted))
		})
	}, func() {
		selected := func() map[string]bool { return mcpAllowedSet(allHosts(), s.MCPAllowedHosts) }
		totalSelected := func() int { return len(selected()) }
		totalHosts := func() int { return len(allHosts()) }
		show(func() bool { return totalSelected() == 0 }, func() {
			ui.Box().Style(style.Width(style.Fill), style.Padding(theme.Space(2.5), 14, 0, 14)).Children(func() {
				aiBanner(tok.Warning, icons.Warning, m.McpAllowlistEmpty(), nil)
			})
		})
		rawGroups := func() []string { _, v, _ := a.mcpTreeView.get(a.store, a.mcpTreeQuery); return v }
		byGroup := func() map[string][]assets.Host { _, _, v := a.mcpTreeView.get(a.store, a.mcpTreeQuery); return v }
		visGroups := func() []string { return mcpVisibleGroups(rawGroups(), byGroup()) }
		ungrouped := func() []assets.Host { return byGroup()[""] }
		visHosts := func() []assets.Host { return mcpVisibleHosts(visGroups(), byGroup()) }
		sectionKeys := func() []string { return mcpGroupSectionKeys(visGroups(), len(ungrouped()) > 0) }
		ui.Row().Key("mcp:toolbar").Style(style.Width(style.Fill), style.Padding(theme.Space(2.5), 14, theme.Space(2), 14), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
			show(func() bool { return len(visHosts()) == 0 }, func() {
				off := false
				formDisabled(ui.Checkbox(bind(&off), "").Key("mcp:pickall").Label(m.SelectAll()).Style(style.NoShrink(true)), true)
			}, func() {
				allState := func() pickState { v, _, _ := mcpPickState(visHosts(), selected()); return v }
				masterLabel := func() string {
					masterLabel := m.SelectAll()
					if allState() == pickFull {
						masterLabel = m.McpDeselectAll()
					}
					return masterLabel
				}
				anew(masterLabel, func(label string) {
					pickBox(label, allState, func(on bool) {
						s.MCPAllowedHosts = mcpToggleHosts(allHosts(), s.MCPAllowedHosts, visHosts(), on)
						*changed = true
					})
				})
			})
			ui.Text(val(func() string { return m.McpAllowedSummary(strconv.Itoa(totalSelected()), strconv.Itoa(totalHosts())) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.SingleLine(true), style.NoShrink(true))
			ui.Box().Style(style.Grow(1), style.Shrink(1), style.MinWidth(120)).Children(func() {
				searchField(m, tok, &a.mcpTreeQuery, m.SearchHosts())
			})
			show(func() bool { return len(sectionKeys()) > 0 }, func() {
				anyOpen := func() bool { return a.mcpAnyGroupOpen(sectionKeys()) }
				liveIconButton(func() IconButton {
					if anyOpen() {
						return IconButton{Icon: icons.CollapseAll, Label: m.CollapseAllGroups(), Size: Small}
					}
					return IconButton{Icon: icons.ExpandAll, Label: m.ExpandAllGroups(), Size: Small}
				}, func() {
					a.setAllMCPGroupsOpen(sectionKeys(), !anyOpen())
				})
			})
		})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(tok.Line))
		ui.Column().Key("mcp:tree").Style(style.Width(style.Fill), style.Padding(theme.Space(2), theme.Space(2.5)), style.Gap(theme.Space(0.5))).Children(func() {
			show(func() bool { return len(visHosts()) == 0 }, func() {
				ui.Row().Style(style.MinHeight(36), style.Padding(theme.Space(1), theme.Space(2)), style.Align(style.Center)).Children(func() {
					ui.Text(m.McpAllowlistNoMatches()).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted))
				})
			}, func() {
				rows(visGroups, func(_ int, g string) {
					if assets.GroupParent(g) == "" {
						{
							type made struct {
								a []string
								b map[string][]assets.Host
								c []assets.Host
								d map[string]bool
							}
							anewValue(func() made { return made{visGroups(), byGroup(), allHosts(), selected()} }, func(v made) {
								a.mcpGroupTree(m, tok, g, v.a, v.b, v.c, v.d, s, changed)
							})
						}
					}
				})
				show(func() bool { return len(ungrouped()) > 0 }, func() {
					show(func() bool { return len(visGroups()) == 0 }, func() {
						rows(ungrouped, func(_ int, h assets.Host) {
							{
								type made struct {
									a []assets.Host
									b map[string]bool
								}
								anewValue(func() made { return made{allHosts(), selected()} }, func(v made) {
									a.mcpHostRow(m, tok, h, v.a, v.b, s, changed)
								})
							}
						})
					}, func() {
						{
							type made struct {
								a []assets.Host
								b []assets.Host
								c map[string]bool
							}
							anewValue(func() made { return made{ungrouped(), allHosts(), selected()} }, func(v made) {
								a.mcpUngroupedTree(m, tok, v.a, v.b, v.c, s, changed)
							})
						}
					})
				})
			})
		})
	})
}

func (a *App) mcpGroupTree(m locales.Messages, tok theme.Tokens, g string, groups []string, byGroup map[string][]assets.Host, allHosts []assets.Host, selected map[string]bool, s *settings.Settings, changed *bool) {
	var subs []string
	for _, sub := range groups {
		if assets.GroupParent(sub) == g {
			subs = append(subs, sub)
		}
	}
	descendants := mcpGroupDescendantHosts(g, groups, byGroup)
	state, selCount, total := mcpPickState(descendants, selected)
	key := "g:" + g
	open := func() bool { return a.mcpGroupOpen(key) }
	leaf := assets.GroupLeaf(g)
	ui.Column().Key("mcp:s:"+key).Style(style.Gap(theme.Space(0.5)), style.NoShrink(true), style.Width(style.Fill)).Children(func() {
		head := ui.Row().Key("head").Style(style.Width(style.Fill), style.Height(groupRowHeight), style.NoShrink(true), style.Padding(0, theme.Space(2)), style.Gap(theme.Space(1.5)), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Cursor(style.CursorPointer)).Role(ui.RoleTreeItem).Expanded(val(open))
		headOver := hoverOf(head)
		head.Style(style.Dynamic(val(func() style.Attr {
			if headOver() {
				return style.Of(style.Background(tok.Hover))
			}
			return style.Of()
		})))
		head.Children(func() {
			arrow := func() *icons.Icon {
				arrow := icons.GroupClosed
				if open() {
					arrow = icons.GroupOpen
				}
				return arrow
			}
			ui.Icon(val(func() *ui.SVG { return arrow().SVG })).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.TextMuted))
			pickBox(m.McpAllowItem(leaf), func() pickState { return state }, func(on bool) {
				s.MCPAllowedHosts = mcpToggleHosts(allHosts, s.MCPAllowedHosts, descendants, on)
				*changed = true
			})
			anew(func() assets.GroupLook { return a.store.GroupLook(g) }, func(v assets.GroupLook) {
				groupGlyph(tok, v, 16)
			})
			ui.Text(leaf).Style(style.FontSize(theme.Body), style.Grow(1), style.Shrink(1), style.MinWidth(0), style.SingleLine(true))
			ui.Text(strconv.Itoa(selCount)+"/"+strconv.Itoa(total)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.NoShrink(true)).
				Label(m.McpAllowedSummary(strconv.Itoa(selCount), strconv.Itoa(total)))
		})
		head.OnClick(func() {
			a.setMCPGroupOpen(key, !open())
		})
		show(open, func() {
			hosts := byGroup[g]
			n, i := len(subs)+len(hosts), 0
			branch := func(bkey string, fn func()) {
				i++
				first, last := i == 1, i == n
				ui.Column().Key(bkey).Style(style.Width(style.Fill), style.PaddingStart(groupIndent), style.NoShrink(true)).
					DrawOver(func(p *ui.Painter, r ui.Rect) { groupGuide(p, r, tok, first, last) }).Children(fn)
			}
			for _, sub := range subs {
				branch("b:g:"+sub, func() {
					a.mcpGroupTree(m, tok, sub, groups, byGroup, allHosts, selected, s, changed)
				})
			}
			for _, h := range hosts {
				branch("b:h:"+h.ID, func() {
					a.mcpHostRow(m, tok, h, allHosts, selected, s, changed)
				})
			}
		})
	})
}

func (a *App) mcpUngroupedTree(m locales.Messages, tok theme.Tokens, hosts []assets.Host, allHosts []assets.Host, selected map[string]bool, s *settings.Settings, changed *bool) {
	state, selCount, total := mcpPickState(hosts, selected)
	key := "none"
	open := func() bool { return a.mcpGroupOpen(key) }
	title := m.Ungrouped()
	ui.Column().Key("mcp:s:"+key).Style(style.Gap(theme.Space(0.5)), style.NoShrink(true), style.Width(style.Fill)).Children(func() {
		head := ui.Row().Key("head").Style(style.Width(style.Fill), style.Height(groupRowHeight), style.NoShrink(true), style.Padding(0, theme.Space(2)), style.Gap(theme.Space(1.5)), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Cursor(style.CursorPointer)).Role(ui.RoleTreeItem).Expanded(val(open))
		headOver := hoverOf(head)
		head.Style(style.Dynamic(val(func() style.Attr {
			if headOver() {
				return style.Of(style.Background(tok.Hover))
			}
			return style.Of()
		})))
		head.Children(func() {
			arrow := func() *icons.Icon {
				arrow := icons.GroupClosed
				if open() {
					arrow = icons.GroupOpen
				}
				return arrow
			}
			ui.Icon(val(func() *ui.SVG { return arrow().SVG })).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.TextMuted))
			pickBox(m.McpAllowItem(title), func() pickState { return state }, func(on bool) {
				s.MCPAllowedHosts = mcpToggleHosts(allHosts, s.MCPAllowedHosts, hosts, on)
				*changed = true
			})
			ui.Icon(icons.Folder.SVG).Style(style.Width(16), style.Height(16), style.NoShrink(true), style.TextColor(tok.TextMuted))
			ui.Text(title).Style(style.FontSize(theme.Body), style.Grow(1), style.Shrink(1), style.MinWidth(0), style.SingleLine(true))
			ui.Text(strconv.Itoa(selCount)+"/"+strconv.Itoa(total)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.NoShrink(true)).
				Label(m.McpAllowedSummary(strconv.Itoa(selCount), strconv.Itoa(total)))
		})
		head.OnClick(func() {
			a.setMCPGroupOpen(key, !open())
		})
		show(open, func() {
			for i, h := range hosts {
				first, last := i == 0, i == len(hosts)-1
				ui.Column().Key("b:h:"+h.ID).Style(style.Width(style.Fill), style.PaddingStart(groupIndent), style.NoShrink(true)).
					DrawOver(func(p *ui.Painter, r ui.Rect) { groupGuide(p, r, tok, first, last) }).Children(func() {
					a.mcpHostRow(m, tok, h, allHosts, selected, s, changed)
				})
			}
		})
	})
}

func (a *App) mcpHostRow(m locales.Messages, tok theme.Tokens, h assets.Host, allHosts []assets.Host, selected map[string]bool, s *settings.Settings, changed *bool) {
	state := pickNone
	if selected[h.ID] {
		state = pickFull
	}
	rawLabel := h.Label()
	rawTarget := h.Target()
	label := func() string { return a.pv(rawLabel) }
	target := func() string {
		target := ""
		if rawTarget != "" && rawTarget != rawLabel {
			target = a.pv(rawTarget)
		}
		return target
	}
	row := ui.Row().Key("mcp:h:"+h.ID).Style(style.Width(style.Fill), style.Height(groupRowHeight), style.NoShrink(true), style.Padding(0, theme.Space(2)), style.Gap(theme.Space(1.5)), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Cursor(style.CursorPointer))
	rowOver := hoverOf(row)
	row.Style(style.Dynamic(val(func() style.Attr {
		if rowOver() {
			return style.Of(style.Background(tok.Hover))
		}
		return style.Of()
	})))
	row.Children(func() {
		anew(func() string { return m.McpAllowItem(label()) }, func(v string) {
			pickBox(v, func() pickState { return state }, func(on bool) {
				s.MCPAllowedHosts = mcpToggleHost(allHosts, s.MCPAllowedHosts, h.ID, on)
				*changed = true
			})
		})
		hostAvatar(tok, h, 20)
		ui.Text(val(label)).Style(style.FontSize(theme.Body), style.Grow(1), style.Shrink(1), style.MinWidth(0), style.SingleLine(true))
		show(func() bool { return target() != "" }, func() {
			ui.Text(val(target)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Shrink(1), style.MaxWidth(220))
		})
		if !h.SSH() {
			ui.Box().Key("proto").Style(style.NoShrink(true), style.Padding(theme.Space(0.5), theme.Space(1.5)), style.Radius(theme.RadiusSmall), style.Background(tok.Fill)).Tooltip(m.McpNonSSHNote()).Children(func() {
				ui.Text(protocolName(m, h.Protocol)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
			})
		}
	})
	row.OnClick(func() {
		s.MCPAllowedHosts = mcpToggleHost(allHosts, s.MCPAllowedHosts, h.ID, !selected[h.ID])
		*changed = true
	})
}
