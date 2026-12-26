package app

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/ai/acp"
	"github.com/Licoy/sshyard/internal/ai/acp/detect"
	"github.com/Licoy/sshyard/internal/aibrands"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// scanACPAgents finds the ACP agents on this computer; tests replace it.
var scanACPAgents = detect.Scan

// probeACP starts an agent only to read its model and thinking selectors;
// tests replace it.
var probeACP = acp.Probe

// acpProbeTimeout bounds a probe, which may first download the agent's
// adapter.
const acpProbeTimeout = 2 * time.Minute

type acpForm struct {
	// saved is the configuration as the sheet opened; added are the ids
	// of the detected agents kept, customs the commands the user typed.
	saved   []settings.ACPConfig
	added   map[string]bool
	customs []settings.ACPConfig
	// adding shows the fields of a new custom command.
	adding             bool
	command, args, err string
	agents             []detect.Agent
	scanning           bool
	hold               focusHold
}

func (a *App) openACP() {
	f := &acpForm{saved: slices.Clone(a.settings.AIACPAgents), added: map[string]bool{}}
	for _, cfg := range f.saved {
		if cfg.Agent != "" {
			f.added[cfg.Agent] = true
		} else {
			f.customs = append(f.customs, cfg)
		}
	}
	a.acpForm = f
	a.acpOpen = true
	a.scanACP(f, false)
}

// scanACP detects the agents off the UI thread; refresh reads the login
// shell again.
func (a *App) scanACP(f *acpForm, refresh bool) {
	if f.scanning {
		return
	}
	f.scanning = true
	a.acpWG.Add(1)
	go func() {
		defer a.acpWG.Done()
		agents := scanACPAgents(context.Background(), refresh)
		a.post(func() {
			if a.acpForm != f {
				return
			}
			f.agents, f.scanning = agents, false
			// Nothing configured yet: the first agent that can run is offered.
			if len(f.saved) == 0 && len(f.added) == 0 && len(f.customs) == 0 {
				for _, ag := range agents {
					if !ag.Missing {
						f.added[ag.ID] = true
						break
					}
				}
			}
		})
	}()
}

// addCustom keeps the command typed in the form.
func (f *acpForm) addCustom(m locales.Messages) bool {
	command := strings.TrimSpace(f.command)
	if command == "" || strings.ContainsRune(command, 0) || strings.ContainsRune(f.args, 0) {
		f.err = m.AiACPCommandRequired()
		return false
	}
	var args []string
	if f.args != "" {
		args = strings.Split(strings.ReplaceAll(f.args, "\r\n", "\n"), "\n")
	}
	f.customs = append(f.customs, settings.ACPConfig{Command: command, Args: args})
	f.command, f.args, f.adding, f.err = "", "", false, ""
	return true
}

func (a *App) saveACP(m locales.Messages) bool {
	f := a.acpForm
	if f.adding && strings.TrimSpace(f.command) != "" && !f.addCustom(m) {
		return false
	}
	prev := map[string]settings.ACPConfig{}
	for _, cfg := range f.saved {
		if cfg.Agent != "" {
			if _, ok := prev[cfg.Agent]; !ok {
				prev[cfg.Agent] = cfg
			}
		}
	}
	var list []settings.ACPConfig
	keep := func(id string) {
		cfg, ok := prev[id]
		if ok && cfg.Command != "" {
			list = append(list, cfg)
		}
		delete(prev, id)
	}
	for _, ag := range f.agents {
		if !f.added[ag.ID] {
			delete(prev, ag.ID)
			continue
		}
		if ag.Missing {
			keep(ag.ID)
			continue
		}
		cfg := prev[ag.ID]
		if cfg.ID == "" {
			cfg.ID = ag.ID
		}
		cfg.Agent, cfg.Command, cfg.Args = ag.ID, ag.Command, ag.Args
		list = append(list, cfg)
		delete(prev, ag.ID)
	}
	// An agent kept before that this scan did not find stays as it was.
	for _, cfg := range f.saved {
		if cfg.Agent != "" && f.added[cfg.Agent] {
			keep(cfg.Agent)
		}
	}
	list = append(list, f.customs...)
	s := a.settings
	s.AIACPAgents, s.AIACP = list, nil
	s.Normalize()
	if _, ok := s.ACP(s.AIDefaultAgent); settings.IsACP(s.AIDefaultAgent) && !ok {
		s.AIDefaultAgent = "builtin"
	}
	if err := a.ApplySettings(s); err != nil {
		f.err = m.AiSettingsSaveFailed()
		return false
	}
	// A changed command line may offer other models.
	a.stopACPProbes()
	a.acpOpen = false
	return true
}

