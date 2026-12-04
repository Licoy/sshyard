package app

import (
	"strconv"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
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
func (a *App) mcpHostTreeSection(c *ui.Context, m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	allHosts := a.store.List()
	if len(allHosts) == 0 {
		ui.Row(c).MinHeight(44).Padding(8, 14).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.NoHosts()).FontSize(theme.Body).TextColor(tok.TextMuted)
		})
		return
	}

	selected := mcpAllowedSet(allHosts, s.MCPAllowedHosts)
	totalSelected := len(selected)
	totalHosts := len(allHosts)

	if totalSelected == 0 {
		ui.Box(c).FillWidth().Padding(theme.Space(2.5), 14, 0, 14).Children(func() {
			aiBanner(c, tok.Warning, icons.Warning, m.McpAllowlistEmpty(), nil)
		})
	}

	_, rawGroups, byGroup := a.mcpTreeView.get(a.store, a.mcpTreeQuery)
	visGroups := mcpVisibleGroups(rawGroups, byGroup)
	ungrouped := byGroup[""]
	visHosts := mcpVisibleHosts(visGroups, byGroup)
	sectionKeys := mcpGroupSectionKeys(visGroups, len(ungrouped) > 0)

	ui.Row(c.Key("mcp:toolbar")).FillWidth().Padding(theme.Space(2.5), 14, theme.Space(2), 14).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
		if len(visHosts) == 0 {
			off := false
			formDisabled(ui.Checkbox(c.Key("mcp:pickall"), &off, "").Label(m.SelectAll()).Shrink(0), true)
		} else {
			allState, _, _ := mcpPickState(visHosts, selected)
			masterLabel := m.SelectAll()
			if allState == pickFull {
				masterLabel = m.McpDeselectAll()
			}
			pickBox(c, "mcp:pickall", masterLabel, allState, func(on bool) {
				s.MCPAllowedHosts = mcpToggleHosts(allHosts, s.MCPAllowedHosts, visHosts, on)
				*changed = true
			})
		}
		ui.Text(c, m.McpAllowedSummary(strconv.Itoa(totalSelected), strconv.Itoa(totalHosts))).
			FontSize(theme.Footnote).TextColor(tok.TextMuted).SingleLine().Shrink(0)
		ui.Box(c).Grow(1).Shrink(1).MinWidth(120).Children(func() {
			searchField(c, m, tok, "mcp:search", &a.mcpTreeQuery, m.SearchHosts())
		})
		if len(sectionKeys) > 0 {
			anyOpen := a.mcpAnyGroupOpen(sectionKeys)
			icon, label := icons.ExpandAll, m.ExpandAllGroups()
			if anyOpen {
				icon, label = icons.CollapseAll, m.CollapseAllGroups()
			}
			if (IconButton{Icon: icon, Label: label, Size: Small}).Clicked(c, "mcp:sections") {
				a.setAllMCPGroupsOpen(sectionKeys, !anyOpen)
			}
		}
	})

	ui.Box(c).Height(1).FillWidth().Background(tok.Line)

	ui.Column(c.Key("mcp:tree")).FillWidth().Padding(theme.Space(2), theme.Space(2.5)).Gap(theme.Space(0.5)).Children(func() {
		if len(visHosts) == 0 {
			ui.Row(c).MinHeight(36).Padding(theme.Space(1), theme.Space(2)).AlignItems(ui.Center).Children(func() {
				ui.Text(c, m.McpAllowlistNoMatches()).FontSize(theme.Body).TextColor(tok.TextMuted)
			})
			return
		}
		for _, g := range visGroups {
			if assets.GroupParent(g) == "" {
				a.mcpGroupTree(c, m, tok, g, visGroups, byGroup, allHosts, selected, s, changed)
			}
		}
		if len(ungrouped) > 0 {
			if len(visGroups) == 0 {
				for _, h := range ungrouped {
					a.mcpHostRow(c, m, tok, h, allHosts, selected, s, changed)
				}
			} else {
				a.mcpUngroupedTree(c, m, tok, ungrouped, allHosts, selected, s, changed)
			}
		}
	})
}

