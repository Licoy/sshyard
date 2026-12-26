package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/ai/llm"
	"github.com/Licoy/sshyard/internal/aibrands"
	"github.com/Licoy/sshyard/internal/applog"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// providerForm edits one built-in provider. The API key is never written
// into settings; an empty key on edit keeps the keychain entry. An
// advanced parameter is sent only while its box is ticked.
type providerForm struct {
	id                 string
	name, base, model  string
	key, headers       string
	format             int
	models             []string
	useTemp, useTopP   bool
	useTokens, legacy  bool
	temp, topP, tokens float64
	advanced           bool
	isNew              bool
	err, warn, test    string
	testing, fetching  bool
	// fetched is how many models the last fetch found, -1 before one;
	// fetchErr is why it failed.
	fetched  int
	fetchErr string
	hold     focusHold
	// proxy is the proxy choice (settings.AIProvider.Proxy)
	proxy string
	meta  providerMetadata
}

// providerFormats are the wire formats in the order the sheet lists them.
var providerFormats = []string{settings.AIFormatChat, settings.AIFormatResponses, settings.AIFormatAnthropic, settings.AIFormatTypeSafe}

// jevModels are TypeSafe's decision models, which its API does not list.
var jevModels = []string{settings.AIJevModel, "jev-preview"}

func formatIndex(format string) int {
	for i, f := range providerFormats {
		if f == format {
			return i
		}
	}
	return 0
}

// provider is the profile the form describes, before it is checked.
func (f *providerForm) provider(id string) settings.AIProvider {
	p := settings.AIProvider{ID: id, Name: strings.TrimSpace(f.name), Format: providerFormats[f.format],
		BaseURL: strings.TrimSpace(f.base), Model: strings.TrimSpace(f.model), Models: f.models,
		LegacyMaxTokens: f.legacy && f.format == 0, Proxy: f.proxy}
	if f.useTemp {
		v := f.temp
		p.Temperature = &v
	}
	if f.useTopP {
		v := f.topP
		p.TopP = &v
	}
	if f.useTokens {
		v := int(f.tokens)
		p.MaxTokens = &v
	}
	return p
}

// llmClient is the client for one profile and its key, going out
// through the profile's proxy.
func (a *App) llmClient(p settings.AIProvider, key string) *llm.Client {
	hdr := map[string]string{}
	for k, v := range p.Headers {
		hdr[k] = v
	}
	endpoint := applog.SafeEndpoint(p.BaseURL)
	cl := &llm.Client{Format: p.Format, BaseURL: p.BaseURL, APIKey: key, Model: p.Model, Headers: hdr,
		Temperature: p.Temperature, TopP: p.TopP, LegacyMaxTokens: p.LegacyMaxTokens, HTTP: a.proxyClient(p.Proxy),
		Timeout: time.Duration(a.settings.AIRequestTimeout) * time.Second,
		OnWarning: func(code string, diag llm.ProtocolDiag) {
			fields := map[string]any{"code": code, "diag": diag}
			if p.ID != "" {
				fields["provider_id"] = p.ID
			}
			if endpoint != "" {
				fields["endpoint"] = endpoint
			}
			a.logEvent("warn", "ai.llm", "protocol compatibility fallback", fields)
		}}
	if p.MaxTokens != nil {
		cl.MaxTokens = *p.MaxTokens
	} else if p.CanChat() {
		for id, d := range p.ModelDefaults {
			if n := d.RequestLimit(); n > 0 {
				if cl.ModelMaxTokens == nil {
					cl.ModelMaxTokens = make(map[string]int)
				}
				cl.ModelMaxTokens[id] = n
			}
		}
	}
	return cl
}

