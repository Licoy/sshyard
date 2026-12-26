package app

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/ai/agent"
	"github.com/Licoy/sshyard/internal/ai/llm"
	"github.com/Licoy/sshyard/internal/ai/policy"
	"github.com/Licoy/sshyard/internal/aibrands"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// aiPane is an AI pane: its header, with the model it asks, the timeline
// of the conversation, and the composer, with the permission it runs under.
// It works with the terminal of its host in its tab (syncLink).
func (a *App) aiPane(t *layout.Tab, n *layout.Node, cn *conn, tok theme.Tokens, m locales.Messages) {
	c := ui.Current()
	always(func() {
		a.refreshMode(cn)
		a.syncLink(t, cn)
	})
	tick(func() time.Duration { return a.watchTermUser(cn, c.Now()) })
	when(func() bool { return t.Focus == n.ID }, func() {
		a.aiRecent[cn.host.ID] = cn.id
	})
	cn.ai.md = a.aiMarkdown(cn)
	// The pane's width as last laid out, 0 before: its controls give way
	// to it, labels first.
	w := func() float32 { return a.paneBounds[cn.id].W }
	headFit := func() aiFit {
		headFit := aiFull
		if w() > 0 && w() < aiHeadWidth {
			headFit = aiIcons
		}
		return headFit
	}
	head := ui.Column().Key("aihead").Style(style.NoShrink(true), style.Width(style.Fill))
	head.Children(func() {
		title := func() string { return m.AiPane(a.pv(cn.host.Label())) }
		split := func(edge layout.Edge) func() {
			return func() {
				t.Focus = n.ID
				a.SplitFocused(edge)
			}
		}
		empty := func() bool { return len(cn.ai.items) == 0 }
		acts := func() []barAction {
			out := []barAction{
				{Key: "agent", Show: func() ui.Element {
					return a.agentChip(cn, tok, m, headFit)
				}},
				{Key: "newchat", Button: IconButton{Icon: icons.NewChat, Label: m.AiNewChat(), Size: Tiny, Disabled: cn.ai.running || empty()},
					Do: func() { a.NewChat(cn.id) }},
			}
			if a.keepsChats(cn) {
				out = append(out, barAction{Key: "history", Show: func() ui.Element {
					return a.historyButton(cn, tok, m)
				}})
			}
			return append(out,
				barAction{Key: "splitright", Button: IconButton{Icon: icons.SplitRight, Label: m.SplitRight(), Size: Tiny}, Do: split(layout.Right)},
				barAction{Key: "splitdown", Button: IconButton{Icon: icons.SplitDown, Label: m.SplitDown(), Size: Tiny}, Do: split(layout.Bottom)})
		}
		row := a.paneHead(cn, m, func() {
			{
				type made struct {
					a *icons.Icon
					b style.Color
				}
				anew(func() made { return made{kindIcon(layout.AI, t.Focus == n.ID), hostTint(tok, a.liveHost(cn.host))} }, func(v made) {
					softTile(v.a, v.b, paneHeadIcon)
				})
			}
			tt := ui.Text(val(title)).Style(style.FontWeight(600), style.FontSize(theme.Footnote), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
			tt.Style(style.Dynamic(val(func() style.Attr {
				if t.Focus != n.ID && len(t.Panes()) > 1 {
					return style.Of(style.TextColor(tok.TextMuted))
				}
				return style.Of()
			})))
			show(func() bool { return isTemp(cn.host.ID) }, func() {
				tempBadge(m, tok)
			})
		}, func() float32 { return paneHeadIcon + 8 + titleRoom(title()) }, acts, func() []menuEntry {
			return []menuEntry{{Icon: icons.Clear, Label: m.AiClearChat(), Danger: true, Disabled: cn.ai.running || empty(), Do: func() {
				if cn.ai.conv == "" {
					a.ClearChat(cn.id)
					return
				}
				cn.ai.drop = cn.ai.conv
			}}}
		})
		row.OnClick(func() {
			t.Focus = n.ID
			a.focusReq = cn.id
			a.aiRecent[cn.host.ID] = cn.id
		})
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
	})
	a.chatConfirm(cn, m)
	a.aiTimeline(cn, tok, m)
	a.aiComposer(cn, tok, m, func() aiFit { return composerFit(w()) })
}

// aiFit is how much of an AI pane's controls show at its width: all of
// them labelled; the model's name cut short and the other choices as
// their icons; or every choice as its icon alone.
type aiFit int

const (
	aiFull aiFit = iota
	aiShort
	aiIcons
)

// Widths of an AI pane: from aiFullWidth its composer's choices all show
// their labels, from aiShortWidth the model's; under aiHeadWidth its
// header shows the backend as an icon.
const (
	aiFullWidth  = 472
	aiShortWidth = 342
	aiHeadWidth  = 420
)

// composerFit is how much of the composer's controls show in a pane w
// wide, 0 for not laid out yet.
func composerFit(w float32) aiFit {
	switch {
	case w == 0 || w >= aiFullWidth:
		return aiFull
	case w >= aiShortWidth:
		return aiShort
	}
	return aiIcons
}

// aiModelShort is the widest the model's name shows at aiShort.
const aiModelShort = 110

// providerName is the short name of a provider: its name, else its model.
func providerName(p settings.AIProvider) string {
	switch {
	case p.Name != "":
		return p.Name
	case p.Model != "":
		return p.Model
	}
	return p.ID
}

// effortLevels are the thinking levels a pane chooses from, in the order
// its menu lists them; "" leaves the provider's default.
var effortLevels = []string{"", llm.EffortNone, llm.EffortLow, llm.EffortMedium, llm.EffortHigh, llm.EffortXHigh}

func effortName(m locales.Messages, e string) string {
	switch e {
	case llm.EffortNone:
		return m.AiEffortNone()
	case llm.EffortLow:
		return m.AiEffortLow()
	case llm.EffortMedium:
		return m.AiEffortMedium()
	case llm.EffortHigh:
		return m.AiEffortHigh()
	case llm.EffortXHigh:
		return m.AiEffortXHigh()
	}
	return m.AiEffortAuto()
}

// effortMeters are the signal bars lit for each thinking level, by the
// names the providers and the ACP agents give it.
var effortMeters = map[string]int{
	llm.EffortNone: 0, "off": 0,
	"minimal": 1, llm.EffortLow: 1,
	llm.EffortMedium: 2,
	llm.EffortHigh:   3,
	llm.EffortXHigh:  4, "max": 4,
}

// meter shows thinking level e on ch as signal bars in place of the
// bulb, in the accent while thinking is on, so the level reads even on a
// bare chip. A level it does not know, as "" for the provider's default,
// keeps the bulb.
func (ch chip) meter(tok theme.Tokens, e string) chip {
	n, ok := effortMeters[strings.ToLower(e)]
	if !ok {
		return ch
	}
	ch.Meter, ch.Level = true, n
	if n > 0 {
		ch.Tint = tok.Accent
	}
	return ch
}

// effortChip shows the pane's thinking level and chooses another. The
// Anthropic format cannot turn thinking off, so it offers no "off".
func (a *App) effortChip(cn *conn, tok theme.Tokens, m locales.Messages, fit func() aiFit) {
	cur := func() string {
		if p := a.paneProvider(cn); p != nil {
			return paneEffort(cn, p)
		}
		return ""
	}
	a.menuChip("aieffort:"+strconv.Itoa(cn.id), func() chip {
		return chip{Icon: icons.Thinking, Label: effortName(m, cur()), Tip: m.AiThinkingLevel()}.meter(tok, cur()).fit(m, fit(), 0)
	}, func() []menuEntry {
		p := a.paneProvider(cn)
		out := make([]menuEntry, 0, len(effortLevels))
		for _, e := range effortLevels {
			if e == llm.EffortNone && p != nil && p.Format == settings.AIFormatAnthropic {
				continue
			}
			entry := menuEntry{Label: effortName(m, e), Checked: e == cur(), Do: func() {
				if e != cur() {
					a.revokeAISteer(cn)
				}
				cn.ai.effort = e
				a.saveLayout()
			}}
			if e == "" {
				entry.Note = m.AiEffortAutoNote()
			}
			out = append(out, entry)
		}
		return out
	})
}

// modelChoice is one model in the model menu, of provider p.
type modelChoice struct {
	p     *settings.AIProvider
	model string
}

// modelChoices are the models of each provider matching query, the
// provider's default first, in the order the settings list providers.
func (a *App) modelChoices(query string) [][]modelChoice {
	query = strings.ToLower(strings.TrimSpace(query))
	var out [][]modelChoice
	for i := range a.settings.AIProviders {
		p := &a.settings.AIProviders[i]
		if !p.CanChat() {
			continue
		}
		var group []modelChoice
		seen := map[string]bool{}
		for _, id := range append([]string{p.Model}, p.Models...) {
			if id == "" || seen[id] || !strings.Contains(strings.ToLower(id), query) {
				continue
			}
			seen[id] = true
			group = append(group, modelChoice{p: p, model: id})
		}
		out = append(out, group)
	}
	return out
}

// chooseModel makes the pane ask model of provider p. Another provider
// starts a new session; another model of the same one keeps it.
func (a *App) chooseModel(cn *conn, p *settings.AIProvider, model string) {
	current := a.paneProvider(cn)
	if current == nil || current.ID != p.ID || paneModel(cn, current) != model {
		a.revokeAISteer(cn)
	}
	if cn.ai.provider != p.ID && !(cn.ai.provider == "" && a.defaultProvider() == p.ID) {
		a.invalidateAI(cn)
	}
	cn.ai.provider = p.ID
	cn.ai.model = model
	if model == p.Model {
		cn.ai.model = ""
	}
	cn.ai.customModel = cn.ai.model != "" && !slices.Contains(p.Models, model)
	a.saveLayout()
}

// modelMenuMax is the most models one provider lists before a search.
const modelMenuMax = 200

// modelMenuWidth is the width of the model menu and of each provider's
// submenu, wide enough for a long model id beside its check.
const modelMenuWidth = 300

// modelChip shows the pane's model and chooses another, of any provider,
// from a menu of providers, each opening its own models: a search field
// above them takes a matching ID on Enter. Without a provider it shows
// in the warning color.
func (a *App) modelChip(cn *conn, tok theme.Tokens, m locales.Messages, fit func() aiFit) {
	key := "aimodel:" + strconv.Itoa(cn.id)
	el := showChip(func() chip {
		ch := chip{Icon: icons.Model, Label: m.AiNoProvider(), Tip: m.AiModel(), Tint: tok.Warning}
		if p := a.paneProvider(cn); p != nil {
			cur := paneModel(cn, p)
			ch.Label, ch.Tint = cur, style.Color{}
			ch.Brand = aibrands.Model(cur, *p)
		}
		ch = ch.fit(m, fit(), aiModelShort)
		ch.open = a.menu.key == key
		return ch
	})
	when(func() bool { return a.menu.key == key }, func() { cn.ai.query = "" })
	a.dropDown(key, el, func() []menuEntry { return a.modelEntries(cn, m) }, menuLayout{width: modelMenuWidth})
}

// modelEntries lists the model menu under its search field: one entry per
// provider, whose submenu holds its models, so the first level names the
// groups and only the second one the models. One provider alone has nothing
// to name first, and a query has already narrowed the list, so both show
// their models flat rather than one step further away.
func (a *App) modelEntries(cn *conn, m locales.Messages) []menuEntry {
	p := a.paneProvider(cn)
	cur := ""
	if p != nil {
		cur = paneModel(cn, p)
	}
	typed := strings.TrimSpace(cn.ai.query)
	groups := a.modelChoices(typed)
	model := func(mc modelChoice) menuEntry {
		e := menuEntry{
			Lead:    func() { brandImage(aibrands.Model(mc.model, *mc.p), 16) },
			Label:   mc.model,
			Checked: p != nil && mc.p.ID == p.ID && mc.model == cur,
			Do:      func() { a.chooseModel(cn, mc.p, mc.model) },
		}
		if mc.model == mc.p.Model {
			e.InlineNote = m.AiDefaultModel()
		}
		return e
	}
	providers := 0
	for _, g := range groups {
		if len(g) > 0 {
			providers++
		}
	}
	flat := typed != "" || providers <= 1
	out := []menuEntry{{Search: &cn.ai.query, Label: m.AiSearchModels(), Do: func() {
		if match := submittedModel(groups, p, typed); match.p != nil {
			a.chooseModel(cn, match.p, match.model)
		}
	}}}
	for _, g := range groups {
		if len(g) == 0 {
			continue
		}
		models := make([]menuEntry, 0, min(len(g), modelMenuMax))
		for _, mc := range g[:min(len(g), modelMenuMax)] {
			models = append(models, model(mc))
		}
		if flat {
			out = append(out, models...)
			continue
		}
		gp := g[0].p
		out = append(out, menuEntry{
			Lead:     func() { brandImage(aibrands.Provider(*gp), 16) },
			Label:    providerName(*gp),
			Checked:  p != nil && gp.ID == p.ID,
			Sub:      models,
			SubWidth: modelMenuWidth,
		})
	}
	if typed != "" && providers == 0 {
		if p != nil {
			out = append(out, menuEntry{Lead: func() { brandImage(aibrands.Model(typed, *p), 16) }, Label: m.AiUseModel(typed),
				Do: func() { a.chooseModel(cn, p, typed) }})
		} else {
			out = append(out, menuEntry{Label: m.AiNoModels(), Disabled: true})
		}
	}
	return append(out, menuSep, menuEntry{Icon: icons.Settings, Label: m.AiManageProviders(), Do: func() { a.openSettings(prefAI) }})
}

// aiModes are the permissions a pane runs under, in the order its menu
// lists them, with their icons; modeTint colors each.
var aiModes = []struct {
	mode policy.Mode
	icon *icons.Icon
}{
	{policy.ModeAsk, icons.ModeAsk},
	{policy.ModeReview, icons.ModeReview},
	{policy.ModeFull, icons.ModeFull},
}

func modeTint(tok theme.Tokens, mode policy.Mode) style.Color {
	switch mode {
	case policy.ModeFull:
		return tok.Danger
	case policy.ModeReview:
		return tok.Warning
	default:
		return tok.Success
	}
}

func modeName(m locales.Messages, mode policy.Mode) (name, note string) {
	switch mode {
	case policy.ModeFull:
		return m.AiModeFull(), m.AiModeFullNote()
	case policy.ModeReview:
		return m.AiModeReview(), m.AiModeReviewNote()
	default:
		return m.AiModeAsk(), m.AiModeAskNote()
	}
}

// modeChip shows the permission the pane runs under, in its color, and
// chooses another from a menu. Full access asks to be confirmed first.
func (a *App) modeChip(cn *conn, tok theme.Tokens, m locales.Messages, fit func() aiFit) {
	a.menuChip("aimode:"+strconv.Itoa(cn.id), func() chip {
		cur := a.modeOf(cn)
		ch := chip{Icon: icons.ModeAsk, Tip: m.AiPermission(), Tint: modeTint(tok, cur)}
		for _, md := range aiModes {
			if md.mode == cur {
				ch.Icon = md.icon
			}
		}
		ch.Label, _ = modeName(m, cur)
		return ch.fit(m, fit(), 0)
	}, func() []menuEntry {
		out := make([]menuEntry, 0, len(aiModes))
		for _, md := range aiModes {
			mode := md.mode
			name, note := modeName(m, mode)
			out = append(out, menuEntry{Icon: md.icon, Tint: modeTint(tok, mode), Label: name, Note: note,
				Checked: mode == a.modeOf(cn), Danger: mode == policy.ModeFull, Do: func() { a.setPaneMode(cn, string(mode)) }})
		}
		return out
	})
}

// aiTimeline is the conversation, which follows its end as it grows
// unless the user scrolled up from it; before the first question, a word
// on what the pane does, centered while it fits and scrolling, never over
// the composer, in a short pane.
func (a *App) aiTimeline(cn *conn, tok theme.Tokens, m locales.Messages) {
	c := ui.Current()
	show(func() bool { return len(cn.ai.items) == 0 && !cn.ai.running }, func() {
		ui.ScrollView().Key("aiempty").Style(style.Grow(1), style.Width(style.Fill), style.Padding(theme.Space(6)), style.Gap(theme.Space(2)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			softTile(icons.Robot, tok.Accent, 44).Style(style.Margin(0, 0, theme.Space(1), 0))
			ui.Text(val(func() string { return m.AiEmptyTitle(a.pv(cn.host.Label())) })).Style(style.FontSize(theme.Title3), style.FontWeight(600), style.TextAlign(style.Center), style.MaxWidth(320))
			empty := func() string {
				empty := m.AiEmpty()
				if aiTargetOf(cn) != agent.TargetSSH {
					empty = m.AiEmptyTerminal()
				}
				return empty
			}
			ui.Text(val(empty)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.TextAlign(style.Center), style.MaxWidth(300))
			a.recentChats(cn, tok, m)
		})
	}, func() {
		// Shown again, it stays where the user had scrolled it, else at its
		// end, which it follows.
		st := cn.ai.timeline()
		if ui.Untrack(func() bool { return st.Y() == st.MaxY() }) {
			cn.ai.toEnd()
		}
		ui.ScrollView().TrackScroll(st).FollowEnd().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Padding(theme.Space(3), theme.Space(3), theme.Space(4), theme.Space(3)), style.Gap(theme.Space(3)), style.Width(style.Fill)).Children(func() {
				type at struct{ gen, i int }
				each(func() []at {
					out := make([]at, len(cn.ai.items))
					for i := range out {
						out[i] = at{cn.ai.gen, i}
					}
					return out
				}, func(k at) at { return k }, func(k at) {
					show(func() bool { return !cn.ai.item(k.i).hidden }, func() {
						a.aiCard(cn, k.i, tok, m)
					})
				})
				working := func() bool { v, _ := aiWorking(cn.ai, c.Now()); return v }
				wait := func() time.Duration { _, v := aiWorking(cn.ai, c.Now()); return v }
				tick(func() time.Duration {
					if wait() > 0 {
						return wait()
					}
					return 0
				})
				show(working, func() {
					ui.Row().Key("aiworking").Style(style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
						ui.Spinner().Label(m.AiWorking())
						ui.Text(m.AiWorking()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
					})
				})
				show(func() bool { return cn.ai.paused && !cn.ai.running }, func() {
					ui.Row().Key("aipaused").Style(style.Gap(theme.Space(2)), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
						ui.Text(val(func() string { return m.AiPaused(cn.ai.pauseCalls) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.Shrink(1))
						pill(m.AiContinue(), true, false, func() bool { return a.unlistedModel(cn) != nil }, func() {
							a.ContinueAI(cn.id)
						})
					})
				})
			})
		})
	})
}