// acpName names a configured agent: the detected agent, or the program a
// command the user typed runs.
func acpName(cfg settings.ACPConfig) string {
	if name := detect.Name(cfg.Agent); name != "" {
		return name
	}
	return filepath.Base(cfg.Command)
}

// acpNames are the configured agents' names, told apart by their ids
// where two share a name.
func acpNames(list []settings.ACPConfig) []string {
	count := map[string]int{}
	for _, cfg := range list {
		count[acpName(cfg)]++
	}
	out := make([]string, len(list))
	for i, cfg := range list {
		out[i] = acpName(cfg)
		if count[out[i]] > 1 {
			out[i] += " (" + cfg.ID + ")"
		}
	}
	return out
}

// acpSummary describes the configured ACP agents in a settings row.
func (a *App) acpSummary(m locales.Messages) string {
	if len(a.settings.AIACPAgents) == 0 {
		return m.AiACPConfigNote()
	}
	return strings.Join(acpNames(a.settings.AIACPAgents), ", ")
}

// commandLine shows an executable by its name, then its arguments.
func commandLine(command string, args []string) string {
	return strings.Join(append([]string{filepath.Base(command)}, args...), " ")
}

func (a *App) acpSheet(m locales.Messages, tok theme.Tokens) {
	show(func() bool { return !(a.acpForm == nil) }, func() {
		anew(func() *acpForm { return a.acpForm }, func(f *acpForm) {
			modal(&a.acpOpen, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Gap(theme.Space(3)), style.Width(480)).Children(func() {
					sheetTitle(m.AiACPConfigure())
					ui.Text(m.AiACPConfigNote()).Style(style.FontSize(theme.Footnote), style.Width(style.Fill), style.TextColor(tok.TextMuted))
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
						ui.Text(m.AiACPDetected()).Style(style.FontSize(theme.Footnote), style.FontWeight(600), style.TextColor(tok.TextMuted))
						ui.Spacer()
						liveIconButton(func() IconButton {
							return IconButton{Icon: icons.Refresh, Label: m.AiACPDetectAgain(), Disabled: f.scanning, Size: Small}
						}, func() {
							a.scanACP(f, true)
						})
					})
					card(tok).Style(style.Width(style.Fill), style.Padding(theme.Space(1)), style.Gap(theme.Space(0.5))).Children(func() {
						anew(func() int {
							switch {
							case f.scanning && len(f.agents) == 0:
								return 1
							case len(f.agents) == 0:
								return 2
							}
							return 0
						}, func(v int) {
							switch v {
							case 1: // f.scanning && len(f.agents) == 0
								ui.Row().Style(style.Padding(theme.Space(2)), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
									ui.Spinner().Style(style.Width(14), style.Height(14))
									ui.Text(m.AiACPDetecting()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
								})
							case 2: // len(f.agents) == 0
								ui.Text(m.AiACPNoneDetected()).Style(style.FontSize(theme.Footnote), style.Width(style.Fill), style.TextColor(tok.TextMuted), style.Padding(theme.Space(2)))
							}
						})
						rows(func() []detect.Agent { return f.agents }, func(_ int, ag detect.Agent) {
							a.acpAgentRow(m, tok, f, ag)
						})
					})
					ui.Text(m.AiACPCustom()).Style(style.FontSize(theme.Footnote), style.FontWeight(600), style.TextColor(tok.TextMuted))
					show(func() bool { return len(f.customs) > 0 }, func() {
						card(tok).Style(style.Width(style.Fill), style.Padding(theme.Space(1)), style.Gap(theme.Space(0.5))).Children(func() {
							rows(func() []settings.ACPConfig { return f.customs }, func(i int, cfg settings.ACPConfig) {
								a.acpCustomRow(m, tok, f, i, cfg)
							})
						})
					})
					show(func() bool { return f.adding }, func() {
						ui.Field(m.AiACPCommand(), func() {
							in := formTextInput(&f.command).Label(m.AiACPCommand()).AutoFocus()
							f.hold.apply(f, in)
						})
						ui.Field(m.AiACPArgs(), func() {
							formTextArea(&f.args).Label(m.AiACPArgs()).Style(style.Width(style.Fill), style.Height(100))
						})
						ui.Text(m.AiACPArgsNote()).Style(style.FontSize(theme.Caption), style.Width(style.Fill), style.TextColor(tok.TextMuted))
						ui.Row().Style(style.Gap(theme.Space(2))).Children(func() {
							pill(m.AiACPAddCommand(), false, false, false, func() {
								f.addCustom(m)
							})
						})
					}, func() {
						ui.Row().Style(style.Gap(theme.Space(2))).Children(func() {
							pill(m.AiACPAddCustom(), false, false, false, func() {
								f.adding, f.err = true, ""
							})
						})
					})
					show(func() bool { return f.err != "" }, func() {
						ui.Text(val(func() string { return f.err })).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
					})
					ui.Row().Style(style.Gap(theme.Space(2))).Children(func() {
						ui.Spacer()
						pill(m.Cancel(), false, false, false, func() {
							a.acpOpen = false
						})
						pill(m.Save(), true, false, false, func() {
							a.saveACP(m)
						})
					})
				})
			})
			when(func() bool { return !a.acpOpen }, func() {
				a.acpForm = nil
			})
		})
	})
}

