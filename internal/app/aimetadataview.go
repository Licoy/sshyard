package app

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/ai/modelcatalog"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func metaNote(text string) {
	ui.Text(text).Style(style.FontSize(theme.Caption), style.Width(style.Fill), style.TextColor(currentTokens().TextMuted))
}

func (a *App) modelMetadataView(m locales.Messages, f *providerForm) {
	s := &f.meta
	ui.Collapsible(m.AiMetaTitle(), bind(&s.open), func() {
		a.loadModelCatalog(f, false)
		ui.Column().Style(style.Gap(theme.Space(2)), style.Width(style.Fill), style.Padding(theme.Space(2), 0, 0, 0)).Children(func() {
			metaNote(m.AiMetaHint())
			ui.Row().Style(style.Gap(theme.Space(2)), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
				status := func() string {
					status := m.AiMetaLoading()
					if s.cancel == nil {
						status = m.AiMetaUnavailable()
						if !s.snapshot.Checked.IsZero() {
							status = m.AiMetaChecked(s.snapshot.Checked.Local().Format(time.DateOnly))
						}
					}
					return status
				}
				ui.Text(val(status)).Style(style.FontSize(theme.Caption), style.TextColor(currentTokens().TextMuted), style.Grow(1))
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Refresh, Label: m.Refresh(), Disabled: s.cancel != nil}
				}, func() {
					a.loadModelCatalog(f, true)
				})
			})
			show(func() bool { return s.snapshot.Catalog != nil }, func() {
				show(func() bool { return s.err != nil }, func() {
					message := func() string {
						message := m.AiMetaStale()
						if errors.Is(s.err, modelcatalog.ErrCache) {
							message = m.AiMetaCacheError()
						}
						return message
					}
					ui.Text(val(message)).Style(style.FontSize(theme.Caption), style.Width(style.Fill), style.TextColor(currentTokens().Warning))
				})
				always(f.selectSource)
				f.sourcePicker(m)
			})
			show(func() bool { return strings.TrimSpace(f.model) != "" }, func() {
				anew(func() *modelDraft { return f.activeDraft() }, func(d *modelDraft) {
					ui.Column().Key(fmt.Sprintf("ap:meta:%p", d)).Style(style.Gap(theme.Space(2)), style.Width(style.Fill)).Children(func() {
						d.fields(m)
					})
				})
			})
		})
	}).Key("ap:meta")
}

func (f *providerForm) sourcePicker(m locales.Messages) {
	s := &f.meta
	p := func() modelcatalog.Provider { return s.snapshot.Catalog[s.provider] }
	sideField(m.AiProvider(), func() {
		on(func() int { return len(s.providers.labels) }, func(int) {
			var label string
			linked(&label, func() string { return catalogLabel(p().ID, p().Name) })
			formCombobox(&label, s.providers.labels, style.Width(style.Fill)).Label(m.AiProvider()).OnChange(func() {
				s.selectProvider(s.providers.ids[label])
			})
		})
	})
	source := func() settings.AIModel { return p().Models[s.model] }
	on(func() string { return p().ID }, func(id string) {
		if id == "" {
			return
		}
		sideField(m.AiMetaReference(), func() {
			var label string
			linked(&label, func() string { return catalogLabel(source().ID, source().Name) })
			formCombobox(&label, s.models.labels, style.Width(style.Fill)).Label(m.AiMetaReference()).OnChange(func() {
				s.model = s.models.ids[label]
			})
		})
	})
	show(func() bool { _, ok := p().Models[s.model]; return !ok }, func() {
		metaNote(m.AiMetaNoMatch())
	}, func() {
		ui.Row().Style(style.Gap(theme.Space(2)), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
			ui.Text(val(func() string { return m.AiMetaUpdated(known(source().Updated)) })).Style(style.FontSize(theme.Caption), style.TextColor(currentTokens().TextMuted), style.Grow(1))
			on(func() bool { return strings.TrimSpace(f.model) == "" }, func(empty bool) {
				label := m.AiMetaApply()
				if empty {
					label = m.AiMetaApplyID()
				}
				pill(label, false, false, false, func() { f.applySource(source()) })
			})
		})
	})
}

func known(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func costText(cost *float64) string {
	if cost == nil {
		return "—"
	}
	return strconv.FormatFloat(*cost, 'f', -1, 64)
}

func support(m locales.Messages, flag *bool) string {
	if flag == nil {
		return m.AiRiskUnknown()
	}
	if *flag {
		return m.AiMetaYes()
	}
	return m.AiMetaNo()
}

func (d *modelDraft) reference(m locales.Messages) {
	anew(func() *settings.AIModel { return d.source }, func(s *settings.AIModel) {
		ui.Row().Style(style.Gap(theme.Space(1)), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
			anew(func() string { return m.AiMetaSource(s.Provider, s.ID, known(s.Updated)) }, func(v string) {
				ui.Collapsible(m.AiMetaSource(s.Provider, s.ID, known(s.Updated)), bind(&d.details), func() {
					modelFacts(m, s)
				}).Key("source").Style(style.Grow(1), style.MinWidth(0))
			})
			iconButton(icons.Close, m.AiMetaRemove(), func() {
				d.source = nil
				if strings.TrimSpace(d.output) == "" {
					d.useOutput = false
				}
			})
		})
	})
}