// item is item i of the timeline, or an empty one once it is gone.
func (s *aiState) item(i int) *aiItem {
	if i >= len(s.items) {
		return &aiItem{}
	}
	return &s.items[i]
}

// aiQuiet is how long the reply's text may stop growing before the
// timeline says the agent is at work again: a tool call being written, or
// reviewed, streams nothing.
const aiQuiet = 800 * time.Millisecond

// aiWorking reports whether the running turn shows that it is at work:
// always, unless its text is streaming. Otherwise wait is when to look
// again, for the text to go quiet.
func aiWorking(s *aiState, now time.Time) (working bool, wait time.Duration) {
	if !s.running || s.steer != nil {
		return false, 0
	}
	n := len(s.items)
	if n == 0 || s.items[n-1].kind != "text" {
		return true, 0
	}
	if l := len(s.items[n-1].text); n != s.textN || l != s.textLen {
		s.textN, s.textLen, s.textAt = n, l, now
	}
	if wait = s.textAt.Add(aiQuiet).Sub(now); wait > 0 {
		return false, wait
	}
	return true, 0
}

// aiComposer is the question being written, on two to eight lines of its
// own that grow with it, then scroll. Under it, in the same box: the
// permission and the attachment button, and on the right, for the built-in
// agent, the model and thinking level, then the stop and send controls.
// Enter sends; Shift+Enter breaks the line. Under
// full access the box's edge is a red light running around it
// (drawFullEdge). The choices show as fit allows.
func (a *App) aiComposer(cn *conn, tok theme.Tokens, m locales.Messages, fit func() aiFit) {
	c := ui.Current()
	ui.Column().Style(style.NoShrink(true), style.Width(style.Fill), style.Padding(0, theme.Space(3), theme.Space(3), theme.Space(3)), style.Gap(theme.Space(2))).Children(func() {
		a.termUserBanner(cn, tok, m)
		a.aiBastionBanner(cn, tok, m)
		anew(func() *settings.AIProvider { return a.unlistedModel(cn) }, func(unlisted *settings.AIProvider) {
			if unlisted != nil {
				a.modelBanner(cn, unlisted)
			}
		})
		a.aiApproval(cn, tok, m)
		steering := func() bool { return cn.ai.steer != nil }
		full := func() bool { return a.modeOf(cn) == policy.ModeFull }
		run, over := here(), ui.NewSignal(false)
		drag := func() bool { return over.Get() && !steering() }
		box := ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(1)), style.Gap(theme.Space(1)), style.Radius(theme.RadiusCard), style.Background(tok.Fill))
		box.OnFileDragOver(over.Set).OnFileDrop(func(paths []string) {
			if len(paths) > 0 && !steering() {
				run(func() { a.attachPaths(cn, paths) })
				changes.Changed()
			}
		})
		lit := ui.NewMemo(val(func() bool { return full() && !drag() }))
		box.Draw(func(p *ui.Painter, r ui.Rect) {
			if ui.Untrack(lit.Get) {
				drawFullEdge(p, r, theme.RadiusCard, tok.Danger, c.Preferences().ReduceMotion)
			}
		})
		ui.Watch(lit.Get, func(_, _ bool) { box.Repaint() })
		box.Style(style.BorderWidth(1), style.BorderColor(val(func() style.Color {
			switch {
			case drag():
				return tok.Accent
			case full():
				return style.Transparent
			case box.FocusWithin():
				return tok.Focus
			}
			return tok.Line
		}))).Children(func() {
			show(drag, func() {
				ui.Text(m.AiDropFiles()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Accent), style.Padding(theme.Space(1), theme.Space(2), 0, theme.Space(2)))
			})
			type strip struct {
				files    []*aiAttach
				steering bool
			}
			anewValue(func() strip { return strip{slices.Clone(cn.ai.attach), steering()} }, func(v strip) {
				if len(v.files) == 0 {
					return
				}
				var remove func(int)
				if !v.steering {
					remove = func(i int) {
						cn.ai.attach = append(cn.ai.attach[:i:i], cn.ai.attach[i+1:]...)
					}
				}
				ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(1), theme.Space(1), 0, theme.Space(1))).Children(func() {
					a.attachStrip(tok, m, v.files, remove)
				})
			})
			a.aiComposerInput(cn, m)
			show(steering, func() {
				ui.Text(m.AiSwitching()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.Padding(0, theme.Space(2)))
			})
			anew(func() int { return len(cn.ai.queue) }, func(n int) {
				if n == 0 {
					return
				}
				tip := m.AiQueued(strconv.Itoa(n))
				ui.Row().Style(style.Width(style.Fill), style.Gap(theme.Space(1)), style.Align(style.Center), style.Padding(0, theme.Space(2))).
					Label(tip).Tooltip(tip).Children(func() {
					ui.Icon(icons.Tmux.SVG).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(tok.Accent))
					ui.Text(tip).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Shrink(1))
				})
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(theme.Space(1)), style.Align(style.Center)).Children(func() {
				a.modeChip(cn, tok, m, fit)
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Attach, Label: m.AiAttach(), Size: Small, Disabled: steering() || a.p.PickFiles == nil}
				}, func() {
					a.pickAttach(cn, m)
				})
				show(func() bool { return cn.ai.agent == "builtin" && hasSSH(cn.host) }, func() {
					liveIconButton(func() IconButton {
						return IconButton{Icon: icons.Terminal, On: icons.TerminalOn, Label: m.AiRunInTerminal(), Size: Small,
							Toggle: true, Active: cn.ai.inTerm, Disabled: cn.ai.running}
					}, func() {
						a.SetAITerminal(cn.id, !cn.ai.inTerm)
					})
				})
				ui.Spacer().Style(style.Shrink(1))
				a.contextChip(cn, tok, m, fit)
				show(func() bool { return cn.ai.agent == "builtin" }, func() {
					a.modelChip(cn, tok, m, fit)
					a.effortChip(cn, tok, m, fit)
				}, func() {
					a.acpOptionChips(cn, tok, m, fit)
				})
				empty := func() bool { return strings.TrimSpace(cn.ai.input) == "" && len(cn.ai.attach) == 0 }
				show(func() bool { return cn.ai.running }, func() {
					IconButton{Icon: icons.Stop, Label: m.StopAI(), Size: Small, Danger: true, Active: true}.Show(func() {
						a.StopAI(cn.id)
					})
				})
				show(func() bool { return !cn.ai.running || !empty() }, func() {
					liveIconButton(func() IconButton {
						disabled := empty() || cn.ai.sendBlocked() || a.unlistedModel(cn) != nil
						return IconButton{Icon: icons.Send, Label: m.AiSend(), Size: Small, Active: !disabled, Disabled: disabled}
					}, func() {
						a.sendAI(cn)
					})
				})
			})
		})
	})
}

