package app

import (
	"context"
	"errors"
	"strings"

	"github.com/Licoy/sshyard/internal/ai/acp"
)

// A pane can already be composing the next question during startup.
// Keep this one out of history until the agent is ready to receive it.
type acpDraft struct {
	aiSubmission
	input string
	dest  aiDestination
	gen   int
}

func (r *acpRuntime) takeDraft(c *conn, d aiSubmission) {
	s := c.ai
	s.turnStart = len(s.items)
	r.draft = &acpDraft{aiSubmission: d, dest: c.aiDestination(), input: d.text}
	if d.queued != nil {
		return // Still owned by the queue until beforeACPPrompt accepts it.
	}
	if strings.TrimSpace(s.input) == d.text {
		r.draft.input = s.input
	}
	s.consumeSubmission(d)
	r.draft.gen = s.gen
}

func (r *acpRuntime) restoreDraft(s *aiState) {
	d := r.draft
	r.draft = nil
	if d.queued != nil || s.steer != nil {
		return
	}
	if s.gen == d.gen && s.input == "" && len(s.attach) == 0 && len(s.queue) == 0 {
		s.input, s.attach = d.input, d.files
		s.gen++
	} else if s.cancel != nil && !s.interrupting {
		// A later question already owns the composer. Keep the unsent
		// original ahead of any entries added during initialization.
		q := &aiQueued{input: d.input, files: d.files, dest: d.dest}
		s.queue = append([]*aiQueued{q}, s.queue...)
	}
}

// beforeACPPrompt runs after initialization, preference negotiation and
// attachment validation. A cancelled or replaced turn must not be sent.
func (a *App) beforeACPPrompt(c *conn, r *acpRuntime) func(context.Context) error {
	s := c.ai
	return func(ctx context.Context) error {
		done := make(chan error, 1)
		a.post(func() {
			if ctx.Err() != nil || a.conns[c.id] != c || c.ai != s || s.acp != r || s.interrupting {
				done <- context.Canceled
				return
			}
			d := r.draft
			if d.queued != nil {
				if len(s.queue) == 0 || s.queue[0] != d.queued || d.dest != c.aiDestination() || !a.consented(c.host.ID) {
					done <- context.Canceled
					return
				}
				s.consumeSubmission(d.aiSubmission)
			}
			r.draft = nil
			a.noteQuestion(c, d.text, d.files)
			s.items = append(s.items, aiItem{kind: "user", text: d.text, files: d.files})
			s.turnStart, s.task = len(s.items), d.text
			s.msgs = nil // The built-in agent no longer holds the whole conversation.
			done <- nil
		})
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Avoid interrupting an active turn for a draft this agent cannot read.
// The process that actually submits it always checks again.
func (r *acpRuntime) checkAttachments(files []*aiAttach) error {
	if r == nil || len(files) == 0 {
		return nil
	}
	select {
	case <-r.ready:
	default: // The agent hasn't answered initialize yet.
		return nil
	}
	if r.session == nil {
		return nil // Startup failed.
	}
	for _, f := range files {
		if err := r.session.CheckAttachment(f.mime); err != nil {
			return acpPromptFailure(err)
		}
	}
	return nil
}

func acpPromptFailure(err error) error {
	var failure *acpFailure
	switch {
	case errors.As(err, &failure):
		return err
	case errors.Is(err, acp.ErrImageUnsupported):
		return &acpFailure{"image", err}
	case errors.Is(err, acp.ErrPDFUnsupported):
		return &acpFailure{"pdf", err}
	default:
		return &acpFailure{"session", err}
	}
}
