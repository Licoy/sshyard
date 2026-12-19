package settings

import (
	"path/filepath"
	"testing"
)

func TestAIModelDefaultsRoundTrip(t *testing.T) {
	var m AIModel
	m.Name, m.Provider, m.ID, m.Updated = "Model", "provider", "original", "2026-09-20"
	m.Limit.Context, m.Limit.Output = 65536, 16384
	m.ToolCall = ptr(true)
	m.Modalities.Input = []string{"text", "image"}
	d := AIModelDefaults{Source: &m, UseOutput: true}
	d.Manual.ToolCall = ptr(false)
	d.Manual.Limit.Output = 4096
	s := Default()
	s.AIProviders = []AIProvider{{ID: "p", Model: "alias", BaseURL: "https://example.test/v1", ModelDefaults: map[string]AIModelDefaults{"alias": d}}}
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p := saved.AIProviders[0]
	got := p.ModelDefaults["alias"]
	if p.Model != "alias" || len(p.Models) != 0 || p.MaxTokens != nil || got.Source == nil || got.Source.ID != "original" ||
		got.Source.Reasoning != nil || got.Manual.ToolCall == nil || *got.Manual.ToolCall || got.RequestLimit() != 4096 ||
		got.Source.Limit.Context != 65536 || len(got.Source.Modalities.Input) != 2 {
		t.Fatalf("restored %+v", p)
	}
	got.Manual.Limit.Output = 0
	if got.RequestLimit() != 16384 {
		t.Fatal("source limit lost")
	}
	got.UseOutput = false
	if got.RequestLimit() != 0 {
		t.Fatal("metadata implicitly changed requests")
	}
}

func TestAIModelDefaultsNormalize(t *testing.T) {
	bad := AIModelDefaults{UseOutput: true}
	bad.Manual.Limit.Input = -1
	large := AIModelDefaults{UseOutput: true}
	large.Manual.Limit.Output = AIMaxTokensMax + 1
	original := map[string]AIModelDefaults{"bad": bad, "large": large}
	p := AIProvider{Format: AIFormatChat, ModelDefaults: original}
	p.normalize()
	if len(original) != 2 || len(p.ModelDefaults) != 1 || p.ModelDefaults["large"].RequestLimit() != 0 {
		t.Fatalf("normalized %+v", p)
	}
	p.Format = AIFormatTypeSafe
	p.normalize()
	if p.ModelDefaults != nil {
		t.Fatalf("decision format: %+v", p)
	}
}