// aiComposerInput is the field of the composer. Each conversation has its
// own, so that a late key or paste of one never reaches the next, which
// takes over the keyboard from it.
func (a *App) aiComposerInput(cn *conn, m locales.Messages) {
	svc := &window{c: ui.Current()}
	type made struct {
		state *aiState
		gen   int
	}
	hadFocus := false
	anew(func() made {
		// The field of the last conversation is still there.
		if s := cn.ai; s.composerGen != s.gen && ui.Untrack(s.composerInput.Focused) && a.focused() == cn {
			hadFocus = true
		}
		return made{cn.ai, cn.ai.gen}
	}, func(v made) {
		state, focus := v.state, hadFocus
		hadFocus = false
		state.composerGen = v.gen
		currentDraft := func(turn int) bool {
			return a.conns[cn.id] == cn && cn.ai == state && state.gen == v.gen && state.turn == turn && state.steer == nil
		}
		in := ui.TextAreaBase(bind(&state.input)).Placeholder(m.AiPlaceholder()).Lines(2, 8).ReadOnly(val(func() bool { return state.steer != nil })).
			OnPaste(func(text string) bool {
				return !currentDraft(state.turn) || a.pasteAttach(cn, svc, text)
			}).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Key != ui.KeyEnter || k.Mods != 0 {
					return false
				}
				if turn := state.turn; currentDraft(turn) && !state.sendBlocked() {
					text := k.Text()
					a.post(func() {
						if currentDraft(turn) && !state.sendBlocked() {
							state.input = text
							a.sendAI(cn)
						}
					})
				}
				return true
			})
		state.composerInput = in.Label(m.AiPlaceholder()).Style(style.FontSize(theme.Body), style.Padding(theme.Space(1), theme.Space(2)), style.Width(style.Fill))
		when(func() bool { return a.page == pageWorkspace && (focus || a.focusReq == cn.id) }, func() {
			state.composerInput.Focus()
			focus = false
			if a.focusReq == cn.id {
				a.focusReq = 0
			}
		})
	})
}

