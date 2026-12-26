package app

import (
	"errors"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/ai/history"
	"github.com/Licoy/sshyard/internal/aibrands"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A saved host keeps its AI conversations (internal/ai/history), sealed by
// the keychain: a pane saves its own as each turn ends, as it starts
// another and as it closes, and can open one again from its history to
// carry on.

// chatHistory is the store of the conversations, nil while the keychain
// is locked.
func (a *App) chatHistory() *history.Store {
	if a.p.DataDir == "" || !a.unlocked() || a.kc == nil {
		return nil
	}
	return history.New(filepath.Join(a.p.DataDir, "ai-history"), a.kc)
}

// deleteHostChats removes ciphertext files without reading or decrypting them.
func (a *App) deleteHostChats(host string) error {
	if a.p.DataDir == "" {
		return keychain.ErrUnavailable
	}
	return history.New(filepath.Join(a.p.DataDir, "ai-history"), a.kc).DeleteHost(host)
}

// loadChats reads saved summaries without requesting system authorization.
func (a *App) loadChats(host string) ([]history.Summary, error) {
	if !a.unlocked() {
		return nil, keychain.ErrLocked
	}
	if list, ok := a.chatList[host]; ok {
		return list, nil
	}
	st := a.chatHistory()
	if st == nil {
		return nil, keychain.ErrUnavailable
	}
	list, err := st.List(host)
	if err != nil {
		return nil, err
	}
	if a.chatList == nil {
		a.chatList = map[string][]history.Summary{}
	}
	a.chatList[host] = list
	return list, nil
}

// keepsChats is whether the pane's conversations are saved: those on a
// saved host.
func (a *App) keepsChats(c *conn) bool {
	if c == nil || c.ai == nil || isTemp(c.host.ID) {
		return false
	}
	_, ok := a.store.Get(c.host.ID)
	return ok
}

// noteQuestion starts the pane's conversation with its first question:
// its ID and its title.
func (a *App) noteQuestion(c *conn, text string, files []*aiAttach) {
	if c.ai.conv == "" {
		c.ai.conv, c.ai.created = history.NewID(), time.Now()
		// The first ACP question can still be initializing when later
		// questions are queued. Bind those entries to this conversation.
		for i := range c.ai.queue {
			if c.ai.queue[i].dest.conv == "" {
				c.ai.queue[i].dest.conv = c.ai.conv
			}
		}
	}
	if c.ai.title == "" {
		c.ai.title = history.Title(text)
		if c.ai.title == "" && len(files) > 0 {
			c.ai.title = files[0].name
		}
	}
}

// saveChat keeps the pane's conversation, once it has one.
func (a *App) saveChat(c *conn) (err error) {
	defer func() {
		if err != nil {
			if a.closing {
				log.Print("sshyard: AI conversation save failed during close")
			} else {
				a.historyFailure(true)
			}
		}
	}()
	if !a.keepsChats(c) || c.ai.conv == "" || len(c.ai.items) == 0 {
		return nil
	}
	st := a.chatHistory()
	if st == nil {
		return keychain.ErrLocked
	}
	conv := history.Conversation{ID: c.ai.conv, Host: c.host.ID, Title: c.ai.title, Agent: c.ai.agent, Provider: c.ai.provider,
		Model: c.ai.model, CustomModel: c.ai.customModel, Effort: c.ai.effort,
		Created: c.ai.created, Updated: time.Now(), Messages: c.ai.msgs}
	if c.ai.acpSID != "" {
		conv.ACP = &history.ACPSession{ID: c.ai.acpSID, Agent: c.ai.acpAgent, Cwd: c.ai.acpCwd}
	}
	if c.ai.agent == "builtin" && c.ai.provider != "" {
		if p := a.paneProvider(c); p != nil && conv.Model == "" {
			conv.Model = p.Model
		}
	}
	for i, it := range c.ai.items {
		if c.ai.interrupting && i >= c.ai.turnStart {
			var keep bool
			it, keep = interruptedAIItem(it)
			if !keep {
				continue
			}
		}
		if it.kind == "think" && strings.TrimSpace(it.text) == "" {
			continue
		}
		item := history.Item{Kind: it.kind, Text: it.text}
		for _, f := range it.files {
			item.Files = append(item.Files, history.File{Name: f.name, MIME: f.mime})
		}
		if it.kind == "tool" {
			card := it.tool
			item.Tool = &card
		}
		conv.Items = append(conv.Items, item)
	}
	if c.ai.interrupting {
		conv.Items = append(conv.Items, history.Item{Kind: "interrupted"})
	}
	delete(a.chatList, c.host.ID)
	return st.Save(conv)
}

func (a *App) historyFailure(save bool) {
	a.toasts = append(a.toasts, func(m locales.Messages) ui.Toast {
		text := m.AiHistoryLoadFailed()
		if save {
			text = m.AiHistorySaveFailed()
		}
		return ui.Toast{Title: text, Type: "error"}
	})
}

// withAISecrets resumes only if the pane still shows the intended conversation.
func (a *App) withAISecrets(c *conn, after func()) {
	state, gen := c.ai, c.ai.gen
	a.withSecrets(func() {
		if a.conns[c.id] == c && c.ai == state && state.gen == gen && !state.running {
			after()
		}
	})
}

// resetChat empties the pane for a new conversation, the current one
// left as it was saved.
func (a *App) resetChat(c *conn) {
	a.invalidateAI(c)
	if c.ai.acp != nil {
		c.ai.acp.close()
		c.ai.acp = nil
	}
	c.ai.turn++
	c.ai.running, c.ai.cancel, c.ai.paused = false, nil, false
	c.ai.interrupting, c.ai.turnStart = false, 0
	c.ai.sess, c.ai.box, c.ai.tools, c.ai.msgs = nil, nil, nil, nil
	c.ai.items, c.ai.input, c.ai.attach, c.ai.task = nil, "", nil, ""
	c.ai.queue, c.ai.ctxUsed, c.ai.ctxSize, c.ai.ctxExact = nil, 0, 0, false
	c.ai.conv, c.ai.title, c.ai.created = "", "", time.Time{}
	c.ai.acpSID, c.ai.acpAgent, c.ai.acpCwd = "", "", ""
	c.ai.gen++
	c.ai.toEnd()
	a.focusReq = c.id
}

// NewChat saves the pane's conversation and starts another.
func (a *App) NewChat(id int) {
	c := a.conns[id]
	if c == nil || c.ai == nil || c.ai.running {
		return
	}
	if !a.unlocked() && a.keepsChats(c) && len(c.ai.items) > 0 {
		a.withAISecrets(c, func() { a.NewChat(id) })
		return
	}
	if err := a.saveChat(c); err != nil {
		return
	}
	a.resetChat(c)
}

// ClearChat forgets the pane's conversation, from the history too, and
// starts another.
func (a *App) ClearChat(id int) {
	c := a.conns[id]
	if c == nil || c.ai == nil || c.ai.running {
		return
	}
	if c.ai.conv != "" && a.keepsChats(c) {
		if !a.unlocked() {
			a.withAISecrets(c, func() { a.ClearChat(id) })
			return
		}
		if err := a.forgetChat(c.host.ID, c.ai.conv); err != nil {
			return
		}
	}
	a.resetChat(c)
}

// forgetChat deletes host's conversation id from the history.
func (a *App) forgetChat(host, id string) error {
	st := a.chatHistory()
	if st == nil {
		a.historyFailure(false)
		return keychain.ErrLocked
	}
	if err := st.Delete(host, id); err != nil {
		a.historyFailure(false)
		return err
	}
	delete(a.chatList, host)
	return nil
}

// DeleteChat deletes host's conversation id; a pane showing it starts another.
func (a *App) DeleteChat(host, id string) {
	if !a.unlocked() {
		a.withSecrets(func() { a.DeleteChat(host, id) })
		return
	}
	for _, c := range a.conns {
		if c.ai != nil && c.host.ID == host && c.ai.conv == id && c.ai.running {
			return
		}
	}
	if err := a.forgetChat(host, id); err != nil {
		return
	}
	for _, c := range a.conns {
		if c.ai != nil && c.host.ID == host && c.ai.conv == id {
			a.resetChat(c)
		}
	}
}

// OpenChat shows the pane's host's conversation id in the pane, to carry
// on, after saving the one it showed. The built-in agent takes it up
// where it was, from its messages or, saved without them, from what the
// pane showed; an external agent loads the session it had, or is told
// the conversation again (sendACP).
func (a *App) OpenChat(paneID int, id string) {
	c := a.conns[paneID]
	if c == nil || c.ai == nil || id == c.ai.conv {
		return
	}
	if c.ai.running {
		a.toasts = append(a.toasts, func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.AiHistoryBusy()} })
		return
	}
	if !a.unlocked() {
		a.withAISecrets(c, func() { a.OpenChat(paneID, id) })
		return
	}
	st := a.chatHistory()
	if st == nil {
		return
	}
	conv, err := st.Load(c.host.ID, id)
	if err != nil {
		if errors.Is(err, history.ErrNotFound) {
			delete(a.chatList, c.host.ID)
		}
		a.toasts = append(a.toasts, func(m locales.Messages) ui.Toast {
			return ui.Toast{Title: m.AiHistoryLoadFailed(), Type: "error"}
		})
		return
	}
	if err := a.saveChat(c); err != nil {
		return
	}
	a.resetChat(c)
	if conv.Agent == "builtin" || settings.IsACP(conv.Agent) {
		c.ai.agent = conv.Agent
	}
	if a.providerByID(conv.Provider) != nil {
		c.ai.provider, c.ai.model, c.ai.effort = conv.Provider, conv.Model, conv.Effort
		c.ai.customModel = conv.CustomModel
	}
	for _, it := range conv.Items {
		item := aiItem{kind: it.Kind, text: it.Text}
		for _, f := range it.Files {
			item.files = append(item.files, &aiAttach{name: f.Name, mime: f.MIME})
		}
		if it.Tool != nil {
			item.tool = *it.Tool
		}
		c.ai.items = append(c.ai.items, item)
	}
	c.ai.conv, c.ai.title, c.ai.created, c.ai.msgs = conv.ID, conv.Title, conv.Created, conv.Messages
	if s := conv.ACP; s != nil {
		c.ai.acpSID, c.ai.acpAgent, c.ai.acpCwd = s.ID, s.Agent, s.Cwd
	}
	c.ai.toEnd()
	a.saveLayout()
}

