// Package modelcatalog reads public models.dev metadata. Catalog entries are
// never evidence of an endpoint's available models or instructions to dial it.
package modelcatalog

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Licoy/sshyard/internal/settings"
)

const maxBytes = 24 << 20

var ErrInvalid = errors.New("models.dev: invalid catalog")

type Catalog map[string]Provider

type Provider struct {
	ID     string                      `json:"id"`
	Name   string                      `json:"name"`
	API    string                      `json:"api"`
	Models map[string]settings.AIModel `json:"models"`
}

func parse(raw []byte) (Catalog, error) {
	var c Catalog
	if len(raw) > maxBytes || !utf8.Valid(raw) || json.Unmarshal(raw, &c) != nil || len(c) == 0 || len(c) > 2048 {
		return nil, ErrInvalid
	}
	total := 0
	for id, p := range c {
		total += len(p.Models)
		if id != p.ID || !validLabel(id) || !validLabel(p.Name) || len(p.Models) == 0 || total > 50000 {
			return nil, ErrInvalid
		}
		for key, m := range p.Models {
			m.Name = strings.TrimSpace(m.Name)
			m.Description = strings.Join(strings.Fields(m.Description), " ")
			m.Provider = id
			if key != m.ID || !m.Valid() {
				return nil, ErrInvalid
			}
			p.Models[key] = m
		}
	}
	return c, nil
}

func validLabel(s string) bool {
	return s != "" && len(s) <= 512 && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

// ProviderFor compares exact endpoints locally. Never infer a provider from
// the wire format, an arbitrary profile name, a URL substring or a model ID.
func (c Catalog) ProviderFor(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return ""
	}
	match := ""
	for id, p := range c {
		api := strings.TrimRight(p.API, "/")
		switch id {
		case "openai":
			api = "https://api.openai.com/v1"
		case "anthropic":
			api = "https://api.anthropic.com/v1"
		}
		if base == api {
			if match != "" {
				return ""
			}
			match = id
		}
	}
	return match
}

// Match resolves within the chosen provider only. A canonical ID may be
// shared by multiple deployments, in which case a manual choice is needed.
func (p Provider) Match(id string) (settings.AIModel, bool) {
	m, found := p.Models[id]
	if found || id == "" {
		return m, found
	}
	for _, candidate := range p.Models {
		if candidate.CanonicalID == id {
			if found {
				return settings.AIModel{}, false
			}
			m, found = candidate, true
		}
	}
	return m, found
}