func (a *App) aiSettings(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	a.settingsSection(tok, nil, "", func(g *settingsGroup) {
		g.row(m.AiDefaultAgent(), "", func() {
			// The built-in agent, then each ACP agent by name; a backend
			// the file names but this build lacks shows as it is.
			type choices struct{ names, ids []string }
			anewValue(func() choices {
				all := choices{append([]string{m.AiBuiltin()}, acpNames(s.AIACPAgents)...), []string{"builtin"}}
				for _, cfg := range s.AIACPAgents {
					all.ids = append(all.ids, "acp:"+cfg.ID)
				}
				if _, ok := s.ACP(s.AIDefaultAgent); !ok && s.AIDefaultAgent != "" && s.AIDefaultAgent != "builtin" {
					all.names, all.ids = append(all.names, s.AIDefaultAgent), append(all.ids, s.AIDefaultAgent)
				}
				return all
			}, func(all choices) {
				var cur string
				linked(&cur, func() string {
					id := s.AIDefaultAgent
					if cfg, ok := s.ACP(id); ok {
						id = "acp:" + cfg.ID
					}
					return all.names[max(slices.Index(all.ids, id), 0)]
				})
				formSelect(&cur, all.names).Label(m.AiDefaultAgent()).Style(style.Width(180)).OnChange(func() {
					if i := slices.Index(all.names, cur); i >= 0 {
						s.AIDefaultAgent, *changed = all.ids[i], true
					}
				})
			})
		})
		g.liveRow(m.AiACP(), func() string { return a.acpSummary(m) }, func() {
			pill(m.AiACPConfigure(), false, false, false, func() {
				a.openACP()
			})
		}, func() {
			show(func() bool { return len(a.settings.AIACPAgents) > 0 }, func() {
				show(func() bool {
					icon := aibrands.Agent(a.settings.AIACPAgents[0].Agent)
					return icon != nil
				}, func() {
					anew(func() *aibrands.Icon { return aibrands.Agent(a.settings.AIACPAgents[0].Agent) }, func(icon *aibrands.Icon) {
						brandImage(icon, 20)
					})
				})
			})
		})
		g.row(m.AiContextLines(), "", func() {
			formNumberInput(&a.aiLines, 50, 2000, 10, m.AiContextLines(), false, func() {
				s.AIContextLines = int(a.aiLines)
				*changed = true
			})
		})
		g.row(m.AiMaxToolCalls(), m.AiMaxToolCallsNote(), func() {
			in := formTextInput(&a.aiCalls).Placeholder(strconv.Itoa(settings.DefaultMaxToolCalls))
			in.Label(m.AiMaxToolCalls()).Style(style.Width(88))
			cur := func() string { return maxToolCallsText(s.AIMaxToolCalls) }
			seeded(&a.aiCalls, cur)
			settled(in, func() {
				v, ok := maxToolCallsCommit(a.aiCalls)
				if !ok {
					a.aiCalls = cur()
					return
				}
				a.aiCalls = maxToolCallsText(v)
				if !sameIntPtr(s.AIMaxToolCalls, v) {
					s.AIMaxToolCalls, *changed = v, true
				}
			}, func() bool { return a.aiCalls != cur() }, func() { a.aiCalls = cur() })
		})
		g.row(m.AiRequestTimeout(), m.AiRequestTimeoutNote(), func() {
			formNumberInput(&a.aiWait, settings.AIRequestTimeoutMin, settings.AIRequestTimeoutMax, 10, m.AiRequestTimeout(), false, func() {
				s.AIRequestTimeout = int(a.aiWait)
				*changed = true
			})
		})
		g.row(m.AiAuditDays(), "", func() {
			formNumberInput(&a.aiDays, 1, 3650, 1, m.AiAuditDays(), false, func() {
				s.AIAuditRetentionDays = int(a.aiDays)
				*changed = true
			})
		})
		g.row(m.AiRedact(), m.AiRedactNote(), func() {
			var on bool
			linked(&on, func() bool {
				on := s.AIRedact
				return on
			})
			formSwitch(&on).Label(m.AiRedact()).OnChange(func() {
				s.AIRedact = on
				*changed = true
			})
		})
	})
	a.settingsSection(tok, icons.InstallKey, m.AiConsentSection(), func(g *settingsGroup) {
		show(func() bool { return len(s.AIConsentHosts) == 0 }, func() {
			ui.Row().Style(style.MinHeight(44), style.Padding(8, 14)).Children(func() {
				ui.Text(m.AiConsentEmpty()).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted))
			})
		})
		rows(func() []string { return s.AIConsentHosts }, func(_ int, id string) {
			label := func() string {
				label := id
				if h, ok := a.host(id); ok {
					label = h.Label()
				}
				return label
			}
			anew(label, func(v string) {
				g.row(v, "", func() {
					iconButton(icons.Delete, m.AiForgetConsent(), func() {
						a.forgetConsent(id)
					})
				})
			})
		})
	})
	a.settingsSection(tok, icons.ModeAsk, m.AiPermissionSection(), func(g *settingsGroup) {
		g.row(m.AiDefaultMode(), "", func() {
			linked(&a.aiModeIdx, func() int { return modeIndex(s.AIDefaultMode) })
			formSegmented(&a.aiModeIdx, false, m.AiModeAsk(), m.AiModeReview(), m.AiModeFull()).Label(m.AiDefaultMode()).OnChange(func() {
				mode := []string{"ask", "review", "full"}[a.aiModeIdx]
				if mode == "full" && a.settings.AIDefaultMode != "full" {
					a.openFull("settings", 0)
				} else {
					s.AIDefaultMode = mode
					*changed = true
				}
			})
		})
		a.reviewSettings(m, g, s, changed)
	})
	a.settingsSection(tok, icons.Robot, m.AiProvidersSection(), func(g *settingsGroup) {
		show(func() bool { return len(s.AIProviders) == 0 }, func() {
			ui.Row().Style(style.MinHeight(44), style.Padding(8, 14)).Children(func() {
				ui.Text(m.AiNoProvider()).Style(style.FontSize(theme.Body), style.TextColor(tok.TextMuted))
			})
		})
		def := func() string {
			def := s.AIDefaultProvider
			if def == "" {
				def = firstChat(s.AIProviders)
			}
			return def
		}
		rows(func() []settings.AIProvider { return s.AIProviders }, func(_ int, p settings.AIProvider) {
			g.row(providerLabel(p), p.BaseURL, func() {
				// The default shows a filled star; a star on another
				// makes it the default.
				star := func() IconButton {
					star := IconButton{Icon: icons.Star, On: icons.StarOn, Label: m.AiSetDefaultProvider(), Active: p.ID == def(), Disabled: !p.CanChat()}
					if star.Active {
						star.Label = m.AiDefaultProvider()
					}
					return star
				}
				liveIconButton(star, func() {
					if !star().Active {
						s.AIDefaultProvider = p.ID
						*changed = true
					}
				})
				iconButton(icons.Edit, m.Edit(), func() {
					pp := p
					a.openProvider(&pp)
				})
				iconButton(icons.Delete, m.Delete(), func() {
					a.provDeleteID, a.provDeleting = p.ID, true
				})
			}, func() {
				brandImage(aibrands.Provider(p), 20)
			})
		})
		g.divider()
		ui.Row().Style(style.Padding(8, 14)).Children(func() {
			pill(m.AiAddProvider(), true, false, false, func() {
				a.openProvider(nil)
			})
		})
	})
}