// chatWhen is when a conversation was last carried on: the time today,
// the day this year, else the date.
func chatWhen(t, now time.Time) string {
	t = t.Local()
	switch {
	case t.YearDay() == now.YearDay() && t.Year() == now.Year():
		return t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("01-02 15:04")
	}
	return t.Format("2006-01-02")
}

// chatLead is the mark of a conversation in a list: its model's or ACP
// agent's brand, else the robot.
func (a *App) chatLead(tok theme.Tokens, s history.Summary) func() {
	return func() {
		if settings.IsACP(s.Agent) {
			if cfg, ok := a.settings.ACP(s.Agent); ok {
				if icon := aibrands.Agent(cfg.Agent); icon != nil {
					brandImage(icon, 16)
					return
				}
			}
		} else if p := a.providerByID(s.Provider); p != nil {
			brandImage(aibrands.Model(s.Model, *p), 16)
			return
		}
		ui.Icon(icons.Robot.SVG).Style(style.Width(16), style.Height(16), style.TextColor(tok.TextMuted))
	}
}

// chatTitle is how a list names a conversation.
func chatTitle(m locales.Messages, s history.Summary) string {
	if s.Title == "" {
		return m.AiUntitled()
	}
	return s.Title
}

// historyButton opens the pane's host's saved conversations: a search
// field, then each with its model and when, the one shown checked, and a
// button to delete it. It is for a host that keeps conversations
// (keepsChats).
func (a *App) historyButton(cn *conn, tok theme.Tokens, m locales.Messages) ui.Element {
	key := "aihist:" + strconv.Itoa(cn.id)
	open := func() bool { return a.menu.key == key }
	list := func() {
		a.menu = dropMenu{key: key}
		cn.ai.hquery = ""
	}
	el := liveIconButton(func() IconButton {
		return IconButton{Icon: icons.History, Label: m.AiChatHistory(), Size: Tiny, Disabled: cn.ai.running, Active: open()}
	}, func() {
		switch {
		case open():
			a.menu = dropMenu{}
		case !a.unlocked():
			a.withAISecrets(cn, list)
		default:
			list()
		}
	}).Role(ui.RoleMenuButton).Expanded(val(open))
	ui.PopoverBase(el, a.menuOpen(key), part2(func(panel ui.Element) {
		menuLook(panel.Role(ui.RoleMenu).FocusGroup(ui.Vertical).Style(style.Width(300)), tok, 300)
		a.chatPanel(cn, tok, m)
	}), ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: 4})
	return el
}