func (s *aiState) sendBlocked() bool {
	return s.acpBlocked() || s.interrupting || s.running && s.cancel == nil
}

// sendAI sends the question written in the pane, and follows the reply.
func (a *App) sendAI(cn *conn) {
	if cn.ai.sendBlocked() || (strings.TrimSpace(cn.ai.input) == "" && len(cn.ai.attach) == 0) {
		return
	}
	if a.unlistedModel(cn) != nil {
		// Enter must not interrupt a running turn for a blocked draft.
		return
	}
	cn.ai.toEnd()
	if cn.ai.running {
		a.queueAI(cn)
	} else {
		a.SendAI(cn.id, cn.ai.input)
	}
}

// contextChip shows the tokens in the pane's context window, just before
// the model selector. Providers report exact usage once a reply arrives;
// before that the label is an estimate of the conversation so far.
func (a *App) contextChip(cn *conn, tok theme.Tokens, m locales.Messages, fit func() aiFit) {
	type contextKey struct {
		used, size  int
		exact, bare bool
	}
	anew(func() contextKey {
		used, size, exact := cn.aiContextTokens()
		return contextKey{used: used, size: size, exact: exact, bare: fit() == aiIcons}
	}, func(k contextKey) {
		if k.used == 0 && k.size == 0 {
			return
		}
		label := formatAITokens(k.used)
		if k.size > 0 {
			label += "/" + formatAITokens(k.size)
		}
		usedText, sizeText := strconv.Itoa(k.used), strconv.Itoa(k.size)
		tip := m.AiContextTokens(usedText)
		if !k.exact {
			tip = m.AiContextTokensEstimated(usedText)
		}
		if k.size > 0 {
			tip += m.AiContextCapacity(sizeText)
		}
		ui.Row().Style(style.Gap(theme.Space(1)), style.Align(style.Center), style.Padding(3, 6, 3, 8),
			style.Radius(theme.Capsule), style.NoShrink(true), style.Background(tok.TextMuted.Alpha(0.10))).
			Label(tip).Tooltip(tip).Children(func() {
			ui.Icon(icons.CPU.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.TextMuted))
			if !k.bare {
				ui.Text(label).Style(style.FontSize(theme.Footnote), style.FontWeight(500), style.TextColor(tok.TextMuted),
					style.SingleLine(true), style.NoShrink(true))
			}
		})
	})
}

