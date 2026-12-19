package llm

import (
	"encoding/json"
	"testing"
)

func TestModelOutputLimitByWireID(t *testing.T) {
	cl := &Client{Model: "a", ModelMaxTokens: map[string]int{"a": 128, "alias": 64}}
	for _, tc := range []struct {
		model                  string
		manual, explicit, want int
	}{
		{"a", 0, 0, 128}, {"alias", 0, 0, 64}, {"other", 0, 0, 0},
		{"alias", 48, 0, 48}, {"alias", 48, 16, 16},
	} {
		cl.MaxTokens = tc.manual
		req := Request{Model: tc.model, MaxTokens: tc.explicit}
		for _, format := range []struct {
			key     string
			payload func(Request) ([]byte, error)
		}{{"max_completion_tokens", cl.chatPayload}, {"max_output_tokens", cl.responsesPayload}, {"max_tokens", cl.anthropicPayload}} {
			raw, err := format.payload(req)
			if err != nil {
				t.Fatal(err)
			}
			var b map[string]any
			if err := json.Unmarshal(raw, &b); err != nil {
				t.Fatal(err)
			}
			want := tc.want
			if want == 0 && format.key == "max_tokens" {
				want = AnthropicMaxTokens
			}
			if b["model"] != tc.model || want == 0 && b[format.key] != nil || want != 0 && b[format.key] != float64(want) {
				t.Errorf("%s: %+v got %s", format.key, tc, raw)
			}
		}
	}
}
