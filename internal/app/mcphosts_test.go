package app

import (
	"slices"
	"testing"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/egoist/mygo/ui"
)

func TestMCPAllowedSetAndOrder(t *testing.T) {
	hosts := []assets.Host{
		{ID: "h1", Name: "alpha"},
		{ID: "h2", Name: "beta"},
		{ID: "h3", Name: "gamma"},
	}

	gotSet := mcpAllowedSet(hosts, []string{"h3", "stale", "h1", "h3"})
	if len(gotSet) != 2 || !gotSet["h1"] || !gotSet["h3"] || gotSet["stale"] {
		t.Fatalf("mcpAllowedSet = %v, want {h1, h3}", gotSet)
	}

	// Deterministic store order, deduplicated, stale IDs dropped.
	gotOrder := mcpOrderedAllowedIDs(hosts, map[string]bool{"h3": true, "stale": true, "h1": true})
	if !slices.Equal(gotOrder, []string{"h1", "h3"}) {
		t.Fatalf("mcpOrderedAllowedIDs = %q, want [h1 h3]", gotOrder)
	}

	if got := mcpAllowedSet(nil, []string{"h1"}); len(got) != 0 {
		t.Fatalf("empty hosts set = %v", got)
	}
	if got := mcpOrderedAllowedIDs(hosts, nil); got != nil {
		t.Fatalf("empty selection = %v, want nil", got)
	}
}

func TestMCPHostTreeVisibleAndPickState(t *testing.T) {
	groups := []string{
		"Cloud",
		"Cloud/EU",
		"Empty",
		"Prod",
		"Prod/EmptySub",
		"Prod/Web",
		"Prod/DB",
	}
	eu := assets.Host{ID: "eu1", Name: "eu-1", Group: "Cloud/EU"}
	web1 := assets.Host{ID: "web1", Name: "web-1", Group: "Prod/Web"}
	web2 := assets.Host{ID: "web2", Name: "web-2", Group: "Prod/Web"}
	db := assets.Host{ID: "db1", Name: "db-1", Group: "Prod/DB"}
	prodRoot := assets.Host{ID: "p0", Name: "prod-bastion", Group: "Prod"}
	loose := assets.Host{ID: "u1", Name: "loose", Group: ""}

	byGroup := map[string][]assets.Host{
		"Cloud/EU": {eu},
		"Prod":     {prodRoot},
		"Prod/Web": {web1, web2},
		"Prod/DB":  {db},
		"":         {loose},
	}

	// Empty top-level and nested empty subgroups are omitted; ancestor-only
	// groups (Cloud) stay visible because a subgroup has hosts.
	visGroups := mcpVisibleGroups(groups, byGroup)
	wantGroups := []string{"Cloud", "Cloud/EU", "Prod", "Prod/Web", "Prod/DB"}
	if !slices.Equal(visGroups, wantGroups) {
		t.Fatalf("mcpVisibleGroups = %q, want %q", visGroups, wantGroups)
	}

	prodHosts := mcpGroupDescendantHosts("Prod", visGroups, byGroup)
	if len(prodHosts) != 4 {
		t.Fatalf("Prod descendants = %d, want 4", len(prodHosts))
	}
	visHosts := mcpVisibleHosts(visGroups, byGroup)
	if len(visHosts) != 6 {
		t.Fatalf("visible hosts = %d, want 6", len(visHosts))
	}

	// None selected.
	if st, sel, tot := mcpPickState(prodHosts, map[string]bool{}); st != pickNone || sel != 0 || tot != 4 {
		t.Fatalf("none: got (%v, %d, %d)", st, sel, tot)
	}
	// Partially selected: Prod/Web full, Prod partial, Cloud/EU none.
	selected := map[string]bool{"web1": true, "web2": true}
	if st, sel, tot := mcpPickState(mcpGroupDescendantHosts("Prod/Web", visGroups, byGroup), selected); st != pickFull || sel != 2 || tot != 2 {
		t.Fatalf("Prod/Web: got (%v, %d, %d)", st, sel, tot)
	}
	if st, sel, tot := mcpPickState(prodHosts, selected); st != pickSome || sel != 2 || tot != 4 {
		t.Fatalf("Prod partial: got (%v, %d, %d)", st, sel, tot)
	}
	if st, sel, tot := mcpPickState(mcpGroupDescendantHosts("Cloud", visGroups, byGroup), selected); st != pickNone || sel != 0 || tot != 1 {
		t.Fatalf("Cloud none: got (%v, %d, %d)", st, sel, tot)
	}
	// All Prod hosts selected.
	for _, h := range prodHosts {
		selected[h.ID] = true
	}
	if st, sel, tot := mcpPickState(prodHosts, selected); st != pickFull || sel != 4 || tot != 4 {
		t.Fatalf("Prod full: got (%v, %d, %d)", st, sel, tot)
	}
	// Overall still partial because eu1 and u1 are unchecked.
	if st, sel, tot := mcpPickState(visHosts, selected); st != pickSome || sel != 4 || tot != 6 {
		t.Fatalf("all partial: got (%v, %d, %d)", st, sel, tot)
	}
}

