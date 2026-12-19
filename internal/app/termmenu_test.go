package app

import (
	"testing"

	"github.com/Licoy/sshyard/internal/layout"
)

func TestTerminalMenuPasteInput(t *testing.T) {
	for _, choice := range []string{"single", "Paste", "Cancel"} {
		t.Run(choice, func(t *testing.T) {
			a, tt, cs, shells := broadcastPair(t)
			a.ws.Activate(cs[1].id)
			a.focusReq = cs[1].id
			tt.SetClipboard("one")
			if choice != "single" {
				a.ToggleTool(layout.Broadcast)
				a.bc.live = true
				tt.SetClipboard("one\ntwo")
			}
			tt.Frame()
			tt.Frame()
			if err := tt.RightClick("Terminal a"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if err := tt.Click("Paste"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if choice == "single" {
				readExactly(t, tt, shells[0], "\x1b[200~one\x1b[201~")
			} else {
				if !a.bc.pasteAsk || shells[0].take()+shells[1].take() != "" {
					t.Fatal("multiline paste did not wait for confirmation")
				}
				if err := tt.Click(choice); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if choice == "Paste" {
					readExactly(t, tt, shells[0], "\x1b[200~one\rtwo\x1b[201~")
					readExactly(t, tt, shells[1], "one\rtwo")
				}
				a.bc.live = false
			}
			tt.Type("next")
			readExactly(t, tt, shells[0], "next")
			if a.focused() != cs[0] || shells[1].take() != "" {
				t.Fatal("input went to the previous pane")
			}
		})
	}
}