// forgetConsent drops one host's first-use confirmation and saves it.
// A save error leaves the in-memory list unchanged and shows a toast.
func (a *App) forgetConsent(hostID string) {
	old := a.settings
	s := a.settings
	next := make([]string, 0, len(s.AIConsentHosts))
	for _, id := range s.AIConsentHosts {
		if id != hostID {
			next = append(next, id)
		}
	}
	s.AIConsentHosts = next
	if err := a.ApplySettings(s); err != nil {
		a.settings = old
		a.toast(func(m locales.Messages) ui.Toast {
			return ui.Toast{Title: m.ErrGeneric(err.Error()), Type: "error"}
		})
	}
}

func providerLabel(p settings.AIProvider) string {
	if p.Name != "" && p.Model != "" {
		return p.Name + " · " + p.Model
	}
	if p.Name != "" {
		return p.Name
	}
	if p.Model != "" {
		return p.Model
	}
	return p.ID
}

func (a *App) openProvider(p *settings.AIProvider) {
	f := &providerForm{base: providerURLHint(0), isNew: p == nil, temp: 1, topP: 1, tokens: 8192, fetched: -1}
	if p != nil {
		f.id, f.name, f.base, f.model = p.ID, p.Name, p.BaseURL, p.Model
		f.format, f.models, f.legacy = formatIndex(p.Format), append([]string(nil), p.Models...), p.LegacyMaxTokens
		f.proxy = p.Proxy
		f.editModelDefaults(p.ModelDefaults)
		if p.Temperature != nil {
			f.useTemp, f.temp = true, *p.Temperature
		}
		if p.TopP != nil {
			f.useTopP, f.topP = true, *p.TopP
		}
		if p.MaxTokens != nil {
			f.useTokens, f.tokens = true, float64(*p.MaxTokens)
		}
		var b strings.Builder
		for k, v := range p.Headers {
			fmt.Fprintf(&b, "%s: %s\n", k, v)
		}
		f.headers = b.String()
		f.advanced = f.useTemp || f.useTopP || f.useTokens || f.headers != ""
	}
	a.prov, a.provOpen = f, true
}

