package app

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/live"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// quietControl shares the quiet pill's fill without fading its text.
func quietControl(el ui.Element) ui.Element {
	tok := currentTokens()
	return formPointer(el).Style(style.Radius(theme.Capsule), style.TextColor(tok.Text), style.Background(tok.Fill),
		style.Hover(style.Background(tok.Text.Alpha(0.10))), style.Pressed(style.Background(tok.Text.Alpha(0.14))),
		style.Disabled(style.Background(tok.Fill)))
}

// optionStyle is an option of a menu of choices: tinted under the
// highlight, and more lightly while chosen.
func optionStyle(tok theme.Tokens) style.Attr {
	return style.Of(style.Padding(theme.Space(1.5), theme.Space(2)), style.Gap(theme.Space(1.5)), style.Radius(theme.RadiusSmall),
		style.Cursor(style.CursorPointer))
}

// menuPanel styles the panel of a menu of choices.
func menuPanel(panel ui.Element, tok theme.Tokens) ui.Element {
	return panel.Style(style.Padding(theme.Space(1)), style.Radius(theme.RadiusCard), style.Background(tok.Inset),
		style.BorderWidth(1), style.BorderColor(tok.Line), style.MaxHeight(menuHeight))
}

func formSelect(selected *string, options []string) ui.Element {
	return formSelectContent(selected, func() []string { return options }, selectText)
}

// selectText draws an option that is its label alone.
func selectText(label string) {
	ui.Text(label).Style(style.FontSize(theme.Body), style.TextColor(currentTokens().Text), style.SingleLine(true), style.Grow(1), style.Shrink(1), style.MinWidth(0))
}

// formSelectOrNew is a select whose last option, more, chooses nothing:
// it leaves the choice as it was and runs open, which makes a new one.
func formSelectOrNew(selected *string, options func() []string, more string, open func()) ui.Element {
	var prev string
	linked(&prev, func() string {
		if *selected == more {
			return prev
		}
		return *selected
	})
	return formSelectContent(selected, func() []string { return append(options(), more) }, selectText).OnChange(func() {
		if *selected == more {
			*selected = prev
			open()
		}
	})
}

// formSelectContent is a select of the options, each drawn by content. A
// change by the user runs the element's OnChange.
func formSelectContent(selected *string, options func() []string, content func(string)) ui.Element {
	tok := currentTokens()
	sig, sync := live.Edit(&changes, selected)
	sel := ui.SelectBase(sig)
	sel.Trigger.OnChange(sync)
	quietControl(sel.Trigger).Style(style.Padding(theme.Space(1.5), theme.Space(3.5)), style.Gap(theme.Space(1.5)), style.MinWidth(theme.Space(35))).Children(func() {
		on(func() string { return *selected }, content)
		ui.Icon(icons.Collapse.SVG).Style(style.Width(12), style.Height(12), style.TextColor(tok.TextMuted), style.NoShrink(true))
	})
	sel.Popup(func(panel ui.Element) {
		menuPanel(panel, tok)
		gutterScroll(ui.ScrollView().Style(style.MaxHeight(menuHeight))).Children(func() {
			ui.Column().Style(style.Width(style.Fill)).Children(func() {
				each(options, func(o string) string { return o }, func(option string) {
					sel.Item(option).Label(option).Style(optionStyle(tok), style.Checked(style.Background(tok.Fill)), style.Focused(style.Background(tok.Press))).
						Children(func() { content(option) })
				})
			})
		})
	})
	return sel.Trigger
}

// formSwitch has no label of its own: the row it is in names it, with
// the element's Label.
func formSwitch(on *bool) ui.Element {
	return formPointer(edit(on, func(sig *ui.Signal[bool]) ui.Element { return ui.Switch(sig, "") }))
}

func formCheckbox(checked *bool, label string) ui.Element {
	return formPointer(edit(checked, func(sig *ui.Signal[bool]) ui.Element { return ui.Checkbox(sig, label) }))
}

// formDisabled turns a control off while disabled, a value or a function
// of the app's fields, with the pointer that says so.
func formDisabled[V boolValue](el ui.Element, disabled V) ui.Element {
	return formPointer(el.Disabled(follow(disabled)))
}

func formPointer(el ui.Element) ui.Element {
	return el.Style(style.Cursor(style.CursorPointer), style.Disabled(style.Cursor(style.CursorDefault)))
}

// sideLabelWidth is the width of a sideForm's labels in every language:
// a longer label wraps rather than widening the column and narrowing every
// control beside it.
var sideLabelWidth = theme.Space(30)

// sideForm is ui.Form with its labels in a column of sideLabelWidth; its
// fields are sideField.
func sideForm(fn func()) ui.Element {
	return ui.Column().Style(style.Gap(theme.Space(3)), style.Width(style.Fill)).Children(fn)
}