// aiContextTokens returns the pane's context usage and, where the agent
// reports it, the window capacity.
func (cn *conn) aiContextTokens() (used, size int, exact bool) {
	s := cn.ai
	if s.ctxUsed > 0 {
		return s.ctxUsed, s.ctxSize, s.ctxExact
	}
	var b strings.Builder
	for _, msg := range s.msgs {
		b.WriteString(msg.Content)
	}
	for _, it := range s.items {
		b.WriteString(it.text)
	}
	return aiEstimateTokens(b.String()), s.ctxSize, false
}

// aiEstimateTokens approximates token count from the conversation text:
// a non-ASCII rune is roughly one token, four ASCII characters one token.
func aiEstimateTokens(text string) int {
	n := 0
	for _, r := range text {
		if r < 0x80 {
			n++
		} else {
			n += 4
		}
	}
	return (n + 3) / 4
}

// formatAITokens abbreviates a token count as 12 or 12.4k.
func formatAITokens(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	if n < 100_000 {
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "k"
	}
	return strconv.Itoa(n/1000) + "k"
}

// aiBanner is a rounded notice tinted with col, as the panes' banners are.
// With dismiss, a close button at its end calls it.
func aiBanner(col style.Color, ic *icons.Icon, text string, dismiss func()) ui.Element {
	return aiBannerWith(col, ic, text, nil, dismiss)
}

// aiBannerWith is aiBanner with acts, its own buttons, drawn before the
// close button.
func aiBannerWith(col style.Color, ic *icons.Icon, text string, acts func(), dismiss func()) ui.Element {
	c := ui.Current()
	pad := float32(10)
	if dismiss != nil || acts != nil {
		pad = 4
	}
	return ui.Row().Style(style.Width(style.Fill), style.Padding(6, pad, 6, 10), style.Gap(theme.Space(2)), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Background(col.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(col.Alpha(0.22))).Children(func() {
		ui.Icon(ic.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(col))
		ui.Text(text).Style(style.FontSize(theme.Footnote), style.Grow(1), style.Shrink(1))
		if acts != nil {
			acts()
		}
		if dismiss != nil {
			m := locales.In(c.Locale())
			IconButton{Icon: icons.Close, Label: m.AiDismiss(), Size: Tiny}.Show(func() {
				dismiss()
			})
		}
	})
}

// shellLangs are the languages of code blocks that are commands to run,
// which a pane can insert into its terminal; a block that names none is
// taken for one.
var shellLangs = map[string]bool{"": true, "sh": true, "bash": true, "zsh": true, "shell": true, "console": true, "fish": true}

// aiMarkdown is how the pane shows Markdown: its code blocks in a box of
// its own, with buttons to copy them and, for a command of one line, to
// insert it into the terminal.
func (a *App) aiMarkdown(cn *conn) *markdown.Options {
	return &markdown.Options{CodeBlock: partOf(func(b *markdown.CodeBlockView) { a.aiCodeBlock(cn, b) })}
}

func (a *App) aiCodeBlock(cn *conn, b *markdown.CodeBlockView) {
	tok := currentTokens()
	m := locales.In(ui.Current().Locale())
	ui.Column().Direction(ui.LeftToRight).Style(style.Width(style.Fill), style.Radius(theme.RadiusControl), style.Background(tok.Fill), style.BorderWidth(1), style.BorderColor(tok.Line), style.Overflow(style.Clip)).Children(func() {
		ui.Row().Style(style.Padding(2, 4, 0, 10), style.Gap(2), style.Align(style.Center), style.Height(26)).Children(func() {
			ui.Text(b.Language).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Shrink(1))
			ui.Spacer()
			a.codeActions(cn, b.Code, shellLangs[b.Language], b.Open, m)
		})
		b.Body()
	})
}

// codeActions are the buttons on code: Copy, which shows a check for a
// moment once it has, and, for a command of one line, Insert into the
// pane's terminal, without Enter.
func (a *App) codeActions(cn *conn, text func() string, shell bool, open func() bool, m locales.Messages) {
	c := ui.Current()
	code := func() string { return strings.TrimRight(text(), "\n") }
	liveIconButton(func() IconButton {
		code := code()
		ic := icons.Copy
		if cn.ai.copied == code && c.Now().Before(cn.ai.copiedTill) {
			ic = icons.Check
		}
		return IconButton{Icon: ic, Label: m.Copy(), Size: Small, Disabled: open() || code == ""}
	}, func() {
		c.WriteClipboard(code())
		cn.ai.copied, cn.ai.copiedTill = code(), c.Now().Add(2*time.Second)
		c.After(2*time.Second, changes.Changed)
	})
	if !shell {
		return
	}
	show(func() bool {
		t := a.conns[cn.ai.link]
		return t != nil && t.tv != nil && !strings.Contains(code(), "\n")
	}, func() {
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.Terminal, Label: m.AiInsert(), Size: Small, Disabled: open() || code() == ""}
		}, func() {
			a.InsertAI(cn.id, code())
		})
	})
}

