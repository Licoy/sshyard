package app

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/aibrands"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// menuEntry is an entry of a menu, the same in the app's drop-down menus
// (menuButton) and context menus (contextMenu), drawn with its icon.
type menuEntry struct {
	Icon *icons.Icon
	// Image keeps a content icon's original colors; DarkImage is its dark-theme variant.
	Image, DarkImage ui.ImageSource
	// Lead, when set, builds what shows in place of the icon, 16 DIPs
	// square, as a host's tile.
	Lead  func()
	Label string
	// Mods and Key are the shortcut shown beside it; Key 0 shows none.
	Mods ui.Modifiers
	Key  ui.Key
	// Note is a line below the label that says more of it; "" for none.
	Note       string
	InlineNote string
	// Tint colors its icon; zero is the muted text color.
	Tint s.Color
	// Swatch, the name of a theme tint (theme.TintNames), shows a dot of
	// it in place of the icon.
	Swatch string
	// Checked marks the entry with a check, Danger tints it red.
	Disabled, Checked, Danger bool
	// Sep makes the entry a separator.
	Sep bool
	// Sub are the entries of its submenu, nil for none.
	Sub []menuEntry
	// SubWidth is the narrowest that submenu grows to; 0 for menuWidth.
	SubWidth float32
	// Search, when set, makes the entry a search field editing it, Label
	// its placeholder; it takes the keyboard as the menu opens and Do runs
	// on Enter.
	Search *string
	// Do runs as the entry is chosen.
	Do func()
}

// menuSep is a separator between entries.
var menuSep = menuEntry{Sep: true}

// menuWidth is the narrowest a drop-down menu is, menuMaxWidth the widest
// a context menu grows to; menuHeight the most it grows to before it
// scrolls.
const (
	menuWidth    = 200
	menuMaxWidth = 420
	menuHeight   = 480
)

// dropMenu is the drop-down menu open, at most one in a window: the key
// of its button, or "" for none. Code away from the button opens and
// closes it through App.menu too.
type dropMenu struct{ key string }

// ctxMenuKey starts the key of the menu open while it is a context menu.
const ctxMenuKey = "\x00context"

// menuOpen is a signal of whether the menu under key is the one open,
// which opens and closes it.
func (a *App) menuOpen(key string) *ui.Signal[bool] {
	return bindTo(func() bool { return a.menu.key == key }, func(open bool) {
		a.menu = dropMenu{}
		if open {
			a.menu.key = key
		}
	})
}

// ctxMenu is the context menu open: its entries, and what closes it.
type ctxMenu struct {
	entries func() []menuEntry
	close   func()
}

// ctxMenus numbers the elements with a context menu, for their keys.
var ctxMenus int

// contextMenu gives el a context menu drawn as the app's drop-down menus
// are, an icon on each entry, in place of one of the system's: it opens
// where el is right-clicked (the innermost element with one gets the
// click), or at el on the menu key or Shift+F10 while the focus is in it.
// entries runs as it opens and while it shows. It opens only when each
// of allow does, if given.
func (a *App) contextMenu(el ui.Element, entries func() []menuEntry, allow ...func() bool) {
	ctxMenus++
	open := a.menuOpen(ctxMenuKey + strconv.Itoa(ctxMenus))
	if len(allow) > 0 {
		ui.Watch(open.Get, func(on, _ bool) {
			if on && slices.ContainsFunc(allow, func(ok func() bool) bool { return !ok() }) {
				open.Set(false)
			}
		})
	}
	parts := ui.ContextMenuBase(el, open)
	parts.Popup(part2(func(panel ui.Element) {
		panel.Style(s.MaxWidth(menuMaxWidth))
		a.ctx = ctxMenu{entries: entries, close: parts.Close}
		ui.OnCleanup(func() { a.ctx = ctxMenu{} })
		a.menuPanel(parts, panel, entries, menuLayout{})
	}))
}

// contextOpen reports whether a context menu shows.
func (a *App) contextOpen() bool { return strings.HasPrefix(a.menu.key, ctxMenuKey) }

// menuLabels are the labels of entries, "-" for separators, as a test
// reads a menu.
func menuLabels(entries []menuEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Sep {
			out = append(out, "-")
		} else {
			out = append(out, e.Label)
		}
	}
	return out
}

// menuButton is the button b gives, opening a drop-down menu of entries
// below it, under key, which is unique in the window: the app's own, drawn
// as its popovers are, an icon on each entry. entries runs only while it
// shows.
func (a *App) menuButton(key string, b func() IconButton, entries func() []menuEntry, options ...menuLayout) ui.Element {
	return a.dropDown(key, liveIconButton(func() IconButton {
		b := b()
		b.Active = b.Active || a.menu.key == key
		return b
	}, nil), entries, options...)
}

