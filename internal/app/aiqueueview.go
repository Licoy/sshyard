package app

import (
	"strconv"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) aiQueueControls(cn *conn, tok theme.Tokens, m locales.Messages) {
	show(func() bool { return len(cn.ai.queue) > 0 }, func() {
		tip := val(func() string { return m.AiQueued(strconv.Itoa(len(cn.ai.queue))) })
		ui.Row().Style(style.Width(style.Fill), style.Gap(theme.Space(1)), style.Align(style.Center), style.Padding(0, theme.Space(2))).
			Label(tip).Tooltip(tip).Children(func() {
			ui.Icon(icons.Tmux.SVG).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(tok.Accent))
			ui.Text(tip).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Shrink(1))
			show(func() bool { return !cn.ai.running }, func() {
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Run, Label: m.AiQueueResume(), Size: Tiny,
						Disabled: !cn.ai.queueReady() || a.unlistedModel(cn) != nil}
				}, func() { a.resumeAIQueue(cn) })
				IconButton{Icon: icons.Delete, Label: m.AiQueueRemove(), Size: Tiny, Danger: true}.Show(func() {
					if !cn.ai.running && len(cn.ai.queue) > 0 {
						cn.ai.dropQueuedAI()
					}
				})
			})
		})
	})
}