// providerURLHint is the official default base URL for a wire format.
func providerURLHint(format int) string {
	switch providerFormats[format] {
	case settings.AIFormatAnthropic:
		return "https://api.anthropic.com/v1"
	case settings.AIFormatTypeSafe:
		return "https://api.typesafe.ai/v1"
	}
	return "https://api.openai.com/v1"
}

func (a *App) providerSheet(m locales.Messages, tok theme.Tokens) {
	show(func() bool { return !(a.prov == nil) }, func() {
		anew(func() *providerForm { return a.prov }, func(f *providerForm) {
			title := func() string {
				title := m.AiAddProvider()
				if !f.isNew {
					title = m.AiEditProvider()
				}
				return title
			}
			note := func(s string) {
				ui.Text(s).Style(style.FontSize(theme.Caption), style.Width(style.Fill), style.TextColor(tok.TextMuted))
			}
			modal(&a.provOpen, func(panel ui.Element) {
				sheet(panel, tok)
				sheetScroll(ui.ScrollView().Key("ap:scroll").Style(style.MaxHeight(640))).Children(func() {
					ui.Column().Style(style.Gap(theme.Space(3)), style.Width(460)).Children(func() {
						anew(title, func(v string) {
							sheetTitle(v)
						})
						ui.Field(m.FieldName(), func() {
							in := formTextInput(&f.name).Placeholder("OpenAI").Label(m.FieldName()).AutoFocus()
							f.hold.apply(f, in)
						})
						ui.Field(m.AiFormat(), func() {
							format := f.format
							providerFormatControl(m, &f.format, func() {
								if base := strings.TrimSpace(f.base); base == "" || base == providerURLHint(format) {
									f.base = providerURLHint(f.format)
								}
								format = f.format
							})
						})
						typesafe := func() bool { return providerFormats[f.format] == settings.AIFormatTypeSafe }
						show(typesafe, func() {
							note(m.AiTypeSafeNote())
						})
						ui.Field(m.AiProviderURL(), func() {
							formTextInput(&f.base).Placeholder(val(func() string { return providerURLHint(f.format) })).Label(m.AiProviderURL())
						})
						ui.Field(m.AiAPIKey(), func() {
							hint := func() string {
								hint := m.AiAPIKeyKeep()
								if f.isNew {
									hint = m.AiAPIKeyPlaceholder()
								}
								return hint
							}
							formTextInput(&f.key).Password(true).Placeholder(val(hint)).Label(m.AiAPIKey())
						})
						note(m.AiAPIKeyNote())
						ui.Field(m.FieldProxy(), func() {
							a.proxySelect(m, &f.proxy, proxyPick{system: true, owner: f,
								leave: func() { a.provOpen = false },
								back: func(id string) {
									a.prov, a.provOpen = f, true
									if id != "" {
										f.proxy = id
									}
								}})
						})
						note(m.ProxySystemNote())
						ui.Field(m.AiDefaultModel(), func() {
							ui.Row().Style(style.Gap(theme.Space(2)), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
								models := func() []string {
									if typesafe() {
										return jevModels
									}
									return f.models
								}
								hint := func() string {
									if typesafe() {
										return settings.AIJevModel
									}
									return "gpt-5.1"
								}
								anew(func() *aibrands.Icon { return aibrands.Model(f.model, f.provider(f.id)) }, func(v *aibrands.Icon) {
									brandImage(v, 16)
								})
								anewValue(func() settings.AIProvider { return f.provider(f.id) }, func(v settings.AIProvider) {
									brandAutocomplete(&f.model, models, v).Placeholder(val(hint)).Label(m.AiDefaultModel()).Style(style.Grow(1), style.MinWidth(0))
								})
								liveIconButton(func() IconButton {
									return IconButton{Icon: icons.Refresh, Label: m.AiFetchModels(), Disabled: f.fetching}
								}, func() {
									a.fetchModels()
								})
							})
						})
						anew(func() int {
							switch {
							case f.fetching:
								return 1
							case f.fetchErr == "key":
								return 2
							case f.fetchErr != "":
								return 3
							case f.fetched >= 0:
								return 4
							default:
								return 5
							}
						}, func(v int) {
							switch v {
							case 1: // f.fetching
								note(m.AiFetchingModels())
							case 2: // f.fetchErr == "key"
								ui.Text(m.AiNoKey()).Style(style.FontSize(theme.Caption), style.TextColor(tok.Danger))
							case 3: // f.fetchErr != ""
								ui.Text(val(func() string { return m.AiFetchModelsFailed(f.fetchErr) })).Style(style.FontSize(theme.Caption), style.Width(style.Fill), style.TextColor(tok.Danger))
							case 4: // f.fetched >= 0
								anew(func() string { return m.AiFetchedModels(f.fetched) }, func(v string) {
									note(v)
								})
							case 5: //
								note(m.AiDefaultModelNote())
							}
						})
						show(func() bool { return !typesafe() }, func() {
							a.modelMetadataView(m, f)
						})
						ui.Collapsible(m.AiAdvanced(), bind(&f.advanced), func() {
							a.providerAdvanced(m, tok, f)
						}).Key("ap:adv")
						show(func() bool { return f.discardsModels() }, func() {
							var confirmed bool
							linked(&confirmed, func() bool {
								confirmed := f.discardConfirmed()
								return confirmed
							})
							formCheckbox(&confirmed, m.AiMetaDiscard()).OnChange(func() {
								f.meta.discardFor = nil
								if confirmed {
									key := f.modelKey()
									f.meta.discardFor = &key
								}
							})
						}, func() {
							f.meta.discardFor = nil
						})
						show(func() bool { return f.warn != "" }, func() {
							ui.Text(val(func() string { return f.warn })).Style(style.FontSize(theme.Footnote), style.Width(style.Fill), style.TextColor(tok.Warning))
						})
						show(func() bool { return f.err != "" }, func() {
							ui.Text(val(func() string { return f.err })).Style(style.FontSize(theme.Footnote), style.Width(style.Fill), style.TextColor(tok.Danger))
						})
						show(func() bool { return f.test == "ok" }, func() {
							ui.Text(m.AiTestOK()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Success))
						}, func() {
							show(func() bool { return f.test == "key" }, func() {
								ui.Text(m.AiNoKey()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.Danger))
							}, func() {
								show(func() bool { return f.test != "" }, func() {
									ui.Text(val(func() string { return m.AiTestFail(f.test) })).Style(style.FontSize(theme.Footnote), style.Width(style.Fill), style.TextColor(tok.Danger))
								})
							})
						})
						ui.Row().Style(style.Gap(theme.Space(2))).Children(func() {
							pill(m.AiTestConnection(), false, false, func() bool { return f.testing }, func() {
								a.testProvider()
							})
							ui.Spacer()
							pill(m.Cancel(), false, false, false, func() {
								a.provOpen = false
							})
							pill(m.Save(), true, false, false, func() {
								a.saveProvider(m)
							})
						})
					})
				})
			})
			when(func() bool { return !a.provOpen && !a.proxyKeeps(f) }, func() {
				if f.meta.cancel != nil {
					f.meta.cancel()
				}
				a.prov = nil
			})
		})
	})
}