func (a *App) acpAgentRow(m locales.Messages, tok theme.Tokens, f *acpForm, ag detect.Agent) {
	detail, tint := commandLine(ag.Command, ag.Args), style.Color{}
	switch {
	case ag.Missing:
		detail, tint = m.AiACPNeedsAdapter(ag.Package), tok.Warning
	case ag.Fetch:
		detail = m.AiACPViaNpx()
	}
	on := func() bool { return f.added[ag.ID] }
	// An agent missing its adapter can be taken off, not added.
	{
		type made struct {
			a bool
			b bool
		}
		anew(func() made { return made{on(), ag.Missing && !on()} }, func(v made) {
			acpChoiceRow(tok, "acp:agent:"+ag.ID, ag.Name, ag.Version, detail, tint, v.a, v.b, func() {
				if icon := aibrands.Agent(ag.ID); icon != nil {
					brandImage(icon, 20)
				} else {
					softTile(icons.Robot, tok.TextMuted, 20)
				}
			}, func() { f.added[ag.ID], f.err = !on(), "" })
		})
	}
}

func (a *App) acpCustomRow(m locales.Messages, tok theme.Tokens, f *acpForm, i int, cfg settings.ACPConfig) {
	ui.Row().Key("acp:custom:"+strconv.Itoa(i)).Style(style.Width(style.Fill), style.Padding(theme.Space(2)), style.Gap(theme.Space(2.5)), style.Align(style.Center)).Children(func() {
		softTile(icons.Terminal, tok.TextMuted, 20)
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(theme.Space(0.5))).Children(func() {
			ui.Text(acpName(cfg)).Style(style.FontSize(theme.Body), style.FontWeight(600), style.SingleLine(true))
			ui.Text(commandLine(cfg.Command, cfg.Args)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Width(style.Fill))
		})
		IconButton{Icon: icons.Delete, Label: m.AiACPRemove(acpName(cfg)), Size: Small, Danger: true}.Show(func() {
			f.customs = slices.Delete(slices.Clone(f.customs), i, i+1)
		})
	})
}

