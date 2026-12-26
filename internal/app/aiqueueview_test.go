package app

import (
	"slices"
	"testing"

	"github.com/Licoy/sshyard/internal/ai/agent"
	"github.com/Licoy/sshyard/locales"
)

func TestAIQueueEditDuringTurn(t *testing.T) {
	a, pump, c := steerApp(t)
	model := &blockModel{done: make(chan struct{})}
	a.newModel = func(*conn) agent.Streamer { return model }
	a.SendAI(c.id, "active")
	c.ai.input = "first"
	a.sendAI(c)
	const draft = "  middle\nquestion  "
	c.ai.input = draft
	c.ai.attach = []*aiAttach{{name: "middle.txt", data: []byte("original bytes")}}
	a.sendAI(c)
	c.ai.input = "last"
	a.sendAI(c)
	v := c.queueMenu()
	a.focusReq = 0
	current := a.attachDraft(c)
	v.entries(a, locales.In("en"))[1].Sub[0].Do()
	if !slices.Equal(c.ai.queue, []*aiQueued{v.rows[0], v.rows[2]}) || current() ||
		c.ai.input != draft || len(c.ai.attach) != 1 || string(c.ai.attach[0].data) != "original bytes" ||
		a.focusReq != c.id || !c.ai.running || c.ai.turn != 1 || c.ai.steer != nil {
		t.Fatal("edit did not return only the selected question and its attachment to a fresh draft")
	}
	close(model.done)
	pumpUntil(t, pump, "remaining queue", func() bool { return !c.ai.running })
	var sent []string
	for _, item := range c.ai.items {
		if item.kind == "user" {
			sent = append(sent, item.text)
		}
	}
	if !slices.Equal(sent, []string{"active", "first", "last"}) || c.ai.input != draft || len(c.ai.attach) != 1 {
		t.Fatalf("the edited question was lost or sent automatically: %q", sent)
	}
}

func TestAIQueueDeleteKeepsDraftAndOrder(t *testing.T) {
	a, _, c := steerApp(t)
	d := c.aiDestination()
	c.ai.queue = []*aiQueued{{input: "first", dest: d}, {input: "duplicate", dest: d}, {input: "duplicate", dest: d}}
	v := c.queueMenu()
	remove := v.entries(a, locales.In("en"))[1].Sub[1].Do
	old := c.ai.queue
	current := a.attachDraft(c)
	c.ai.input = "unfinished"
	remove()
	remove() // The next message has the same displayed text, but is a different question.
	if !slices.Equal(c.ai.queue, []*aiQueued{v.rows[0], v.rows[2]}) || old[2] != nil ||
		!current() || c.ai.input != "unfinished" || c.ai.running || c.ai.turn != 0 {
		t.Fatal("delete changed the draft, retained a stale reference or removed another question")
	}
}

func TestAIQueueEditRequiresEmptyDraft(t *testing.T) {
	a, _, c := steerApp(t)
	q := &aiQueued{files: []*aiAttach{{name: "queued.txt", data: []byte("queued")}}, dest: c.aiDestination()}
	c.ai.queue = []*aiQueued{q}
	v := c.queueMenu()
	edit := v.entries(a, locales.In("en"))[0].Sub[0].Do
	current := a.attachDraft(c)
	c.ai.input = " \n"
	edit()
	if !current() || c.ai.input != " \n" || len(c.ai.queue) != 1 {
		t.Fatal("an edit click overwrote whitespace entered after opening the menu")
	}
	file := &aiAttach{name: "new.txt", data: []byte("new")}
	c.ai.input, c.ai.attach = "", []*aiAttach{file}
	edit()
	if !current() || len(c.ai.attach) != 1 || c.ai.attach[0] != file || len(c.ai.queue) != 1 {
		t.Fatal("an edit click overwrote the draft attachment")
	}
	c.ai.attach = nil
	edit()
	if current() || len(c.ai.queue) != 0 || len(c.ai.attach) != 1 || c.ai.attach[0] != q.files[0] || c.ai.running {
		t.Fatal("editing an attachment-only question did not restore it to the composer")
	}
}

func TestAIQueueStaleMenuActions(t *testing.T) {
	for _, change := range []string{"item", "link", "conversation", "state", "tab", "pane", "handoff"} {
		t.Run(change, func(t *testing.T) {
			a, _, c := steerApp(t)
			q := &aiQueued{input: "queued", dest: c.aiDestination()}
			c.ai.queue = []*aiQueued{q}
			v := c.queueMenu()
			actions := v.entries(a, locales.In("en"))[0].Sub
			switch change {
			case "item":
				q = &aiQueued{input: q.input, dest: q.dest}
				c.ai.queue[0] = q
			case "link":
				c.ai.link++
			case "conversation":
				c.ai.conv = "other"
			case "state":
				c.ai = &aiState{agent: v.state.agent, queue: []*aiQueued{q}}
			case "tab":
				openAIPane(t, a, c.host.ID)
			case "pane":
				a.conns[c.id] = &conn{id: c.id, host: c.host, kind: c.kind, ai: c.ai}
			case "handoff":
				c.ai.interrupting = true
			}
			actions[0].Do()
			actions[1].Do()
			if len(c.ai.queue) != 1 || c.ai.queue[0] != q || c.ai.input != "" ||
				len(v.state.queue) != 1 || v.state.input != "" {
				t.Fatal("an obsolete callback changed the queue or draft")
			}
		})
	}
}

func TestAIQueueMenuProtectsPendingACP(t *testing.T) {
	a, _, c := steerApp(t)
	s := c.ai
	s.running = true
	d := c.aiDestination()
	first := &aiQueued{input: "starting", dest: d}
	s.queue = []*aiQueued{first, {input: "next", dest: d}}
	v := c.queueMenu()
	rows := v.entries(a, locales.In("en"))
	s.acp = &acpRuntime{}
	defer func() { s.acp = nil }()
	s.acp.takeDraft(c, aiSubmission{text: first.input, queued: first})
	rows[0].Sub[0].Do()
	rows[0].Sub[1].Do()
	rows[1].Sub[0].Do()
	if len(s.queue) != 1 || s.queue[0] != first || s.acp.draft.queued != first || s.input != "next" || !s.running {
		t.Fatal("ACP startup must reserve only its own message")
	}
}
