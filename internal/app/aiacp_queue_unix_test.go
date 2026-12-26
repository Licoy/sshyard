//go:build !windows

package app

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func (bin attachmentAgent) recoverQueue(t *testing.T) {
	a, c := bin.pane(t, "embedded\n---\nmessage accepted\n")
	a.setAIAgent(c, "acp")
	c.ai.input = "  rejected image  "
	a.addAttach(c, &aiAttach{name: "shot.png", mime: "image/png", data: pngBytes(t)})
	a.sendAI(c)
	c.ai.input = "second"
	a.sendAI(c)
	c.ai.input = "later draft"
	file := &aiAttach{name: "later.txt", data: []byte("later file")}
	a.addAttach(c, file)
	gen := c.ai.gen
	waitAttachmentTurn(t, a, c)
	if len(c.ai.queue) != 2 || c.ai.queue[0].input != "  rejected image  " || len(c.ai.queue[0].files) != 1 ||
		c.ai.queue[1].input != "second" || len(c.ai.items) != 1 || c.ai.items[0].text != "acp-image" || c.ai.conv != "" {
		t.Fatalf("startup rejection did not keep both unsent questions in order: %+v", c.ai.items)
	}
	first := c.ai.queue[0]
	a.resumeAIQueue(c)
	waitAttachmentTurn(t, a, c)
	if len(c.ai.queue) != 2 || c.ai.queue[0] != first || len(c.ai.items) != 2 ||
		c.ai.items[1].text != "acp-image" || strings.Contains(c.ai.acpLast.session.Diagnostics(), "prompt ") {
		t.Fatal("the agent received an unsupported attachment or its rejection dropped the queue head")
	}
	c.ai.dropQueuedAI()
	a.resumeAIQueue(c)
	waitAttachmentTurn(t, a, c)
	if len(c.ai.queue) != 0 || len(c.ai.items) != 4 || c.ai.items[2].text != "second" ||
		c.ai.items[3].text != "accepted" || c.ai.input != "later draft" ||
		len(c.ai.attach) != 1 || c.ai.attach[0] != file || c.ai.gen != gen {
		t.Fatalf("failed to recover after removing an unsupported attachment: %+v", c.ai.items)
	}
}

func TestAIQueueStaleACPSubmission(t *testing.T) {
	a, pump, c := steerApp(t)
	r := &acpRuntime{}
	c.ai.acp = r
	defer func() { c.ai.acp = nil }()
	first := &aiQueued{input: "first", dest: c.aiDestination()}
	c.ai.queue = []*aiQueued{first}
	r.takeDraft(c, aiSubmission{text: first.input, queued: first})
	before := a.beforeACPPrompt(c, r)
	done := make(chan error, 1)
	go func() { done <- before(t.Context()) }()
	replacement := &aiQueued{input: "replacement", dest: first.dest}
	c.ai.queue = []*aiQueued{replacement}
	pump.next(t)
	if !errors.Is(steerReceive(t, done), context.Canceled) ||
		len(c.ai.queue) != 1 || c.ai.queue[0] != replacement || len(c.ai.items) != 0 {
		t.Fatal("late ACP startup consumed a newer queue head with the same destination")
	}
	c.ai.queue = []*aiQueued{first}
	a.forgetConsent(c.host.ID)
	go func() { done <- before(t.Context()) }()
	pump.next(t)
	if !errors.Is(steerReceive(t, done), context.Canceled) || len(c.ai.items) != 0 {
		t.Fatal("ACP sent a queued question after consent was revoked")
	}
}