// sideField is ui.Field in a sideForm: its label, at the right of
// sideLabelWidth and level with the first line of the controls fn builds
// beside it. The label names them as a group, and a click on it focuses
// the first, as a Field's does.
func sideField(label string, fn func()) ui.Element {
	return ui.Row().Style(style.Gap(theme.Space(3)), style.Align(style.Baseline), style.Width(style.Fill)).Children(func() {
		l := ui.Text(label).Style(style.Width(sideLabelWidth), style.NoShrink(true), style.TextAlign(style.End))
		in := ui.Column().Style(style.Gap(theme.Space(1.5)), style.Grow(1), style.MinWidth(0)).Children(fn)
		if label != "" {
			in.Role(ui.RoleGroup).LabelledBy(l)
		}
	})
}

func formTextInput(value *string) *ui.TextInputElement {
	sig, sync := live.Edit(&changes, value)
	in := ui.TextInput(sig).OnChange(sync)
	in.Style(style.Background(currentTokens().Fill), style.Radius(theme.RadiusControl))
	return in
}

func formTextArea(value *string) *ui.TextAreaElement {
	sig, sync := live.Edit(&changes, value)
	in := ui.TextArea(sig).OnChange(sync)
	in.Style(style.Background(currentTokens().Fill), style.Radius(theme.RadiusControl))
	return in
}

// formCombobox lights its options in the neutral tint the selects use,
// not MyGo's solid accent. It keeps only an option: what is typed filters
// them, and the field shows the choice again as it loses the focus. size
// is how it lies among the elements beside it.
func formCombobox[V []string | func() []string](selected *string, options V, size ...style.Attr) *ui.TextInputElement {
	th := *windowTheme()
	tok := currentTokens()
	th.Accent, th.AccentText = tok.Press, tok.Text
	list, ok := any(options).(func() []string)
	if ok {
		list = val(list)
	} else {
		list = func() []string { return any(options).([]string) }
	}
	var in *ui.TextInputElement
	ui.Themed(&th).Style(style.Background(style.Transparent)).Style(size...).Children(func() {
		sig, sync := live.Edit(&changes, selected)
		in = ui.Combobox(sig, list).OnChange(sync)
		in.Style(style.Width(style.Fill), style.PaddingEnd(theme.Space(7)), style.Background(tok.Fill), style.Radius(theme.RadiusControl), style.CaretColor(tok.Accent),
			style.Focused(style.BorderColor(tok.Accent)))
		// A click on the arrow is one on the field under it.
		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Right(theme.Space(2.5)), style.Justify(style.Center)).PassThrough(true).Children(func() {
			ui.Icon(icons.Collapse.SVG).Style(style.Width(12), style.Height(12), style.TextColor(tok.TextMuted))
		})
	})
	return in
}

// formComboInput is a text input editing *text that also offers options:
// a click or Down lists them all, typing lists those containing the text,
// and choosing one puts it in *text. Unlike formCombobox, which keeps only
// an option, whatever is typed stays, for the caller to check.
func formComboInput(text *string, options func() []string) *ui.TextInputElement {
	tok := currentTokens()
	sig, sync := live.Edit(&changes, text)
	cb := ui.ComboboxBase(sig)
	cb.Input.OnChange(sync)
	cb.Input.Style(style.Padding(theme.Space(1.5), theme.Space(2.5)), style.Radius(theme.RadiusControl), style.Background(tok.Fill),
		style.TextColor(tok.Text), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Focused(style.BorderColor(style.Palette.Accent)))
	cb.Popup(func(panel ui.Element) {
		menuPanel(panel, tok)
		gutterScroll(ui.ScrollView().Style(style.MaxHeight(menuHeight))).Children(func() {
			ui.Column().Style(style.Width(style.Fill)).Children(func() {
				each(func() []string {
					q := strings.TrimSpace(*text)
					if !cb.Filtering() {
						return options()
					}
					return slices.DeleteFunc(slices.Clone(options()), func(o string) bool { return !strings.Contains(o, q) })
				}, func(o string) string { return o }, func(option string) {
					cb.Item(option).Label(option).Style(optionStyle(tok),
						style.Background(val(func() style.Color {
							if option == strings.TrimSpace(*text) {
								return tok.Fill
							}
							return style.Transparent
						})), style.Checked(style.Background(tok.Press))).Children(func() {
						ui.Text(option).Style(style.FontSize(theme.Body), style.TextColor(tok.Text), style.SingleLine(true))
					})
				})
			})
		})
	})
	return cb.Input
}

func formSegmented[V boolValue](selected *int, disabled V, labels ...string) ui.Element {
	return segmentedControl(selected, disabled, labels, theme.Space(3), func(i int) {
		ui.Text(labels[i]).Style(style.FontSize(theme.Footnote), style.FontWeight(500), style.SingleLine(true))
	})
}

