package app

import (
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// hostCardDelay is how long the pointer rests on a sidebar host before
// its card shows.
const hostCardDelay = time.Second

// cardHover is the sidebar item the pointer rests on, by its key, since
// when; hidden is set once a press, a drag or a menu hid its card, until
// the pointer leaves the item.
type cardHover struct {
	key    string
	since  time.Time
	hidden bool
}

// hostCardOn shows the card of h beside el, its sidebar item of key, once
// the pointer has rested on it for hostCardDelay, until it leaves.
func (a *App) hostCardOn(m locales.Messages, tok theme.Tokens, el ui.Element, key string, h assets.Host) {
	c := ui.Current()
	over, down := hoverOf(el), pressOf(el)
	dragging := ui.NewSignal(false)
	el.OnDragging(dragging.Set)
	ui.Watch(over, func(in, _ bool) {
		switch {
		case in:
			a.card = cardHover{key: key, since: c.Now()}
			changes.Changed()
		case a.card.key == key:
			a.card = cardHover{}
			changes.Changed()
		}
	})
	showOf(over, func() {
		mine := func() bool { return over() && a.card.key == key && !a.card.hidden }
		when(func() bool { return mine() && (down() || dragging.Get() || a.menu.key != "") }, func() { a.card.hidden = true })
		wait := func() time.Duration { return hostCardDelay - c.Now().Sub(a.card.since) }
		tick(func() time.Duration {
			if !mine() {
				return 0
			}
			return wait()
		})
		show(func() bool { return mine() && wait() <= 0 }, func() { a.hostCard(m, tok, el, h) })
	})
}

// hostCard is a host's card, beside anchor: who it is, how it is reached
// and how it is, then its provider, subscription and note. The pointer
// goes through it.
func (a *App) hostCard(m locales.Messages, tok theme.Tokens, anchor ui.Element, h assets.Host) {
	c := ui.Current()
	now := func() time.Time { return c.Now() }
	ui.AttachTo(anchor, ui.Placement{Side: ui.SideRight, Align: s.Start, Offset: theme.Space(2)}, part2(func(card ui.Element) {
		card.PassThrough(true).Style(tok.Lift.Attr(), s.Width(300), s.Padding(theme.Space(3)), s.Gap(theme.Space(2.5)), s.Radius(theme.RadiusCard), s.Background(tok.Inset), s.BorderWidth(1), s.BorderColor(tok.GlassEdge)).PassThrough(true).Role(ui.RoleTooltip)
		ui.Column().Style(s.Gap(theme.Space(2.5)), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(10), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				hostAvatar(tok, h, 32)
				ui.Column().Style(s.Gap(1), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
					ui.Text(val(func() string { return a.pv(h.Label()) })).Style(s.FontSize(theme.Body), s.FontWeight(600), s.SingleLine(true))
					ui.Text(val(func() string { return a.pv(h.Target()) })).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted), s.SingleLine(true))
				})
			})
			ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(tok.Line))
			fact := func(label, value string, col s.Color, lines int) {
				ui.Row().Style(s.Gap(theme.Space(3)), s.Width(s.Fill), s.Align(s.Start)).Children(func() {
					ui.Text(label).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted), s.Width(76), s.NoShrink(true), s.SingleLine(true))
					t := ui.Text(value).Style(s.FontSize(theme.Footnote), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.MaxLines(lines))
					t.Style(s.Dynamic(val(func() s.Attr {
						if col != (s.Color{}) {
							return s.Of(s.TextColor(col))
						}
						return s.Of()
					})))
				})
			}
			none := s.Color{}
			if h.Group != "" {
				fact(m.FieldGroup(), h.Group, none, 1)
			}
			anew(func() string { return a.authText(m, h) }, func(v string) {
				fact(m.FieldAuth(), v, none, 1)
			})
			show(func() bool {
				_, ok := a.proxyOf(h)
				return ok
			}, func() {
				px := func() assets.Proxy { v, _ := a.proxyOf(h); return v }
				anew(func() string { return px().Name }, func(v string) {
					fact(m.FieldProxy(), v, none, 1)
				})
			})
			show(func() bool {
				path, _ := a.store.JumpPath(h.ID)
				return len(path) > 0
			}, func() {
				jumps := func() []string {
					var jumps []string
					path, _ := a.store.JumpPath(h.ID)
					for _, j := range path {
						jumps = append(jumps, a.hostLabel(j.ID))
					}
					return jumps
				}
				anew(func() string { return strings.Join(jumps(), " → ") }, func(v string) {
					fact(m.JumpHosts(), v, none, 2)
				})
			})
			show(func() bool {
				_, ok := a.hostState(h.ID)
				return ok
			}, func() {
				st := func() session.State { v, _ := a.hostState(h.ID); return v }
				{
					type made struct {
						a string
						b s.Color
					}
					anew(func() made {
						return made{a.pv(a.statusText(m, h, session.Status{State: st()}, now())), stateColor(tok, st())}
					}, func(v made) {
						fact(m.FieldStatus(), v.a, v.b, 1)
					})
				}
			})
			show(func() bool {
				r, ok := a.pingOf(h)
				return ok && r.ok
			}, func() {
				r := func() pingResult { v, _ := a.pingOf(h); return v }
				{
					type made struct {
						a string
						b s.Color
					}
					anew(func() made { return made{latencyValue(m, r().d, true), latencyColor(tok, r().d, true)} }, func(v made) {
						fact(m.SysLatency(), v.a, v.b, 1)
					})
				}
			})
			if !h.LastUsed.IsZero() {
				fact(m.LastConnected(), h.LastUsed.Local().Format("2006-01-02 15:04"), none, 1)
			}
			if h.Provider != "" {
				fact(m.FieldProvider(), h.Provider, none, 1)
			}
			show(func() bool {
				_, _, ok := renewalLine(m, tok, h.Renewal, now())
				return ok
			}, func() {
				line := func() string { v, _, _ := renewalLine(m, tok, h.Renewal, now()); return v }
				col := func() s.Color { _, v, _ := renewalLine(m, tok, h.Renewal, now()); return v }
				{
					type made struct {
						a string
						b s.Color
					}
					anew(func() made { return made{line(), col()} }, func(v made) {
						fact(m.RenewalNext(), v.a, v.b, 2)
					})
				}
			})
			if h.Note != "" {
				anew(func() string { return a.pv(h.Note) }, func(v string) {
					fact(m.FieldNote(), v, none, 4)
				})
			}
		})
	}))
}
