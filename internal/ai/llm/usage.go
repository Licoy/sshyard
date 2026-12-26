package llm

import (
	"cmp"
	"math"
)

// Counts in successive events are cumulative. Pointers distinguish a
// replacement count of zero from a field omitted in a later event.
type wireUsage struct {
	PromptTokens     *int `json:"prompt_tokens"`
	CompletionTokens *int `json:"completion_tokens"`
	TotalTokens      *int `json:"total_tokens"`
	InputTokens      *int `json:"input_tokens"`
	OutputTokens     *int `json:"output_tokens"`
	CacheRead        *int `json:"cache_read_input_tokens"`
	CacheCreation    *int `json:"cache_creation_input_tokens"`
}

func (u *wireUsage) merge(part *wireUsage) {
	if u == nil || part == nil {
		return
	}
	u.InputTokens = cmp.Or(part.PromptTokens, part.InputTokens, u.InputTokens)
	u.OutputTokens = cmp.Or(part.CompletionTokens, part.OutputTokens, u.OutputTokens)
	u.TotalTokens = cmp.Or(part.TotalTokens, u.TotalTokens)
	u.CacheRead = cmp.Or(part.CacheRead, u.CacheRead)
	u.CacheCreation = cmp.Or(part.CacheCreation, u.CacheCreation)
}

// Only Anthropic reports cache reads and writes outside the input count.
func (u *wireUsage) input(format string) (int, bool) {
	inputs := []*int{u.InputTokens}
	if format == FormatAnthropic {
		inputs = append(inputs, u.CacheRead, u.CacheCreation)
	}
	var input int
	for _, n := range inputs {
		if n == nil {
			continue
		}
		if *n < 0 || *n > math.MaxInt-input {
			return 0, false
		}
		input += *n
	}
	return input, true
}

// Ignore invalid optional accounting without discarding a valid reply.
// A partial breakdown is useful only with a provider-reported total.
func (u *wireUsage) result(format string) *Usage {
	input, ok := u.input(format)
	if !ok {
		return nil
	}
	result := Usage{Input: input}
	if u.OutputTokens != nil {
		result.Output = *u.OutputTokens
	}
	if result.Output < 0 || result.Output > math.MaxInt-result.Input {
		return nil
	}
	sum := result.Input + result.Output
	complete := u.InputTokens != nil && u.OutputTokens != nil
	if u.TotalTokens != nil {
		result.Total = *u.TotalTokens
	} else if complete {
		result.Total = sum
	}
	if result.Total <= 0 || result.Total < sum || (complete && result.Total != sum) {
		return nil
	}
	return &result
}