// providerAdvanced is the optional request parameters, each sent only
// while ticked, and the custom headers.
func (a *App) providerAdvanced(m locales.Messages, tok theme.Tokens, f *providerForm) {
	anthropic := func() bool { return providerFormats[f.format] == settings.AIFormatAnthropic }
	param := func(key, label string, on *bool, v *float64, lo, hi, step float64) {
		ui.Row().Key(key).Style(style.Gap(theme.Space(3)), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
			formCheckbox(on, label).Style(style.Width(180))
			formNumberInput(v, lo, hi, step, label, val(func() bool { return !*on }), nil)
		})
	}
	ui.Column().Style(style.Gap(theme.Space(2)), style.Width(style.Fill), style.Padding(theme.Space(2), 0, 0, 0)).Children(func() {
		// A decision model takes no sampling parameters.
		show(func() bool { return providerFormats[f.format] != settings.AIFormatTypeSafe }, func() {
			note := func() string {
				note := m.AiParamsNote()
				if d := f.meta.drafts[f.modelKey()]; d != nil && d.useOutput {
					note = m.AiMetaOverride()
				}
				return note
			}
			ui.Text(val(note)).Style(style.FontSize(theme.Caption), style.Width(style.Fill), style.TextColor(tok.TextMuted))
			hi := func() float64 {
				hi := 2.0
				if anthropic() {
					hi = 1
				}
				return hi
			}
			anew(hi, func(v float64) {
				param("ap:temp", m.AiProviderTemp(), &f.useTemp, &f.temp, 0, v, 0.1)
			})
			param("ap:topp", m.AiProviderTopP(), &f.useTopP, &f.topP, 0, 1, 0.05)
			param("ap:tok", m.AiProviderTokens(), &f.useTokens, &f.tokens, 1, settings.AIMaxTokensMax, 256)
		})
		anew(func() int {
			switch providerFormats[f.format] {
			case settings.AIFormatChat:
				return 1
			case settings.AIFormatAnthropic:
				return 2
			}
			return 0
		}, func(v int) {
			switch v {
			case 1: // settings.AIFormatChat
				formCheckbox(&f.legacy, m.AiLegacyTokens())
			case 2: // settings.AIFormatAnthropic
				show(func() bool {
					d := f.meta.drafts[f.modelKey()]
					return d == nil || !d.useOutput
				}, func() {
					anew(func() *modelDraft { return f.meta.drafts[f.modelKey()] }, func(d *modelDraft) {
						ui.Text(m.AiAnthropicTokensNote(strconv.Itoa(llm.AnthropicMaxTokens))).Style(style.FontSize(theme.Caption), style.Width(style.Fill), style.TextColor(tok.TextMuted))
					})
				})
			}
		})
		ui.Field(m.AiHeaders(), func() {
			formTextArea(&f.headers).Placeholder("X-Title: SSHYard").Label(m.AiHeaders()).Style(style.Width(style.Fill), style.Height(72))
		})
		ui.Text(m.AiHeadersNote()).Style(style.FontSize(theme.Caption), style.Width(style.Fill), style.TextColor(tok.TextMuted))
	})
}

