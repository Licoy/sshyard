package app

import (
	"slices"
	"strconv"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// barAction is an action of a bar that gives way to its width
// (actionBar): its IconButton while the bar has room for it, else an
// entry of the bar's More menu.
type barAction struct {
	Key    string
	Button IconButton
	// Do runs as it is clicked or chosen from the menu.
	Do func()
	// Show, when set, draws it in place of Button, as a spinner or a
	// button with a menu of its own: it stays in the bar and takes the
	// room it took last frame.
	Show func() ui.Element
}

// entry is the action as an entry of a More menu: its badge as a note,
// checked while it is on.
func (b barAction) entry() menuEntry {
	ic := b.Button.Icon
	if b.Button.Active && b.Button.On != nil {
		ic = b.Button.On
	}
	return menuEntry{Icon: ic, Label: b.Button.Label, InlineNote: b.Button.Badge, Checked: b.Button.Active,
		Disabled: b.Button.Disabled, Danger: b.Button.Danger, Do: b.Do}
}

// barFit is how many of the buttons, as wide as widths and gap apart,
// show in room, from the first, the others going into a More button as
// wide as more: all of them when they fit, else as many as fit beside
// it. menu keeps the More button even when all fit.
func barFit(widths []float32, gap, room, more float32, menu bool) int {
	if !menu {
		var total float32
		for i, w := range widths {
			if i > 0 {
				total += gap
			}
			total += w
		}
		if total <= room {
			return len(widths)
		}
	}
	used, k := more, 0
	for k < len(widths) && used+gap+widths[k] <= room {
		used += gap + widths[k]
		k++
	}
	return k
}

// actionBar draws acts gap apart, under key, unique in the app: as many
// as fit in a row w wide less reserve, what the row's other parts keep,
// and those that do not, from the last, as entries of a More menu after
// them, over menu's own entries (nil for none). While w is 0, before the
// row was laid out, all show.
func (a *App) actionBar(key string, w, reserve func() float32, gap float32, acts func() []barAction, menu func() []menuEntry, m locales.Messages) {
	if a.barWidths == nil {
		a.barWidths = map[string]float32{}
	}
	more := IconButton{Icon: icons.More, Label: m.MoreActions(), Size: Tiny}
	split := func() (shown, hidden []barAction) {
		all, room := acts(), w()-reserve()
		var widths []float32
		for _, b := range all {
			if b.Show != nil {
				room -= a.barWidths[key+"/"+b.Key] + gap
				continue
			}
			widths = append(widths, b.Button.width())
		}
		fit := len(widths)
		if w() > 0 {
			fit = barFit(widths, gap, room, more.width(), menu != nil)
		}
		for _, b := range all {
			if b.Show == nil {
				if fit--; fit < 0 {
					hidden = append(hidden, b)
					continue
				}
			}
			shown = append(shown, b)
		}
		return shown, hidden
	}
	now := func(k string) (barAction, bool) {
		all := acts()
		i := slices.IndexFunc(all, func(b barAction) bool { return b.Key == k })
		if i < 0 {
			return barAction{}, false
		}
		return all[i], true
	}
	show(func() bool { return len(acts()) > 0 || menu != nil }, func() {
		ui.Row().Key("bar:"+key).Style(s.NoShrink(true), s.Gap(gap), s.Align(s.Center)).Children(func() {
			each(func() []string {
				shown, _ := split()
				keys := make([]string, len(shown))
				for i, b := range shown {
					keys[i] = b.Key
				}
				return keys
			}, func(k string) string { return k }, func(k string) {
				first, _ := now(k)
				if first.Show != nil {
					el := first.Show()
					size := el.Size()
					ui.Watch(func() float32 { return size.Get().Width }, func(w, _ float32) {
						if a.barWidths[key+"/"+k] != w {
							a.barWidths[key+"/"+k] = w
							changes.Changed()
						}
					})
					return
				}
				liveIconButton(func() IconButton {
					if b, ok := now(k); ok {
						return b.Button
					}
					return first.Button
				}, func() {
					if b, ok := now(k); ok && b.Do != nil {
						b.Do()
					}
				})
			})
			show(func() bool { _, hidden := split(); return len(hidden) > 0 || menu != nil }, func() {
				a.menuButton("more:"+key, func() IconButton { return more }, func() []menuEntry {
					var es []menuEntry
					_, hidden := split()
					for _, b := range hidden {
						es = append(es, b.entry())
					}
					if menu != nil {
						if len(es) > 0 {
							es = append(es, menuSep)
						}
						es = append(es, menu()...)
					}
					return es
				})
			})
		})
	})
}

// paneTitleMin is the narrowest a pane header's title gives way to its
// actions.
const paneTitleMin = 96

// titleRoom is the room a pane header keeps for title: as wide as it is,
// up to paneTitleMin.
func titleRoom(title string) float32 {
	return min(textWidth(title, s.FontSize(theme.Footnote), s.FontWeight(600)), paneTitleMin)
}

// textWidth is how wide text is on one line in the look of attrs.
func textWidth(text string, attrs ...s.Attr) float32 {
	return ui.Current().ShapeText(text, s.Of(attrs...), 0).Width
}

// paneHead is the header row of pane cn, which drags it: lead, what the
// pane is, giving way to the actions down to leadMin wide and cut beyond;
// then the pane's actions, as many as fit (actionBar); then its close
// button, always there.
func (a *App) paneHead(cn *conn, m locales.Messages, lead func(), leadMin func() float32, acts func() []barAction, menu func() []menuEntry) ui.Element {
	row := ui.Row().Key("head").Style(s.Height(paneHeadHeight), s.NoShrink(true), s.Padding(0, 6, 0, 10), s.Gap(8), s.Align(s.Center)).
		Drag(dragSession{ID: cn.id}).Label(m.PaneActions())
	closeB := IconButton{Icon: icons.Close, Label: m.ClosePane(), Size: Tiny, Danger: true}
	size := row.Size()
	row.Children(func() {
		ui.Row().Key("lead").Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip), s.Gap(8), s.Align(s.Center)).Children(lead)
		a.actionBar("head:"+strconv.Itoa(cn.id), func() float32 { return size.Get().Width }, func() float32 { return 10 + 6 + leadMin() + 8 + 8 + closeB.width() }, 8, acts, menu, m)
		closeB.Show(func() { a.closeSoon(cn.id) })
	})
	a.tearPane(row, cn.id)
	return row
}
