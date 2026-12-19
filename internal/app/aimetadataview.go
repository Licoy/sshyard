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
	"github.com/egoist/mygo/ui"
)

func metaNote(c *ui.Context, text string) {
	ui.Text(c, text).FontSize(theme.Caption).FillWidth().TextColor(currentTokens(c).TextMuted)
}

func (a *App) modelMetadataView(c *ui.Context, m locales.Messages, f *providerForm) {
	s := &f.meta
	ui.Collapsible(c.Key("ap:meta"), m.AiMetaTitle(), &s.open, func() {
		a.loadModelCatalog(f, false)
		ui.Column(c).Gap(theme.Space(2)).FillWidth().Padding(theme.Space(2), 0, 0, 0).Children(func() {
			metaNote(c, m.AiMetaHint())
			ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).FillWidth().Children(func() {
				status := m.AiMetaLoading()
				if s.cancel == nil {
					status = m.AiMetaUnavailable()
					if !s.snapshot.Checked.IsZero() {
						status = m.AiMetaChecked(s.snapshot.Checked.Local().Format(time.DateOnly))
					}
				}
				ui.Text(c, status).FontSize(theme.Caption).TextColor(currentTokens(c).TextMuted).Grow(1)
				if (IconButton{Icon: icons.Refresh, Label: m.Refresh(), Disabled: s.cancel != nil}).Clicked(c, "ap:meta:refresh") {
					a.loadModelCatalog(f, true)
				}
			})
			if s.snapshot.Catalog != nil {
				if s.err != nil {
					message := m.AiMetaStale()
					if errors.Is(s.err, modelcatalog.ErrCache) {
						message = m.AiMetaCacheError()
					}
					ui.Text(c, message).FontSize(theme.Caption).FillWidth().TextColor(currentTokens(c).Warning)
				}
				f.selectSource()
				f.sourcePicker(c, m)
			}
			if strings.TrimSpace(f.model) != "" {
				d := f.activeDraft()
				ui.Column(c.Key(fmt.Sprintf("ap:meta:%p", d))).Gap(theme.Space(2)).FillWidth().Children(func() {
					d.fields(c, m)
				})
			}
		})
	})
}