// acpChoiceRow is one agent of the ACP sheet's list: its icon, name,
// version and a line below; a click adds or takes it off.
func acpChoiceRow(tok theme.Tokens, key, name, version, detail string, tint style.Color, on, disabled bool, lead, toggle func()) {
	row := ui.ButtonBase().Key(key).Label(name).Checked(on).Disabled(disabled).Style(style.Width(style.Fill), style.Padding(theme.Space(2)), style.Gap(theme.Space(2.5)), style.Align(style.Center), style.Justify(style.Start), style.Radius(theme.RadiusControl))
	rowOver := hoverOf(row)
	row.Style(style.Dynamic(val(func() style.Attr {
		switch {
		case on:

			return style.Of(style.Background(tok.Accent.Alpha(accentWash(tok))))
		case disabled:

			return style.Opacity(0.7)
		case rowOver():

			return style.Of(style.Background(tok.Hover))
		}
		return style.Of()
	})))
	row.Style(style.Dynamic(val(func() style.Attr {
		if !disabled {
			return style.Of(style.Cursor(style.CursorPointer))
		}
		return style.Of()
	})))
	if tint == (style.Color{}) {
		tint = tok.TextMuted
	}
	row.Style(style.TextColor(tok.Text)).Children(func() {
		lead()
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(theme.Space(0.5))).Children(func() {
			ui.Row().Style(style.Gap(theme.Space(1.5)), style.Align(style.Center)).Children(func() {
				ui.Text(name).Style(style.FontSize(theme.Body), style.FontWeight(600), style.SingleLine(true))
				if version != "" {
					ui.Text(version).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
				}
			})
			if detail != "" {
				ui.Text(detail).Style(style.FontSize(theme.Caption), style.TextColor(tint), style.Width(style.Fill))
			}
		})
		if on {
			ui.Icon(icons.Check.SVG).Style(style.Width(16), style.Height(16), style.NoShrink(true), style.TextColor(tok.Accent))
		}
	})
	row.OnClick(func() {
		if !disabled {
			toggle()
		}
	})
}

func (a *App) agentChip(cn *conn, tok theme.Tokens, m locales.Messages, fit func() aiFit) ui.Element {
	cur := func() settings.ACPConfig { v, _ := a.settings.ACP(cn.ai.agent); return v }
	curOK := func() bool { _, v := a.settings.ACP(cn.ai.agent); return v }
	get := func() chip {
		ch := chip{Icon: icons.Robot, Tip: m.AiBackend(), Label: m.AiBackendUnavailable(), Tint: tok.Warning}
		switch {
		case cn.ai.agent == "builtin":
			ch.Label, ch.Tint = m.AiBuiltin(), style.Color{}
		case curOK():
			ch.Label, ch.Tint = acpName(cur()), style.Color{}
			ch.Brand = aibrands.Agent(cur().Agent)
		}
		return ch.fit(m, fit(), 0)
	}
	return a.menuChip("aiagent:"+strconv.Itoa(cn.id), get, func() []menuEntry {
		builtin := cn.ai.agent == "builtin"
		out := []menuEntry{{Icon: icons.Robot, Label: m.AiBuiltin(), Checked: builtin, Disabled: !builtin && cn.ai.interrupting,
			Do: func() { a.setAIAgent(cn, "builtin") }}}
		names := acpNames(a.settings.AIACPAgents)
		for i, cfg := range a.settings.AIACPAgents {
			on := curOK() && cur().ID == cfg.ID
			backend := "acp:" + cfg.ID
			// An external agent's tools reach SSH hosts only.
			e := menuEntry{Icon: icons.Robot, Label: names[i], Checked: on, Disabled: !on && (!hasSSH(cn.host) || cn.ai.interrupting), Do: func() {
				if !on {
					a.setAIAgent(cn, backend)
				}
			}}
			if icon := aibrands.Agent(cfg.Agent); icon != nil {
				e.Image, e.DarkImage = icon.Light(), icon.Dark()
			}
			out = append(out, e)
		}
		return append(out, menuSep, menuEntry{Icon: icons.Settings, Label: m.AiACPConfigure(), Do: a.openACP})
	})
}

// acpProbe is what a probe of one configured agent found: its selectors
// as the agent starts, before any choice is applied.
type acpProbe struct {
	opts    []acp.Option
	running bool
	failed  bool
	cancel  context.CancelFunc
}

// acpOptions are the selectors an ACP pane shows: its session's while it
// has one, else the agent's as last seen with the choices kept for it.
// The probe is nil while the session's are shown or nothing is known.
func (a *App) acpOptions(cn *conn, cfg settings.ACPConfig) ([]acp.Option, *acpProbe) {
	if (cn.ai.acp != nil || cn.ai.acpRefused.category != "") && cn.ai.acpOpts != nil {
		return cn.ai.acpOpts, nil
	}
	p := a.acpProbes[cfg.ID]
	if p == nil {
		return nil, nil
	}
	out := make([]acp.Option, len(p.opts))
	for i, o := range p.opts {
		if v, ok := cfg.Options[o.ID]; ok {
			if _, offered := o.Value(v); offered {
				o.Current = v
			}
		}
		out[i] = o
	}
	return out, p
}