func (a *App) providerDelete(m locales.Messages) {
	show(func() bool { return a.provDeleting }, func() {
		name := func() string {
			name := a.provDeleteID
			if p := a.providerByID(a.provDeleteID); p != nil && p.Name != "" {
				name = p.Name
			}
			return name
		}
		ask(&a.provDeleting, func() string { return m.Delete() }, func() string { return m.AiDeleteProviderConfirm(name()) }, ui.AlertButton{Label: m.Cancel()}, ui.AlertButton{Label: m.Delete(), OnClick: func() {
			id := a.provDeleteID
			a.runSecretAction(func() error { return a.deleteProvider(id) }, func(err error) { a.toastError(m.ErrGeneric(secretStoreErrorText(m, err))) })
		}})
	})
}

func (a *App) saveProvider(m locales.Messages) bool {
	if a.prov != nil && strings.TrimSpace(a.prov.key) != "" && !a.unlocked() {
		draft := a.prov
		a.withSecrets(func() {
			if a.prov == draft {
				a.saveProvider(m)
			}
		})
		return false
	}

	f := a.prov
	if f == nil {
		return false
	}
	f.err, f.warn = "", ""
	name, base, model := strings.TrimSpace(f.name), strings.TrimSpace(f.base), strings.TrimSpace(f.model)
	switch {
	case name == "":
		f.err = m.RequiredField(m.FieldName())
		return false
	case base == "":
		f.err = m.RequiredField(m.AiProviderURL())
		return false
	case model == "":
		f.err = m.RequiredField(m.AiDefaultModel())
		return false
	}
	warn, err := settings.CheckBaseURL(base)
	if err != nil {
		f.err = m.AiBadURL()
		return false
	}
	if warn != nil {
		f.warn = m.AiHTTPWarn()
	}
	hdr, err := parseHeaders(f.headers)
	if err != nil {
		f.err = m.AiBadHeader()
		return false
	}
	if f.discardsModels() && !f.discardConfirmed() {
		f.err = m.AiMetaDiscard()
		return false
	}
	defaults, invalid := f.modelDefaults()
	if invalid != "" {
		f.err = m.AiMetaInvalid(invalid)
		return false
	}
	id := f.id
	if id == "" {
		id = newProviderID()
	}
	var previousKey []byte
	keyChanged := false
	if key := strings.TrimSpace(f.key); key != "" {
		previousKey, err = a.kc.Get(keychain.AIKey(id))
		if err != nil && !errors.Is(err, keychain.ErrNotFound) {
			f.err = m.ErrGeneric(secretStoreErrorText(m, err))
			return false
		}
		if err := a.kc.Set(keychain.AIKey(id), []byte(key)); err != nil {
			f.err = m.ErrGeneric(secretStoreErrorText(m, err))
			return false
		}
		keyChanged = true
		a.invalidateAIProvider(id)
	} else if f.isNew {
		f.err = m.AiNoKey()
		return false
	}
	p := f.provider(id)
	p.ModelDefaults = defaults
	p.Headers = hdr
	s := a.settings
	next := append([]settings.AIProvider{}, s.AIProviders...)
	found := false
	for i := range next {
		if next[i].ID == id {
			next[i] = p
			found = true
		}
	}
	if !found {
		next = append(next, p)
	}
	s.AIProviders = next
	if err := a.ApplySettings(s); err != nil {
		f.err = m.AiSettingsSaveFailed()
		if keyChanged {
			var rollback error
			if previousKey == nil {
				rollback = a.kc.Delete(keychain.AIKey(id))
			} else {
				rollback = a.kc.Set(keychain.AIKey(id), previousKey)
			}
			if rollback != nil {
				f.err = m.AiSettingsRollbackFailed()
			}
		}
		return false
	}
	f.key = ""
	f.id = id
	// A plain-HTTP warning stays on the open sheet; the profile is saved.
	if warn == nil {
		a.provOpen = false
	}
	return true
}

