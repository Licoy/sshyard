package app

import (
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The app's own building blocks over MyGo's native elements, after the
// design language in AGENTS.md: capsules for controls, rounded cards with
// hairlines for groups, tiles for identity.

// toolbarHeight is the height of the unified title and toolbar band.
const toolbarHeight = 40

// bandHeight is the toolbar band's height, at least what the window
// controls take. Read it in a binding, which follows it.
func bandHeight() float32 {
	return max(ui.Current().TitleBar().Get().Height, toolbarHeight)
}

// canvasAlpha and paneAlpha are how much of their fill the canvas of the
// content and the panes on it keep over the window's material when the
// content is translucent: the canvas lets most of it through, the panes,
// whose text must read, less.
const (
	canvasAlpha = 0.35
	paneAlpha   = 0.6
)

// contentFill is col, a fill of the content, as it shows: lightened to
// alpha over the window's material while the content is translucent.
func (a *App) contentFill(col style.Color, alpha float32) style.Color {
	if a.hasBackground() {
		if alpha == canvasAlpha {
			return style.Transparent
		}
		return a.backgroundContentFill(col)
	}
	if !a.clearContent {
		return col
	}
	return col.Alpha(alpha)
}

// tile is a rounded square of tint holding a white icon, like the macOS
// sidebar's colored icons.
func tile(ic *icons.Icon, tint style.Color, size float32) ui.Element {
	return ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Radius(size*0.28), style.Background(tint), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Icon(ic.SVG).Style(style.Width(size*0.58), style.Height(size*0.58), style.TextColor(style.Hex("#FFFFFF")))
	})
}

// softTile is a tile tinted lightly with the icon in the tint, for rows
// that are not chosen.
func softTile(ic *icons.Icon, tint style.Color, size float32) ui.Element {
	return ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Radius(size*0.28), style.Background(tint.Alpha(0.15)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Icon(ic.SVG).Style(style.Width(size*0.58), style.Height(size*0.58), style.TextColor(tint))
	})
}

// glyph is an icon alone in one color, in the space a tile of that size
// takes.
func glyph(ic *icons.Icon, col style.Color, size float32) ui.Element {
	return ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Icon(ic.SVG).Style(style.Width(size*0.82), style.Height(size*0.82), style.TextColor(col))
	})
}

// dot is a status dot.
func dot(col style.Color) ui.Element {
	return ui.Box().Style(style.Width(7), style.Height(7), style.NoShrink(true), style.Radius(3.5), style.Background(col))
}

// card is a rounded inset card on the canvas: a group of settings, a
// pane. Its children go in fn.
func card(tok theme.Tokens) ui.Element {
	el := ui.Column().Style(style.Radius(theme.RadiusCard), style.Background(tok.Inset), style.BorderWidth(1), style.BorderColor(tok.Line))
	return tok.Card.On(el)
}

// pill is a capsule text button: quiet (a tint of the text) or primary
// (the accent), for the actions of a dialog or a form. It runs onClick
// when clicked while enabled; label and disabled are values, or functions
// of the app's fields, which it follows.
func pill[L textValue, V boolValue](label L, primary, danger bool, disabled V, onClick func()) ui.Element {
	tok := currentTokens()
	fg, rest, over, press := tok.Text, tok.Fill, tok.Text.Alpha(0.10), tok.Text.Alpha(0.14)
	switch {
	case primary:
		fg, rest, over, press = tok.AccentText, tok.Accent, tok.AccentHover, tok.AccentPressed
	case danger:
		fg = tok.Danger
	}
	return ui.ButtonBase().Label(followText(label)).Disabled(follow(disabled)).OnClick(onClick).
		Style(style.Padding(6, 14), style.Radius(theme.Capsule), style.Align(style.Center), style.Justify(style.Center), style.MinWidth(72),
			style.Background(rest), style.Cursor(style.CursorPointer),
			style.Hover(style.Background(over)), style.Pressed(style.Background(press)),
			style.Disabled(style.Background(rest), style.Opacity(0.45), style.Cursor(style.CursorDefault))).
		Children(func() {
			ui.Text(followText(label)).Style(style.FontSize(theme.Body), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true))
		})
}

// windowTheme is the theme in use, read once: a view reads it as it is
// made, and the window makes its views anew as the theme changes.
func windowTheme() *ui.Theme { return ui.Untrack(ui.Current().Theme) }

// currentTokens are the tokens of the theme in use, read once as
// windowTheme is.
func currentTokens() theme.Tokens {
	if windowTheme().Dark {
		return theme.DarkTokens()
	}
	return theme.LightTokens()
}