// segmentedControl is the one look of a segmented choice: a capsule track
// of the segments, the selected one raised on it. content draws segment i,
// which takes the segment's text color; padX is a segment's horizontal
// padding.
func segmentedControl[V boolValue](selected *int, disabled V, labels []string, padX float32, content func(i int)) ui.Element {
	tok := currentTokens()
	sig, sync := live.Edit(&changes, selected)
	parts := ui.SegmentedBase(sig)
	parts.Group.OnChange(sync)
	formDisabled(parts.Group, disabled).Style(style.Align(style.Stretch), style.Padding(theme.Space(0.5)), style.Gap(theme.Space(0.5)), style.Radius(theme.Capsule), style.Background(tok.Fill)).Children(func() {
		for i, label := range labels {
			formPointer(parts.Segment()).Label(label).Style(style.Padding(theme.Space(1), padX), style.Gap(theme.Space(1.5)), style.Radius(theme.Capsule), style.Align(style.Center),
				style.TextColor(tok.TextMuted), style.Hover(style.Background(tok.Hover)), style.Disabled(style.Background(style.Transparent)),
				style.Checked(style.Background(tok.Inset), style.TextColor(tok.Text), tok.Card.Attr())).
				Children(func() { content(i) })
		}
	})
	return parts.Group
}

func numberDecimals(step float64) int {
	if s := strconv.FormatFloat(step, 'f', -1, 64); strings.Contains(s, ".") {
		return len(s) - strings.IndexByte(s, '.') - 1
	}
	return 0
}

func clampNumber(v, lo, hi float64, decimals int) float64 {
	v = math.Max(lo, math.Min(hi, v))
	p := math.Pow(10, float64(decimals))
	v = math.Round(v*p) / p
	v = math.Max(lo, math.Min(hi, v))
	if v == 0 {
		v = 0 // avoid -0
	}
	return v
}

func parseNumber(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// formNumberInput edits *value within [lo, hi], stepping by step on Up/Down
// and the −/+ buttons. Typed text is committed and clamped to [lo, hi] on
// Enter or when focus leaves the field rather than on each intermediate
// keystroke; invalid or empty text restores *value. changed, if not nil,
// runs after the user changed it.
func formNumberInput[V boolValue](value *float64, lo, hi, step float64, label string, disabled V, changed func()) ui.Element {
	c := ui.Current()
	t := windowTheme()
	m := locales.In(c.Locale())
	decimals := numberDecimals(step)
	format := func(v float64) string { return strconv.FormatFloat(v, 'f', decimals, 64) }
	off := follow(disabled)

	text := ui.NewSignal(format(*value))
	ui.Watch(val(func() float64 { return *value }), func(v, _ float64) { text.Set(format(v)) })
	set := func(v float64) {
		v = clampNumber(v, lo, hi, decimals)
		moved := v != *value
		*value = v
		text.Set(format(v))
		if moved {
			changes.Changed()
			if changed != nil {
				changed()
			}
		}
	}
	base := func(s string) float64 {
		if v, ok := parseNumber(s); ok {
			return clampNumber(v, lo, hi, decimals)
		}
		return *value
	}
	commit := func() {
		if v, ok := parseNumber(text.Peek()); ok {
			set(v)
		} else {
			text.Set(format(*value))
		}
	}
	return ui.Row().Style(style.Gap(t.Space(1)), style.NoShrink(true), style.Align(style.Center)).Disabled(off).Children(func() {
		in := ui.TextInput(text).OnSubmit(commit)
		if label != "" {
			in.Label(label)
		}
		in.OnFocusLeave(commit).
			OnShortcut(0, ui.KeyUp, func() { set(base(text.Peek()) + step) }).
			OnShortcut(0, ui.KeyDown, func() { set(base(text.Peek()) - step) }).
			OnKey(func(ev ui.KeyEvent) bool {
				// Escape restores what was typed over, and is the dialog's else.
				if ev.Key != ui.KeyEscape || ev.Mods != 0 || text.Peek() == format(*value) {
					return false
				}
				text.Set(format(*value))
				return true
			}).
			Style(style.Width(t.Space(20)), style.Shrink(1), style.MinWidth(0))
		stepper := func(glyph, tip string, delta float64, end func(v float64) bool) {
			formDisabled(ui.Button(glyph), func() bool { return off() || end(base(text.Get())) }).Label(tip).
				OnClick(func() { set(base(text.Peek()) + delta) }).
				Style(style.Padding(t.Space(1), t.Space(2)), style.TextColor(t.Text))
		}
		stepper("−", m.NumberDecrease(), -step, func(v float64) bool { return v <= lo })
		stepper("+", m.NumberIncrease(), step, func(v float64) bool { return v >= hi })
	})
}