// chatPanel is what historyButton opens.
func (a *App) chatPanel(cn *conn, tok theme.Tokens, m locales.Messages) {
	note := func(text string, col style.Color) {
		ui.Text(text).Style(style.FontSize(theme.Footnote), style.TextColor(col), style.Padding(6, 8))
	}
	const failed, none, some = 0, 1, 2
	on(func() int {
		switch all, err := a.loadChats(cn.host.ID); {
		case err != nil:
			return failed
		case len(all) == 0:
			return none
		}
		return some
	}, func(what int) {
		switch what {
		case failed:
			note(m.AiHistoryLoadFailed(), tok.Danger)
			return
		case none:
			note(m.AiHistoryEmpty(), tok.TextMuted)
			return
		}
		shown := computed(func() []history.Summary {
			all, _ := a.loadChats(cn.host.ID)
			q := strings.ToLower(strings.TrimSpace(cn.ai.hquery))
			var shown []history.Summary
			for _, s := range all {
				if q == "" || strings.Contains(strings.ToLower(chatTitle(m, s)), q) {
					shown = append(shown, s)
				}
			}
			return shown
		})
		pick := func(id string) {
			a.menu = dropMenu{}
			a.OpenChat(cn.id, id)
		}
		in := formTextInput(&cn.ai.hquery).Placeholder(m.AiSearchChats()).OnSubmit(func() {
			if list := shown(); len(list) > 0 {
				pick(list[0].ID)
			}
		})
		in.Label(m.AiSearchChats()).Style(style.FontSize(theme.Footnote), style.Width(style.Fill), style.Margin(0, 0, 4, 0)).AutoFocus()
		gutterScroll(ui.ScrollView().Style(style.MaxHeight(menuHeight), style.Width(style.Fill))).Children(func() {
			ui.Column().Style(style.Width(style.Fill)).Children(func() {
				now := time.Now()
				rows(shown, func(_ int, s history.Summary) {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(2)).Children(func() {
						row := ui.ButtonBase().Role(ui.RoleMenuItemCheckBox).Checked(val(func() bool { return s.ID == cn.ai.conv })).OnClick(func() { pick(s.ID) })
						menuRowLook(row, tok, menuEntry{Lead: a.chatLead(tok, s), Label: chatTitle(m, s), Note: chatWhen(s.Updated, now),
							Checked: s.ID == cn.ai.conv}, false)
						row.Style(style.Grow(1), style.Shrink(1), style.MinWidth(0))
						IconButton{Icon: icons.Delete, Label: m.AiDeleteChat(), Size: Small, Danger: true}.Show(func() {
							cn.ai.drop = s.ID
							a.menu = dropMenu{}
						})
					})
				})
				show(func() bool { return len(shown()) == 0 }, func() { note(m.AiNoChats(), tok.TextMuted) })
			})
		})
	})
}

