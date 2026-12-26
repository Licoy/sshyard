package app

import (
	"hash/fnv"
	"strings"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// lookSeed is what picks the icon and the tint of a host that has none of
// its own: its address, so that the same server looks the same under any
// name, and in every run.
func lookSeed(h assets.Host) string {
	if a := strings.ToLower(strings.TrimSpace(h.Address)); a != "" {
		return a
	}
	if h.Serial != nil && h.Serial.Device != "" {
		return strings.ToLower(h.Serial.Device)
	}
	return h.ID
}

// hostTint is the host's color: its own, else one picked from its address.
func hostTint(tok theme.Tokens, h assets.Host) s.Color {
	if isLocal(h.ID) {
		return tok.Accent
	}
	if c, ok := tok.TintNamed(h.Color); ok {
		return c
	}
	return tok.Tint(lookSeed(h))
}

// hostIcon is the host's icon, or the text (an emoji) it shows instead.
// A host without its own gets one of the plain ones, from its address.
func hostIcon(h assets.Host) (*icons.Icon, string) {
	if isLocal(h.ID) {
		return icons.LocalShell, ""
	}
	if key, ok := strings.CutPrefix(h.Icon, assets.IconPrefix); ok {
		if ic, ok := icons.HostIconOf(key); ok {
			return ic, ""
		}
	} else if h.Icon != "" {
		return nil, h.Icon
	}
	switch h.Protocol {
	case assets.ProtoTelnet:
		return icons.TelnetHost, ""
	case assets.ProtoSerial:
		return icons.SerialHost, ""
	case assets.ProtoRDP:
		return icons.RDPHost, ""
	case assets.ProtoADB:
		return icons.ADBHost, ""
	}
	f := fnv.New32a()
	f.Write([]byte(lookSeed(h)))
	return icons.HostIcons[f.Sum32()%icons.AutoHostIcons].Icon, ""
}

// hostAvatar is the host's tile: its icon in white on its tint, or its
// emoji on a light wash of it.
func hostAvatar(tok theme.Tokens, h assets.Host, size float32) ui.Element {
	ic, text := hostIcon(h)
	tint := hostTint(tok, h)
	if ic != nil {
		return tile(ic, tint, size)
	}
	return ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(size*0.28), s.Background(tint.Alpha(0.2)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(text).Style(s.FontSize(size*0.58), s.SingleLine(true), s.TextAlign(s.Center))
	})
}

// groupGlyph is a group's icon: its own icon or emoji, else the folder,
// in its color or else muted.
func groupGlyph(tok theme.Tokens, look assets.GroupLook, size float32) ui.Element {
	color, tinted := tok.TintNamed(look.Color)
	if !tinted {
		color = tok.TextMuted
	}
	ic := icons.Folder
	if key, ok := strings.CutPrefix(look.Icon, assets.IconPrefix); ok {
		if hi, ok := icons.HostIconOf(key); ok {
			ic = hi
		}
	} else if look.Icon != "" {
		if !tinted {
			color = tok.Text
		}
		return ui.Text(look.Icon).Style(s.FontSize(size*0.85), s.TextColor(color), s.SingleLine(true), s.NoShrink(true))
	}
	return ui.Icon(ic.SVG).Style(s.Width(size), s.Height(size), s.NoShrink(true), s.TextColor(color))
}

// look is the host as the editor shows it so far: where it is and how
// it looks, for its tile.
func (f *hostForm) look() assets.Host {
	h := f.orig
	h.Address, h.Icon, h.Color = f.address, f.icon, f.color
	h.Protocol, h.Serial = f.protocol(), nil
	if h.Protocol == assets.ProtoSerial {
		h.Address, h.Serial = "", &assets.SerialLine{Device: strings.TrimSpace(f.device)}
	}
	if f.isNew && lookSeed(h) == "" {
		h.ID = "new"
	}
	return h
}

