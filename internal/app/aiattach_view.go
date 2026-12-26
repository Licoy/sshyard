package app

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type aiAttachmentPreview struct {
	file *aiAttach
	open bool
}

func (f *aiAttach) format() string {
	if f.mime != "" {
		_, format, _ := strings.Cut(f.mime, "/")
		return strings.ToUpper(format)
	}
	if ext := filepath.Ext(f.name); ext != "" {
		return strings.ToUpper(strings.TrimPrefix(ext, "."))
	}
	return "TXT"
}

// attachStrip shares chips between the composer and sent messages, with
// removal available only in the composer: each one row tall, a thumbnail
// or the file's icon flush with its start, its name and kind beside it.
func (a *App) attachStrip(tok theme.Tokens, m locales.Messages, files []*aiAttach, remove func(i int)) {
	side := theme.Space(10)
	ui.Row().Key("attach").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space(2))).Children(func() {
		for i, f := range files {
			end := theme.Space(3)
			if remove != nil {
				end = theme.Space(1)
			}
			ui.Row().Key("at:"+strconv.Itoa(i)).Style(s.MaxWidth(theme.Space(55)), s.Shrink(1), s.MinWidth(0), s.Height(side), s.Gap(theme.Space(1)), s.Padding(0, end, 0, 0), s.Align(s.Center), s.Radius(theme.RadiusControl), s.BorderWidth(1), s.BorderColor(tok.Line), s.Overflow(s.Clip), s.Dynamic(val(func() s.Attr { return s.Background(a.contentSurfaceFill(tok.Inset)) }))).Label(val(func() string { return f.name })).Children(func() {
				on(func() bool { return f.bmp != nil }, func(pic bool) {
					var body ui.Element
					if pic {
						preview := val(func() string { return m.AiPreviewAttachment(f.name) })
						body = ui.ButtonBase().Key("preview").Style(s.Cursor(s.CursorPointer)).Label(preview).Tooltip(preview).OnClick(func() {
							a.attachmentPreview = &aiAttachmentPreview{file: f, open: true}
						})
					} else {
						body = ui.Row().Key("file").Tooltip(val(func() string { return f.name }))
					}
					body.Style(s.Shrink(1), s.MinWidth(0), s.Gap(theme.Space(2)), s.Align(s.Center)).Children(func() {
						if pic {
							ui.Image(picture(func() *ui.Bitmap { return f.bmp })).Fit(ui.Cover).Style(s.Width(side), s.Height(side), s.NoShrink(true))
						} else {
							ui.Box().Style(s.Width(side), s.Height(side), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Background(tok.Fill)).Children(func() {
								ui.Icon(val(func() *ui.SVG { return f.icon().SVG })).Style(s.Width(theme.Space(4)), s.Height(theme.Space(4)), s.TextColor(tok.TextMuted))
							})
						}
						ui.Column().Style(s.Shrink(1), s.MinWidth(0), s.MaxWidth(theme.Space(35))).Children(func() {
							ui.Text(val(func() string { return f.name })).Style(s.FontSize(theme.Footnote), s.FontWeight(500), s.SingleLine(true), s.Shrink(1))
							ui.Text(val(func() string { return f.format() + " · " + humanSize(int64(len(f.data))) })).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted), s.SingleLine(true), s.Shrink(1))
						})
					})
				})
				if remove != nil {
					IconButton{Icon: icons.Close, Label: m.AiRemoveAttachment(f.name), Size: Tiny}.Show(func() { remove(i) }).Style(s.NoShrink(true))
				}
			})
		}
	})
}

func (a *App) aiAttachmentPreviewView(m locales.Messages, tok theme.Tokens) {
	c := ui.Current()
	anew(func() *aiAttachmentPreview { return a.attachmentPreview }, func(p *aiAttachmentPreview) {
		if p == nil {
			return
		}
		ww := func() float32 { return c.Size().Get().Width }
		wh := func() float32 { return c.Size().Get().Height }
		width := s.Dynamic(func() s.Attr { return s.Width(min(float32(960), max(0, ww()-theme.Space(24)))) })
		height := s.Dynamic(func() s.Attr { return s.Height(min(float32(640), max(0, wh()-theme.Space(48)))) })
		modal(&p.open, func(panel ui.Element) {
			sheet(panel, tok)
			ui.Column().Style(width, s.Gap(theme.Space(3))).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space(2))).Children(func() {
					ui.Text(val(func() string { return p.file.name })).Style(s.FontSize(theme.Title3), s.FontWeight(600), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
					IconButton{Icon: icons.Close, Label: m.ClosePreview()}.Show(func() {
						p.open = false
					})
				})
				ui.Image(picture(func() *ui.Bitmap { return p.file.bmp })).Fit(ui.ScaleDown).Style(width, height, s.Radius(theme.RadiusControl), s.Background(tok.Canvas)).Label(val(func() string { return m.AiPreviewAttachment(p.file.name) }))
			})
		})
		when(func() bool { return !p.open }, func() {
			a.attachmentPreview = nil
		})
	})
}