func TestMCPHostTreeToggleAndFilter(t *testing.T) {
	allHosts := []assets.Host{
		{ID: "web1", Name: "web-1", Group: "Prod/Web"},
		{ID: "web2", Name: "web-2", Group: "Prod/Web"},
		{ID: "db1", Name: "db-1", Group: "Prod/DB"},
		{ID: "dev1", Name: "dev-1", Group: "Dev"},
	}

	// Single toggle on adds host and prunes stale IDs.
	allowed := mcpToggleHost(allHosts, []string{"stale-id"}, "web1", true)
	if !slices.Equal(allowed, []string{"web1"}) {
		t.Fatalf("toggle on = %q, want [web1]", allowed)
	}

	// Group bulk toggle on adds remaining Prod hosts without losing prior choices.
	prodTargets := allHosts[:3]
	allowed = mcpToggleHosts(allHosts, allowed, prodTargets, true)
	if !slices.Equal(allowed, []string{"web1", "web2", "db1"}) {
		t.Fatalf("group toggle on = %q, want [web1 web2 db1]", allowed)
	}

	// Filtered select-all: searching for "dev" shows only dev1; toggling it on
	// keeps previously allowed Prod hosts intact.
	filtered := []assets.Host{allHosts[3]}
	allowed = mcpToggleHosts(allHosts, allowed, filtered, true)
	if !slices.Equal(allowed, []string{"web1", "web2", "db1", "dev1"}) {
		t.Fatalf("filtered select all = %q", allowed)
	}

	// Filtered deselect-all removes only matching visible hosts.
	allowed = mcpToggleHosts(allHosts, allowed, filtered, false)
	if !slices.Equal(allowed, []string{"web1", "web2", "db1"}) {
		t.Fatalf("filtered deselect = %q", allowed)
	}

	// Unchecking a single host updates accurately.
	allowed = mcpToggleHost(allHosts, allowed, "web2", false)
	if !slices.Equal(allowed, []string{"web1", "db1"}) {
		t.Fatalf("toggle off = %q", allowed)
	}

	// Clearing all visible hosts yields nil.
	allowed = mcpToggleHosts(allHosts, allowed, allHosts, false)
	if allowed != nil {
		t.Fatalf("clear all = %v, want nil", allowed)
	}
}

func TestMCPHostTreeCollapseState(t *testing.T) {
	a := &App{}

	// Nil map defaults to all open.
	keys := mcpGroupSectionKeys([]string{"Prod", "Prod/Web"}, true)
	if !slices.Equal(keys, []string{"g:Prod", "g:Prod/Web", "none"}) {
		t.Fatalf("section keys = %q", keys)
	}
	if !a.mcpGroupOpen("g:Prod") || !a.mcpAnyGroupOpen(keys) {
		t.Fatal("default groups should be open")
	}

	// Collapsing one group lazily allocates map and leaves others open.
	a.setMCPGroupOpen("g:Prod", false)
	if a.mcpGroupOpen("g:Prod") || !a.mcpGroupOpen("g:Prod/Web") || !a.mcpAnyGroupOpen(keys) {
		t.Fatalf("unexpected collapse state: %v", a.mcpTreeCollapsed)
	}

	// Collapse all, then expand all.
	a.setAllMCPGroupsOpen(keys, false)
	if a.mcpAnyGroupOpen(keys) {
		t.Fatalf("expected all collapsed: %v", a.mcpTreeCollapsed)
	}
	a.setAllMCPGroupsOpen(keys, true)
	if !a.mcpGroupOpen("g:Prod") || !a.mcpGroupOpen("none") || len(a.mcpTreeCollapsed) != 0 {
		t.Fatalf("expected all expanded and map clean: %v", a.mcpTreeCollapsed)
	}

	// Without groups, no collapsible section keys are emitted.
	if got := mcpGroupSectionKeys(nil, true); got != nil {
		t.Fatalf("no-group keys = %q, want nil", got)
	}
}

