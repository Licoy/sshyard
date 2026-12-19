package settings

import (
	"strings"
	"unicode"
)

// AIModelDefaults belongs to one exact wire ID, which need not equal the
// catalog ID. Refreshing the directory never replaces an adopted snapshot.
// Manual fields are separate so that even an explicit false survives a refill.
type AIModelDefaults struct {
	Source    *AIModel      `json:"source,omitempty"`
	Manual    AIModelFields `json:"manual"`
	UseOutput bool          `json:"useOutput,omitempty"`
}

type AIModel struct {
	AIModelFields
	Provider    string `json:"sourceProvider"`
	ID          string `json:"id"`
	CanonicalID string `json:"canonical_model_id,omitempty"`
	Description string `json:"description,omitempty"`
	Family      string `json:"family,omitempty"`
	OpenWeights *bool  `json:"open_weights,omitempty"`
	Updated     string `json:"last_updated,omitempty"`
	Knowledge   string `json:"knowledge,omitempty"`
	Released    string `json:"release_date,omitempty"`
	Cost        struct {
		Input      *float64 `json:"input,omitempty"`
		Output     *float64 `json:"output,omitempty"`
		CacheRead  *float64 `json:"cache_read,omitempty"`
		CacheWrite *float64 `json:"cache_write,omitempty"`
	} `json:"cost"`
}

type AIModelFields struct {
	Name        string `json:"name,omitempty"`
	ToolCall    *bool  `json:"tool_call,omitempty"`
	Structured  *bool  `json:"structured_output,omitempty"`
	Reasoning   *bool  `json:"reasoning,omitempty"`
	Temperature *bool  `json:"temperature,omitempty"`
	Attachment  *bool  `json:"attachment,omitempty"`
	Limit       struct {
		Context int `json:"context,omitempty"`
		Input   int `json:"input,omitempty"`
		Output  int `json:"output,omitempty"`
	} `json:"limit"`
	Modalities struct {
		Input  []string `json:"input,omitempty"`
		Output []string `json:"output,omitempty"`
	} `json:"modalities"`
}

// OutputLimit is metadata until the user opts in. Larger published limits
// remain visible but cannot be used as a request parameter.
func (d AIModelDefaults) OutputLimit() int {
	if d.Manual.Limit.Output != 0 || d.Source == nil {
		return d.Manual.Limit.Output
	}
	return d.Source.Limit.Output
}

func (d AIModelDefaults) RequestLimit() int {
	if n := d.OutputLimit(); d.UseOutput && n > 0 && n <= AIMaxTokensMax {
		return n
	}
	return 0
}

func modelText(s string) bool {
	return len(s) <= 512 && s == strings.TrimSpace(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (f AIModelFields) Valid() bool {
	for _, n := range []int{f.Limit.Context, f.Limit.Input, f.Limit.Output} {
		if n < 0 || n > 1_000_000_000 {
			return false
		}
	}
	for _, list := range [][]string{f.Modalities.Input, f.Modalities.Output} {
		if len(list) > 16 {
			return false
		}
		for _, s := range list {
			if s == "" || !modelText(s) || len(s) > 64 || strings.Contains(s, ",") {
				return false
			}
		}
	}
	return modelText(f.Name)
}

func (m AIModel) Valid() bool {
	for _, s := range []string{m.Provider, m.ID, m.CanonicalID, m.Family, m.Updated, m.Knowledge, m.Released} {
		if !modelText(s) {
			return false
		}
	}
	for _, cost := range []*float64{m.Cost.Input, m.Cost.Output, m.Cost.CacheRead, m.Cost.CacheWrite} {
		if cost != nil && (*cost < 0 || *cost > 1e9) {
			return false
		}
	}
	if len(m.Description) > 4096 || strings.IndexFunc(m.Description, unicode.IsControl) >= 0 {
		return false
	}
	return m.ID != "" && m.Provider != "" && m.Name != "" && m.AIModelFields.Valid()
}

func (d AIModelDefaults) Valid(id string) bool {
	return id != "" && modelText(id) && d.Manual.Valid() && (d.Source == nil || d.Source.Valid())
}

func (p *AIProvider) normalizeModelDefaults() {
	if p.Format == AIFormatTypeSafe || len(p.ModelDefaults) == 0 || len(p.ModelDefaults) > AIModelsMax {
		p.ModelDefaults = nil
		return
	}
	clean := make(map[string]AIModelDefaults, len(p.ModelDefaults))
	for id, d := range p.ModelDefaults {
		if d.Valid(id) {
			clean[id] = d
		}
	}
	p.ModelDefaults = clean
}
