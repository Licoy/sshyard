package app

import (
	"errors"
	"reflect"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/ai/policy"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

var errAIStopUnconfirmed = errors.New("ai: could not confirm the previous turn stopped")

type aiSteer struct {
	aiQueued
	gen, turn int
}

type aiQueued struct {
	input string
	files []*aiAttach
	dest  aiDestination
}

type aiDestination struct {
	host, conv, agent, provider, model, effort string
	link                                       int
	inTerm                                     bool
}

func (c *conn) aiDestination() aiDestination {
	s := c.ai
	return aiDestination{host: c.host.ID, conv: s.conv, agent: s.agent, provider: s.provider,
		model: s.model, effort: s.effort, link: s.link, inTerm: s.inTerm}
}

func (a *App) checkAIDraft(c *conn) bool {
	s := c.ai
	if a.conns[c.id] != c || s.sendBlocked() || a.unlistedModel(c) != nil ||
		(strings.TrimSpace(s.input) == "" && len(s.attach) == 0) {
		return false
	}
	if err := s.acp.checkAttachments(s.attach); err != nil {
		a.toast(func(m locales.Messages) ui.Toast {
			return ui.Toast{Title: aiErrLine(m, aiErrText(err)), Type: "error"}
		})
		return false
	}
	return true
}

func (c *conn) snapshotAIDraft() aiQueued {
	return aiQueued{input: c.ai.input, files: cloneAIAttach(c.ai.attach), dest: c.aiDestination()}
}

// steerAI submits the composer's current draft when a turn is still running.
// The next turn starts from onAIDone, after the old runner has cleaned up.
func (a *App) steerAI(c *conn) {
	s := c.ai
	if !s.running || !a.checkAIDraft(c) {
		return
	}
	s.toEnd()
	a.clearAIQueue(c) // The new instruction supersedes the pending ones too.
	s.steer = &aiSteer{aiQueued: c.snapshotAIDraft(), gen: s.gen, turn: s.turn}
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
	a.clearAIQueue(c)
}

func (a *App) clearAIQueue(c *conn) {
	n := len(c.ai.queue)
	c.ai.queue = nil
	if n > 0 && !a.closing {
		a.toast(func(m locales.Messages) ui.Toast {
			return ui.Toast{Title: m.AiQueueCleared(strconv.Itoa(n))}
		})
	}
}

func (a *App) discardStaleAIQueue(c *conn) {
	if q := c.ai.queue; len(q) > 0 && (q[0].dest != c.aiDestination() || !a.consented(c.host.ID)) {
		a.clearAIQueue(c)
	}
}

const maxAIQueue = 16

func aiAttachmentBytes(files []*aiAttach) int {
	total := 0
	for _, f := range files {
		total += len(f.data)
		if f.bmp != nil {
			w, h := f.bmp.Size()
			total += w * h * 4
		}
	}
	return total
}

// Reserve room for an unsent ACP question until the agent accepts it.
// If startup fails it must precede the questions queued during startup.
func (s *aiState) queueFull() bool {
	n, total := len(s.queue), aiAttachmentBytes(s.attach)
	if r := s.acp; r != nil && r.draft != nil && r.draft.queued == nil {
		n++
		total += aiAttachmentBytes(r.draft.files)
	}
	for _, q := range s.queue {
		total += aiAttachmentBytes(q.files)
	}
	return n >= maxAIQueue || total > maxAttachTotal
}

// queueAI holds the composer's draft for the next turn. Attachments are
// checked now so an unsupported file stays in the draft with its error.
func (a *App) queueAI(c *conn) {
	s := c.ai
	if (!s.running && len(s.queue) == 0) || !a.checkAIDraft(c) {
		return
	}
	if s.queueFull() {
		a.toast(func(m locales.Messages) ui.Toast {
			return ui.Toast{Title: m.AiQueueLimit(strconv.Itoa(maxAIQueue), humanSize(maxAttachTotal)), Type: "error"}
		})
		return
	}
	q := c.snapshotAIDraft()
	s.queue = append(s.queue, &q)
	s.input, s.attach = "", nil
	s.gen++
	s.attachGen++
	a.invalidate()
}

type aiSubmission struct {
	text   string
	files  []*aiAttach
	queued *aiQueued
}

func (s *aiState) dropQueuedAI() {
	s.queue[0] = nil
	s.queue = s.queue[1:]
}

func (s *aiState) consumeSubmission(d aiSubmission) {
	if d.queued != nil {
		s.dropQueuedAI()
		return
	}
	s.input, s.attach = "", nil
	s.gen++
}

// A pending turn keeps its own Continue/Retry action. A startup, save or
// non-retryable failure can instead be resumed from the queue itself.
func (s *aiState) queueReady() bool {
	n := len(s.items)
	return len(s.queue) > 0 && !s.running && !s.paused && !s.sendBlocked() &&
		(n == 0 || !s.items[n-1].retry)
}

func (a *App) sendQueuedAI(c *conn) {
	s := c.ai
	if !s.queueReady() || a.conns[c.id] != c {
		return
	}
	a.refreshMode(c)
	a.discardStaleAIQueue(c)
	if len(s.queue) == 0 || a.unlistedModel(c) != nil || !a.unlocked() && a.aiNeedsSecrets(c) {
		return
	}
	q := s.queue[0]
	a.submitAI(c, aiSubmission{text: strings.TrimSpace(q.input), files: q.files, queued: q})
}

func (a *App) resumeAIQueue(c *conn) {
	if !c.ai.queueReady() || a.conns[c.id] != c {
		return
	}
	if !a.unlocked() && a.aiNeedsSecrets(c) {
		q := c.ai.queue[0]
		a.withAISecrets(c, func() {
			if len(c.ai.queue) > 0 && c.ai.queue[0] == q {
				a.resumeAIQueue(c)
			}
		})
		return
	}
	if a.saveChat(c) == nil {
		a.sendQueuedAI(c)
	}
}

func (st *aiSteer) matches(c *conn) bool {
	s := c.ai
	return st != nil && st.gen == s.gen && st.turn == s.turn && st.dest == c.aiDestination() &&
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