func (a *App) aiCard(cn *conn, i int, tok theme.Tokens, m locales.Messages) {
	it := func() *aiItem { return cn.ai.item(i) }
	last := func() bool { return i == len(cn.ai.items)-1 }
	on(func() string { return it().kind }, func(kind string) {
		switch kind {
		case "user":
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
				strong := float32(0.12)
				if tok.Dark {
					strong = 0.22
				}
				ui.Column().Style(style.Shrink(1), style.MinWidth(0), style.MarginStart(theme.Space(8)), style.Padding(7, 12), style.Gap(theme.Space(1)), style.Radius(theme.RadiusCard), style.Background(tok.Accent.Alpha(strong))).Selectable().Children(func() {
					anewValue(func() []*aiAttach { return it().files }, func(v []*aiAttach) {
						if len(v) > 0 {
							a.attachStrip(tok, m, v, nil)
						}
					})
					show(func() bool { return it().text != "" }, func() {
						ui.Text(val(func() string { return it().text })).Style(style.FontSize(theme.Body))
					})
				})
			})
		case "text":
			// The text is read again with every change of the app: what it
			// becomes is worked out only as it grows.
			var from, to string
			text := val(func() string {
				if s := it().text; s != from {
					from, to = s, boldAsMeant(s)
				}
				return to
			})
			done := val(func() bool { return !cn.ai.running || !last() })
			anew(func() *markdown.Options { return cn.ai.md }, func(md *markdown.Options) {
				if ui.Untrack(done) {
					markdown.View(text, md).Style(style.Width(style.Fill))
					return
				}
				markdown.Stream(text, done, md).Style(style.Width(style.Fill))
			})
		case "think":
			// Some models send thinking that is only blank lines: nothing to show.
			text := func() string { return strings.TrimSpace(it().text) }
			show(func() bool { return text() != "" }, func() {
				ui.Collapsible(m.AiThinking(), bindTo(func() bool { return it().open }, func(open bool) { it().open = open }), func() {
					ui.Row().Style(style.Gap(theme.Space(2)), style.Width(style.Fill)).Children(func() {
						ui.Box().Style(style.Width(2), style.NoShrink(true), style.AlignSelf(style.Stretch), style.Radius(1), style.Background(tok.Line))
						ui.Text(val(text)).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.Grow(1), style.Shrink(1))
					})
				}).Style(style.Width(style.Fill))
			})
		case "interrupted":
			ui.Text(m.AiInterrupted()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
		case "err":
			anew(func() string { return it().text }, func(text string) {
				aiBannerWith(tok.Danger, icons.Warning, aiErrLine(m, text), func() {
					show(func() bool { return it().retry && last() }, func() {
						liveIconButton(func() IconButton {
							return IconButton{Icon: icons.Refresh, Label: m.AiRetry(), Size: Tiny, Disabled: cn.ai.running || a.unlistedModel(cn) != nil}
						}, func() { a.RetryAI(cn.id, i) })
					})
				}, func() {
					if it().text == text {
						a.dropAIItem(cn, i)
					}
				})
			})
		case "tool":
			a.toolCard(cn, it, tok, m)
		}
	})
}

// riskTint is the color of a tool's risk: green to red, with an ungraded
// action marked amber so full access still shows what ran unjudged.
func riskTint(tok theme.Tokens, s string) style.Color {
	switch s {
	case "readonly", "low":
		return tok.Success
	case "medium", "unknown":
		return tok.Warning
	case "high", "critical":
		return tok.Danger
	default:
		return tok.TextMuted
	}
}

// connAI reports whether pane cn's AI runs, and whether it has full access.
func (a *App) connAI(cn *conn) (running, full bool) {
	if cn == nil || cn.ai == nil {
		return false, false
	}
	a.refreshMode(cn)
	return cn.ai.running, a.modeOf(cn) == policy.ModeFull
}

// tabAI is connAI of any of tab t's panes.
func (a *App) tabAI(t *layout.Tab) (running, full bool) {
	for _, p := range t.Panes() {
		r, f := a.connAI(a.conns[p.Item.ID])
		running, full = running || r, full || f
	}
	return running, full
}

func (a *App) tabAIMarks(t *layout.Tab, tok theme.Tokens, m locales.Messages) {
	mark := func(ic *icons.Icon, col style.Color, tip string) {
		ui.Icon(ic.SVG).Label(tip).Tooltip(tip).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(col))
	}
	show(func() bool { running, _ := a.tabAI(t); return running }, func() {
		mark(icons.Robot, tok.Accent, m.AiRunning())
	})
	show(func() bool { _, full := a.tabAI(t); return full }, func() {
		mark(icons.Warning, tok.Danger, m.AiTabWarning())
	})
}

func modeIndex(mode string) int {
	switch mode {
	case "review":
		return 1
	case "full":
		return 2
	default:
		return 0
	}
}

func riskText(m locales.Messages, s string) string {
	switch s {
	case "readonly":
		return m.AiRiskReadonly()
	case "low":
		return m.AiRiskLow()
	case "medium":
		return m.AiRiskMedium()
	case "high":
		return m.AiRiskHigh()
	case "critical":
		return m.AiRiskCritical()
	default:
		return m.AiRiskUnknown()
	}
}

func riskOf(m locales.Messages, r policy.Risk) string {
	switch r {
	case policy.RiskReadOnly:
		return m.AiRiskReadonly()
	case policy.RiskLow:
		return m.AiRiskLow()
	case policy.RiskMedium:
		return m.AiRiskMedium()
	case policy.RiskHigh:
		return m.AiRiskHigh()
	case policy.RiskCritical:
		return m.AiRiskCritical()
	default:
		return m.AiRiskUnknown()
	}
}

func verdictText(m locales.Messages, v string) string {
	switch v {
	case "full":
		return m.AiAutoFull()
	case "auto":
		return m.AiVerdictAuto()
	case "reviewer":
		return m.AiVerdictReviewer()
	case "user":
		return m.AiVerdictUser()
	case "timeout":
		return m.AiVerdictTimeout()
	case "cancel":
		return m.AiVerdictCancel()
	default:
		return m.AiVerdictReject()
	}
}

func toolOutput(m locales.Messages, s string) string {
	if s == "remote tools are not connected yet" {
		return m.AiToolsPending()
	}
	if text, ok := auditText(m, s); ok {
		return text
	}
	// The bastion note is for the model; the pane's banner tells the user.
	if i := strings.Index(s, bastionNote); i >= 0 {
		s = strings.TrimRight(s[:i], "\n")
	}
	first, rest, multiline := strings.Cut(s, "\n")
	if first == "ai.command_output_limit" {
		text := m.AiCommandOutputLimit()
		if multiline {
			text += "\n" + rest
		}
		return text
	}
	return securityText(m, s)
}

