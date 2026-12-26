package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Licoy/sshyard/internal/ai/agent"
	"github.com/Licoy/sshyard/internal/ai/history"
	"github.com/Licoy/sshyard/internal/ai/llm"
	"github.com/Licoy/sshyard/internal/ai/remote"
	"github.com/Licoy/sshyard/internal/keychain"
)

func TestAIQueueRetryKeepsDraft(t *testing.T) {
	a, pump, c := steerApp(t)
	model := &flakyModel{}
	a.newModel = func(*conn) agent.Streamer { return model }
	a.SendAI(c.id, "first")
	file := &aiAttach{name: "sent.txt", data: []byte("queued attachment")}
	c.ai.input, c.ai.attach = "second", []*aiAttach{file}
	a.sendAI(c)
	file.data[0] = 'X'
	draft := &aiAttach{name: "unfinished.txt", data: []byte("private draft")}
	c.ai.input, c.ai.attach = "still editing", []*aiAttach{draft}
	gen, current := c.ai.gen, a.attachDraft(c)
	pumpUntil(t, pump, "failed turn", func() bool { return !c.ai.running })
	a.resumeAIQueue(c)
	if c.ai.running || c.ai.turn != 1 || len(c.ai.queue) != 1 || len(c.ai.items) != 2 || !c.ai.items[1].retry {
		t.Fatalf("the queue bypassed retry: %+v", c.ai.items)
	}
	a.RetryAI(c.id, 1)
	pumpUntil(t, pump, "retry and queue", func() bool { return c.ai.turn == 3 && !c.ai.running })
	if len(c.ai.queue) != 0 || model.calls.Load() != 3 || len(c.ai.items) != 4 ||
		c.ai.items[2].text != "second" || !strings.Contains(c.ai.items[3].text, "queued attachment") ||
		strings.Contains(c.ai.items[3].text, "private draft") {
		t.Fatalf("retried or dispatched the wrong question: %+v", c.ai.items)
	}
	if !current() || gen != c.ai.gen || c.ai.input != "still editing" || len(c.ai.attach) != 1 || c.ai.attach[0] != draft {
		t.Fatal("automatic delivery replaced the live draft")
	}
}

func TestAIQueuePauseAndContinue(t *testing.T) {
	a, pump, c := steerApp(t)
	one := 1
	s := a.Settings()
	s.AIDefaultMode, s.AIMaxToolCalls = "full", &one
	if err := a.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	a.newTools = func(*conn) agent.Tools { return diskTools{} }
	a.newModel = func(*conn) agent.Streamer {
		return &replyModel{replies: []llm.Message{{ToolCalls: []llm.ToolCall{
			{ID: "first", Name: "run_command", Arguments: `{"command":"uptime"}`},
			{ID: "second", Name: "run_command", Arguments: `{"command":"uptime"}`},
		}}}}
	}
	a.SendAI(c.id, "check twice")
	c.ai.input = "queued"
	a.sendAI(c)
	pumpUntil(t, pump, "pause", func() bool { return !c.ai.running })
	a.resumeAIQueue(c)
	if !c.ai.paused || c.ai.turn != 1 || len(c.ai.queue) != 1 || paneHas(a, c.id, "queued") {
		t.Fatalf("a queued question displaced a pause: %+v", c.ai.items)
	}
	a.ContinueAI(c.id)
	pumpUntil(t, pump, "continued turn and queue", func() bool { return c.ai.turn == 3 && !c.ai.running })
	if c.ai.paused || len(c.ai.queue) != 0 || !paneHas(a, c.id, "queued") {
		t.Fatalf("failed to advance after Continue: %+v", c.ai.items)
	}
}

func TestAIQueueStopsOnCancellationOrUnconfirmedStop(t *testing.T) {
	for _, err := range []error{context.Canceled, errors.Join(context.Canceled, remote.ErrStopUnconfirmed)} {
		a, pump, c := steerApp(t)
		a.newModel = func(*conn) agent.Streamer {
			return steerModel(func(context.Context, llm.Request, func(llm.Event)) (llm.Message, error) {
				return llm.Message{}, err
			})
		}
		a.SendAI(c.id, "first")
		c.ai.input = "not yet"
		a.sendAI(c)
		pumpUntil(t, pump, "cancellation", func() bool { return !c.ai.running })
		if c.ai.turn != 1 || len(c.ai.queue) != 1 || paneHas(a, c.id, "not yet") {
			t.Fatalf("%v advanced or lost the queue: %+v", err, c.ai.items)
		}
		if errors.Is(err, remote.ErrStopUnconfirmed) && !paneHas(a, c.id, "ai-stop-unconfirmed") {
			t.Fatal("missing stop warning")
		}
	}
}