func (a *App) deleteProvider(id string) error {
	// Revoke cached clients even if metadata persistence subsequently fails
	a.invalidateAIProvider(id)
	if err := a.kc.Delete(keychain.AIKey(id)); err != nil && !errors.Is(err, keychain.ErrNotFound) {
		return err
	}
	s := a.settings
	next := make([]settings.AIProvider, 0, len(s.AIProviders))
	for _, p := range s.AIProviders {
		if p.ID != id {
			next = append(next, p)
		}
	}
	s.AIProviders = next
	if s.AIReviewProvider == id {
		s.AIReviewProvider = ""
	}
	if s.AIDefaultProvider == id {
		s.AIDefaultProvider = ""
	}
	return a.ApplySettings(s)
}

// formKey is the key the form's requests use: the one typed, else the saved one.
func (a *App) formKey(f *providerForm) (string, error) {
	if key := strings.TrimSpace(f.key); key != "" {
		return key, nil
	}
	if f.id == "" {
		return "", nil
	}
	b, err := a.kc.Get(keychain.AIKey(f.id))
	if errors.Is(err, keychain.ErrNotFound) {
		return "", nil
	}
	return strings.TrimSpace(string(b)), err
}

func (a *App) testProvider() {
	if a.prov != nil && a.prov.id != "" && strings.TrimSpace(a.prov.key) == "" && !a.unlocked() {
		draft := a.prov
		a.withSecrets(func() {
			if a.prov == draft {
				a.testProvider()
			}
		})
		return
	}

	f := a.prov
	if f == nil || f.testing {
		return
	}
	key, err := a.formKey(f)
	if err != nil {
		f.err = secretStoreErrorText(locales.In(a.settings.Language), err)
		return
	}
	if key == "" {
		f.test = "key"
		return
	}
	hdr, _ := parseHeaders(f.headers)
	p := f.provider(f.id)
	p.Headers = hdr
	cl := a.llmClient(p, key)
	f.testing = true
	f.test = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := cl.Test(ctx)
		if err != nil {
			a.logAIFailure("probe", &p, p.Model, err)
		}
		a.post(func() {
			if a.prov != f {
				return
			}
			f.testing = false
			if err != nil {
				f.test = strings.ReplaceAll(err.Error(), key, "[redacted]")
				return
			}
			f.test = "ok"
		})
	}()
}

