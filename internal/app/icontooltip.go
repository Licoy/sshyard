package app

import (
	"github.com/Licoy/sshyard/internal/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// instantIconTooltip shows label under anchor as soon as the pointer or
// the keyboard focus is on it, not after MyGo's delay.
func instantIconTooltip(anchor ui.Element, label func() string) {
	c := ui.Current()
	tok := currentTokens()
	hovered, pressed := ui.NewSignal(false), ui.NewSignal(false)
	anchor.OnHover(func(in bool) {
		hovered.Set(in)
		if !in {
			pressed.Set(false)
		}
	})
	anchor.OnPress(func(down bool) {
		if down {
			pressed.Set(true)
		}
	})
	size := c.Size()
	ui.Show(func() bool {
		return label() != "" && !pressed.Get() && (hovered.Get() || anchor.FocusVisible())
	}, func() {
		// The tip flips to the other side when needed and stays in the
		// window, beside the rightmost button too.
		ui.AttachTo(anchor, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: theme.Space(1)}, func(tip ui.Element) {
			tip.PassThrough(true).Role(ui.RoleTooltip).Style(
				s.MaxWidth(func() s.Length { return s.Px(max(0, size.Get().Width-theme.Space(4))) }),
				s.Padding(theme.Space(1), theme.Space(2)), s.Radius(theme.RadiusSmall), s.Background(tok.Inset),
				s.BorderWidth(1), s.BorderColor(tok.GlassEdge), s.TextColor(tok.Text), tok.Lift.Attr())
			ui.Text(label).Style(s.FontSize(theme.Footnote))
		})
	})
}