func TestAIQueueWaitsForSave(t *testing.T) {
	a, pump, c := steerApp(t)
	a.newModel = func(*conn) agent.Streamer { return echoModel{} }
	block := filepath.Join(a.p.DataDir, "ai-history")
	if err := os.WriteFile(block, []byte("block directory"), 0600); err != nil {
		t.Fatal(err)
	}
	a.SendAI(c.id, "first")
	c.ai.input = "queued"
	a.sendAI(c)
	pumpUntil(t, pump, "save error", func() bool { return !c.ai.running })
	a.resumeAIQueue(c)
	if c.ai.turn != 1 || len(c.ai.queue) != 1 || len(a.toasts) == 0 {
		t.Fatal("the queue advanced before the conversation was saved")
	}
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	a.resumeAIQueue(c)
	pumpUntil(t, pump, "queue resumed", func() bool { return !c.ai.running })
	if c.ai.turn != 2 || len(c.ai.queue) != 0 || !paneHas(a, c.id, "echo:queued") {
		t.Fatalf("the pending question did not resume: %+v", c.ai.items)
	}
}

func TestAIQueueRejectsChangedDestination(t *testing.T) {
	for _, change := range []string{"conversation", "unsavable conversation", "terminal", "model", "effort", "consent"} {
		t.Run(change, func(t *testing.T) {
			a, pump, c := steerApp(t)
			a.newModel = func(*conn) agent.Streamer { return echoModel{} }
			a.SendAI(c.id, "first")
			c.ai.input = "old target"
			a.sendAI(c)
			before := len(a.toasts)
			switch change {
			case "conversation":
				c.ai.conv = history.NewID()
			case "unsavable conversation":
				c.ai.conv = "changed"
			case "terminal":
				if _, err := a.reuse(c, c.host.ID, 23); err != nil {
					t.Fatal(err)
				}
			case "model":
				c.ai.model = "changed"
			case "effort":
				c.ai.effort = "high"
			case "consent":
				a.forgetConsent(c.host.ID)
			}
			pumpUntil(t, pump, "first", func() bool { return !c.ai.running })
			if c.ai.turn != 1 || len(c.ai.queue) != 0 || len(a.toasts) <= before || paneHas(a, c.id, "old target") {
				t.Fatal("a target change dispatched the pending message or dropped it silently")
			}
		})
	}
}

func TestAIQueueResumeAfterUnlock(t *testing.T) {
	b := &authorizationBackend{Memory: keychain.NewMemory()}
	b.fail.Store(true)
	a, tt := lockedTestApp(t, b)
	h := savedHost(t, a, "AI host", "host.example")
	consentHost(t, a, h.ID)
	a.newModel = func(*conn) agent.Streamer { return echoModel{} }
	c := a.conns[openAIPane(t, a, h.ID)]
	c.ai.queue = []*aiQueued{{input: "queued", dest: c.aiDestination()}}
	a.sendQueuedAI(c)
	if b.calls.Load() != 0 || c.ai.running || len(c.ai.queue) != 1 {
		t.Fatal("automatic dispatch requested authorization or consumed a locked queue")
	}
	a.resumeAIQueue(c)
	waitFor(t, tt, "authorization denied", func() bool { return a.unlock.modal })
	mustClick(t, tt, "Cancel")
	if c.ai.running || len(c.ai.queue) != 1 || len(c.ai.items) > 0 {
		t.Fatal("canceling authorization changed the queue")
	}
	b.fail.Store(false)
	a.resumeAIQueue(c)
	waitFor(t, tt, "authorized response", func() bool { return !c.ai.running && paneHas(a, c.id, "echo:queued") })
	if len(c.ai.queue) > 0 || c.ai.turn != 1 {
		t.Fatal("authorized queue was not dispatched exactly once")
	}
}

func TestAIPausedTurnKeepsOrdinaryDraft(t *testing.T) {
	a, _, c := steerApp(t)
	a.newModel = func(*conn) agent.Streamer { return echoModel{} }
	c.ai.paused, c.ai.input = true, "draft"
	a.sendAI(c)
	a.SendAI(c.id, c.ai.input)
	if !c.ai.paused || c.ai.input != "draft" || c.ai.turn != 0 || c.ai.running {
		t.Fatal("a normal send displaced a paused turn")
	}
}

func TestAIQueueLimitsPreserveDraft(t *testing.T) {
	for _, limit := range []string{"count", "bytes"} {
		t.Run(limit, func(t *testing.T) {
			a, _, c := steerApp(t)
			c.ai.running, c.ai.cancel = true, func() {}
			count := maxAIQueue
			if limit == "bytes" {
				count = 1
				c.ai.attach = []*aiAttach{{name: "queued.pdf", data: make([]byte, maxAttachTotal)}}
			}
			for range count {
				c.ai.input = "queued"
				a.sendAI(c)
			}
			before, gen := len(a.toasts), c.ai.gen
			file := &aiAttach{name: "extra.txt", data: []byte("x")}
			c.ai.input, c.ai.attach = "keep", []*aiAttach{file}
			a.sendAI(c)
			if len(c.ai.queue) != count || c.ai.input != "keep" || c.ai.gen != gen ||
				len(c.ai.attach) != 1 || c.ai.attach[0] != file || len(a.toasts) != before+1 {
				t.Fatal("the limit was silent or lost the draft")
			}
		})
	}
}