// setACPOptions takes the selectors a pane's session reports, which are
// also what a new pane of that agent shows until its session starts.
func (a *App) setACPOptions(c *conn, opts []acp.Option) {
	if opts == nil {
		opts = []acp.Option{}
	}
	if r := c.ai.acp; r != nil {
		prev, _ := firstOption(c.ai.acpOpts, acp.CategoryModel)
		next, _ := firstOption(opts, acp.CategoryModel)
		if prev.ID != next.ID || prev.Current != next.Current {
			r.ctxUsed, r.ctxSize = 0, 0
		}
	}
	c.ai.acpOpts = opts
	cfg, ok := a.settings.ACP(c.ai.agent)
	if !ok {
		return
	}
	if p := a.acpProbes[cfg.ID]; p != nil && p.cancel != nil {
		p.cancel()
	}
	if a.acpProbes == nil {
		a.acpProbes = map[string]*acpProbe{}
	}
	a.acpProbes[cfg.ID] = &acpProbe{opts: opts}
}

// startACPProbe reads an agent's selectors off the UI thread.
func (a *App) startACPProbe(cfg settings.ACPConfig) {
	ctx, cancel := context.WithTimeout(context.Background(), acpProbeTimeout)
	p := &acpProbe{running: true, cancel: cancel}
	if a.acpProbes == nil {
		a.acpProbes = map[string]*acpProbe{}
	}
	a.acpProbes[cfg.ID] = p
	a.acpWG.Add(1)
	go func() {
		defer a.acpWG.Done()
		defer cancel()
		options := acp.Config{Command: cfg.Command, Args: slices.Clone(cfg.Args), Type: detect.Type(cfg.Agent), Redact: true}
		locateACP(ctx, cfg.Agent, &options)
		opts, err := probeACP(ctx, options)
		a.post(func() {
			if a.acpProbes[cfg.ID] == p {
				p.opts, p.running, p.failed, p.cancel = opts, false, err != nil, nil
			}
		})
	}()
}

// stopACPProbes forgets every agent's selectors and stops the probes
// still running.
func (a *App) stopACPProbes() {
	for _, p := range a.acpProbes {
		if p.cancel != nil {
			p.cancel()
		}
	}
	a.acpProbes = nil
}

// acpOptionChips asks for the model and thinking level as soon as the
// pane is shown. Panes share the probe, including a failure until retry.
func (a *App) acpOptionChips(cn *conn, tok theme.Tokens, m locales.Messages, fit func() aiFit) {
	cfg := func() settings.ACPConfig { v, _ := a.settings.ACP(cn.ai.agent); return v }
	ok := func() bool { _, v := a.settings.ACP(cn.ai.agent); return v }
	show(ok, func() {
		opts := func() []acp.Option { v, _ := a.acpOptions(cn, cfg()); return v }
		when(func() bool {
			_, probe := a.acpOptions(cn, cfg())
			return probe == nil && cn.ai.acp == nil && cn.ai.acpRefused.category == ""
		}, func() {
			a.startACPProbe(cfg())
		})
		ch := func() chip {
			model, hasModel := firstOption(opts(), acp.CategoryModel)
			ch := chip{Icon: icons.Model, Tip: m.AiModel(), Label: m.AiACPAgentDefault()}
			if hasModel {
				ch.Label = optionName(model)
				ch.Brand = acpModelBrand(model.Current)
			}
			if cn.ai.acpRefused.category != "" {
				ch.Tint, ch.Tip = tok.Warning, m.AiACPModelFailed()
				if cn.ai.acpRefused.category == acp.CategoryThought {
					ch.Tip = m.AiACPThoughtFailed()
				}
			}
			return ch
		}
		a.menuChip("acpmodel:"+strconv.Itoa(cn.id), func() chip { return ch().fit(m, fit(), aiModelShort) }, func() []menuEntry {
			return a.acpModelEntries(cn, cfg(), m)
		})
		thought := func() acp.Option { v, _ := firstOption(opts(), acp.CategoryThought); return v }
		show(func() bool { _, ok := firstOption(opts(), acp.CategoryThought); return ok }, func() {
			a.menuChip("acpeffort:"+strconv.Itoa(cn.id), func() chip {
				o := thought()
				return chip{Icon: icons.Thinking, Tip: m.AiThinkingLevel(), Label: optionName(o)}.meter(tok, o.Current).fit(m, fit(), 0)
			}, func() []menuEntry {
				out := a.acpOptionEntries(cn, cfg(), thought(), false)
				if cn.ai.acpRefused.category == acp.CategoryThought {
					out = append(out, menuSep, a.clearACPChoiceEntry(cn, cfg(), m))
				}
				return out
			})
		})
	})
}