// auditText is a policy.AuditNotice code in the user's language.
func auditText(m locales.Messages, s string) (string, bool) {
	if reason, ok := strings.CutPrefix(s, "audit-unavailable:"); ok {
		return m.AiAuditUnavailable(reason), true
	}
	if reason, ok := strings.CutPrefix(s, "audit-failed:"); ok {
		return m.AiAuditRecordFailed(reason), true
	}
	return "", false
}

func aiErrLine(m locales.Messages, s string) string {
	if text, ok := auditText(m, s); ok {
		return text
	}
	if rest, ok := strings.CutPrefix(s, "http:"); ok {
		status, detail, _ := strings.Cut(rest, ":")
		if detail != "" {
			return m.AiHTTPFailedDetail(status, detail)
		}
		return m.AiHTTPFailed(status)
	}
	if code, ok := strings.CutPrefix(s, "protocol:"); ok {
		if detail := protocolReasonText(m, code); detail != "" {
			return m.AiFailureProtocolDetail(detail)
		}
		return m.AiFailureProtocol()
	}
	switch s {
	case "key":
		return m.AiNoKey()
	case "backend":
		return m.AiBackendUnavailable()
	case "acp-auth":
		return m.AiACPAuthRequired()
	case "acp-host":
		return m.AiACPHostFailed()
	case "acp-files":
		return m.AiACPFilesFailed()
	case "acp-close":
		return m.AiACPCloseFailed()
	case "acp-start":
		return m.AiACPStartFailed()
	case "acp-ssh":
		return m.AiACPNeedsSSH()
	case "acp-protocol":
		return m.AiACPProtocolFailed()
	case "acp-model":
		return m.AiACPModelFailed()
	case "acp-option":
		return m.AiACPThoughtFailed()
	case "acp-session":
		return m.AiACPSessionFailed()
	case "acp-image":
		return m.AiACPImageUnsupported()
	case "acp-pdf":
		return m.AiACPPDFUnsupported()
	case "acp-incomplete":
		return m.AiACPIncomplete()
	case "acp-warning":
		return m.AiACPSafetyWarning()
	case "ai-stop-unconfirmed":
		return m.AiStopUnconfirmed()
	case "provider":
		return m.AiNoModel()
	case "timeout":
		return m.AiFailureTimeout()
	case "network":
		return m.AiFailureNetwork()
	case "protocol":
		return m.AiFailureProtocol()
	case "incomplete":
		return m.AiFailureIncomplete()
	case "size":
		return m.AiFailureSize()
	case "request":
		return m.AiFailureRequest()
	default:
		return m.AiRequestFailed(toolOutput(m, s))
	}
}

func protocolReasonText(m locales.Messages, code string) string {
	switch code {
	case llm.ProtoMissingDelta:
		return m.AiProtoMissingDelta()
	case llm.ProtoMissingMessage:
		return m.AiProtoMissingMessage()
	case llm.ProtoDataAfterCompletion:
		return m.AiProtoDataAfterCompletion()
	case llm.ProtoToolsWithStop:
		return m.AiProtoToolsWithStop()
	case llm.ProtoNoCompletedTools:
		return m.AiProtoNoCompletedTools()
	case llm.ProtoNegativeToolIndex:
		return m.AiProtoNegativeToolIndex()
	case llm.ProtoConflictingToolID:
		return m.AiProtoConflictingToolID()
	case llm.ProtoConflictingToolName:
		return m.AiProtoConflictingToolName()
	case llm.ProtoToolCallMissingID:
		return m.AiProtoToolCallMissingID()
	case llm.ProtoToolCallMissingName:
		return m.AiProtoToolCallMissingName()
	case llm.ProtoToolCallDuplicateID:
		return m.AiProtoToolCallDuplicateID()
	case llm.ProtoToolCallEmptyArgs:
		return m.AiProtoToolCallEmptyArgs()
	case llm.ProtoToolCallInvalidArgs:
		return m.AiProtoToolCallInvalidArgs()
	case llm.ProtoBadContentBlock:
		return m.AiProtoBadContentBlock()
	case llm.ProtoDeltaWithoutBlock:
		return m.AiProtoDeltaWithoutBlock()
	case llm.ProtoCompletionWithoutResp:
		return m.AiProtoCompletionWithoutResp()
	default:
		return ""
	}
}

// aiSheetStop is the stop shortcut from inside a sheet. The window
// shortcut is not delivered while a dialog is up, and Stop has to close
// that dialog.
func (a *App) aiSheetStop(panel ui.Element) {
	run := here()
	panel.OnKey(func(ev ui.KeyEvent) (took bool) {
		pressed := func(id string) bool {
			k := a.keyOf(id)
			return k.Key != 0 && ev.Key == k.Key && ev.Mods == k.Mods
		}
		run(func() {
			switch {
			case pressed(actStopAI):
				a.stopShortcut()
			case pressed(actStopAllAI):
				a.StopAllAI()
			default:
				return
			}
			took = true
			changes.Changed()
		})
		return took
	})
}

func (a *App) aiSheets(m locales.Messages) {
	tok := currentTokens()
	a.consentSheet(m, tok)
	a.fullSheet(m, tok)
	c := ui.Current()
	always(func() { a.askElsewhere(c, m) })
	a.providerSheet(m, tok)
	a.acpSheet(m, tok)
	a.providerDelete(m)
	a.mcpSheet(m, tok)
}

func (a *App) consentSheet(m locales.Messages, tok theme.Tokens) {
	c := ui.Current()
	show(func() bool { return !(a.consent == nil) }, func() {
		anew(func() *consentAsk { return a.consent }, func(ask *consentAsk) {
			modal(&ask.open, func(panel ui.Element) {
				sheet(panel, tok)
				a.aiSheetStop(panel)
				ui.Column().Style(style.Gap(14), style.Width(420)).Children(func() {
					sheetTitle(m.AiConsentTitle())
					ui.Text(m.AiConsentBody()).Style(style.FontSize(theme.Body), style.Width(style.Fill))
					ui.Row().Style(style.Gap(8)).Children(func() {
						ui.Spacer()
						pill(m.Cancel(), false, false, false, func() {
							ask.open = false
						})
						pill(m.AiConsentConfirm(), true, false, false, func() {
							if err := a.grantConsent(ask.host); err != nil {
								c.AddToast(ui.Toast{Title: m.AiSettingsSaveFailed(), Type: "error"})
								return
							}
							id, text := ask.conn, ask.text
							ask.open = false
							a.consent = nil
							a.SendAI(id, text)
						})
					})
				})
			})
			when(func() bool { return a.consent == ask && !ask.open }, func() {
				a.consent = nil
			})
		})
	})
}

