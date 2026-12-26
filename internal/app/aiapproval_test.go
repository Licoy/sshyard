package app

import (
	"testing"

	"github.com/Licoy/sshyard/internal/ai/agent"
	"github.com/Licoy/sshyard/internal/ai/llm"
	"github.com/Licoy/sshyard/internal/ai/policy"
	"github.com/egoist/mygo/ui"
)

// TestAIApprovalInline checks that an approval in its pane stays when
// clicked away from and answers with its buttons.
func TestAIApprovalInline(t *testing.T) {
	a, tt := newTestApp(t)
	h := savedHost(t, a, "web", "10.0.0.8")
	id, err := a.OpenAI(h.ID, openAt{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	cn := a.conns[id]
	ch := make(chan policy.Answer, 1)
	cn.ai.pending = &aiPend{ch: ch, prompt: policy.Prompt{
		Action:   policy.Action{Where: policy.Remote, Tool: "run_command", Command: "rm -rf /tmp/build"},
		Decision: policy.Decision{Grade: policy.Grade{Risk: policy.RiskHigh}, Similar: true},
	}}
	frame(tt)
	input := mustFind(t, tt, "Ask about this host")
	// Clicking the timeline, away from the approval, leaves it waiting.
	tt.ClickAt(ui.Point{X: input.X + input.W/2, Y: input.Y / 2})
	frame(tt)
	if cn.ai.pending == nil || len(ch) != 0 {
		t.Fatal("clicking away answered the approval")
	}
	mustClick(t, tt, "Allow once")
	frame(tt)
	if ans := <-ch; ans != policy.AllowOnce {
		t.Fatalf("answered %v, not allow once", ans)
	}
	if cn.ai.pending != nil {
		t.Fatal("the approval stays once answered")
	}
}

// TestAIApprovalElsewhere checks that an approval in a pane out of sight
// is told of by a toast whose action shows the pane, and that the toast
// goes once the pane shows.
func TestAIApprovalElsewhere(t *testing.T) {
	a, tt := newTestApp(t)
	h := savedHost(t, a, "web", "10.0.0.8")
	id, err := a.OpenAI(h.ID, openAt{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	a.page = pageSettings
	ch := make(chan policy.Answer, 1)
	a.conns[id].ai.pending = &aiPend{ch: ch, prompt: policy.Prompt{
		Action: policy.Action{Where: policy.Remote, Tool: "run_command", Command: "uptime"},
	}}
	frame(tt)
	frame(tt)
	if a.askToasts[id] != a.conns[id].ai.pending || a.paneShown(id) {
		t.Fatalf("no toast for the approval out of sight: %v", a.askToasts)
	}
	mustClick(t, tt, "Show")
	frame(tt)
	frame(tt)
	if a.page != pageWorkspace || !a.paneShown(id) {
		t.Fatalf("Show does not show the pane: page %v", a.page)
	}
	if a.askToasts[id] != nil || len(ch) != 0 {
		t.Fatal("the toast stays, or the approval was answered")
	}
}

// TestModeChangeKeepsTurnRunning: a mode chosen while the agent works takes
// effect on the action it waits on and those after it, and the turn runs to
// its end.
func TestModeChangeKeepsTurnRunning(t *testing.T) {
	start := func(t *testing.T) (*App, *ui.Tester, *conn) {
		a, tt := newTestApp(t)
		h := savedHost(t, a, "web", "10.0.0.8")
		consentHost(t, a, h.ID)
		call := func(id, cmd string) llm.Message {
			return llm.Message{ToolCalls: []llm.ToolCall{{ID: id, Name: "run_command", Arguments: `{"command":"` + cmd + `"}`}}}
		}
		model := &replyModel{replies: []llm.Message{call("c1", "systemctl restart nginx"), call("c2", "systemctl restart redis")}}
		a.newModel = func(*conn) agent.Streamer { return model }
		a.newTools = func(*conn) agent.Tools { return diskTools{} }
		c := a.conns[openAIPane(t, a, h.ID)]
		a.SendAI(c.id, "restart them")
		waitFor(t, tt, "the first approval", func() bool { return c.ai.pending != nil })
		return a, tt, c
	}
	finished := func(t *testing.T, a *App, tt *ui.Tester, c *conn) {
		t.Helper()
		waitFor(t, tt, "the turn's end", func() bool { return !c.ai.running })
		ran := 0
		for _, it := range c.ai.items {
			if it.kind == "tool" && it.tool.Run {
				ran++
			}
		}
		if ran != 2 || c.ai.pending != nil || !paneHas(a, c.id, "done") {
			t.Fatalf("ran %d actions; items %+v", ran, c.ai.items)
		}
	}

	t.Run("pane", func(t *testing.T) {
		a, tt, c := start(t)
		a.setPaneMode(c, "full")
		if c.ai.pending == nil {
			t.Fatal("the approval went before full access was confirmed")
		}
		a.applyFull()
		finished(t, a, tt, c)
	})

	t.Run("default, with the pane out of sight", func(t *testing.T) {
		a, tt, c := start(t)
		a.page = pageSettings
		s := a.Settings()
		s.AIDefaultMode = "full"
		if err := a.ApplySettings(s); err != nil {
			t.Fatal(err)
		}
		finished(t, a, tt, c)
	})

	t.Run("still asks", func(t *testing.T) {
		a, tt, c := start(t)
		first := c.ai.pending
		a.setPaneMode(c, "review") // no review model: the user is asked
		waitFor(t, tt, "the approval asked again", func() bool { return c.ai.pending != nil && c.ai.pending != first })
		if got := c.ai.pending.prompt.Decision.Mode; got != policy.ModeReview || !c.ai.running {
			t.Fatalf("asked under %q, running %v", got, c.ai.running)
		}
		a.answerAI(c, policy.AllowOnce)
		waitFor(t, tt, "the second approval", func() bool { return c.ai.pending != nil })
		a.answerAI(c, policy.AllowOnce)
		finished(t, a, tt, c)
	})
}
