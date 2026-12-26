package app

import (
	"context"
	"testing"

	"github.com/Licoy/sshyard/internal/ai/acp"
	"github.com/Licoy/sshyard/internal/ai/agent"
	"github.com/Licoy/sshyard/internal/ai/llm"
	"github.com/Licoy/sshyard/internal/settings"
)

func TestAIContextModelAndTurn(t *testing.T) {
	a, pump, c := steerApp(t)
	d := settings.AIModelDefaults{Source: &settings.AIModel{}}
	d.Source.Limit.Context = 8192
	override := d
	override.Manual.Limit.Context = 4096
	a.settings.AIProviders = []settings.AIProvider{
		{ID: "one", Model: "default", ModelDefaults: map[string]settings.AIModelDefaults{"default": d, "alias": override}},
		{ID: "two", Model: "alias"},
	}
	p := a.providerByID("one")
	a.chooseModel(c, p, "default")
	check := func(want, capacity int) {
		t.Helper()
		if used, size, reported := a.aiContextTokens(c); used != want || size != capacity || reported != (want != 0) {
			t.Fatalf("usage = %d/%d reported=%v, want %d/%d", used, size, reported, want, capacity)
		}
	}
	call := func(_ context.Context, emit func(agent.Event)) error {
		emit(agent.Event{Kind: agent.EventUsage, Usage: &llm.Usage{Total: 123}})
		return nil
	}
	finish := func() { pumpUntil(t, pump, "completion", func() bool { return !c.ai.running }) }
	a.launch(c, call)
	finish()
	check(123, 8192)
	a.chooseModel(c, p, "default")
	check(123, 8192)
	a.chooseModel(c, p, "alias")
	check(0, 4096)
	a.launch(c, call)
	a.chooseModel(c, p, "default") // The previous model's event is still in flight.
	finish()
	check(0, 8192)
	a.launch(c, call)
	finish()
	check(123, 8192)
	a.launch(c, func(context.Context, func(agent.Event)) error { return nil })
	finish()
	check(0, 8192)
	a.launch(c, call)
	finish()
	a.chooseModel(c, a.providerByID("two"), "alias")
	check(0, 0)
}

func TestAIContextToolFollowup(t *testing.T) {
	a, _, c := steerApp(t)
	a.onAIEvent(c.id, agent.Event{Kind: agent.EventUsage, Usage: &llm.Usage{Total: 100}})
	a.onAIEvent(c.id, agent.Event{Kind: agent.EventTool, Tool: &agent.ToolCard{ID: "a", Phase: "done", Output: "ignored"}})
	a.onAIEvent(c.id, agent.Event{Kind: agent.EventDone, Text: "done"})
	if used, _, reported := a.aiContextTokens(c); used != 1 || reported {
		t.Fatalf("follow-up without usage kept the previous request: %d reported=%v", used, reported)
	}
}

func TestAIContextACPUsage(t *testing.T) {
	a, _, c := steerApp(t)
	a.setAIAgent(c, "acp")
	c.ai.items = []aiItem{{kind: "user", text: "test"}}
	c.ai.acp = &acpRuntime{}
	defer func() { c.ai.acp = nil }()
	model := func(name string) {
		a.onACPUpdate(c, acp.Update{Kind: "config", Options: []acp.Option{
			{Category: acp.CategoryModel, ID: "model", Current: name},
		}})
	}
	usage := func(used, size int) {
		a.onACPUpdate(c, acp.Update{Kind: "usage", Used: used, Size: size})
	}
	check := func(want, capacity int) {
		t.Helper()
		if used, size, reported := a.aiContextTokens(c); used != want || size != capacity || reported != (capacity > 0) {
			t.Fatalf("usage = %d/%d reported=%v, want %d/%d", used, size, reported, want, capacity)
		}
	}
	model("small")
	usage(20, 20)
	check(20, 20)
	usage(0, 40)
	check(0, 40)
	for _, invalid := range [][2]int{{-1, 10}, {10, -1}, {0, 0}, {50, 10}} {
		usage(invalid[0], invalid[1])
		check(0, 40)
	}
	model("small")
	check(0, 40)
	c.ai.acp.changing = true
	usage(10, 100)
	c.ai.acp.changing = false
	check(0, 40)
	model("large")
	check(1, 0)
	usage(0, 200)
	check(0, 200)
}

func TestAIContextEstimateAndHistory(t *testing.T) {
	a, _, c := steerApp(t)
	a.noteQuestion(c, "abc", nil)
	c.ai.items = []aiItem{{kind: "user", text: "abc"}, {kind: "err", text: "ignored"}}
	check := func(want int) {
		t.Helper()
		if used, _, reported := a.aiContextTokens(c); used != want || reported {
			t.Fatalf("estimated %d reported=%v, want %d", used, reported, want)
		}
	}
	check(1)
	a.onAIEvent(c.id, agent.Event{Kind: agent.EventThinking, Text: "ignored"})
	a.onAIEvent(c.id, agent.Event{Kind: agent.EventText, Text: "d"})
	check(1) // Round after adding the question and answer together.
	a.onAIEvent(c.id, agent.Event{Kind: agent.EventText, Text: "你好"})
	check(3)
	check(3)
	a.dropAIItem(c, 1)
	check(3)
	conv := c.ai.conv
	a.NewChat(c.id)
	check(0)
	a.noteQuestion(c, "other", nil)
	c.ai.items = []aiItem{{kind: "user", text: "other"}}
	check(2)
	c.ai.lastTotal = 73
	a.OpenChat(c.id, conv)
	check(3)
	c.ai.items = nil
	check(0)
	c.ai.items = []aiItem{{kind: "user", text: "short"}}
	check(2)
	c.ai.items[0].text = "x"
	check(1)
}