func (a *App) fullSheet(m locales.Messages, tok theme.Tokens) {
	anew(func() *fullAsk { return a.full }, func(f *fullAsk) {
		if f == nil {
			return
		}
		modal(&f.open, func(panel ui.Element) {
			sheet(panel, tok)
			a.aiSheetStop(panel)
			ui.Column().Style(style.Gap(14), style.Width(440)).Children(func() {
				sheetTitle(m.AiFullTitle())
				ui.Text(m.AiFullBody()).Style(style.FontSize(theme.Body), style.Width(style.Fill))
				box := formCheckbox(&f.tick, m.AiFullCheck())
				a.fullHold.apply(f, box)
				ui.Row().Style(style.Gap(8)).Children(func() {
					ui.Spacer()
					pill(m.Cancel(), false, false, false, func() {
						f.open = false
					})
					pill(m.AiFullConfirm(), false, true, func() bool { return !f.tick }, func() {
						a.applyFull()
						f.open = false
					})
				})
			})
		})
		when(func() bool { return a.full == f && !f.open }, func() {
			a.full = nil
		})
	})
}

// aiApproval asks, above the composer of the pane whose agent waits, to
// allow what the agent wants to do. It stays until answered, or the turn
// stops: clicking elsewhere leaves it waiting.
func (a *App) aiApproval(cn *conn, tok theme.Tokens, m locales.Messages) {
	anew(func() *aiPend { return cn.ai.pending }, func(p *aiPend) {
		if p == nil {
			return
		}
		pr := func() policy.Prompt { return p.prompt }
		tint := func() style.Color {
			tint := tok.Accent
			if pr().Decision.Red {
				tint = tok.Danger
			}
			return tint
		}
		ui.Column().Key("aiask").Style(style.Width(style.Fill), style.Padding(theme.Space(2), theme.Space(3)), style.Gap(theme.Space(2)), style.Radius(theme.RadiusCard), style.BorderWidth(1), style.Dynamic(val(func() style.Attr {
			return style.Of(style.Background(tint().Alpha(0.12)), style.BorderColor(tint().Alpha(0.22)))
		}))).Label(m.AiApprovalTitle()).Children(func() {
			where := func() string {
				where := m.AiWhereRemote(a.pv(cn.host.Label()))
				if pr().Action.Where == policy.Local {
					where = m.AiWhereLocal()
				}
				return where
			}
			cat := func() string {
				cat := string(pr().Decision.Category)
				if cat == "" {
					cat = pr().Action.Tool
				}
				return cat
			}
			ui.Row().Key("head").Style(style.Width(style.Fill), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
				ui.Icon(icons.ModeAsk.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.Dynamic(val(func() style.Attr { return style.TextColor(tint()) })))
				title := ui.Text(val(func() string { return where() + " · " + cat() + " · " + riskOf(m, pr().Decision.Risk) })).Style(style.FontSize(theme.Footnote), style.FontWeight(600), style.Shrink(1), style.MinWidth(0))
				title.Style(style.Dynamic(val(func() style.Attr {
					if pr().Decision.Red {
						return style.Of(style.TextColor(tok.Danger))
					}
					return style.Of()
				})))
			})
			show(func() bool { return pr().Action.Command != "" }, func() {
				gutterScroll(ui.ScrollView().Key("cmd").Style(style.MaxHeight(96), style.Width(style.Fill))).Children(func() {
					anew(func() string { return pr().Action.Command }, func(v string) {
						toolDetailText(v, tok.Text, theme.Footnote)
					})
				})
			})
			show(func() bool { return pr().Action.Dir != "" }, func() {
				ui.Text(val(func() string { return m.AiDir() + ": " + pr().Action.Dir })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
			})
			show(func() bool { return pr().Diff != "" }, func() {
				formCheckbox(&cn.ai.onlyDiff, m.AiOnlyChanges())
				diff := func() string {
					diff := pr().Diff
					if cn.ai.onlyDiff {
						diff = agent.OnlyChanges(diff)
					}
					return diff
				}
				gutterScroll(ui.ScrollView().Key("diff").Style(style.MaxHeight(180), style.Width(style.Fill))).Children(func() {
					anew(diff, func(v string) {
						toolDetailText(v, tok.Text, theme.Caption)
					})
				})
			}, func() {
				show(func() bool { return pr().Action.Path != "" }, func() {
					ui.Text(val(func() string { return pr().Action.Path })).Style(style.Font("monospace"), style.FontSize(theme.Footnote), style.Width(style.Fill))
				})
			})
			show(func() bool { return pr().Action.Reason != "" }, func() {
				ui.Text(val(func() string { return m.AiReason() + ": " + pr().Action.Reason })).Style(style.FontSize(theme.Footnote), style.Width(style.Fill))
			})
			show(func() bool { return pr().ReviewNote != "" }, func() {
				ui.Text(val(func() string { return m.AiReviewNote() + ": " + reviewNoteText(m, pr().ReviewNote) })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.Width(style.Fill))
			})
			ui.Row().Key("answers").Style(style.Width(style.Fill), style.Wrap(true), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
				pill(m.AiAllowOnce(), false, pr().Decision.Red, false, func() {
					a.answerAI(cn, policy.AllowOnce)
				})
				show(func() bool { return pr().Decision.Similar }, func() {
					pill(m.AiAllowSimilar(), false, pr().Decision.Red, false, func() {
						a.answerAI(cn, policy.AllowSimilar)
					})
				})
				ui.Spacer()
				el := pill(m.AiReject(), false, true, false, func() {
					a.answerAI(cn, policy.Reject)
				})
				// Reject takes the keyboard in the focused pane, unless a
				// question is being written there.
				when(func() bool { return a.focused() == cn && cn.ai.input == "" }, func() {
					a.aiHold.apply(p, el)
				})
			})
		})
	})
}

// askElsewhere tells of an approval waiting in an AI pane out of sight
// with a toast that shows the pane, and closes the toast once the pane
// shows or the approval is no longer waiting.
func (a *App) askElsewhere(c *ui.Context, m locales.Messages) {
	for id, p := range a.askToasts {
		cn := a.conns[id]
		if cn == nil || cn.ai == nil || cn.ai.pending != p || a.paneShown(id) {
			c.CloseToast(askToastID(id))
			delete(a.askToasts, id)
		}
	}
	for id, cn := range a.conns {
		if cn.ai == nil || cn.ai.pending == nil || a.askToasts[id] == cn.ai.pending || a.paneShown(id) {
			continue
		}
		if a.askToasts == nil {
			a.askToasts = map[int]*aiPend{}
		}
		a.askToasts[id] = cn.ai.pending
		c.AddToast(ui.Toast{ID: askToastID(id), Title: m.AiApprovalWaiting(a.pv(cn.host.Label())), Timeout: -1,
			Action: m.AiShowApproval(), OnAction: func() {
				if cn := a.conns[id]; cn != nil {
					a.showPane(cn)
				}
			}})
	}
}

func askToastID(id int) string { return "aiask:" + strconv.Itoa(id) }

// paneShown reports whether pane id is in the tab its window shows.
func (a *App) paneShown(id int) bool {
	w := a.winOf(id)
	if w == nil {
		return false
	}
	t, _ := w.ws.Locate(id)
	return w.page == pageWorkspace && !w.gone && t == w.ws.ActiveTab()
}