// sheetTitle is the title of a dialog or sheet.
func sheetTitle(s string) {
	ui.Text(s).Style(style.FontSize(theme.Title2), style.FontWeight(600))
}

// sheet styles the panel of a dialog as a sheet: the larger radius, a
// hairline and a lifted shadow.
func sheet(el ui.Element, tok theme.Tokens) ui.Element {
	return el.Style(style.Radius(theme.RadiusSheet), style.Background(tok.Inset), style.BorderWidth(1), style.BorderColor(tok.GlassEdge),
		style.Padding(theme.Space(6)), tok.Lift.Attr())
}

// modal shows a sheet over the dimmed window while *open, whose panel fn
// styles and fills. A click beside it closes it.
func modal(open *bool, fn func(panel ui.Element)) { modalOf(open, false, fn) }

// stickyModal is modal for a sheet holding typing or choices worth
// keeping: a click on the dimmed window around it, easily a slip, leaves
// it open, while Escape and its own buttons still close it.
func stickyModal(open *bool, fn func(panel ui.Element)) { modalOf(open, true, fn) }

func modalOf(open *bool, sticky bool, fn func(panel ui.Element)) {
	c := ui.Current()
	t := windowTheme()
	size := c.Size()
	shown, run := bind(open), here()
	ui.DialogBase(shown, func(back, panel ui.Element) {
		back.Style(style.Background(style.RGBA(0, 0, 0, 0.4)))
		if sticky {
			// Taking the press, it is not outside the dialog.
			back.OnPress(func(bool) {}).KeepFocus()
		}
		panel.Style(style.Padding(t.Space(5)), style.Gap(t.Space(3)), style.Radius(t.Space(2.5)), style.Background(t.Background),
			style.MaxWidth(func() style.Length { return style.Px(size.Get().Width - t.Space(10)) }),
			style.MaxHeight(func() style.Length { return style.Px(size.Get().Height - t.Space(10)) }),
			style.Shadow(style.BoxShadow{Y: 10, Blur: 30, Color: style.RGBA(0, 0, 0, 0.3)}))
		run(func() {
			if a := view.a; a != nil {
				a.observe(panel)
			}
			fn(panel)
		})
	})
}

// scrollGutter is the room a vertical Scroll keeps at its end for its
// scroll bar, which MyGo draws over the content (the theme's 8 DIPs, 3 in
// from the edge) and some space before it: the bar never covers or
// crowds a field's border, a pill or a row's trailing button. In a sheet
// it sits about midway between the content and the sheet's edge.
var scrollGutter = theme.Space(4.5)

// sheetScroll lets a vertical Scroll reach scrollGutter into the padding
// of the column holding it, as a sheet's, and keeps its scroll bar there:
// the content stays as wide as the column, in line with the title and the
// buttons. The column must have that much padding at its end.
func sheetScroll(el ui.Element) ui.Element {
	return el.Style(style.AlignSelf(style.Stretch), style.MarginEnd(-scrollGutter), style.PaddingEnd(scrollGutter))
}

// gutterScroll keeps the content of a vertical Scroll with no padding to
// spare, as a menu's, clear of its scroll bar while its content overflows.
func gutterScroll(el ui.Element) ui.Element {
	st := ui.NewScrollState()
	return el.TrackScroll(st).Style(style.PaddingEnd(func() float32 {
		if st.MaxY() > 0 {
			return scrollGutter
		}
		return 0
	}))
}

// focusHold keeps the keyboard on a dialog's first field for a moment
// after the dialog opens (or shows a new error), whatever else claims the
// focus as the overlay settles: the field that had it, the window coming
// to the front. AutoFocus alone acts only in the frame the field is born,
// which may come before the window is ready for keys; the password prompt
// then took no typing until it was clicked.
type focusHold struct {
	key   any
	until time.Time
}

const focusHoldFor = 600 * time.Millisecond

// release ends the hold of key, which is new again after it.
func (h *focusHold) release(key any) {
	if h.key == key {
		h.key = nil
	}
}

// apply focuses in, just made, and again as something else takes the
// focus within focusHoldFor of key being new, unless another key does.
func (h *focusHold) apply(key any, in ui.Element) {
	c := ui.Current()
	now := c.Now()
	if key != h.key {
		h.key, h.until = key, now.Add(focusHoldFor)
	}
	if !now.Before(h.until) {
		return
	}
	in.AutoFocus()
	until := h.until
	var again func()
	again = func() {
		if h.key != key || !in.Valid() || !c.Now().Before(until) {
			return
		}
		if !in.Focused() {
			in.Focus()
		}
		c.After(50*time.Millisecond, again)
	}
	c.After(50*time.Millisecond, again)
}
