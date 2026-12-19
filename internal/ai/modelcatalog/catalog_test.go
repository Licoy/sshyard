package modelcatalog

import (
	"errors"
	"testing"
)

const sample = `{"openai":{"id":"openai","name":"OpenAI","models":{
	"llm":{"id":"llm","name":"LLM","reasoning":false,"temperature":true,"cost":{"input":0},
	"limit":{"input":100,"context":128,"output":28},"modalities":{"input":["text","image"]}},
	"alias":{"id":"alias","name":"Alias","canonical_model_id":"llm"},
	"new":{"id":"new","name":"LLM 2","canonical_model_id":"openai/llm-2"},
	"one":{"id":"one","name":"First","canonical_model_id":"ambiguous"},
	"two":{"id":"two","name":"Second","canonical_model_id":"ambiguous"}
}},"other":{"name":"Other","id":"other","api":"https://elsewhere.example/api","models":{
	"llm":{"id":"llm","name":"LLM elsewhere"}
}}}`

func TestProviderAndModelMatch(t *testing.T) {
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	for base, want := range map[string]string{
		"https://api.openai.com/v1/":            "openai",
		"https://elsewhere.example/api":         "other",
		"https://api.openai.com.example/v1":     "",
		"https://api.openai.com/v1/deployments": "",
		"http://127.0.0.1/v1":                   "",
	} {
		if got := c.ProviderFor(base); got != want {
			t.Errorf("%q matched %q, want %q", base, got, want)
		}
	}
	p := c["openai"]
	m, ok := p.Match("llm")
	if !ok || m.ID != "llm" || m.Name != "LLM" || m.Provider != p.ID ||
		m.Limit.Output != 28 || m.Limit.Input != 100 || m.Limit.Context != 128 ||
		m.Structured != nil || m.Reasoning == nil || *m.Reasoning || m.Temperature == nil || !*m.Temperature ||
		m.Cost.Input == nil || *m.Cost.Input != 0 || m.Cost.Output != nil || len(m.Modalities.Input) != 2 {
		t.Fatalf("metadata: %+v", m)
	}
	if m, ok := p.Match("openai/llm-2"); !ok || m.ID != "new" {
		t.Fatalf("canonical match: %+v", m)
	}
	for _, id := range []string{"ambiguous", "", "LLM", "llm-2", "llm-2-suffix"} {
		if _, ok := p.Match(id); ok {
			t.Errorf("unexpected match for %q", id)
		}
	}
}

func TestCatalogRejectsInvalid(t *testing.T) {
	for _, raw := range []string{
		"null", "{}", "[]", "[", `{"p":{"id":"p","name":"P","models":{}}}`,
		`{"p":{"id":"q","name":"P","models":{"m":{"id":"m","name":"M"}}}}`,
		`{"p":{"id":"p","name":"P","models":{"m":{"id":"n","name":"M"}}}}`,
		`{"p":{"id":"p","name":"P","models":{"m":{"id":"m","name":"M\n!"}}}}`,
		`{"p":{"id":"p","name":"P","models":{"m":{"id":"m","name":"M","cost":{"output":-1}}}}}`,
		`{"p":{"id":"p","name":"P","models":{"m":{"id":"m","name":"M","limit":{"input":-1}}}}}`,
	} {
		if _, err := parse([]byte(raw)); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid directory %q: %v", raw, err)
		}
	}
}
