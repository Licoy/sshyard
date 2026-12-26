package app

import (
	"testing"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestActionBarOverflow: a bar with room shows its actions and no More
// menu; a narrow one keeps the first, and the others run from its More
// menu, a disabled one staying disabled there.
func TestActionBarOverflow(t *testing.T) {
	a := &App{winState: testWin()}
	width := float32(400)
	var splits, finds, files int
	view := func() {
		c := ui.Current()
		m := locales.In(c.Locale())
		ui.Box().Style(s.Width(val(func() float32 { return width }))).Children(func() {
			row := ui.Row().Key("row").Style(s.Width(s.Fill), s.Gap(8))
			row.Children(func() {
				ui.Spacer()
				a.actionBar("test", func() float32 { return row.Size().Get().Width }, func() float32 { return 0 }, 8, func() []barAction {
					return []barAction{
						{Key: "find", Button: IconButton{Icon: icons.Search, Label: m.Find(), Size: Tiny}, Do: func() { finds++ }},
						{Key: "split", Button: IconButton{Icon: icons.SplitRight, Label: m.SplitRight(), Size: Tiny}, Do: func() { splits++ }},
						{Key: "files", Button: IconButton{Icon: icons.Folder, Label: m.OpenFilesHere(), Size: Tiny, Disabled: true}, Do: func() { files++ }},
					}
				}, nil, m)
			})
		})
	}
	tt := newTester(t, view, 500, 300)
	tt.SetLocale("en")
	frame(tt)
	frame(tt)
	if tt.HasText("More Actions") {
		t.Fatal("a wide bar shows More Actions")
	}
	mustClick(t, tt, "Split Right")
	if splits != 1 {
		t.Fatalf("%d splits", splits)
	}

	// Room for the first action and the More button only.
	width = 20 + 8 + 20
	frame(tt)
	frame(tt)
	mustClick(t, tt, "Find")
	if finds != 1 {
		t.Fatalf("%d finds", finds)
	}
	mustClick(t, tt, "More Actions")
	frame(tt)
	mustClick(t, tt, "Split Right")
	frame(tt)
	if splits != 2 {
		t.Fatalf("Split Right from the menu: %d splits", splits)
	}
	mustClick(t, tt, "More Actions")
	frame(tt)
	mustClick(t, tt, "Open Files for This Host")
	frame(tt)
	if files != 0 {
		t.Fatal("a disabled action ran from the menu")
	}
}
