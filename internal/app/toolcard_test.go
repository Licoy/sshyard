package app

import (
	"testing"

	"github.com/Licoy/sshyard/internal/ai/agent"
	"github.com/Licoy/sshyard/locales"
)

func TestAIToolCardStates(t *testing.T) {
	a, tt := newTestApp(t)
	h := savedHost(t, a, "web", "10.0.0.8")
	id, err := a.OpenAI(h.ID, openAt{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	cn := a.conns[id]
	for _, tc := range []struct {
		card agent.ToolCard
		want string
	}{
		{agent.ToolCard{Name: "read_file", Phase: "done", Exit: 1}, "Failed"},
		{agent.ToolCard{Name: "read_file", Phase: "open", Exit: -1}, "Running"},
		{agent.ToolCard{Name: "read_file", Phase: "done", Exit: 0}, "Succeeded"},
		{agent.ToolCard{Name: "read_file", Phase: "done", Exit: -1, Verdict: "reject"}, "Rejected"},
		{agent.ToolCard{Name: "read_file", Phase: "done", Exit: -1, Verdict: "cancel"}, "Cancelled"},
		{agent.ToolCard{Name: "read_file", Phase: "done", Exit: -1, Verdict: "timeout"}, "Timed out"},
		{agent.ToolCard{Name: "read_file", Phase: "done", Exit: -1, Verdict: "user", Run: true, Status: "cancel"}, "Cancelled"},
		{agent.ToolCard{Name: "read_file", Phase: "done", Exit: -1, Verdict: "user", Run: true, Status: "timeout"}, "Timed out"},
	} {
		cn.ai.items = []aiItem{{kind: "tool", tool: tc.card}}
		tt.Frame()
		if !tt.HasText(tc.want) {
			t.Fatalf("%+v missing %q in %q", tc.card, tc.want, tt.Texts())
		}
		if tc.card.Status != "" && !tt.HasText("Approved: You") {
			t.Fatalf("interrupted card lost approval: %q", tt.Texts())
		}
		if tc.card.Verdict == "" && tt.HasText(locales.In("en").AiVerdictReject()) {
			t.Fatalf("missing verdict shown as rejection: %q", tt.Texts())
		}
	}
}