// menuChip is the chip ch gives, opening a drop-down menu of entries below
// it, under key, as menuButton is an IconButton: for a choice that shows
// what is chosen.
func (a *App) menuChip(key string, ch func() chip, entries func() []menuEntry) ui.Element {
	el := showChip(func() chip {
		c := ch()
		c.open = a.menu.key == key
		return c
	})
	first := ui.Untrack(val(ch))
	return a.dropDown(key, el, entries, menuLayout{compact: first.CompactMenu, fit: first.FitMenu})
}

// dropDown makes el, a button under key, open a drop-down menu of entries
// below it while it is not disabled.
func (a *App) dropDown(key string, el ui.Element, entries func() []menuEntry, options ...menuLayout) ui.Element {
	var layout menuLayout
	if len(options) > 0 {
		layout = options[0]
	}
	parts := el.MenuBase(a.menuOpen(key))
	parts.Popup(part2(func(panel ui.Element) {
		if layout.fit {
			layout.maxHeight = menuHeightAt(el.Bounds())
		}
		a.menuPanel(parts, panel, entries, layout)
	}), ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 4})
	return el
}

// part2 is part for a func given an element.
func part2(fn func(ui.Element)) func(ui.Element) {
	run := here()
	return func(el ui.Element) {
		run(func() {
			if a := view.a; a != nil {
				a.observe(el)
			}
			fn(el)
		})
	}
}

type menuLayout struct {
	compact   bool
	maxHeight float32
	// fit limits the height to the room above or below the button.
	fit bool
	// width is the narrowest the panel grows to; 0 for menuWidth.
	width float32
}

// menuHeightAt reserves the popover gap, window margin and panel insets
// on the roomier side of the anchor, without changing other menus.
func menuHeightAt(anchor ui.Rect) float32 {
	height := ui.Untrack(ui.Current().Size().Get).Height
	return min(menuHeight, max(1, max(anchor.Y, height-anchor.Y-anchor.H)-theme.Space(5)))
}

// menuShape is what the rows of a menu are made of but for the funcs they
// run: they are made anew only as it changes, so that the arrows keep the
// row they are on.
func menuShape(entries []menuEntry) string {
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "%p|%t|%q|%d|%d|%q|%q|%v|%q|%t%t%t%t%t|%g(%s)\n", e.Icon, e.Lead != nil, e.Label, e.Mods, e.Key, e.Note, e.InlineNote,
			e.Tint, e.Swatch, e.Disabled, e.Checked, e.Danger, e.Sep, e.Search != nil, e.SubWidth, menuShape(e.Sub))
	}
	return b.String()
}

// menuPanel lays out the panel of a menu with its entries.
func (a *App) menuPanel(parts *ui.MenuParts, panel ui.Element, entries func() []menuEntry, layout menuLayout) {
	tok := currentTokens()
	now := ui.Untrack(val(entries))
	compact := layout.compact
	for _, e := range now {
		if e.Icon != nil || e.Image != nil || e.Lead != nil || e.Swatch != "" || e.Note != "" {
			compact = false // Illustrated or multi-line menus retain their icon column.
		}
	}
	width, height := float32(menuWidth), float32(menuHeight)
	if layout.width > 0 {
		width = layout.width
	}
	if compact {
		width = theme.Space(28)
	}
	if layout.maxHeight > 0 {
		height = layout.maxHeight
	}
	menuLook(panel, tok, width)
	// A search field stays as what it finds changes, keeping the keyboard.
	skip := 0
	if len(now) > 0 && now[0].Search != nil {
		skip = 1
		e := now[0]
		ui.Box().Style(s.Width(s.Fill), s.Padding(0, 0, 4, 0)).Children(func() {
			in := searchField(locales.In(ui.Current().Locale()), tok, e.Search, e.Label)
			in.OnSubmit(func() {
				parts.Close()
				if es := entries(); len(es) > 0 && es[0].Do != nil {
					es[0].Do()
				}
			})
			in.AutoFocus()
		})
	}
	gutterScroll(ui.ScrollView().Style(s.MaxHeight(height), s.Width(s.Fill))).Children(func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			on(func() string { return menuShape(entries()) }, func(string) {
				for i, e := range entries() {
					switch {
					case i < skip:
					case e.Sep:
						parts.Separator().Style(s.Height(1), s.Margin(4, 8), s.Background(tok.Line))
					default:
						a.menuRow(parts, tok, e, compact, func() (menuEntry, bool) {
							es := entries()
							if i < len(es) {
								return es[i], true
							}
							return menuEntry{}, false
						})
					}
				}
			})
		})
	})
}

