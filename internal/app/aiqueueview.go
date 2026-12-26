package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The menu resolves a chosen row by index. Keep its entries pinned to
// their original questions even if a turn finishes with the submenu open.
type aiQueueMenu struct {
	pane  *conn
	state *aiState
	rows  [maxAIQueue]*aiQueued
	count int
}

func (cn *conn) queueMenu() aiQueueMenu {
	v := aiQueueMenu{pane: cn, state: cn.ai}
	v.count = copy(v.rows[:], cn.ai.queue)
	return v
}

func (v *aiQueueMenu) available(a *App, i int) bool {
	cn, s := v.pane, v.state
	if a.closing || a.appLocked() || a.page != pageWorkspace || a.conns[cn.id] != cn || cn.ai != s ||
		i < 0 || i >= v.count || i >= len(s.queue) || s.queue[i] != v.rows[i] ||
		s.interrupting || s.steer != nil || v.rows[i].dest != cn.aiDestination() {
		return false
	}
	if r := s.acp; r != nil && r.draft != nil && r.draft.queued == v.rows[i] {
		return false
	}
	t, _ := a.ws.Locate(cn.id)
	return t != nil && t == a.ws.ActiveTab()
}

func (v *aiQueueMenu) emptyDraft() bool {
	return v.state.input == "" && len(v.state.attach) == 0
}

func (v *aiQueueMenu) remove(a *App, i int, edit bool) {
	if !v.available(a, i) || edit && !v.emptyDraft() {
		return
	}
	s := v.state
	s.queue = slices.Delete(s.queue, i, i+1)
	if edit {
		s.input, s.attach = v.rows[i].input, v.rows[i].files
		s.gen++
		s.attachGen++
		a.showPane(v.pane)
	}
}

func (v *aiQueueMenu) entries(a *App, m locales.Messages) []menuEntry {
	out := make([]menuEntry, 0, v.count)
	for i, q := range v.rows[:v.count] {
		ic := icons.Send
		title, _, _ := strings.Cut(strings.TrimSpace(q.input), "\n")
		if len(q.files) > 0 {
			ic = icons.Attach
			if title != "" {
				title += " · "
			}
			title += q.files[0].name
		}
		label := strconv.Itoa(i+1) + " · " + historySnippetName(a.pv(shownName(title)))
		blocked := !v.available(a, i)
		out = append(out, menuEntry{Icon: ic, Label: label, Disabled: blocked, Sub: []menuEntry{
			{Icon: icons.Edit, Label: m.Edit(), Disabled: blocked || !v.emptyDraft(), Do: func() { v.remove(a, i, true) }},
			{Icon: icons.Delete, Label: m.Delete(), Disabled: blocked, Danger: true, Do: func() { v.remove(a, i, false) }},
		}})
	}
	return out
}

func (a *App) aiQueueControls(cn *conn, tok theme.Tokens, m locales.Messages) {
	anew(cn.queueMenu, func(v aiQueueMenu) {
		if v.count == 0 {
			return
		}
		tip := m.AiQueued(strconv.Itoa(v.count))
		ui.Row().Style(style.Width(style.Fill), style.Gap(theme.Space(1)), style.Align(style.Center), style.Padding(0, theme.Space(2))).Children(func() {
			a.menuButton("aiqueue:"+strconv.Itoa(cn.id), func() IconButton {
				return IconButton{Icon: icons.Tmux, Label: tip, Size: Tiny, Prominent: true}
			}, func() []menuEntry { return v.entries(a, m) }, menuLayout{fit: true})
			ui.Text(tip).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Shrink(1))
			show(func() bool { return !cn.ai.running }, func() {
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Run, Label: m.AiQueueResume(), Size: Tiny,
						Disabled: !cn.ai.queueReady() || a.unlistedModel(cn) != nil}
				}, func() {
					if v.available(a, 0) {
						a.resumeAIQueue(cn)
					}
				})
				IconButton{Icon: icons.Delete, Label: m.AiQueueRemove(), Size: Tiny, Danger: true}.Show(func() {
					if !cn.ai.running {
						v.remove(a, 0, false)
					}
				})
			})
		})
	})
}
