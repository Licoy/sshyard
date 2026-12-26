// Package theme holds SSHYard's design tokens: the brand color, the light
// and dark palettes of the interface and of the terminal, and how a mode
// (auto, light, dark) chooses between them.
package theme

import (
	"math"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// BrandHex is SSHYard's fixed brand color.
const BrandHex = "#1984FC"

// Brand is the brand color.
var Brand = style.Hex(BrandHex)

// Mode is the appearance the user chose.
type Mode string

const (
	Auto  Mode = "auto"  // follow the system
	Light Mode = "light" // always light
	Dark  Mode = "dark"  // always dark
)

// Modes lists the modes in the order the settings show them.
var Modes = []Mode{Auto, Light, Dark}

// Valid reports whether m is one of the known modes.
func (m Mode) Valid() bool { return m == Auto || m == Light || m == Dark }

// IsDark resolves the mode against the system's appearance.
func (m Mode) IsDark(systemDark bool) bool {
	switch m {
	case Light:
		return false
	case Dark:
		return true
	}
	return systemDark
}

// Terminal is the palette of the terminal view.
type Terminal struct {
	Foreground, Background, Cursor, CursorText, Selection, Match, MatchCurrent style.Color
	// ANSI are the 16 colors of SGR 30–37 and 90–97.
	ANSI [16]style.Color
}

// Radii are the corner radii, small to large. Shapes nest concentrically:
// a shape inside another with padding p has the outer radius minus p.
const (
	RadiusSmall   float32 = 6   // icon buttons, menu items, chips
	RadiusControl float32 = 8   // inputs, list rows, selects, banners
	RadiusCard    float32 = 12  // panes, settings groups, popovers
	RadiusSheet   float32 = 16  // dialogs and sheets
	Capsule       float32 = 999 // pill buttons, segmented tracks
)

// SpaceUnit is the step of the spacing scale: Space(n) is n steps.
const SpaceUnit float32 = 4

// Space is n steps of the spacing scale (4, 8, 12, 16, 20, 24 …).
func Space(n float32) float32 { return n * SpaceUnit }

// DenseUnit is MyGo's spacing step in dense lists, as a files table: its
// rows and header are 24 DIPs, not 32.
const DenseUnit float32 = 3

// Dense is a copy of base for dense lists, for ui.Themed: MyGo's widgets
// inside take the DenseUnit step and the Footnote size.
func Dense(base ui.Theme) *ui.Theme {
	th := base
	th.Spacing, th.FontSize = DenseUnit, Footnote
	return &th
}

// The type scale, in DIPs, after Apple's text styles on the Mac.
const (
	Caption  float32 = 11 // details, counts, secondary lines
	Footnote float32 = 12 // pane headers, banners
	Body     float32 = 13 // everything else
	Title3   float32 = 15 // the sidebar's app name, page headers
	Title2   float32 = 17 // dialog titles
	Title1   float32 = 22 // the settings page title, the welcome
)

// Shadow is one soft drop shadow.
type Shadow struct {
	X, Y, Blur, Spread float32
	Color              style.Color
}

// Attr is the shadow as a style attribute.
func (s Shadow) Attr() style.Attr {
	return style.Shadow(style.BoxShadow{X: s.X, Y: s.Y, Blur: s.Blur, Spread: s.Spread, Color: s.Color})
}

// On gives e the shadow.
func (s Shadow) On(e ui.Element) ui.Element { return e.Style(s.Attr()) }

// Tokens are the colors and metrics of one appearance.
type Tokens struct {
	Dark                                      bool
	Background, Surface, SurfaceHover         style.Color
	SurfacePressed, Border, Text, TextMuted   style.Color
	Accent, AccentHover, AccentPressed        style.Color
	AccentText, Danger, Warning, Success      style.Color
	Selection, Focus, Sidebar, TabActive      style.Color
	Inverse, InverseText, Scrollbar           style.Color
	Radius, Spacing, FontSize, ScrollbarWidth float32

	// Canvas is the content area behind the panes, beside the sidebar.
	Canvas style.Color
	// Inset is the fill of what sits on the canvas: panes, cards, the
	// selected tab, menus.
	Inset style.Color
	// Glass is the translucent fill of the toolbar and of the controls
	// floating on content; GlassEdge is its hairline.
	Glass, GlassEdge style.Color
	// Line is a hairline separator; Hover and Press tint a control under
	// the pointer and pressed, over any fill.
	Line, Hover, Press style.Color
	// Fill is the quiet fill of capsule controls at rest.
	Fill style.Color
	// Card is the shadow of a card on the canvas, Lift that of a sheet
	// or popover floating over the window.
	Card, Lift Shadow
	Terminal   Terminal
}

// LightTokens are the tokens of the light appearance. They and
// DarkTokens are made once: views ask for them many times a frame.
func LightTokens() Tokens { return lightTokens }

var lightTokens, darkTokens = makeLightTokens(), makeDarkTokens()

func makeLightTokens() Tokens {
	ink := style.Hex("#1D1D1F")
	return Tokens{
		Background:     style.Hex("#FFFFFF"),
		Surface:        style.Hex("#FFFFFF"),
		SurfaceHover:   style.Hex("#F2F2F4"),
		SurfacePressed: style.Hex("#E8E8EB"),
		Border:         style.Hex("#DCDCE0"),
		Text:           ink,
		TextMuted:      style.Hex("#67676C"),
		Accent:         Brand,
		AccentHover:    style.Hex("#2A8DFC"),
		AccentPressed:  style.Hex("#1570D6"),
		AccentText:     style.Hex("#FFFFFF"),
		Danger:         style.Hex("#E5342A"),
		Warning:        style.Hex("#D97E00"),
		Success:        style.Hex("#24A148"),
		Selection:      Brand.Alpha(0.25),
		Focus:          Brand.Alpha(0.5),
		Sidebar:        style.Hex("#EDEDF0"),
		TabActive:      style.Hex("#FFFFFF"),
		Inverse:        ink,
		InverseText:    style.Hex("#FFFFFF"),
		Scrollbar:      ink.Alpha(0.28),
		Radius:         RadiusControl,
		Spacing:        SpaceUnit,
		FontSize:       Body,
		ScrollbarWidth: 8,
		Canvas:         style.Hex("#F5F5F7"),
		Inset:          style.Hex("#FFFFFF"),
		Glass:          style.RGBA(0xFF, 0xFF, 0xFF, 0.72),
		GlassEdge:      style.RGBA(0, 0, 0, 0.08),
		Line:           style.RGBA(0, 0, 0, 0.07),
		Hover:          style.RGBA(0, 0, 0, 0.05),
		Press:          style.RGBA(0, 0, 0, 0.10),
		Fill:           style.RGBA(0, 0, 0, 0.06),
		Card:           Shadow{0, 1, 3, 0, style.RGBA(0, 0, 0, 0.08)},
		Lift:           Shadow{0, 12, 36, 0, style.RGBA(0, 0, 0, 0.20)},
		Terminal: Terminal{
			Foreground:   style.Hex("#1F2328"),
			Background:   style.Hex("#FFFFFF"),
			Cursor:       Brand,
			CursorText:   style.Hex("#FFFFFF"),
			Selection:    Brand.Alpha(0.25),
			Match:        style.RGBA(0xF5, 0xB0, 0x00, 0.35),
			MatchCurrent: style.RGBA(0xF5, 0x8A, 0x00, 0.70),
			ANSI: [16]style.Color{
				style.Hex("#24292F"), style.Hex("#CF222E"), style.Hex("#116329"), style.Hex("#9A6700"),
				style.Hex("#0B63D6"), style.Hex("#8250DF"), style.Hex("#1B7C83"), style.Hex("#6E7781"),
				style.Hex("#57606A"), style.Hex("#E0383E"), style.Hex("#1A7F37"), style.Hex("#B88700"),
				Brand, style.Hex("#A475F9"), style.Hex("#3192AA"), style.Hex("#8C959F"),
			},
		},
	}
}

// DarkTokens are the tokens of the dark appearance.
func DarkTokens() Tokens { return darkTokens }

func makeDarkTokens() Tokens {
	ink := style.Hex("#F5F5F7")
	return Tokens{
		Dark:           true,
		Background:     style.Hex("#18181A"),
		Surface:        style.Hex("#333336"),
		SurfaceHover:   style.Hex("#3C3C3F"),
		SurfacePressed: style.Hex("#47474A"),
		Border:         style.Hex("#3A3A3D"),
		Text:           ink,
		TextMuted:      style.Hex("#98989D"),
		Accent:         Brand,
		AccentHover:    style.Hex("#2A8DFC"),
		AccentPressed:  style.Hex("#1570D6"),
		AccentText:     style.Hex("#FFFFFF"),
		Danger:         style.Hex("#FF453A"),
		Warning:        style.Hex("#FF9F0A"),
		Success:        style.Hex("#30D158"),
		Selection:      Brand.Alpha(0.4),
		Focus:          Brand.Alpha(0.6),
		Sidebar:        style.Hex("#28282A"),
		TabActive:      style.Hex("#3A3A3D"),
		Inverse:        ink,
		InverseText:    style.Hex("#1D1D1F"),
		Scrollbar:      ink.Alpha(0.25),
		Radius:         RadiusControl,
		Spacing:        SpaceUnit,
		FontSize:       Body,
		ScrollbarWidth: 8,
		Canvas:         style.Hex("#1E1E20"),
		Inset:          style.Hex("#2A2A2D"),
		Glass:          style.RGBA(0x2C, 0x2C, 0x2E, 0.72),
		GlassEdge:      style.RGBA(0xFF, 0xFF, 0xFF, 0.09),
		Line:           style.RGBA(0xFF, 0xFF, 0xFF, 0.08),
		Hover:          style.RGBA(0xFF, 0xFF, 0xFF, 0.06),
		Press:          style.RGBA(0xFF, 0xFF, 0xFF, 0.12),
		Fill:           style.RGBA(0xFF, 0xFF, 0xFF, 0.07),
		Card:           Shadow{0, 1, 3, 0, style.RGBA(0, 0, 0, 0.35)},
		Lift:           Shadow{0, 14, 40, 0, style.RGBA(0, 0, 0, 0.50)},
		Terminal: Terminal{
			Foreground:   style.Hex("#D8DEE9"),
			Background:   style.Hex("#161618"),
			Cursor:       Brand,
			CursorText:   style.Hex("#FFFFFF"),
			Selection:    Brand.Alpha(0.38),
			Match:        style.RGBA(0xF5, 0xB0, 0x00, 0.35),
			MatchCurrent: style.RGBA(0xF5, 0x8A, 0x00, 0.75),
			ANSI: [16]style.Color{
				style.Hex("#2E3440"), style.Hex("#F0626A"), style.Hex("#7FCF8A"), style.Hex("#E9C46A"),
				Brand, style.Hex("#C08CF0"), style.Hex("#5CC8D7"), style.Hex("#C9D1DC"),
				style.Hex("#5C6675"), style.Hex("#FF7B83"), style.Hex("#9BE3A5"), style.Hex("#F4D58A"),
				style.Hex("#5BA8FD"), style.Hex("#D4A9F7"), style.Hex("#86DCE6"), style.Hex("#F2F5F9"),
			},
		},
	}
}

// Tints are Apple's system colors, light then dark, for the tiles that
// tell hosts apart; the brand blue stays the accent.
var Tints = [][2]style.Color{
	{style.Hex("#28B14C"), style.Hex("#30D158")}, // green
	{style.Hex("#F59100"), style.Hex("#FF9F0A")}, // orange
	{style.Hex("#14A3BE"), style.Hex("#40C8E0")}, // teal
	{style.Hex("#AF52DE"), style.Hex("#BF5AF2")}, // purple
	{style.Hex("#5856D6"), style.Hex("#5E5CE6")}, // indigo
	{style.Hex("#FF2D55"), style.Hex("#FF375F")}, // pink
	{style.Hex("#FF3B30"), style.Hex("#FF453A")}, // red
	{style.Hex("#007AFF"), style.Hex("#0A84FF")}, // blue
}

// TintNames name the Tints, in order: what a host saves as its color.
var TintNames = []string{"green", "orange", "teal", "purple", "indigo", "pink", "red", "blue"}

// TintNamed is the tint of a name of TintNames for the mode; ok is false
// for any other name, "" too.
func (t Tokens) TintNamed(name string) (c style.Color, ok bool) {
	i := slices.Index(TintNames, name)
	if i < 0 {
		return c, false
	}
	return t.TintAt(i), true
}

// Tint is the system color picked for name, the same for every run.
func (t Tokens) Tint(name string) style.Color {
	var h uint32 = 2166136261
	for i := 0; i < len(name); i++ {
		h = (h ^ uint32(name[i])) * 16777619
	}
	p := Tints[h%uint32(len(Tints))]
	if t.Dark {
		return p[1]
	}
	return p[0]
}

// Material is the theme for content drawn on the window's material
// (vibrancy), whose own fill must stay clear for the material to show.
func (t Tokens) Material(base ui.Theme) *ui.Theme {
	th := t.Apply(base)
	th.Background = style.Transparent
	return th
}

// SidebarTheme returns the theme of the sidebar: rounded rows,
// a quiet hover and an unfocused selection in gray, on the sidebar's
// own fill (or the clear material, when clear).
func (t Tokens) SidebarTheme(base ui.Theme, clear bool) *ui.Theme {
	th := t.Apply(base)
	th.Surface = t.Sidebar
	if clear {
		th.Surface, th.Background = style.Transparent, style.Transparent
	}
	th.SurfaceHover = t.Hover
	th.SurfacePressed = t.Press
	return th
}

// For returns the tokens of the mode under the system's appearance.
func For(m Mode, systemDark bool) Tokens {
	if m.IsDark(systemDark) {
		return DarkTokens()
	}
	return LightTokens()
}

// Apply writes the tokens over a copy of base, the theme MyGo made, and
// returns it, for Context.SetTheme.
func (t Tokens) Apply(base ui.Theme) *ui.Theme {
	th := base
	th.Dark = t.Dark
	th.Background, th.Surface, th.SurfaceHover, th.SurfacePressed = t.Background, t.Surface, t.SurfaceHover, t.SurfacePressed
	th.Border, th.Text, th.TextMuted = t.Border, t.Text, t.TextMuted
	th.Accent, th.AccentHover, th.AccentPressed, th.AccentText = t.Accent, t.AccentHover, t.AccentPressed, t.AccentText
	// The brand accent stays in windows behind another, where MyGo would
	// fade it to gray.
	th.InactiveAccent = t.Accent
	th.Danger, th.Warning, th.Success = t.Danger, t.Warning, t.Success
	th.Selection, th.Focus = t.Selection, t.Focus
	th.Inverse, th.InverseText = t.Inverse, t.InverseText
	th.Scrollbar, th.ScrollbarWidth = t.Scrollbar, t.ScrollbarWidth
	th.Radius, th.Spacing, th.FontSize = t.Radius, t.Spacing, t.FontSize
	return &th
}

// Luminance is the relative luminance of c (WCAG 2), ignoring alpha.
func Luminance(c style.Color) float64 {
	ch := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
}

// Contrast is the WCAG contrast ratio of two opaque colors.
func Contrast(a, b style.Color) float64 {
	la, lb := Luminance(a), Luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// TintAt returns the i-th system tint for the mode: 0 green, 1 orange,
// 2 teal, 3 purple, 4 indigo, 5 pink, 6 red, 7 blue.
func (t Tokens) TintAt(i int) style.Color {
	p := Tints[((i%len(Tints))+len(Tints))%len(Tints)]
	if t.Dark {
		return p[1]
	}
	return p[0]
}