// menuLook draws the panel of a menu, width wide at least.
func menuLook(panel ui.Element, tok theme.Tokens, width float32) {
	panel.Style(s.MinWidth(width), s.Padding(5), s.Radius(theme.RadiusCard), s.Background(tok.Inset),
		s.BorderWidth(1), s.BorderColor(tok.GlassEdge), tok.Lift.Attr())
}

// menuRow is the entry e of a menu: lit in a neutral tint (a danger
// entry's red) while highlighted; its submenu beside it, which the pointer
// or the right arrow opens. now is the entry as it is once chosen.
func (a *App) menuRow(parts *ui.MenuParts, tok theme.Tokens, e menuEntry, compact bool, now func() (menuEntry, bool)) {
	var row ui.Element
	if e.Sub != nil {
		sub := parts.Submenu()
		row = sub.Trigger
		sub.Popup(part2(func(panel ui.Element) {
			a.menuPanel(sub, panel, func() []menuEntry {
				e, _ := now()
				return e.Sub
			}, menuLayout{width: e.SubWidth})
		}), ui.Placement{Side: ui.SideRight, Align: s.Start, Offset: 6})
	} else {
		run := here()
		row = parts.Item().OnClick(func() {
			run(func() {
				if e, ok := now(); ok && e.Do != nil && !e.Disabled {
					e.Do()
				}
			})
		})
	}
	if e.Checked {
		row.Role(ui.RoleMenuItemCheckBox).Checked(true)
	}
	menuRowLook(row, tok, e, compact)
}

// menuRowLook draws the entry e in row, without its icon while compact.
func menuRowLook(row ui.Element, tok theme.Tokens, e menuEntry, compact bool) {
	strong := float32(0.12)
	if tok.Dark {
		strong = 0.22
	}
	fg, muted, lit, press := tok.Text, tok.TextMuted, tok.Press, tok.Press
	if e.Danger && !e.Disabled {
		fg, muted, lit, press = tok.Danger, tok.Danger, tok.Danger.Alpha(strong), tok.Danger.Alpha(strong*1.8)
	}
	tint := muted
	if e.Tint.IsSet() && !e.Disabled {
		tint = e.Tint
	}
	row.Label(e.Label).Disabled(e.Disabled).FocusRing(false).Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Padding(6, 8), s.Gap(10), s.Radius(theme.RadiusSmall),
		s.Cursor(s.CursorPointer), s.Hover(s.Background(lit)), s.Focused(s.Background(lit)), s.Pressed(s.Background(press)),
		s.Disabled(s.Opacity(0.4), s.Background(s.Transparent), s.Cursor(s.CursorDefault)))
	row.Children(func() {
		if !compact {
			top := s.Of()
			if e.Note != "" {
				top = s.Of(s.AlignSelf(s.Start), s.Margin(1, 0, 0, 0))
			}
			ui.Box().Style(s.Width(16), s.Height(16), s.NoShrink(true), top).Children(func() {
				switch {
				case e.Lead != nil:
					e.Lead()
				case e.Swatch != "":
					if tint, ok := tok.TintNamed(e.Swatch); ok {
						ui.Box().Style(s.Width(12), s.Height(12), s.Margin(2), s.Radius(theme.Capsule), s.Background(tint))
					}
				case e.Image != nil:
					src := e.Image
					if tok.Dark && e.DarkImage != nil {
						src = e.DarkImage
					}
					ui.Image(func() ui.ImageSource { return src }).Style(s.Width(16), s.Height(16))
				case e.Icon != nil:
					ui.Icon(e.Icon.SVG).Style(s.Width(16), s.Height(16), s.TextColor(tint))
				}
			})
		}
		if e.Note == "" {
			ui.Text(e.Label).Style(s.FontSize(theme.Body), s.TextColor(fg), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
		} else {
			ui.Column().Style(s.Gap(1), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
				ui.Text(e.Label).Style(s.FontSize(theme.Body), s.TextColor(fg), s.SingleLine(true))
				ui.Text(e.Note).Style(s.FontSize(theme.Caption), s.TextColor(muted), s.SingleLine(true))
			})
		}
		if e.InlineNote != "" {
			ui.Text(e.InlineNote).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted), s.SingleLine(true), s.NoShrink(true))
		}
		if e.Key != 0 {
			ui.Text(shortcutText(runtime.GOOS, e.Mods, e.Key)).Style(s.FontSize(theme.Footnote), s.TextColor(muted), s.SingleLine(true), s.NoShrink(true), s.MarginStart(theme.Space(4)))
		}
		if e.Checked {
			ui.Icon(icons.Check.SVG).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(tok.Accent))
		}
		if e.Sub != nil {
			ui.Icon(icons.Submenu.SVG).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(muted))
		}
	})
}

