package app

import (
	"errors"
	"reflect"
	"strings"

	"github.com/Licoy/sshyard/internal/ai/policy"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

var errAIStopUnconfirmed = errors.New("ai: could not confirm the previous turn stopped")

type aiSteer struct {
	input                        string
	files                        []*aiAttach
	gen, turn, link              int
	conv, agent, provider, model string
	effort                       string
}

// steerAI submits the composer's current draft when a turn is still running.
// The next turn starts from onAIDone, after the old runner has cleaned up.
func (a *App) steerAI(c *conn) {
	s := c.ai
	if a.conns[c.id] != c || !s.running || s.cancel == nil || s.interrupting ||
		(strings.TrimSpace(s.input) == "" && len(s.attach) == 0) {
		return
	}
	s.steer = &aiSteer{input: s.input, files: cloneAIAttach(s.attach), gen: s.gen, turn: s.turn, link: s.link,
		conv: s.conv, agent: s.agent, provider: s.provider, model: s.model, effort: s.effort}
	s.interrupting = true
	s.attachGen++
	s.cancel()
	a.answerAI(c, policy.Cancelled)
}

func (a *App) revokeAISteer(c *conn) {
	if c.ai.steer != nil {
		c.ai.steer = nil
		c.ai.gen++
	}
	c.ai.queue = nil
}

// aiQueued is a draft held while the pane's current turn runs. Once that
// turn ends it is sent in the order it was queued, unless the pane's
// choices or linked terminal changed meanwhile.
type aiQueued struct {
	input                  string
	files                  []*aiAttach
	link                   int
	agent, provider, model string
	effort                 string
}

// queueAI holds the composer's draft for the next turn. Attachments are
// checked now so an unsupported file stays in the draft with its error.
func (a *App) queueAI(c *conn) {
	s := c.ai
	if a.conns[c.id] != c || !s.running || s.cancel == nil || s.interrupting ||
		(strings.TrimSpace(s.input) == "" && len(s.attach) == 0) {
		return
	}
	if err := s.acp.checkAttachments(s.attach); err != nil {
		a.toast(func(m locales.Messages) ui.Toast {
			return ui.Toast{Title: aiErrLine(m, aiErrText(err)), Type: "error"}
		})
		return
	}
	s.queue = append(s.queue, aiQueued{input: s.input, files: cloneAIAttach(s.attach), link: s.link,
		agent: s.agent, provider: s.provider, model: s.model, effort: s.effort})
	s.input, s.attach = "", nil
	s.gen++
	s.attachGen++
	a.invalidate()
}

// nextQueue pops the first message still belonging to this pane's choices.
// Stale entries are dropped when the agent, model, thinking level or linked
// terminal changed after they were queued. The conversation ID is not part
// of the match: the first question creates it after earlier entries were
// queued.
func (s *aiState) nextQueue() (aiQueued, bool) {
	for len(s.queue) > 0 {
		q := s.queue[0]
		s.queue = s.queue[1:]
		if q.matches(s) {
			return q, true
		}
	}
	s.queue = nil
	return aiQueued{}, false
}

func (q *aiQueued) matches(s *aiState) bool {
	return q.link == s.link && q.agent == s.agent && q.provider == s.provider &&
		q.model == s.model && q.effort == s.effort
}

func (st *aiSteer) matches(c *conn) bool {
	s := c.ai
	return st != nil && st.gen == s.gen && st.turn == s.turn && st.link == s.link && st.conv == s.conv &&
		st.agent == s.agent && st.provider == s.provider && st.model == s.model && st.effort == s.effort &&
		st.input == s.input && reflect.DeepEqual(st.files, s.attach)
}

func (s *aiState) appendOutput(kind, text string) {
	s.items = appendAIChunk(s.items, s.turnStart, aiItem{kind: kind, text: text, hidden: s.interrupting})
}

// finishInterruption removes the unfinished reply, or reveals held output if
// the model had already completed naturally when the draft was submitted.
func (s *aiState) finishInterruption(discard bool) {
	s.interrupting = false
	old := s.items[s.turnStart:]
	items := old[:0]
	for _, it := range old {
		if discard {
			var keep bool
			it, keep = interruptedAIItem(it)
			if !keep {
				continue
			}
		}
		if it.hidden {
			items = appendChunk(items, it.kind, it.text)
			continue
		}
		items = append(items, it)
	}
	clear(old[len(items):])
	s.items = s.items[:s.turnStart+len(items)]
	if discard {
		s.items = append(s.items, aiItem{kind: "interrupted"})
	}
}

func interruptedAIItem(it aiItem) (aiItem, bool) {
	if it.kind == "tool" && it.tool.Phase != "done" {
		it.tool.Phase, it.tool.Status, it.tool.Exit = "done", "cancel", -1
	}
	return it, it.kind != "text" && it.kind != "think"
}