// fetchModels lists the endpoint's chat models for the model field and
// the panes' model menu; they are kept when the profile is saved.
func (a *App) fetchModels() {
	if a.prov != nil && a.prov.id != "" && strings.TrimSpace(a.prov.key) == "" && !a.unlocked() {
		draft := a.prov
		a.withSecrets(func() {
			if a.prov == draft {
				a.fetchModels()
			}
		})
		return
	}

	f := a.prov
	if f == nil || f.fetching {
		return
	}
	key, err := a.formKey(f)
	if err != nil {
		f.err = secretStoreErrorText(locales.In(a.settings.Language), err)
		return
	}
	if key == "" {
		f.fetchErr = "key"
		return
	}
	hdr, _ := parseHeaders(f.headers)
	p := f.provider(f.id)
	p.Headers = hdr
	cl := a.llmClient(p, key)
	choice := f.modelKey()
	f.fetching, f.fetchErr = true, ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ids, err := cl.ListModels(ctx)
		if err != nil {
			a.logAIFailure("list_models", &p, "", err)
		}
		a.post(func() {
			if a.prov != f {
				return
			}
			f.fetching = false
			current := f.modelKey()
			if current.base != choice.base || current.format != choice.format {
				return
			}
			if err != nil {
				f.fetchErr = strings.ReplaceAll(err.Error(), key, "[redacted]")
				return
			}
			f.models, f.fetched = ids, len(ids)
			if current.id == "" && choice.id == "" && len(ids) > 0 {
				f.model = ids[0]
			}
		})
	}()
}

func parseHeaders(s string) (map[string]string, error) {
	h := map[string]string{}
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return nil, settings.ErrHeader
		}
		h[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	if len(h) == 0 {
		return nil, nil
	}
	if err := settings.CheckHeaders(h); err != nil {
		return nil, err
	}
	return h, nil
}

func newProviderID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "p" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return "p" + hex.EncodeToString(b[:])
}

func linesOf(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.ContainsRune(line, 0) {
			out = append(out, line)
		}
	}
	return out
}

func hostModeIndex(mode string) int {
	switch mode {
	case "ask":
		return 1
	case "review":
		return 2
	case "full":
		return 3
	default:
		return 0
	}
}

// aiHostFields is the host editor's AI section. A Telnet or serial
// host, whose assistant has no files, has the mode only.
func (a *App) aiHostFields(m locales.Messages, tok theme.Tokens, f *hostForm, files bool) {
	ui.Collapsible(m.AiSettings(), bind(&f.aiOpen), func() {
		ui.Column().Style(style.Gap(8), style.Width(style.Fill), style.Margin(8, 0, 0, 0)).Children(func() {
			ui.Text(m.AiHostMode()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
			formSegmented(&f.aiIdx, false, m.AiModeInherit(), m.AiModeAsk(), m.AiModeReview(), m.AiModeFull()).Label(m.AiHostMode()).OnChange(func() {
				if f.aiIdx == 3 && f.orig.AIPolicy.Mode != "full" && !f.fullOK {
					f.aiIdx = f.aiPrev
					a.openFull("host", 0)
				} else {
					f.aiPrev = f.aiIdx
				}
			})
			if !files {
				return
			}
			ui.Text(m.AiWritableRoots()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
			ui.Text(m.AiWritableRootsNote()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
			formTextArea(&f.roots).Style(style.Width(style.Fill), style.Height(64))
			ui.Text(m.AiSensitive()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
			ui.Text(m.AiSensitiveNote()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
			formTextArea(&f.sens).Style(style.Width(style.Fill), style.Height(64))
		})
	}).Key("f:ai")
}

// maxToolCallsValue reads the tool-call limit field: empty is the default
// (nil), 0 is no limit, and any other value must be a whole number the
// setting accepts. A text that is none of these leaves the setting as it was.
// No limit takes the explicit 0 so that clearing the field never lifts it.
func maxToolCallsValue(text string) (*int, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, true
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 0 || n > settings.AIMaxToolCallsMax {
		return nil, false
	}
	return &n, true
}

// maxToolCallsCommit parses the field on Enter or blur: empty is the default
// (nil), 0 is no limit, whole numbers above AIMaxToolCallsMax clamp to the cap,
// and negative or non-integer text is rejected so the field restores its value.
func maxToolCallsCommit(text string) (*int, bool) {
	if v, ok := maxToolCallsValue(text); ok {
		return v, true
	}
	trimmed := strings.TrimSpace(text)
	n, err := strconv.Atoi(trimmed)
	if (err == nil && n > settings.AIMaxToolCallsMax) || (errors.Is(err, strconv.ErrRange) && allDigits(strings.TrimPrefix(trimmed, "+"))) {
		cap := settings.AIMaxToolCallsMax
		return &cap, true
	}
	return nil, false
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func sameIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// maxToolCallsText is the setting as the field shows it, empty when unset
// so that the placeholder shows the default.
func maxToolCallsText(n *int) string {
	if n == nil {
		return ""
	}
	return strconv.Itoa(*n)
}