// shortcutText is a shortcut as a menu shows it on goos: "⌘K" on macOS,
// "Ctrl+Shift+K" elsewhere.
func shortcutText(goos string, mods ui.Modifiers, key ui.Key) string {
	sep := "+"
	if goos == "darwin" {
		sep = ""
	}
	return strings.Join(keyCaps(goos, mods, key), sep)
}

// chip is a capsule button showing a choice, its icon and label in tint
// over a light wash of it, and a chevron: what opens a drop-down menu of
// the choices (menuChip), as a permission or a model.
type chip struct {
	Icon  *icons.Icon
	Brand *aibrands.Icon
	Label string
	// Tip names what it chooses, from the locale catalog: its tooltip
	// and accessible label.
	Tip string
	// Tint colors it; zero is the muted text color.
	Tint s.Color
	// Bare shows the icon alone, where there is no room for the label;
	// LabelMax narrows the label, 0 for chipLabelWidth.
	Bare     bool
	LabelMax float32
	open     bool
	// CompactMenu narrows a text-only choice menu and omits its empty icon column.
	CompactMenu bool
	// FitMenu limits the scroll height to the room above or below this chip.
	FitMenu bool
	// Meter shows Level of meterBars lit as signal bars in place of the
	// icon, so a level reads even on a bare chip.
	Meter bool
	Level int
}

// meterBars is how many bars a chip's meter has.
const meterBars = 4

// fit is ch at fit, in a pane of controls: bare at aiIcons, its label
// at most short wide at aiShort when it shows bare otherwise. A bare
// chip names what is chosen in its tooltip.
func (ch chip) fit(m locales.Messages, fit aiFit, short float32) chip {
	switch {
	case fit == aiIcons || fit == aiShort && short == 0:
		ch.Bare = true
		ch.Tip = m.AiChipValue(ch.Tip, ch.Label)
	case fit == aiShort:
		ch.LabelMax = short
	}
	return ch
}

// chipLabelWidth is the widest a chip's label grows; a longer one is cut.
const chipLabelWidth = 150

// showChip is the chip get gives, without what it opens.
func showChip(get func() chip) ui.Element {
	tok := currentTokens()
	get = val(get)
	tintOf := func(ch chip) (s.Color, float32) {
		if ch.Tint.IsSet() {
			return ch.Tint, 0.12
		}
		return tok.TextMuted, 0.10
	}
	fg := s.TextColor(func() s.Color { c, _ := tintOf(get()); return c })
	tip := func() string { return get().Tip }
	el := ui.ButtonBase().Label(tip).Tooltip(tip).Style(s.Align(s.Center), s.Radius(theme.Capsule), s.NoShrink(true), s.Cursor(s.CursorPointer), fg,
		s.Dynamic(func() s.Attr {
			ch := get()
			tint, wash := tintOf(ch)
			pad, gap, rest := s.Padding(3, 6, 3, 8), s.Gap(4), wash
			if ch.Bare {
				pad, gap = s.Padding(3, 4, 3, 6), s.Gap(2)
			}
			if ch.open {
				rest = wash * 1.7
			}
			return s.Of(pad, gap, s.Background(tint.Alpha(rest)), s.Hover(s.Background(tint.Alpha(wash*1.7))), s.Pressed(s.Background(tint.Alpha(wash*2.4))))
		}))
	type look struct {
		meter bool
		brand *aibrands.Icon
		icon  *icons.Icon
	}
	return el.Children(func() {
		ui.DynamicOn(func() look { ch := get(); return look{ch.Meter, ch.Brand, ch.Icon} }, func(l look) {
			switch {
			case l.meter:
				ui.Row().Style(s.Width(14), s.Height(14), s.Gap(2), s.Align(s.End), s.Padding(1, 0, 1, 0), s.NoShrink(true)).Children(func() {
					for i := range meterBars {
						ui.Box().Style(s.Width(2), s.Height(float32(3+3*i)), s.Radius(1), s.Background(func() s.Color {
							ch := get()
							tint, _ := tintOf(ch)
							if i < ch.Level {
								return tint
							}
							return tint.Alpha(0.3)
						}))
					}
				})
			case l.brand != nil:
				brandImage(l.brand, 14)
			case l.icon != nil:
				ui.Icon(l.icon.SVG).Style(s.Width(14), s.Height(14), s.NoShrink(true))
			}
		})
		ui.Show(func() bool { return !get().Bare }, func() {
			ui.Text(func() string { return get().Label }).Style(s.FontSize(theme.Footnote), s.FontWeight(500), s.SingleLine(true),
				s.MaxWidth(func() s.Length {
					if w := get().LabelMax; w > 0 {
						return s.Px(w)
					}
					return s.Px(chipLabelWidth)
				}))
		})
		ui.Icon(icons.Collapse.SVG).Style(s.Width(12), s.Height(12), s.NoShrink(true))
	})
}
