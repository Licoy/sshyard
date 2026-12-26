package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Licoy/sshyard/internal/applock"
	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/keymap"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/rdp"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func TestDesktopClipboardFiles(t *testing.T) {
	dir := t.TempDir()
	want := []string{filepath.Join(dir, "a #1.txt"), filepath.Join(dir, "例.txt")}
	data, err := transfer.FileData(want...)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := data.Read(transfer.URIList)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []transfer.Format{transfer.URIList, transfer.FileList} {
		read := func(list string) ([]string, error) {
			return desktopFiles(transfer.New(transfer.NewItem(transfer.Bytes(f, []byte(list)))))
		}
		if got, err := read("# comment\r\n" + string(raw)); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s files = %q, %v", f, got, err)
		}
		if got, err := read("https://example.org/a"); err != nil || len(got) != 0 {
			t.Errorf("%s web link = %q, %v", f, got, err)
		}
		for _, list := range []string{"", "file:///bad%zz", "file://server/share", "file:relative", "file:///a?b",
			string(raw) + "\nhttps://example.org", string(raw) + "\nfile:///bad%zz",
			strings.Repeat("file:///a\n", rdp.MaxClipboardFiles+1)} {
			if got, err := read(list); !errors.Is(err, rdp.ErrFileClipboardSource) || got != nil {
				t.Errorf("%s accepted invalid or partial list %q", f, list)
			}
		}
	}
}

func desktopClipboardTest(t *testing.T) (*desktop, *window, *ui.Tester) {
	t.Helper()
	var svc *window
	tt := newTester(t, func() {
		c := ui.Current()
		svc = &window{c: c}
	}, 200, 100)
	frame(tt)
	data, err := transfer.FileData(filepath.Join(t.TempDir(), "test.txt"))
	if err != nil {
		t.Fatal(err)
	}
	tt.SetClipboardData(transfer.New(append(data.Items(), transfer.TextData("private path").Items()...)...))
	d := &desktop{clip: "old", s: rdp.New(rdp.Config{}, rdp.Options{})}
	t.Cleanup(d.s.Close)
	return d, svc, tt
}

func TestDesktopPasteText(t *testing.T) {
	d, svc, tt := desktopClipboardTest(t)
	a := &App{}
	defer runtime.KeepAlive(tt)
	d.focusChanged(true, true, svc)
	if d.clip != "old" || !a.pasteDesktop(d, svc) || d.clip != "old" || a.rdPaste != nil {
		t.Fatal("file paths offered as text or paste attempted while disconnected")
	}
	for _, plain := range []string{"file:///plain", "https://example.org/", "old"} {
		tt.SetClipboard(plain)
		if a.pasteDesktop(d, svc) || d.clip != plain {
			t.Errorf("ordinary text was intercepted or not offered: %q", plain)
		}
	}
	link, err := transfer.URLData("https://example.org/link")
	if err != nil {
		t.Fatal(err)
	}
	tt.SetClipboardData(link)
	if a.pasteDesktop(d, svc) || d.clip != "https://example.org/link" {
		t.Fatal("web URL interpreted as local files")
	}
	tt.SetClipboard("changed")
	d.focusChanged(false, true, svc)
	d.focusChanged(true, true, svc)
	if d.clip != "changed" {
		t.Fatal("focus no longer offers text")
	}
	d.h.RDP = &assets.RDPOptions{NoClipboard: true}
	tt.SetClipboard("do not share")
	if a.pasteDesktop(d, svc) || d.clip != "changed" || len(a.toasts) != 0 {
		t.Fatal("disabled clipboard shared text or took the remote paste key")
	}
}

