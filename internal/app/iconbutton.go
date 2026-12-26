package app

import (
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// IconButton is the app's one icon-only button: every action shown as an
// icon (toolbar, tab, pane header, sidebar row, files toolbar) is one, and
// a text Button is kept only for the primary actions of a dialog or form.
// Label is required and localized: it is both the tooltip and the name
// assistive technology reads. The look follows the theme in use (light or
// dark): a circle, clear and muted at rest; a quiet tint of the brand
// accent (#1984FC) with the icon in the accent on hover, press and while
// Active, a little deeper on hover while Active; MyGo's focus ring in the
// accent's focus color from the keyboard.
type IconButton struct {
	Icon *icons.Icon
	// On is the icon while Active, as the "-fill" of a "-line" icon; nil
	// keeps Icon.
	On *icons.Icon
	// Label names the action, from the locale catalog.
	Label string
	// InstantTooltip shows a tip immediately on hover or keyboard focus.
	InstantTooltip bool
	// Active shows the button on: a toggle that is set, a view that shows.
	Active bool
	// Toggle reports Active to assistive technology as a toggle's state.
	Toggle bool
	// Disabled dims the button; it reports no clicks.
	Disabled bool
	// Danger tints the hover red, for a destructive action, and an
	// Active button red at rest, as Stop while a turn runs.
	Danger bool
	// Prominent keeps the accent (or danger tint) visible at rest.
	Prominent bool
	// Size is the icon's size; 0 is 16. Small is 14, for dense rows, Tiny
	// 12, for pane headers and the files toolbar.
	Size float32
	// Badge is a count shown on the button's corner, as transfers to go;
	// "" shows none. BadgeDanger draws it red, for failures.
	Badge       string
	BadgeDanger bool
	// Dot shows an accent dot when there is no count.
	Dot bool
}

// Small is the icon size of IconButtons in dense rows (tabs, sidebar
// rows), Tiny in the slimmest (pane headers, the files toolbar).
const (
	Small = 14
	Tiny  = 12
)

// metrics are the size of b's icon and the padding round it: 28 DIPs
// round for the 16 icon, 24 for the small one, 20 for the tiny one, a
// circle.
func (b IconButton) metrics() (size, pad float32) {
	size = b.Size
	if size == 0 {
		size = 16
	}
	switch {
	case size <= Tiny:
		return size, 4
	case size <= Small:
		return size, 5
	}
	return size, 6
}

// width is how wide b is.
func (b IconButton) width() float32 {
	size, pad := b.metrics()
	return size + 2*pad
}

// Show makes the button as b is now, which runs onClick when clicked. For
// a button whose look follows the app's state, use liveIconButton.
func (b IconButton) Show(onClick func()) ui.Element {
	return iconButtonOf(func() IconButton { return b }, onClick)
}

// liveIconButton is an IconButton whose icon, label, badge and states are
// what fn gives of the app's fields, followed as they change.
func liveIconButton(fn func() IconButton, onClick func()) ui.Element {
	return iconButtonOf(memo(fn), onClick)
}

// iconButton is the common case: an icon and its label.
func iconButton(ic *icons.Icon, label string, onClick func()) ui.Element {
	return IconButton{Icon: ic, Label: label}.Show(onClick)
}

// iconButtonOf makes the button. Size and InstantTooltip are what get
// gives as it is made; the rest follows it.
func iconButtonOf(get func() IconButton, onClick func()) ui.Element {
	th := windowTheme()
	first := ui.Untrack(get)
	size, pad := first.metrics()
	strong := float32(0.12)
	if th.Dark {
		strong = 0.22
	}
	hue := func(b IconButton) s.Color {
		if b.Danger {
			return th.Danger
		}
		return th.Accent
	}
	label := func() string { return get().Label }
	el := ui.ButtonBase().Label(label).Disabled(func() bool { return get().Disabled }).OnClick(onClick)
	if first.Toggle {
		el.Checked(func() bool { return get().Active })
	}
	el.Style(s.Padding(pad), s.Radius(theme.Capsule), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			b := get()
			h := hue(b)
			fg, rest, over := th.TextMuted, s.Transparent, h.Alpha(strong)
			if b.Prominent {
				fg = h
			}
			if b.Active && !b.Disabled {
				fg, rest, over = h, h.Alpha(strong), h.Alpha(strong*1.4)
			}
			return s.Of(s.TextColor(fg), s.Background(rest),
				s.Hover(s.Background(over), s.TextColor(h)),
				s.Pressed(s.Background(h.Alpha(strong*1.8)), s.TextColor(h)),
				s.Disabled(s.Opacity(0.4), s.Cursor(s.CursorDefault)))
		}))
	el.Children(func() {
		ui.Icon(func() *ui.SVG {
			b := get()
			if b.Active && b.On != nil {
				return b.On.SVG
			}
			return b.Icon.SVG
		}).Style(s.Width(size), s.Height(size))
		ui.Show(func() bool { return get().Badge != "" }, func() {
			ui.Box().Style(s.Position(s.Absolute), s.Top(-4), s.Right(-5), s.Height(15), s.MinWidth(15), s.Padding(0, 4),
				s.Radius(theme.Capsule), s.Align(s.Center), s.Justify(s.Center),
				s.Background(func() s.Color {
					if get().BadgeDanger {
						return th.Danger
					}
					return th.Accent
				})).Children(func() {
				ui.Text(func() string { return get().Badge }).Style(s.FontSize(theme.Caption), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
			})
		}, func() {
			ui.Show(func() bool { return get().Dot }, func() {
				ui.Box().Style(s.Position(s.Absolute), s.Top(theme.Space(0.25)), s.Right(theme.Space(0.25)),
					s.Width(theme.Space(1.5)), s.Height(theme.Space(1.5)), s.Radius(theme.Capsule), s.Background(th.Accent))
			})
		})
	})
	if first.InstantTooltip {
		instantIconTooltip(el, label)
	} else {
		el.Tooltip(label)
	}
	return el
}
