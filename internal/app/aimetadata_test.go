package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/ai/modelcatalog"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func referenceModel(limit int) settings.AIModel {
	var m settings.AIModel
	m.Provider, m.ID, m.Name, m.Updated = "openai", "original", "Demo", "2026-12-01"
	m.Limit.Context, m.Limit.Output, m.Limit.Input = 8192, limit, 4096
	m.ToolCall = new(true)
	return m
}

func directoryFor(m settings.AIModel) modelcatalog.Snapshot {
	return modelcatalog.Snapshot{Checked: time.Now(), Catalog: modelcatalog.Catalog{
		m.Provider: {ID: m.Provider, Name: "OpenAI", Models: map[string]settings.AIModel{m.ID: m}},
	}}
}

func TestModelMetadataManualOverridesAndRefresh(t *testing.T) {
	a := &App{}
	a.openProvider(nil)
	f := a.prov
	f.base, f.model = "http://127.0.0.1:1337/v1", "local-alias"
	d := f.activeDraft()
	d.manual.Name, d.manual.ToolCall = "Mine", new(false)
	d.output, d.useOutput = "300", true
	d.inModes = "text, pdf"
	m := referenceModel(1024)
	a.finishModelCatalog(f, directoryFor(m), nil)
	f.selectSource()
	if f.meta.provider != "" || len(f.models) != 0 {
		t.Fatal("guessed custom endpoint or listed unauthorized models")
	}
	f.meta.selectProvider("openai")
	if len(f.meta.models.labels) != 1 || f.meta.model != "" {
		t.Fatal("provider selection rewrote alias")
	}
	f.applySource(m)
	updated := referenceModel(2048)
	a.finishModelCatalog(f, directoryFor(updated), nil)
	if d.source.Limit.Output != 1024 || f.model != "local-alias" || len(f.models) != 0 {
		t.Fatal("refresh changed model, snapshot or endpoint models")
	}
	f.applySource(updated)
	values, invalid := f.modelDefaults()
	v := values["local-alias"]
	if invalid != "" || v.Source == nil || v.Source.Limit.Output != 2048 || v.RequestLimit() != 300 ||
		v.Manual.Name != "Mine" || v.Manual.ToolCall == nil || *v.Manual.ToolCall || len(v.Manual.Modalities.Input) != 2 {
		t.Fatalf("overrides lost: %+v %q", v, invalid)
	}
	a.finishModelCatalog(f, modelcatalog.Snapshot{}, errors.New("offline"))
	if f.meta.err == nil || f.meta.snapshot.Catalog == nil || d.output != "300" {
		t.Fatal("lost valid data on error")
	}
}

func TestModelMetadataSelectionAndSwitch(t *testing.T) {
	a := &App{}
	a.openProvider(nil)
	f := a.prov
	m := referenceModel(1024)
	f.model = m.ID
	a.finishModelCatalog(f, directoryFor(m), nil)
	f.selectSource()
	if f.meta.model != m.ID || f.meta.provider != m.Provider || f.activeDraft().source != nil {
		t.Fatal("match should only suggest a source")
	}
	f.applySource(m)
	f.activeDraft().useOutput = true
	f.model = "other"
	f.selectSource()
	if f.meta.model != "" || f.activeDraft().source != nil || f.activeDraft().useOutput {
		t.Fatal("settings followed new model")
	}
	f.activeDraft().context = "4096"
	f.model = m.ID
	if v, invalid := f.modelDefaults(); invalid != "" || len(v) != 2 || v["other"].Manual.Limit.Context != 4096 || v[m.ID].RequestLimit() != 1024 {
		t.Fatalf("drafts: %+v", v)
	}
	f.base = "https://other.example/v1"
	if v, _ := f.modelDefaults(); len(v) != 0 {
		t.Fatal("settings followed new endpoint")
	}
	a.openProvider(nil)
	a.finishModelCatalog(f, directoryFor(referenceModel(4000)), nil)
	if a.prov.meta.snapshot.Catalog != nil || f.meta.snapshot.Catalog[m.Provider].Models[m.ID].Limit.Output != 1024 {
		t.Fatal("closed form accepted late response")
	}
	a.prov.applySource(m)
	if a.prov.model != m.ID || len(a.prov.models) != 0 {
		t.Fatal("empty ID not filled independently of endpoint models")
	}
}

