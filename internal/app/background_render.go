package app

import (
	"github.com/Licoy/sshyard/internal/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) chromeFill(col s.Color) s.Color {
	if a.hasBackground() {
		col.A = 255
		return col.Alpha(float32(a.effectiveBackground().ChromeOpacity) / 100)
	}
	return col
}

func (a *App) backgroundContentFill(col s.Color) s.Color {
	if a.hasBackground() {
		col.A = 255
		return col.Alpha(float32(a.effectiveBackground().ContentOpacity) / 100)
	}
	return col
}

func (a *App) contentRegionFill(col s.Color) s.Color {
	if a.hasBackground() {
		return a.backgroundContentFill(col)
	}
	return s.Transparent
}

func (a *App) editorWindowFill(col s.Color) s.Color {
	if a.hasBackground() {
		return a.backgroundContentFill(col)
	}
	return s.Transparent
}

func (a *App) editorChromeFill(col s.Color) s.Color {
	if a.hasBackground() {
		return a.chromeFill(col)
	}
	return s.Transparent
}

// contentSurfaceFill leaves the owning content region as the only image tint;
// cards must not hide the image or compound that region's configured opacity.
// Controls and overlays retain their own readable fills.
func (a *App) contentSurfaceFill(col s.Color) s.Color {
	if a.hasBackground() || a.clearContent {
		return s.Transparent
	}
	return col
}

func (a *App) contentCard(tok theme.Tokens) ui.Element {
	return card(tok).Style(s.Dynamic(val(func() s.Attr { return s.Background(a.contentSurfaceFill(tok.Inset)) })))
}

// paintBackground resets even alpha images and contain letterboxes to the same
// opaque canvas before drawing the image in full-window coordinates.
func (a *App) paintBackground(p *ui.Painter, window ui.Rect, tok theme.Tokens) {
	fit := ui.Cover
	if a.effectiveBackground().Fit == "contain" {
		fit = ui.Contain
	}
	p.Fill(window, tok.Canvas, 0)
	p.Image(a.background.bmp, window, fit)
}

// paneBackground replaces the region's tint inside the card, preserving each
// pane's palette without compounding ContentOpacity with the region beneath it.
func (a *App) paneBackground(pane ui.Element, tok theme.Tokens, col func() s.Color) {
	size := ui.Current().Size()
	pane.Draw(func(p *ui.Painter, r ui.Rect) {
		if !a.hasBackground() {
			return
		}
		sz := size.Peek() // the Watch below repaints as it changes
		window := ui.Rect{W: sz.Width, H: sz.Height}
		p.Clip(r, theme.RadiusCard, func() {
			a.paintBackground(p, window, tok)
			p.Fill(r, a.backgroundContentFill(col()), 0)
		})
	})
	type image struct {
		bmp  *ui.Bitmap
		fit  string
		size ui.Size
		fill s.Color
	}
	ui.Watch(val(func() image {
		return image{a.background.bmp, a.effectiveBackground().Fit, size.Get(), a.backgroundContentFill(col())}
	}), func(_, _ image) { pane.Repaint() })
}

// backgroundSeparator gives a standalone edge the same image tint as its band.
func (a *App) backgroundSeparator(edge, fill s.Color) ui.Element {
	el := ui.Box().Style(s.Background(val(func() s.Color {
		if a.hasBackground() {
			return fill
		}
		return edge
	})))
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		if a.hasBackground() {
			p.Fill(r, edge, 0)
		}
	})
	return el
}