// chatConfirm asks before the pane's conversation, or one of its
// history, is deleted.
func (a *App) chatConfirm(cn *conn, m locales.Messages) {
	show(func() bool { return cn.ai.drop != "" }, func() {
		open := true
		title, body, ok := m.AiClearChatTitle(), m.AiClearChatBody(), m.AiClear()
		if cn.ai.drop != cn.ai.conv {
			title, body, ok = m.AiDeleteChatTitle(), m.AiDeleteChatBody(), m.Delete()
		}
		ask(&open, func() string { return title }, func() string { return body }, ui.AlertButton{Label: m.Cancel()}, ui.AlertButton{Label: ok, OnClick: func() {
			if cn.ai.drop == cn.ai.conv {
				a.ClearChat(cn.id)
			} else {
				a.DeleteChat(cn.host.ID, cn.ai.drop)
			}
			cn.ai.drop = ""
		}})
		when(func() bool { return !open }, func() { cn.ai.drop = "" })
	})
}

// recentChats lists, on an empty pane, the host's latest conversations
// to carry on.
func (a *App) recentChats(cn *conn, tok theme.Tokens, m locales.Messages) {
	type recent struct {
		list []history.Summary
		note string
	}
	anewValue(func() (r recent) {
		if !a.keepsChats(cn) {
			return r
		}
		list, err := a.loadChats(cn.host.ID)
		switch {
		case errors.Is(err, keychain.ErrLocked):
			r.note = m.SecretsLockedTitle()
		case err != nil:
			r.note = m.AiHistoryLoadFailed()
		default:
			r.list = list[:min(len(list), 3)]
		}
		return r
	}, func(r recent) {
		if r.note != "" {
			ui.Text(r.note).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.Margin(theme.Space(4), 0, 0, 0))
			return
		}
		if len(r.list) == 0 {
			return
		}
		ui.Column().Style(style.Width(300), style.MaxWidth(300), style.Margin(theme.Space(4), 0, 0, 0), style.Gap(2)).Children(func() {
			ui.Text(m.AiRecentChats()).Style(style.FontSize(theme.Caption), style.FontWeight(600), style.TextColor(tok.TextMuted), style.Padding(0, 8, 4, 8))
			now := time.Now()
			for _, s := range r.list {
				row := ui.ButtonBase().OnClick(func() { a.OpenChat(cn.id, s.ID) })
				menuRowLook(row, tok, menuEntry{Lead: a.chatLead(tok, s), Label: chatTitle(m, s), InlineNote: chatWhen(s.Updated, now)}, false)
			}
		})
	})
}
