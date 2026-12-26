package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/egoist/mygo/ui"
)

// menuTester shows two menu buttons and a box with a context menu, with
// the input of each event telling the views of changes as the window does.
func menuTester(t *testing.T) (*App, *ui.Tester, *[]string) {
	t.Helper()
	a := &App{winState: &winState{}}
	var did []string
	do := func(s string) func() { return func() { did = append(did, s) } }
	hosts, q := []string{"alpha", "beta"}, ""
	tt := newTester(t, func() {
		c := ui.Current()
		c.Root().ObserveInput(func(ui.InputEvent) { c.Post(changes.Changed) })
		a.in(a.winState, func() {
			a.menuButton("one", func() IconButton { return IconButton{Icon: icons.Add, Label: "One"} }, func() []menuEntry {
				return []menuEntry{{Label: "First", Do: do("first")}, {Label: "Off", Disabled: true, Do: do("off")}, menuSep, {Label: "Last", Do: do("last")},
					{Label: "More", Sub: []menuEntry{{Label: "Inner", Do: do("inner")}}}}
			})
			a.menuButton("two", func() IconButton { return IconButton{Icon: icons.Add, Label: "Two"} }, func() []menuEntry {
				es := []menuEntry{{Search: &q, Label: "Find", Do: do("search")}}
				for _, h := range hosts {
					if strings.Contains(h, q) {
						es = append(es, menuEntry{Label: h, Do: do(h)})
					}
				}
				return es
			})
			a.contextMenu(ui.Box().Label("area").Children(func() { ui.Text("area") }), func() []menuEntry {
				return []menuEntry{{Label: "Copy", Do: do("copy")}}
			})
		})
	}, 700, 500)
	frame(tt)
	return a, tt, &did
}

func TestMenuKeyboardAndToggle(t *testing.T) {
	a, tt, did := menuTester(t)
	mustClick(t, tt, "One")
	frame(tt)
	if a.menu.key != "one" || !tt.HasText("First") {
		t.Fatalf("not open: %q %q", a.menu.key, tt.Texts())
	}
	tt.Key(0, ui.KeyDown)
	frame(tt)
	tt.Key(0, ui.KeyDown)
	frame(tt)
	tt.Key(0, ui.KeyEnter)
	frame(tt)
	if a.menu.key != "" || len(*did) != 1 || (*did)[0] == "off" {
		t.Fatalf("keyboard chose %q, open %q", *did, a.menu.key)
	}
	mustClick(t, tt, "One")
	tt.Key(0, ui.KeyEscape)
	frame(tt)
	if a.menu.key != "" {
		t.Fatal("Escape left it open")
	}
}

func TestMenuOneAtATimeAndFromCode(t *testing.T) {
	a, tt, _ := menuTester(t)
	a.menu = dropMenu{key: "one"}
	changes.Changed()
	frame(tt)
	if !tt.HasText("First") {
		t.Fatal("code did not open it")
	}
	a.menu = dropMenu{key: "two"}
	changes.Changed()
	frame(tt)
	if tt.HasText("First") || !tt.HasText("alpha") || a.menu.key != "two" {
		t.Fatalf("menus: %q %q", a.menu.key, tt.Texts())
	}
}

func TestMenuSearchKeepsField(t *testing.T) {
	_, tt, did := menuTester(t)
	mustClick(t, tt, "Two")
	frame(tt)
	tt.Type("b")
	frame(tt)
	tt.Type("e")
	frame(tt)
	if tt.HasText("alpha") || !tt.HasText("beta") {
		t.Fatalf("not filtered: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	frame(tt)
	if !slices.Equal(*did, []string{"search"}) {
		t.Fatalf("did %q", *did)
	}
}

func TestSubmenuAndContextMenu(t *testing.T) {
	a, tt, did := menuTester(t)
	mustClick(t, tt, "One")
	frame(tt)
	mustClick(t, tt, "More")
	frame(tt)
	mustClick(t, tt, "Inner")
	frame(tt)
	if err := tt.RightClick("area"); err != nil {
		t.Fatal(err)
	}
	frame(tt)
	if got := menuOf(a); !slices.Equal(got, []string{"Copy"}) {
		t.Fatalf("context menu %q", got)
	}
	mustClick(t, tt, "Copy")
	frame(tt)
	if !slices.Equal(*did, []string{"inner", "copy"}) || a.menu.key != "" || menuOf(a) != nil {
		t.Fatalf("did %q, open %q", *did, a.menu.key)
	}
	for _, bad := range [][]string{tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects()} {
		if len(bad) > 0 {
			t.Errorf("reported: %v", bad)
		}
	}
}