func TestDesktopPasteInput(t *testing.T) {
	d, svc, tt := desktopClipboardTest(t)
	d.h.RDP = &assets.RDPOptions{NoClipboard: true}
	a := &App{}
	defer runtime.KeepAlive(tt) // Services holds a weak reference to the window
	for _, mods := range []ui.Modifiers{0, ui.Shift, ui.Ctrl | ui.Alt, ui.Shift | ui.Ctrl} {
		a.desktopInput(d, inputEvent{Kind: inputKeyDown, Key: ui.KeyV, Mods: mods, Code: ui.CodeKeyV}, svc)
	}
	rec := keymap.Combo{Mods: appMods | ui.Alt, Key: ui.KeyV}
	a.settings.Shortcuts = map[string]string{actQuickConnect: rec.String()}
	if a.desktopInput(d, inputEvent{Kind: inputKeyDown, Key: ui.KeyV, Mods: rec.Mods, Code: ui.CodeKeyV}, svc) || len(a.toasts) != 0 {
		t.Fatal("ordinary V or a recorded shortcut triggered file paste")
	}
	for _, ev := range []inputEvent{
		{Kind: inputKeyDown, Key: ui.KeyV, Mods: ui.Ctrl},
		{Kind: inputKeyDown, Key: ui.KeyInsert, Mods: ui.Shift},
	} {
		a.toasts = nil
		if !a.desktopInput(d, ev, svc) || d.pasteKey != ev.Key || len(a.toasts) != 1 {
			t.Fatal("disabled file paste did not consume the key and notify once")
		}
		ev.Repeat = true
		a.desktopInput(d, ev, svc)
		if !a.desktopInput(d, inputEvent{Kind: inputKeyUp, Key: ev.Key}, svc) ||
			d.pasteKey != ui.KeyUnknown || d.keyed || len(a.toasts) != 1 {
			t.Fatal("repeated file paste or forwarded unmatched key-up")
		}
	}
	for _, cmd := range []string{"paste", "pasteAndMatchStyle"} {
		d.winPending, a.toasts = true, nil
		if !a.desktopCommand(d, cmd, svc) || d.winPending || len(a.toasts) != 1 || a.rdPaste != nil {
			t.Fatalf("menu %s mishandled Command or disabled paste", cmd)
		}
	}
}

func TestDesktopPasteTarget(t *testing.T) {
	a := &App{}
	a.initWindows()
	w := a.NewWindow()
	a.focusWin = w
	d := &desktop{s: rdp.New(rdp.Config{}, rdp.Options{})}
	cn := &conn{id: 1, kind: layout.Desktop, rd: d}
	a.conns = map[int]*conn{1: cn}
	w.ws.Open(cn.item())
	p := &desktopPaste{w: w, d: d, s: d.s, connects: 2}
	st := rdp.Status{State: rdp.Connected, Connects: 2}
	if !a.desktopPasteTarget(p, st) {
		t.Fatal("rejected original secondary window")
	}
	w.fullScreenChanged(true, func(bool) { t.Fatal("unexpected fullscreen toggle") })
	w.enterDesktopScreen(cn.id)
	if !a.desktopPasteTarget(p, st) || a.desktopPasteTarget(p, rdp.Status{State: rdp.Connected, Connects: 3}) ||
		a.desktopPasteTarget(p, rdp.Status{State: rdp.Disconnected, Connects: 2}) {
		t.Fatal("failed to bind full-screen paste to the original connection")
	}
	a.focusWin = a.main
	if a.desktopPasteTarget(p, st) {
		t.Fatal("paste followed the user to another window")
	}
	a.focusWin = w
	w.ws.SplitFocused(layout.Row, layout.Item{ID: 2, Kind: layout.Terminal})
	w.focusReq = 0
	if a.desktopPasteTarget(p, st) {
		t.Fatal("paste followed the user to another pane")
	}
	w.ws.Close(2)
	d.s = rdp.New(rdp.Config{}, rdp.Options{})
	if a.desktopPasteTarget(p, st) {
		t.Fatal("paste survived session replacement with matching connection count")
	}
	d.s = p.s
	a.rdPaste = p
	a.lock.cfg.Method = applock.Password
	a.LockApp()
	if a.rdPaste != nil || a.desktopPasteTarget(p, st) {
		t.Fatal("lock left a file paste pending")
	}
}