func (a *App) mcpGroupTree(c *ui.Context, m locales.Messages, tok theme.Tokens, g string, groups []string, byGroup map[string][]assets.Host, allHosts []assets.Host, selected map[string]bool, s *settings.Settings, changed *bool) {
	var subs []string
	for _, sub := range groups {
		if assets.GroupParent(sub) == g {
			subs = append(subs, sub)
		}
	}
	descendants := mcpGroupDescendantHosts(g, groups, byGroup)
	state, selCount, total := mcpPickState(descendants, selected)
	key := "g:" + g
	open := a.mcpGroupOpen(key)
	leaf := assets.GroupLeaf(g)

	ui.Column(c.Key("mcp:s:" + key)).Gap(theme.Space(0.5)).Shrink(0).FillWidth().Children(func() {
		head := ui.Row(c.Key("head")).FillWidth().Height(groupRowHeight).Shrink(0).Padding(0, theme.Space(2)).Gap(theme.Space(1.5)).
			AlignItems(ui.Center).Radius(theme.RadiusControl).Role(ui.RoleTreeItem).Expanded(open).Cursor(ui.CursorPointer)
		if head.Hovered() {
			head.Background(tok.Hover)
		}
		toggled := false
		head.Children(func() {
			arrow := icons.GroupClosed
			if open {
				arrow = icons.GroupOpen
			}
			ui.Icon(c, arrow.SVG).Size(14, 14).Shrink(0).TextColor(tok.TextMuted)
			pickBox(c, "pick", m.McpAllowItem(leaf), state, func(on bool) {
				toggled = true
				s.MCPAllowedHosts = mcpToggleHosts(allHosts, s.MCPAllowedHosts, descendants, on)
				*changed = true
			})
			groupGlyph(c, tok, a.store.GroupLook(g), 16)
			ui.Text(c, leaf).FontSize(theme.Body).Grow(1).Shrink(1).MinWidth(0).SingleLine()
			ui.Text(c, strconv.Itoa(selCount)+"/"+strconv.Itoa(total)).FontSize(theme.Footnote).TextColor(tok.TextMuted).Shrink(0).
				Label(m.McpAllowedSummary(strconv.Itoa(selCount), strconv.Itoa(total)))
		})
		if !toggled && head.Clicked() {
			a.setMCPGroupOpen(key, !open)
		}
		if !open {
			return
		}
		hosts := byGroup[g]
		n, i := len(subs)+len(hosts), 0
		branch := func(bkey string, fn func()) {
			i++
			first, last := i == 1, i == n
			ui.Column(c.Key(bkey)).FillWidth().PaddingStart(groupIndent).Shrink(0).
				DrawOver(func(p *ui.Painter, r ui.Rect) { groupGuide(p, r, tok, first, last) }).Children(fn)
		}
		for _, sub := range subs {
			branch("b:g:"+sub, func() {
				a.mcpGroupTree(c, m, tok, sub, groups, byGroup, allHosts, selected, s, changed)
			})
		}
		for _, h := range hosts {
			branch("b:h:"+h.ID, func() {
				a.mcpHostRow(c, m, tok, h, allHosts, selected, s, changed)
			})
		}
	})
}

