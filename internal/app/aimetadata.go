package app

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/ai/modelcatalog"
	"github.com/Licoy/sshyard/internal/settings"
)

// The directory is public and read-only. The editable drafts are scoped
// separately by endpoint, wire format and exact request ID.
type providerMetadata struct {
	open, started bool
	cancel        context.CancelFunc
	snapshot      modelcatalog.Snapshot
	err           error
	drafts        map[modelKey]*modelDraft

	discardFor        *modelKey
	current           modelKey
	provider, model   string
	providers, models catalogChoices
}

type modelKey struct {
	base, id string
	format   int
}

func (f *providerForm) modelKey() modelKey {
	format := f.format
	// Chat Completions and Responses are two views of the same OpenAI
	// model directory. Keep manual choices when switching between them.
	if providerFormats[format] == settings.AIFormatResponses {
		format = formatIndex(settings.AIFormatChat)
	}
	return modelKey{strings.TrimRight(strings.TrimSpace(f.base), "/"), strings.TrimSpace(f.model), format}
}

type modelDraft struct {
	source                 *settings.AIModel
	manual                 settings.AIModelFields
	context, input, output string
	inModes, outModes      string
	useOutput, details     bool
}

func tokenText(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func (f *providerForm) editModelDefaults(saved map[string]settings.AIModelDefaults) {
	f.meta.drafts = make(map[modelKey]*modelDraft, len(saved))
	key := f.modelKey()
	for id, d := range saved {
		key.id = id
		v := d.Manual
		f.meta.drafts[key] = &modelDraft{
			source: d.Source, manual: v, useOutput: d.UseOutput,
			context: tokenText(v.Limit.Context), input: tokenText(v.Limit.Input), output: tokenText(v.Limit.Output),
			inModes: strings.Join(v.Modalities.Input, ", "), outModes: strings.Join(v.Modalities.Output, ", "),
		}
	}
}

func (f *providerForm) activeDraft() *modelDraft {
	if f.meta.drafts == nil {
		f.editModelDefaults(nil)
	}
	key := f.modelKey()
	if f.meta.drafts[key] == nil {
		f.meta.drafts[key] = &modelDraft{}
	}
	return f.meta.drafts[key]
}

func modalities(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	parts := strings.Split(text, ",")
	for i, part := range parts {
		parts[i] = strings.TrimSpace(part)
	}
	return parts
}

func (d *modelDraft) defaults() (settings.AIModelDefaults, bool) {
	v := d.manual
	v.Name = strings.TrimSpace(v.Name)
	v.Modalities.Input, v.Modalities.Output = modalities(d.inModes), modalities(d.outModes)
	for _, field := range []struct {
		text string
		dest *int
	}{
		{d.context, &v.Limit.Context}, {d.input, &v.Limit.Input}, {d.output, &v.Limit.Output},
	} {
		s := strings.TrimSpace(field.text)
		*field.dest = 0
		if s == "" {
			continue
		}
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			return settings.AIModelDefaults{}, false
		}
		*field.dest = n
	}
	result := settings.AIModelDefaults{Source: d.source, Manual: v, UseOutput: d.useOutput}
	return result, v.Valid() && (!d.useOutput || result.RequestLimit() != 0)
}

// A different service may reuse an ID for an unrelated model. Keep all
// drafts while editing and require explicit consent before discarding any.
func (f *providerForm) discardsModels() bool {
	key := f.modelKey()
	for k, d := range f.meta.drafts {
		if k.id == "" || k.base == key.base && k.format == key.format {
			continue
		}
		if v, valid := d.defaults(); !valid || !reflect.DeepEqual(v, settings.AIModelDefaults{}) {
			return true
		}
	}
	return false
}

func (f *providerForm) discardConfirmed() bool {
	return f.meta.discardFor != nil && *f.meta.discardFor == f.modelKey()
}

// Save every edited model for this endpoint, including ones the user visited
// before changing the default. Empty drafts from typing partial IDs are ignored.
func (f *providerForm) modelDefaults() (map[string]settings.AIModelDefaults, string) {
	key := f.modelKey()
	if providerFormats[key.format] == settings.AIFormatTypeSafe {
		return nil, ""
	}
	var out map[string]settings.AIModelDefaults
	for k, d := range f.meta.drafts {
		if key.base != k.base || key.format != k.format || k.id == "" {
			continue
		}
		v, ok := d.defaults()
		if !ok {
			return nil, k.id
		}
		if reflect.DeepEqual(v, settings.AIModelDefaults{}) {
			continue
		}
		if !v.Valid(k.id) || len(out) >= settings.AIModelsMax {
			return nil, k.id
		}
		if out == nil {
			out = make(map[string]settings.AIModelDefaults)
		}
		out[k.id] = v
	}
	return out, ""
}

func (a *App) loadModelCatalog(f *providerForm, force bool) {
	if f.meta.cancel != nil || f.meta.started && !force {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.meta.started, f.meta.cancel = true, cancel
	dir := a.p.DataDir
	go func() {
		result, err := modelcatalog.Load(ctx, dir, force)
		defer cancel()
		a.post(func() { a.finishModelCatalog(f, result, err) })
	}()
}

func (a *App) finishModelCatalog(f *providerForm, result modelcatalog.Snapshot, err error) {
	if a.prov != f {
		return
	}
	s := &f.meta
	s.cancel, s.err = nil, err
	if result.Catalog == nil || result.Checked.Before(s.snapshot.Checked) {
		return
	}
	s.snapshot = result
	s.providers = catalogChoices{}
	for id, p := range result.Catalog {
		s.providers.add(id, p.Name)
	}
	slices.Sort(s.providers.labels)
	model := s.model
	s.selectProvider(s.provider)
	if _, ok := s.snapshot.Catalog[s.provider].Models[model]; ok {
		s.model = model
	}
}

// IDs are kept separately from labels. Nothing displayed in the dropdown
// is parsed or copied over the request ID.
type catalogChoices struct {
	labels []string
	ids    map[string]string
}

func catalogLabel(id, name string) string {
	if id == "" {
		return ""
	}
	return name + " · " + id
}

func (c *catalogChoices) add(id, name string) {
	if c.ids == nil {
		c.ids = make(map[string]string)
	}
	label := catalogLabel(id, name)
	c.labels = append(c.labels, label)
	c.ids[label] = id
}

func (s *providerMetadata) selectProvider(id string) {
	s.provider = id
	s.models = catalogChoices{}
	p := s.snapshot.Catalog[id]
	for id, m := range p.Models {
		s.models.add(id, m.Name)
	}
	slices.Sort(s.models.labels)
	m, _ := p.Match(s.current.id)
	s.model = m.ID
}

func (f *providerForm) selectSource() {
	s, key := &f.meta, f.modelKey()
	if s.current == key || s.snapshot.Catalog == nil {
		return
	}
	s.current = key
	if source := f.activeDraft().source; source != nil {
		s.selectProvider(source.Provider)
		s.model = source.ID
		return
	}
	s.selectProvider(s.snapshot.Catalog.ProviderFor(key.base))
}

func (f *providerForm) applySource(source settings.AIModel) {
	if strings.TrimSpace(f.model) == "" {
		f.model = source.ID
	}
	f.activeDraft().source = &source
}