// Only MyGo can deliver the modal's dismissal and hand back the
// keyboard. Check input dispatch without starting any remote session.
func TestDesktopPasteSheetInput(t *testing.T) {
	for _, event := range []string{"escape", "cancel", "inactive", "blur", "hidden", "click", "keyboard", "scroll"} {
		t.Run(event, func(t *testing.T) {
			a, m := &App{}, locales.In("en")
			d := &desktop{s: rdp.New(rdp.Config{}, rdp.Options{})}
			received, confirmed := 0, 0
			tt := newTester(t, func() {
				c := ui.Current()
				body := ui.Box().Focusable().AutoFocus()
				ui.Watch(body.Focused, func(has, _ bool) { d.focusChanged(has, false, &window{c: c}) })
				body.OnKey(func(ev ui.KeyEvent) bool {
					if ev.Key == ui.KeyA {
						received++
						return true
					}
					return false
				})
				on(func() *desktopPaste { return a.rdPaste }, func(p *desktopPaste) {
					if p != nil {
						a.desktopPasteSheet(m, p, func() {
							confirmed++
							p.sending = true
						})
					}
				})
			}, 800, 600)
			frame(tt)
			p := &desktopPaste{d: d}
			a.rdPaste = p
			frame(tt)
			for i := range rdp.MaxClipboardFiles {
				p.paths = append(p.paths, fmt.Sprintf("sample-%d.txt", i))
			}
			frame(tt)
			tt.Key(0, ui.KeyA)
			if a.rdPaste != p || received != 0 || !p.shown {
				t.Fatalf("pending %t, shown %t, desktop keys %d", a.rdPaste == p, p.shown, received)
			}
			want := desktopSheetEvent(t, tt, event)
			frame(tt)
			if confirmed != want || (a.rdPaste != nil) != (want == 1) || len(a.toasts) != 0 {
				t.Fatalf("confirmed %d times, want %d, pending %t", confirmed, want, a.rdPaste != nil)
			}
			a.cancelDesktopPaste()
			tt.SetWindowActive(true)
			tt.SetFocused(true)
			tt.SetWindowHidden(false)
			frame(tt)
			tt.Key(0, ui.KeyA)
			if received != 1 {
				t.Fatal("keyboard input did not return to desktop")
			}
		})
	}
}

func desktopSheetEvent(t *testing.T, tt *ui.Tester, event string) int {
	t.Helper()
	m := locales.In("en")
	switch event {
	case "escape":
		tt.Key(0, ui.KeyEscape)
	case "cancel":
		if err := tt.Click(m.Cancel()); err != nil {
			t.Fatal(err)
		}
	case "inactive":
		tt.SetWindowActive(false)
	case "blur":
		tt.SetFocused(false)
	case "hidden":
		tt.SetWindowHidden(true)
	case "keyboard":
		tt.Key(0, ui.KeyTab)
		tt.Key(0, ui.KeyEnter)
		return 1
	case "scroll":
		if err := tt.Click("sample-0.txt"); err != nil {
			t.Fatal(err)
		}
		tt.Scroll(ui.Point{X: 400, Y: 300}, 0, 160)
		fallthrough
	case "click":
		if err := tt.Click(m.Paste()); err != nil {
			t.Fatal(err)
		}
		return 1
	}
	return 0
}

func TestDesktopPasteErrorPrivacy(t *testing.T) {
	a, m := &App{}, locales.In("en")
	for _, err := range []error{rdp.ErrFileClipboardRejected, rdp.ErrFileClipboardUnavailable,
		rdp.ErrFileClipboardSource, errors.New("unexpected")} {
		a.toasts = nil
		a.desktopPasteError(fmt.Errorf("private path: %w", err))
		if len(a.toasts) != 1 {
			t.Fatal("missing paste error")
		}
		toast := a.toasts[0](m)
		if toast.Type != "error" || toast.Title == "" || strings.Contains(toast.Title+toast.Description, "private path") {
			t.Fatal("untranslated error or leaked file path")
		}
	}
}