func TestMCPHostTreeStoreSearchAndSettings(t *testing.T) {
	a, _ := newTestApp(t)
	web := addGroupedHost(t, a, "web-prod", "Prod/Web")
	db := addGroupedHost(t, a, "db-prod", "Prod/DB")
	rdpHost, err := a.store.Add(assets.Host{Name: "win-box", Address: "10.0.0.9", Protocol: assets.ProtoRDP})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.AddGroup("EmptyGroup"); err != nil {
		t.Fatal(err)
	}

	// Sidebar collapse state stays independent of MCP tree collapse state.
	*a.section("g:Prod") = false
	if !a.mcpGroupOpen("g:Prod") {
		t.Fatal("sidebar collapse leaked into MCP tree")
	}

	// Unfiltered tree hides EmptyGroup and includes SSH + non-SSH hosts.
	_, rawGroups, byGroup := a.mcpTreeView.get(a.store, "")
	visGroups := mcpVisibleGroups(rawGroups, byGroup)
	if slices.Contains(visGroups, "EmptyGroup") {
		t.Fatalf("empty group should be omitted: %q", visGroups)
	}
	visHosts := mcpVisibleHosts(visGroups, byGroup)
	if len(visHosts) != 3 {
		t.Fatalf("visible hosts = %d, want 3", len(visHosts))
	}

	// Search filters tree to matching group + host only.
	_, qGroups, qByGroup := a.mcpTreeView.get(a.store, "web-prod")
	qVisGroups := mcpVisibleGroups(qGroups, qByGroup)
	qVisHosts := mcpVisibleHosts(qVisGroups, qByGroup)
	if !slices.Equal(qVisGroups, []string{"Prod", "Prod/Web"}) || len(qVisHosts) != 1 || qVisHosts[0].ID != web.ID {
		t.Fatalf("filtered tree = groups %q hosts %+v", qVisGroups, qVisHosts)
	}

	// Toggle selection via helpers and persist through ApplySettings.
	allHosts := a.store.List()
	s := a.Settings()
	s.MCPAllowlist = true
	s.MCPAllowedHosts = mcpToggleHosts(allHosts, []string{"deleted-host"}, []assets.Host{web, rdpHost}, true)
	if err := a.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	got := a.Settings()
	if !got.MCPAllowlist {
		t.Fatal("MCPAllowlist did not persist")
	}
	sel := mcpAllowedSet(a.store.List(), got.MCPAllowedHosts)
	if len(sel) != 2 || !sel[web.ID] || !sel[rdpHost.ID] || sel[db.ID] {
		t.Fatalf("persisted allowed hosts = %q (set %v)", got.MCPAllowedHosts, sel)
	}
}

func TestMCPAllowlistSettingsFlow(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1000, 900)
	web := addGroupedHost(t, a, "web-prod", "Prod/Web")
	db := addGroupedHost(t, a, "db-prod", "Prod/DB")
	loose := addGroupedHost(t, a, "loose-box", "")

	a.openSettings(prefAgents)
	frame(tt)
	if a.Settings().MCPAllowlist {
		t.Fatal("allowlist should be off by default")
	}

	clickAllowlistSwitch := func(want bool) {
		t.Helper()
		lbl := mustFind(t, tt, "Restrict to selected hosts")
		note := mustFind(t, tt, "Off by default: agents can access all saved hosts. Turn on to expose only the hosts checked below.")
		y := (lbl.Y + note.Y + note.H) / 2
		for x := float32(960); x > lbl.X+lbl.W; x -= 24 {
			tt.ClickAt(ui.Point{X: x, Y: y})
			frame(tt)
			if a.Settings().MCPAllowlist == want {
				return
			}
		}
		t.Fatalf("could not toggle allowlist switch to %v", want)
	}

	// Enable allowlist via the settings switch.
	clickAllowlistSwitch(true)
	if !a.Settings().MCPAllowlist || len(a.Settings().MCPAllowedHosts) != 0 {
		t.Fatalf("after enabling: allowlist=%v hosts=%q", a.Settings().MCPAllowlist, a.Settings().MCPAllowedHosts)
	}

	// Checking a host via its checkbox persists to settings.
	mustClick(t, tt, "Allow web-prod")
	frame(tt)
	if !slices.Equal(a.Settings().MCPAllowedHosts, []string{web.ID}) {
		t.Fatalf("after clicking web-prod: %q, want [%s]", a.Settings().MCPAllowedHosts, web.ID)
	}

	// Checking a parent group in mixed state checks all its descendant hosts.
	mustClick(t, tt, "Allow Prod")
	frame(tt)
	got := mcpAllowedSet(a.store.List(), a.Settings().MCPAllowedHosts)
	if len(got) != 2 || !got[web.ID] || !got[db.ID] || got[loose.ID] {
		t.Fatalf("after clicking Prod group: %q", a.Settings().MCPAllowedHosts)
	}

	// Checking Select All checks the remaining ungrouped host too.
	mustClick(t, tt, "Select All")
	frame(tt)
	got = mcpAllowedSet(a.store.List(), a.Settings().MCPAllowedHosts)
	if len(got) != 3 || !got[web.ID] || !got[db.ID] || !got[loose.ID] {
		t.Fatalf("after Select All: %q", a.Settings().MCPAllowedHosts)
	}

	// Deselect All clears the allowlist.
	mustClick(t, tt, "Deselect All")
	frame(tt)
	if len(a.Settings().MCPAllowedHosts) != 0 {
		t.Fatalf("after Deselect All: %q, want empty", a.Settings().MCPAllowedHosts)
	}

	// Disabling the switch turns allowlist off.
	clickAllowlistSwitch(false)
	if a.Settings().MCPAllowlist {
		t.Fatal("allowlist did not turn off")
	}
}
