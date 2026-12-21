package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

func TestJumpPickSameNameByID(t *testing.T) {
	a, tt, _ := hostJumpTestEditor(t, true, 0)
	m := locales.In("en")
	addGroupedHost(t, a, "hop", "Prod/Web")
	addGroupedHost(t, a, "hop", "Test/Web")
	if _, err := a.store.Add(assets.Host{Name: "zz", Protocol: assets.ProtoTelnet, Address: "switch"}); err != nil {
		t.Fatal(err)
	}
	hosts := a.store.Search("hop")
	tt.Frame()
	// The popup handles the choice between builds. End picks the second
	// hop, then the first, excluding the target and the Telnet host.
	want := []string{hosts[1].ID, hosts[0].ID}
	for i := range want {
		mustClick(t, tt, m.AddJumpHost())
		tt.Key(0, ui.KeyEnd)
		tt.Key(0, ui.KeyEnter)
		if got := a.form.jumps; !slices.Equal(got, want[:i+1]) {
			t.Fatalf("jump draft = %v, want %v", got, want[:i+1])
		}
	}
	if !a.SaveForm(m) {
		t.Fatal(a.form.err)
	}
	if got, ok := a.store.Get(a.selected); !ok || !slices.Equal(got.JumpChain, want) {
		t.Fatalf("saved jump chain = %v, want %v", got.JumpChain, want)
	}
}

func TestForwardPreservesSameNameHost(t *testing.T) {
	a, _ := newTestApp(t)
	m := locales.In("en")
	addGroupedHost(t, a, "hop", "")
	addGroupedHost(t, a, "hop", "")
	second := a.store.List()[1]
	fw, err := a.store.SaveForward(assets.Forward{HostID: second.ID, Kind: assets.ForwardDynamic, ListenPort: 1080})
	if err != nil {
		t.Fatal(err)
	}
	a.openFwdForm(m, &fw, "")
	a.fwdForm.name = "renamed"
	if !a.SaveFwdForm(m) {
		t.Fatal(a.fwdForm.err)
	}
	if got, ok := a.store.Forward(fw.ID); !ok || got.HostID != second.ID || got.Name != "renamed" {
		t.Fatalf("saved forward = %+v, want host %q", got, second.ID)
	}
}

func TestForwardPickSameNameByID(t *testing.T) {
	a, _ := newTestApp(t)
	m := locales.In("en")
	addGroupedHost(t, a, "hop", "Prod/Web")
	addGroupedHost(t, a, "hop", "Prod/Web")
	hosts := a.store.List()
	a.openFwdForm(m, nil, hosts[0].ID)
	tt := ui.NewTester(func(c *ui.Context) { a.fwdView(c, m) }, 900, 760)
	tt.Frame()
	mustClick(t, tt, a.hostLabel(hosts[0].ID))
	mustClick(t, tt, a.hostLabel(hosts[1].ID))
	if got := a.fwdForm.hostID; got != hosts[1].ID {
		t.Fatalf("picked %q, want %q", got, hosts[1].ID)
	}
	if err := a.store.SetGroup(hosts[1].ID, "New/Web"); err != nil {
		t.Fatal(err)
	}
	a.fwdForm.listenPort, a.fwdForm.targetPort = "8080", "80"
	if !a.SaveFwdForm(m) {
		t.Fatal(a.fwdForm.err)
	}
	if got := a.store.Forwards(); len(got) != 1 || got[0].HostID != hosts[1].ID {
		t.Fatalf("saved forwards = %+v, want host %q", got, hosts[1].ID)
	}
}

func TestHostChoicesDisambiguateAfterMasking(t *testing.T) {
	a, _ := newTestApp(t)
	for _, addr := range []string{"10.0.1.1", "10.0.2.1"} {
		if _, err := a.store.Add(assets.Host{Name: "hop", Group: "Prod/Web", Address: addr, User: "u"}); err != nil {
			t.Fatal(err)
		}
	}
	names, ids := a.hostChoices()
	for _, h := range a.store.List() {
		if got := names[h.ID]; !strings.Contains(got, h.Group) || !strings.Contains(got, h.Target()) {
			t.Fatalf("choice %q missing group or target", got)
		}
	}
	a.settings.Privacy = true
	masked, after := a.hostChoices()
	if !slices.Equal(ids, after) || len(ids) != 2 || masked[ids[0]] == masked[ids[1]] {
		t.Fatalf("masked choices = %v for IDs %v, want distinct choices for %v", masked, after, ids)
	}
	for _, label := range masked {
		if strings.Contains(label, "10.0.") {
			t.Fatalf("unmasked choice %q", label)
		}
	}
}

func TestFlatHostChoicesFollowGroupChanges(t *testing.T) {
	a, _ := newTestApp(t)
	m := locales.In("en")
	addGroupedHost(t, a, "hop", "Test/Web")
	prod := addGroupedHost(t, a, "hop", "Prod/Web")
	check := func(group string) {
		t.Helper()
		a.newTabQuery = group
		want := group + " / hop"
		if got := menuLabels(a.newTabEntries(nil, m)); len(got) != 3 || got[2] != want {
			t.Fatalf("new tab choices for %q = %q", group, got)
		}
		got := paletteMatches(a.paletteItems(m, theme.Tokens{}), group+" hop")
		if len(got) != 1 || got[0].key != "host:"+prod.ID || got[0].title != want {
			t.Fatalf("palette matches for %q = %+v", group, got)
		}
	}
	check("Prod/Web")
	if err := a.store.SetGroup(prod.ID, "Backup/Web"); err != nil {
		t.Fatal(err)
	}
	check("Backup/Web")
}