func modelFacts(m locales.Messages, s *settings.AIModel) {
	show(func() bool { return s.Description != "" }, func() {
		anew(func() string { return s.Description }, func(v string) {
			metaNote(v)
		})
	})
	anew(func() string {
		return m.AiMetaFacts(known(s.Family), known(s.Released), known(s.Knowledge), support(m, s.OpenWeights))
	}, func(v string) {
		metaNote(v)
	})
	price := func() struct {
		Input      *float64 "json:\"input,omitempty\""
		Output     *float64 "json:\"output,omitempty\""
		CacheRead  *float64 "json:\"cache_read,omitempty\""
		CacheWrite *float64 "json:\"cache_write,omitempty\""
	} {
		return s.Cost
	}
	show(func() bool {
		return price().Input != nil || price().Output != nil || price().CacheRead != nil || price().CacheWrite != nil
	}, func() {
		anew(func() string {
			return m.AiMetaCost(costText(price().Input), costText(price().Output), costText(price().CacheRead), costText(price().CacheWrite))
		}, func(v string) {
			metaNote(v)
		})
	})
}

func (d *modelDraft) fields(m locales.Messages) {
	show(func() bool { return d.source != nil }, func() {
		d.reference(m)
	})
	metaNote(m.AiMetaManual())
	inherited := func() settings.AIModelFields {
		var inherited settings.AIModelFields
		if d.source != nil {
			inherited = d.source.AIModelFields
		}
		return inherited
	}
	text := func(label string, dst *string, placeholder string) {
		ui.Field(label, func() {
			formTextInput(dst).Placeholder(known(placeholder)).Label(label).Style(style.Width(style.Fill))
		}).Style(style.Grow(1), style.MinWidth(0))
	}
	anew(func() string { return inherited().Name }, func(v string) {
		text(m.AiMetaName(), &d.manual.Name, v)
	})
	ui.Row().Style(style.Gap(theme.Space(2)), style.Width(style.Fill)).Children(func() {
		anew(func() string { return tokenText(inherited().Limit.Context) }, func(v string) {
			text(m.AiMetaContext(), &d.context, v)
		})
		anew(func() string { return tokenText(inherited().Limit.Input) }, func(v string) {
			text(m.AiMetaInput(), &d.input, v)
		})
		anew(func() string { return tokenText(inherited().Limit.Output) }, func(v string) {
			text(m.AiProviderTokens(), &d.output, v)
		})
	})
	formCheckbox(&d.useOutput, m.AiMetaSend(strconv.Itoa(settings.AIMaxTokensMax)))
	show(func() bool { return d.useOutput }, func() {
		metaNote(m.AiMetaOverride())
	})
	ui.Row().Style(style.Gap(theme.Space(2)), style.Width(style.Fill)).Children(func() {
		anew(func() string { return strings.Join(inherited().Modalities.Input, ", ") }, func(v string) {
			text(m.AiMetaInModes(), &d.inModes, v)
		})
		anew(func() string { return strings.Join(inherited().Modalities.Output, ", ") }, func(v string) {
			text(m.AiMetaOutModes(), &d.outModes, v)
		})
	})
	anewValue(inherited, func(v settings.AIModelFields) {
		d.capabilities(m, v)
	})
}

func (d *modelDraft) capabilities(m locales.Messages, inherited settings.AIModelFields) {
	choice := func(label string, dst **bool, base *bool) {
		options := func() []string { return []string{m.AiMetaDefault(support(m, base)), m.AiMetaYes(), m.AiMetaNo()} }
		var selected string
		linked(&selected, func() string {
			selected := options()[0]
			if *dst != nil {
				selected = support(m, *dst)
			}
			return selected
		})
		ui.Field(label, func() {
			formSelect(&selected, options()).Label(label).Style(style.Width(style.Fill)).OnChange(func() {
				*dst = nil
				if selected != options()[0] {
					value := selected == options()[1]
					*dst = &value
				}
			})
		}).Style(style.Grow(1), style.MinWidth(0))
	}
	ui.Row().Style(style.Gap(theme.Space(2)), style.Width(style.Fill)).Children(func() {
		choice(m.AiMetaTools(), &d.manual.ToolCall, inherited.ToolCall)
		choice(m.AiMetaReasoning(), &d.manual.Reasoning, inherited.Reasoning)
		choice(m.AiMetaStructured(), &d.manual.Structured, inherited.Structured)
	})
	ui.Row().Style(style.Gap(theme.Space(2)), style.Width(style.Fill)).Children(func() {
		choice(m.AiProviderTemp(), &d.manual.Temperature, inherited.Temperature)
		choice(m.AiMetaAttachment(), &d.manual.Attachment, inherited.Attachment)
	})
}
