package app

import (
	"context"
	"github.com/Licoy/sshyard/internal/assets"
	"slices"

	"strings"

	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// challengeAsk is a round of a server's keyboard-interactive login
// questions (a one-time password, a code sent by text message) waiting
// for the user. The answers are typed into it and handed to the login,
// never kept anywhere else: not in a.typed, the store or a log.
type challengeAsk struct {
	// seq keys its fields apart from an earlier round's, whose typing
	// they must not show
	seq     int
	conn    *conn
	ch      session.Challenge
	answers []string
	// ctx ends when the login stops waiting: the pane closed, the
	// handshake failed, or the user took too long.
	ctx   context.Context
	reply chan challengeReply
}

type challengeReply struct {
	answers []string
	err     error
}

// challengeAsker asks the login questions servers put to c's connection
// in a sheet; nil, failing such logins, for a connection no one watches:
// none (MCP), or one started unattended.
func (a *App) challengeAsker(c *conn) session.Ask {
	if c == nil || c.unattended {
		return nil
	}
	return func(ctx context.Context, ch session.Challenge) ([]string, error) {
		r := &challengeAsk{conn: c, ch: ch, answers: make([]string, len(ch.Questions)), ctx: ctx, reply: make(chan challengeReply, 1)}
		a.post(func() { a.showChallenge(r) })
		select {
		case rep := <-r.reply:
			return rep.answers, rep.err
		case <-ctx.Done():
			a.post(func() { a.dropChallenge(r) })
			return nil, ctx.Err()
		}
	}
}

// showChallenge opens the sheet for r, on the UI thread, unless no one
// can answer it: its pane closed, or was restored at launch and not
// connected by the user since.
func (a *App) showChallenge(r *challengeAsk) {
	switch {
	case r.ctx.Err() != nil:
		return
	case r.conn.id != 0 && a.conns[r.conn.id] != r.conn:
		r.reply <- challengeReply{err: session.ErrChallengeCanceled}
		return
	case r.conn.restoredQuiet:
		r.reply <- challengeReply{err: session.ErrChallengeUnattended}
		return
	}
	a.challengeSeq++
	r.seq = a.challengeSeq
	a.challenges = append(a.challenges, r)
	a.challenging = true
	a.invalidate()
}

// answerChallenge hands the answers typed in r to its login, or, with
// cancel, fails the login as canceled, and closes r's sheet.
func (a *App) answerChallenge(r *challengeAsk, cancel bool) {
	if !a.removeChallenge(r) {
		return
	}
	rep := challengeReply{answers: slices.Clone(r.answers)}
	if cancel {
		rep = challengeReply{err: session.ErrChallengeCanceled}
	}
	clear(r.answers)
	r.reply <- rep
}

// dropChallenge closes r's sheet, the login no longer waiting for it.
func (a *App) dropChallenge(r *challengeAsk) {
	if a.removeChallenge(r) {
		clear(r.answers)
	}
}

// removeChallenge takes r out of the sheet's queue; false when it was not
// in it.
func (a *App) removeChallenge(r *challengeAsk) bool {
	i := slices.Index(a.challenges, r)
	if i < 0 {
		return false
	}
	a.challenges = slices.Delete(a.challenges, i, i+1)
	a.challenging = len(a.challenges) > 0
	a.invalidate()
	return true
}

// challengeView is the sheet asking the first round of login questions
// waiting: who asks, what the server says, and a field for each
// question, hidden unless the server lets its answer show.
func (a *App) challengeView(m locales.Messages) {
	show(func() bool { return !(len(a.challenges) == 0) }, func() {
		anew(func() *challengeAsk { return a.challenges[0] }, func(r *challengeAsk) {
			when(func() bool { return r.ctx.Err() != nil }, func() { a.dropChallenge(r) })
			when(func() bool { return !a.challenging }, func() { a.answerChallenge(r, true) })
			tok := currentTokens()
			target := r.ch.Hop
			if r.ch.User != "" {
				target = r.ch.User + "@" + target
			}
			submit := func() { a.answerChallenge(r, false) }
			stickyModal(&a.challenging, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Gap(14), style.Width(400)).Children(func() {
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						anewValue(func() assets.Host { return a.liveHost(r.conn.host) }, func(v assets.Host) {
							hostAvatar(tok, v, 36)
						})
						ui.Text(val(func() string { return m.ChallengeTitle(a.pv(target)) })).Style(style.FontSize(theme.Title3), style.FontWeight(600), style.Shrink(1))
					})
					if s := strings.TrimSpace(r.ch.Name); s != "" {
						ui.Text(s).Style(style.FontSize(theme.Footnote), style.FontWeight(600))
					}
					if s := strings.TrimSpace(r.ch.Instruction); s != "" {
						ui.Text(s).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
					}
					ins := make([]ui.Element, len(r.ch.Questions))
					for i, q := range r.ch.Questions {
						q = strings.TrimSpace(q)
						ui.Column().Style(style.Gap(6), style.Width(style.Fill)).Children(func() {
							ui.Text(q).Style(style.FontSize(theme.Footnote))
							in := formTextInput(&r.answers[i]).OnSubmit(func() {
								if i+1 < len(ins) {
									ins[i+1].Focus()
								} else {
									submit()
								}
							})
							if i >= len(r.ch.Echo) || !r.ch.Echo[i] {
								in.Password(true)
							}
							ins[i] = in.Label(m.ChallengeAnswer(q)).Style(style.Width(style.Fill))
							if i == 0 {
								ins[i].AutoFocus()
								a.challengeHold.apply(r, ins[i])
							}
						})
					}
					ui.Text(m.ChallengeHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
					ui.Row().Style(style.Gap(8), style.Margin(4, 0, 0, 0)).Children(func() {
						ui.Spacer()
						pill(m.Cancel(), false, false, false, func() { a.challenging = false })
						pill(m.ChallengeSubmit(), true, false, false, submit)
					})
				})
			})
		})
	})
}