// iconName is the name of a host icon, for its button's label.
func iconName(m locales.Messages, key string) string {
	switch key {
	case "server":
		return m.IconServer()
	case "database":
		return m.IconDatabase()
	case "cloud":
		return m.IconCloud()
	case "computer":
		return m.IconComputer()
	case "laptop":
		return m.IconLaptop()
	case "router":
		return m.IconRouter()
	case "storage":
		return m.IconStorage()
	case "container":
		return m.IconContainer()
	case "code":
		return m.IconCode()
	case "rocket":
		return m.IconRocket()
	case "planet":
		return m.IconPlanet()
	case "test":
		return m.IconTest()
	case "git":
		return m.IconGit()
	case "home":
		return m.IconHome()
	case "office":
		return m.IconOffice()
	case "secure":
		return m.IconSecure()
	case "game":
		return m.IconGame()
	case "ubuntu":
		return m.IconUbuntu()
	case "centos":
		return m.IconCentOS()
	case "apple":
		return m.IconApple()
	case "windows":
		return m.IconWindows()
	case "android":
		return m.IconAndroid()
	}
	return key
}

// colorNames are the names of theme.TintNames, in order.
func colorNames(m locales.Messages) []string {
	return []string{m.ColorGreen(), m.ColorOrange(), m.ColorTeal(), m.ColorPurple(), m.ColorIndigo(), m.ColorPink(), m.ColorRed(), m.ColorBlue()}
}

// lookFields are an appearance in a form: one of the app's icons or an
// emoji, and a color, each back to the default with the pill autoIcon or
// autoColor names (a host's are picked from its address).
func (a *App) lookFields(m locales.Messages, tok theme.Tokens, icon, emoji, color *string, autoIcon, autoColor string) {
	ui.Column().Style(s.Gap(10), s.Width(s.Fill)).Children(func() {
		ui.Row().Key("f:icons").Style(s.Wrap(true), s.Gap(2), s.Width(s.Fill)).Children(func() {
			for _, hi := range icons.HostIcons {
				on := func() bool { return *icon == assets.IconPrefix+hi.Key }
				liveIconButton(func() IconButton {
					return IconButton{Icon: hi.Icon, Label: iconName(m, hi.Key), Active: on(), Toggle: true, Size: Small}
				}, func() {
					*icon, *emoji = assets.IconPrefix+hi.Key, ""
				})
			}
		})
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			in := formTextInput(emoji).Placeholder(m.EmojiPlaceholder()).Label(m.HostEmoji()).Style(s.Width(200), s.MinWidth(120))
			in.OnChange(func() {
				*icon = assets.IconText(*emoji)
			})
			ui.Spacer()
			pill(autoIcon, *icon == "", false, false, func() {
				*icon, *emoji = "", ""
			})
		})
		// The swatches stay on one line; the pill drops below them, still at
		// the right, when a longer name does not fit beside them.
		ui.Row().Key("f:colors").Style(s.Wrap(true), s.Gap(8), s.Justify(s.End), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				names := colorNames(m)
				for i, key := range theme.TintNames {
					on := func() bool { return *color == key }
					sw := ui.ButtonBase().Key("f:color:"+key).Label(names[i]).Tooltip(names[i]).Style(s.Width(22), s.Height(22), s.Radius(theme.Capsule), s.Background(tok.TintAt(i)), s.Cursor(s.CursorPointer)).Checked(val(on))
					swOver := hoverOf(sw)
					sw.Style(s.Dynamic(val(func() s.Attr {
						if on() {
							return s.Of(s.BorderWidth(2), s.BorderColor(tok.Text.Alpha(0.75)))
						} else if swOver() {
							return s.Of(s.BorderWidth(2), s.BorderColor(tok.Text.Alpha(0.25)))
						}
						return s.Of()
					})))
					sw.OnClick(func() {
						*color = key
					})
				}
			})
			ui.Spacer()
			pill(autoColor, *color == "", false, false, func() {
				*color = ""
			})
		})
	})
}
