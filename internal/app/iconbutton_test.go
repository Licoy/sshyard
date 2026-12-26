package app

import (
	"testing"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestIconButton(t *testing.T) {
	var clicks, disabledClicks int
	view := func() {
		c := ui.Current()
		m := locales.In(c.Locale())
		ui.Row().Style(s.Padding(40), s.Gap(8)).Children(func() {
			IconButton{Icon: icons.SplitRight, Label: m.SplitRight()}.Show(func() {
				clicks++
			})
			IconButton{Icon: icons.Delete, Label: m.DeleteHost(), Disabled: true}.Show(func() {
				disabledClicks++
			})
		})
	}
	tt := newTester(t, view, 400, 200)
	tt.SetLocale("en")
	frame(tt)
	if err := tt.Click("Split Right"); err != nil {
		t.Fatal(err)
	}
	if clicks != 1 {
		t.Errorf("%d clicks", clicks)
	}
	tt.Click("Delete Host")
	if disabledClicks != 0 {
		t.Error("a disabled IconButton reported a click")
	}
}