func (a *App) acpModelEntries(cn *conn, cfg settings.ACPConfig, m locales.Messages) []menuEntry {
	opts, probe := a.acpOptions(cn, cfg)
	model, hasModel := firstOption(opts, acp.CategoryModel)
	if cn.ai.acpChanging() {
		return []menuEntry{{Label: m.AiACPChanging(), Disabled: true}}
	}
	if hasModel {
		out := a.acpOptionEntries(cn, cfg, model, true)
		if cn.ai.acpRefused.category != "" {
			out = append(out, menuSep, a.clearACPChoiceEntry(cn, cfg, m))
		}
		return out
	}
	switch {
	case cn.ai.acpRefused.category != "" || cn.ai.acp != nil && cn.ai.acpOpts != nil:
	case probe == nil || probe.running:
		return []menuEntry{{Label: m.AiACPLoadingOptions(), Disabled: true}}
	case probe.failed:
		return []menuEntry{{Label: m.AiACPOptionsFailed(), Disabled: true}, {Icon: icons.Refresh, Label: m.AiACPRetryOptions(), Do: func() { a.startACPProbe(cfg) }}}
	}
	out := []menuEntry{{Label: m.AiACPNoOptions(), Disabled: true}}
	if cn.ai.acpRefused.category != "" || acp.ModelOptionID(cfg.ModelOptionID, cfg.Options, opts) != "" {
		out = append(out, a.clearACPChoiceEntry(cn, cfg, m))
	}
	return out
}

func (a *App) clearACPChoiceEntry(c *conn, cfg settings.ACPConfig, m locales.Messages) menuEntry {
	label := m.AiACPClearModel()
	if c.ai.acpRefused.category == acp.CategoryThought {
		label = m.AiACPClearThought()
	}
	return menuEntry{Label: label, Disabled: a.acpOptionBusy(c, cfg.ID), Do: func() { a.clearACPChoice(c, cfg.ID) }}
}

func (a *App) acpOptionEntries(cn *conn, cfg settings.ACPConfig, o acp.Option, brands bool) []menuEntry {
	out := make([]menuEntry, 0, len(o.Values))
	busy := a.acpOptionBusy(cn, cfg.ID)
	for _, v := range o.Values {
		e := menuEntry{Label: v.Name, Note: v.Description, Disabled: busy, Checked: v.Value == o.Current, Do: func() { a.chooseACPOption(cn, cfg.ID, o.ID, v.Value) }}
		if brands {
			if icon := acpModelBrand(v.Value); icon != nil {
				e.Image, e.DarkImage = icon.Light(), icon.Dark()
			}
		}
		out = append(out, e)
	}
	return out
}

func firstOption(opts []acp.Option, category string) (acp.Option, bool) {
	for _, o := range opts {
		if o.Category == category {
			return o, true
		}
	}
	return acp.Option{}, false
}

// optionName is the name of the option's current value.
func optionName(o acp.Option) string {
	if v, ok := o.Value(o.Current); ok {
		return v.Name
	}
	return o.Current
}

// acpModelBrand is the brand of a model an agent names, if its name has one.
func acpModelBrand(model string) *aibrands.Icon {
	if icon := aibrands.Model(model, settings.AIProvider{}); icon != aibrands.Provider(settings.AIProvider{}) {
		return icon
	}
	return nil
}