func (a *App) mcpUngroupedTree(c *ui.Context, m locales.Messages, tok theme.Tokens, hosts []assets.Host, allHosts []assets.Host, selected map[string]bool, s *settings.Settings, changed *bool) {
	state, selCount, total := mcpPickState(hosts, selected)
	key := "none"
	open := a.mcpGroupOpen(key)
	title := m.Ungrouped()

	ui.Column(c.Key("mcp:s:" + key)).Gap(theme.Space(0.5)).Shrink(0).FillWidth().Children(func() {
		head := ui.Row(c.Key("head")).FillWidth().Height(groupRowHeight).Shrink(0).Padding(0, theme.Space(2)).Gap(theme.Space(1.5)).
			AlignItems(ui.Center).Radius(theme.RadiusControl).Role(ui.RoleTreeItem).Expanded(open).Cursor(ui.CursorPointer)
		if head.Hovered() {
			head.Background(tok.Hover)
		}
		toggled := false
		head.Children(func() {
			arrow := icons.GroupClosed
			if open {
				arrow = icons.GroupOpen
			}
			ui.Icon(c, arrow.SVG).Size(14, 14).Shrink(0).TextColor(tok.TextMuted)
			pickBox(c, "pick", m.McpAllowItem(title), state, func(on bool) {
				toggled = true
				s.MCPAllowedHosts = mcpToggleHosts(allHosts, s.MCPAllowedHosts, hosts, on)
				*changed = true
			})
			ui.Icon(c, icons.Folder.SVG).Size(16, 16).Shrink(0).TextColor(tok.TextMuted)
			ui.Text(c, title).FontSize(theme.Body).Grow(1).Shrink(1).MinWidth(0).SingleLine()
			ui.Text(c, strconv.Itoa(selCount)+"/"+strconv.Itoa(total)).FontSize(theme.Footnote).TextColor(tok.TextMuted).Shrink(0).
				Label(m.McpAllowedSummary(strconv.Itoa(selCount), strconv.Itoa(total)))
		})
		if !toggled && head.Clicked() {
			a.setMCPGroupOpen(key, !open)
		}
		if !open {
			return
		}
		for i, h := range hosts {
			first, last := i == 0, i == len(hosts)-1
			ui.Column(c.Key("b:h:" + h.ID)).FillWidth().PaddingStart(groupIndent).Shrink(0).
				DrawOver(func(p *ui.Painter, r ui.Rect) { groupGuide(p, r, tok, first, last) }).Children(func() {
				a.mcpHostRow(c, m, tok, h, allHosts, selected, s, changed)
			})
		}
	})
}

func (a *App) mcpHostRow(c *ui.Context, m locales.Messages, tok theme.Tokens, h assets.Host, allHosts []assets.Host, selected map[string]bool, s *settings.Settings, changed *bool) {
	state := pickNone
	if selected[h.ID] {
		state = pickFull
	}
	rawLabel := h.Label()
	rawTarget := h.Target()
	label := a.pv(rawLabel)
	target := ""
	if rawTarget != "" && rawTarget != rawLabel {
		target = a.pv(rawTarget)
	}

	row := ui.Row(c.Key("mcp:h:"+h.ID)).FillWidth().Height(groupRowHeight).Shrink(0).Padding(0, theme.Space(2)).Gap(theme.Space(1.5)).
		AlignItems(ui.Center).Radius(theme.RadiusControl).Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Background(tok.Hover)
	}
	toggled := false
	row.Children(func() {
		pickBox(c, "pick", m.McpAllowItem(label), state, func(on bool) {
			toggled = true
			s.MCPAllowedHosts = mcpToggleHost(allHosts, s.MCPAllowedHosts, h.ID, on)
			*changed = true
		})
		hostAvatar(c, tok, h, 20)
		ui.Text(c, label).FontSize(theme.Body).Grow(1).Shrink(1).MinWidth(0).SingleLine()
		if target != "" {
			ui.Text(c, target).FontSize(theme.Caption).TextColor(tok.TextMuted).SingleLine().Shrink(1).MaxWidth(220)
		}
		if !h.SSH() {
			ui.Box(c.Key("proto")).Shrink(0).Padding(theme.Space(0.5), theme.Space(1.5)).Radius(theme.RadiusSmall).
				Background(tok.Fill).Tooltip(m.McpNonSSHNote()).Children(func() {
				ui.Text(c, protocolName(m, h.Protocol)).FontSize(theme.Caption).TextColor(tok.TextMuted).SingleLine()
			})
		}
	})
	if !toggled && row.Clicked() {
		s.MCPAllowedHosts = mcpToggleHost(allHosts, s.MCPAllowedHosts, h.ID, !selected[h.ID])
		*changed = true
		c.Invalidate()
	}
}