func (f *providerForm) sourcePicker(c *ui.Context, m locales.Messages) {
	s := &f.meta
	p := s.snapshot.Catalog[s.provider]
	sideField(c, m.AiProvider(), func() {
		label := catalogLabel(p.ID, p.Name)
		if formCombobox(c.Key("ap:meta:provider"), &label, s.providers.labels).Label(m.AiProvider()).FillWidth().Changed() {
			s.selectProvider(s.providers.ids[label])
			p = s.snapshot.Catalog[s.provider]
		}
	})
	if p.ID != "" {
		sideField(c, m.AiMetaReference(), func() {
			model := p.Models[s.model]
			label := catalogLabel(model.ID, model.Name)
			if formCombobox(c.Key("ap:meta:model:"+p.ID), &label, s.models.labels).Label(m.AiMetaReference()).FillWidth().Changed() {
				s.model = s.models.ids[label]
			}
		})
	}
	source, ok := p.Models[s.model]
	if !ok {
		metaNote(c, m.AiMetaNoMatch())
		return
	}
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).FillWidth().Children(func() {
		ui.Text(c, m.AiMetaUpdated(known(source.Updated))).FontSize(theme.Caption).TextColor(currentTokens(c).TextMuted).Grow(1)
		label := m.AiMetaApply()
		if strings.TrimSpace(f.model) == "" {
			label = m.AiMetaApplyID()
		}
		if pill(c, label, false, false, false) {
			f.applySource(source)
		}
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

func (d *modelDraft) reference(c *ui.Context, m locales.Messages) {
	s := d.source
	ui.Row(c).Gap(theme.Space(1)).AlignItems(ui.Center).FillWidth().Children(func() {
		ui.Collapsible(c.Key("source"), m.AiMetaSource(s.Provider, s.ID, known(s.Updated)), &d.details, func() {
			modelFacts(c, m, s)
		}).Grow(1).MinWidth(0)
		if iconButton(c, "ap:meta:remove", icons.Close, m.AiMetaRemove()) {
			d.source = nil
			if strings.TrimSpace(d.output) == "" {
				d.useOutput = false
			}
		}
	})
}

func modelFacts(c *ui.Context, m locales.Messages, s *settings.AIModel) {
	if s.Description != "" {
		metaNote(c, s.Description)
	}
	metaNote(c, m.AiMetaFacts(known(s.Family), known(s.Released), known(s.Knowledge), support(m, s.OpenWeights)))
	price := s.Cost
	if price.Input != nil || price.Output != nil || price.CacheRead != nil || price.CacheWrite != nil {
		metaNote(c, m.AiMetaCost(costText(price.Input), costText(price.Output), costText(price.CacheRead), costText(price.CacheWrite)))
	}
}

func (d *modelDraft) fields(c *ui.Context, m locales.Messages) {
	if d.source != nil {
		d.reference(c, m)
	}
	metaNote(c, m.AiMetaManual())
	var inherited settings.AIModelFields
	if d.source != nil {
		inherited = d.source.AIModelFields
	}
	text := func(label string, dst *string, placeholder string) {
		ui.Field(c, label, func() {
			formTextInput(c.Key(label), dst).Label(label).Placeholder(known(placeholder)).FillWidth()
		}).Grow(1).MinWidth(0)
	}
	text(m.AiMetaName(), &d.manual.Name, inherited.Name)
	ui.Row(c).Gap(theme.Space(2)).FillWidth().Children(func() {
		text(m.AiMetaContext(), &d.context, tokenText(inherited.Limit.Context))
		text(m.AiMetaInput(), &d.input, tokenText(inherited.Limit.Input))
		text(m.AiProviderTokens(), &d.output, tokenText(inherited.Limit.Output))
	})
	formCheckbox(c.Key("send"), &d.useOutput, m.AiMetaSend(strconv.Itoa(settings.AIMaxTokensMax)))
	if d.useOutput {
		metaNote(c, m.AiMetaOverride())
	}
	ui.Row(c).Gap(theme.Space(2)).FillWidth().Children(func() {
		text(m.AiMetaInModes(), &d.inModes, strings.Join(inherited.Modalities.Input, ", "))
		text(m.AiMetaOutModes(), &d.outModes, strings.Join(inherited.Modalities.Output, ", "))
	})
	d.capabilities(c, m, inherited)
}

func (d *modelDraft) capabilities(c *ui.Context, m locales.Messages, inherited settings.AIModelFields) {
	choice := func(label string, dst **bool, base *bool) {
		options := []string{m.AiMetaDefault(support(m, base)), m.AiMetaYes(), m.AiMetaNo()}
		selected := options[0]
		if *dst != nil {
			selected = support(m, *dst)
		}
		ui.Field(c, label, func() {
			if formSelect(c.Key(label), &selected, options).Label(label).FillWidth().Changed() {
				*dst = nil
				if selected != options[0] {
					value := selected == options[1]
					*dst = &value
				}
			}
		}).Grow(1).MinWidth(0)
	}
	ui.Row(c).Gap(theme.Space(2)).FillWidth().Children(func() {
		choice(m.AiMetaTools(), &d.manual.ToolCall, inherited.ToolCall)
		choice(m.AiMetaReasoning(), &d.manual.Reasoning, inherited.Reasoning)
		choice(m.AiMetaStructured(), &d.manual.Structured, inherited.Structured)
	})
	ui.Row(c).Gap(theme.Space(2)).FillWidth().Children(func() {
		choice(m.AiProviderTemp(), &d.manual.Temperature, inherited.Temperature)
		choice(m.AiMetaAttachment(), &d.manual.Attachment, inherited.Attachment)
	})
}
