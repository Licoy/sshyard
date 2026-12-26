package app

import (
	"cmp"

	"github.com/Licoy/sshyard/internal/fonts"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// listFonts lists the installed families; tests replace it.
var listFonts = fonts.List

// fontState is what the font settings choose among and what is in effect.
type fontState struct {
	list            []fonts.Family
	loading, loaded bool
	// ui, term and fallback are the families in effect: the chosen ones,
	// or "" (the system's) for one not installed.
	ui, term, fallback string
	// missing are chosen families that are not installed, to tell of.
	missing []string
	// the combobox choices
	uiSel, termSel, fallbackSel string
}

// loadFonts lists the installed families off the UI thread, once.
func (a *App) loadFonts() {
	if a.fonts.loading {
		return
	}
	a.fonts.loading = true
	list := listFonts
	go func() {
		l := list()
		a.post(func() {
			a.fonts.list, a.fonts.loaded = l, true
			a.resolveFonts(true, true, true)
		})
	}()
}

// resolveFonts puts the chosen families in effect, those installed: a
// family the system lacks falls back to the system's font, and when
// reportUI or reportTerm, the user hears of it.
func (a *App) resolveFonts(reportUI, reportTerm, reportFallback bool) {
	pick := func(name string, report bool) string {
		// Until the list is in, a family is taken as installed: text
		// falls back glyph by glyph to the system's fonts anyway.
		if name == "" || !a.fonts.loaded || fonts.Has(a.fonts.list, name) {
			return name
		}
		if report {
			a.fonts.missing = append(a.fonts.missing, name)
		}
		return ""
	}
	a.fonts.ui = pick(a.settings.UIFont, reportUI)
	a.fonts.term = pick(a.settings.TerminalFont, reportTerm)
	a.fonts.fallback = pick(a.settings.TerminalFallbackFont, reportFallback)
	fam := a.termFamily()
	for _, c := range a.conns {
		if c.tv != nil {
			c.tv.family = fam
		}
	}
}

// termFamily is the terminal's font: the chosen family, then the chosen
// fallback family and the system's monospaced font for what it lacks
// (CJK, symbols), then the system's fallbacks.
func (a *App) termFamily() string {
	fam := "monospace"
	if a.fonts.fallback != "" && a.fonts.fallback != a.fonts.term {
		fam = a.fonts.fallback + ", " + fam
	}
	if a.fonts.term != "" {
		fam = a.fonts.term + ", " + fam
	}
	return fam
}

// fontToasts tells of chosen families that are not installed.
func (a *App) fontToasts(m locales.Messages) {
	c := ui.Current()
	for _, n := range a.fonts.missing {
		c.AddToast(ui.Toast{Title: m.ErrFontMissing(n), Type: "error"})
	}
	a.fonts.missing = nil
}

// fontOptions are a font setting's choices: the system's default first,
// then the families.
func fontOptions(def string, fs []fonts.Family) []string {
	opts := make([]string, 0, len(fs)+1)
	opts = append(opts, def)
	for _, f := range fs {
		opts = append(opts, f.Name)
	}
	return opts
}

// fontPicker is a font setting's combobox, which typing filters;
// choose gets a new family, "" for the system's.
func (a *App) fontPicker(label, def string, sel *string, cur func() string, fs func() []fonts.Family, choose func(string)) {
	linked(sel, func() string { return cmp.Or(cur(), def) })
	formCombobox(sel, func() []string { return fontOptions(def, fs()) }, s.Width(220)).Label(label).OnChange(func() {
		if *sel == def {
			choose("")
			return
		}
		choose(*sel)
	})
}

// uiFontPreview and termFontPreview show the fonts in effect: a line of the interface's, and
// a few of the terminal's, in its colors at its size, CJK included.
func (a *App) uiFontPreview(m locales.Messages, tok theme.Tokens) {
	ui.Column().Key("uipreview").Style(s.Width(s.Fill), s.Padding(10, 14), s.Gap(4)).Children(func() {
		el := ui.Text(m.FontPreviewText()).Style(s.FontSize(theme.Title3))
		el.Style(s.Dynamic(val(func() s.Attr {
			if a.fonts.ui != "" {
				return s.Of(s.Font(a.fonts.ui))
			}
			return s.Of()
		})))
		el = ui.Text("The quick brown fox jumps over the lazy dog · 敏捷的棕色狐狸 0123456789").Style(s.FontSize(theme.Body), s.TextColor(tok.TextMuted))
		el.Style(s.Dynamic(val(func() s.Attr {
			if a.fonts.ui != "" {
				return s.Of(s.Font(a.fonts.ui))
			}
			return s.Of()
		})))
	})
}

// spaceTerm sets the terminal's row height and cell width from the
// settings.
func (a *App) spaceTerm(tv *termView) {
	tv.lineHeight = float32(a.settings.TerminalLineHeight) / 100
	tv.charWidth = float32(a.settings.TerminalCharWidth) / 100
}

func (a *App) termFontPreview(tok theme.Tokens) {
	type look struct {
		family     string
		size       float32
		line, char int
		pal        theme.Terminal
	}
	anewValue(func() look {
		return look{a.termFamily(), float32(a.settings.TerminalFontSize), a.settings.TerminalLineHeight, a.settings.TerminalCharWidth, a.termPalette(tok)}
	}, func(v look) {
		// The rows and the cells as the terminal measures them, the cells'
		// extra width spread after each character.
		tv := termView{fontSize: v.size, family: v.family}
		tv.metrics(1)
		natural := tv.cellW
		a.spaceTerm(&tv)
		tv.metrics(1)
		line := func(parts ...ui.Span) {
			ui.Spans(parts).Style(s.Font(v.family), s.LetterSpacing(tv.cellW-natural), s.FontSize(v.size), s.LineHeight(tv.cellH/v.size))
		}
		ansi := v.pal.ANSI
		// The padding is the card's inset: a margin would add to the width.
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, 14, 12, 14)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(2), s.Radius(theme.RadiusControl), s.BorderWidth(1), s.BorderColor(tok.Line), s.Background(v.pal.Background), s.TextColor(v.pal.Foreground)).Children(func() {
				line(ui.Span{Text: "demo@sshyard", Style: s.TextColor(ansi[10])}, ui.Span{Text: ":"}, ui.Span{Text: "~/projects", Style: s.TextColor(ansi[12])}, ui.Span{Text: "$ ls -la"})
				line(ui.Span{Text: "drwxr-xr-x  4 demo staff  128 "}, ui.Span{Text: "src/", Style: s.Of(s.TextColor(ansi[12]), s.FontWeight(700))})
				line(ui.Span{Text: "-rw-r--r--  1 demo staff 2.1K 你好世界.md  ", Style: s.TextColor(v.pal.Foreground)}, ui.Span{Text: "0O 1lI {}[] => != ✓", Style: s.TextColor(ansi[11])})
			})
		})
	})
}