func TestModelMetadataSaveAndCancel(t *testing.T) {
	a, _ := newTestApp(t)
	p := settings.AIProvider{ID: "p", Name: "Provider", BaseURL: "https://example.test/v1", Model: "alias", Models: []string{"available"}}
	a.openProvider(&p)
	f := a.prov
	f.applySource(referenceModel(2048))
	d := f.activeDraft()
	d.useOutput = true
	d.input = "-5"
	if a.saveProvider(locales.In("en")) || f.err == "" {
		t.Fatal("accepted invalid metadata")
	}
	d.input = "2000"
	if !a.saveProvider(locales.In("en")) {
		t.Fatal(f.err)
	}
	saved := a.Settings().AIProviders[0]
	cl := a.llmClient(saved, "")
	if cl.Model != "alias" || cl.MaxTokens != 0 || cl.ModelMaxTokens["alias"] != 2048 || cl.ModelMaxTokens["available"] != 0 ||
		cl.Temperature != nil || len(saved.Models) != 1 || saved.Models[0] != "available" {
		t.Fatalf("client %+v", cl)
	}
	a.openProvider(&saved)
	edited := a.prov.activeDraft()
	if edited.input != "2000" || !edited.useOutput {
		t.Fatal("saved defaults missing after reopen")
	}
	edited.input = "3333"
	a.prov.applySource(referenceModel(64))
	a.openProvider(&saved)
	if a.prov.activeDraft().input != "2000" || a.prov.activeDraft().source.Limit.Output != 2048 {
		t.Fatal("cancel modified saved defaults")
	}
	a.prov.useTokens, a.prov.tokens = true, 500
	if !a.saveProvider(locales.In("en")) {
		t.Fatal(a.prov.err)
	}
	cl = a.llmClient(a.Settings().AIProviders[0], "")
	if cl.MaxTokens != 500 || len(cl.ModelMaxTokens) != 0 {
		t.Fatal("provider override lost")
	}
}

func TestModelCatalogReset(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, modelcatalog.File)
	for _, p := range []string{path, filepath.Join(dir, resetFile)} {
		if err := os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if done, err := finishReset(dir); err != nil || !done {
		t.Fatalf("reset: %v %v", done, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("catalog left after reset: %v", err)
	}
}

// The native editor owns its text across frames. Exercise the real selection
// path to catch data lost when applying a choice after that editor has drawn.
func TestModelMetadataComboboxCommit(t *testing.T) {
	a := &App{}
	a.openProvider(nil)
	f := a.prov
	f.base = "https://custom.example/v1"
	f.meta.open, f.meta.started = true, true
	a.finishModelCatalog(f, directoryFor(referenceModel(1024)), nil)
	m := locales.In("en")
	tt := newTester(t, func() {
		ui.Column().Style(s.Width(460)).Children(func() {
			brandAutocomplete(&f.model, func() []string { return f.models }, f.provider(f.id)).Label(m.AiDefaultModel())
			a.modelMetadataView(m, f)
		})
	}, 700, 1800)
	frame(tt)
	tt.Advance(time.Second)
	pick := func(field, query string) {
		t.Helper()
		mustClick(t, tt, field)
		tt.Command("selectAll")
		tt.Type(query)
		tt.Key(0, ui.KeyEnter)
		frame(tt)
	}
	pick(m.AiProvider(), "openai")
	pick(m.AiMetaReference(), "original")
	mustClick(t, tt, m.AiMetaApplyID())
	frame(tt)
	tt.Advance(time.Second)
	if f.model != "original" || f.activeDraft().source == nil {
		t.Fatalf("source %q/%q, ID %q", f.meta.provider, f.meta.model, f.model)
	}
	mustClick(t, tt, m.AiProviderTokens())
	tt.Command("selectAll")
	tt.Type("512")
	mustClick(t, tt, m.AiMetaApply())
	frame(tt)
	got, invalid := f.modelDefaults()
	if invalid != "" || got["original"].OutputLimit() != 512 || got["original"].Source == nil {
		t.Fatalf("manual input did not survive refill, saved=%+v invalid=%q", got, invalid)
	}
}

func TestModelMetadataEndpointChangeConsent(t *testing.T) {
	a, _ := newTestApp(t)
	p := settings.AIProvider{ID: "p", Name: "Provider", BaseURL: "https://old.example/v1", Model: "alias"}
	a.openProvider(&p)
	f := a.prov
	f.activeDraft()
	f.base = "https://new.example/v1"
	if f.discardsModels() {
		t.Fatal("empty draft triggered warning")
	}
	f.base = p.BaseURL
	f.activeDraft().manual.Name = "Custom"
	f.format = formatIndex(settings.AIFormatResponses)
	if f.discardsModels() || f.activeDraft().manual.Name != "Custom" {
		t.Fatal("same provider lost manual override")
	}
	f.base = "https://new.example/v1"
	f.activeDraft().output = "800"
	if !f.discardsModels() || a.saveProvider(locales.In("en")) || f.err == "" {
		t.Fatal("discarded previous settings without warning")
	}
	key := f.modelKey()
	f.meta.discardFor = &key
	f.base = "https://third.example/v1"
	if f.discardConfirmed() {
		t.Fatal("consent followed another endpoint")
	}
	f.base = key.base
	if !a.saveProvider(locales.In("en")) {
		t.Fatal(f.err)
	}
	v := a.Settings().AIProviders[0].ModelDefaults["alias"]
	if v.OutputLimit() != 800 || v.Manual.Name != "" {
		t.Fatalf("settings leaked to new endpoint: %+v", v)
	}
}
