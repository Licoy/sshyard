package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

// quickDeleteAsk is deleting entries on the server itself rather than one
// request each over SFTP, which the delete dialog offers. It keeps the
// connection and the folder the entries were chosen on, so that a dialog
// left open never acts on another host or folder.
type quickDeleteAsk struct {
	client                    *sftpsvc.Client
	ssh                       *ssh.Client
	connects                  int
	hostID, target, dir, home string
	entries                   []sftpsvc.Entry
	// on is the user's choice, off as the dialog opens; detailed counts
	// the entries first, to show a percentage.
	on, detailed bool
}

func (a *App) canQuickDelete(cn *conn) bool {
	r := &cn.fs.remote
	if cn.ed != nil || cn.dockerTarget != nil || cn.s == nil || r.client == nil || r.client.Sudo() || !cn.host.SSH() || cn.host.SFTPSudo {
		return false
	}
	if cn.fs.working != nil || cn.host.ID != "" && a.liveHost(cn.host).SFTPSudo {
		return false
	}
	st := cn.s.Status()
	return st.State == session.Connected && st.Connects == r.connects && cn.s.Client() != nil
}

// quickDeleteFor is the quick delete of entries of the server's folder
// shown, nil where only the ordinary one works.
func (a *App) quickDeleteFor(cn *conn, entries []sftpsvc.Entry) *quickDeleteAsk {
	r := &cn.fs.remote
	if !a.canQuickDelete(cn) || sftpsvc.CheckQuickDelete(r.dir, r.home, entries) != nil {
		return nil
	}
	return &quickDeleteAsk{client: r.client, ssh: cn.s.Client(), connects: r.connects, hostID: cn.host.ID,
		target: cn.host.Target(), dir: r.dir, home: r.home, entries: entries}
}

func (q *quickDeleteAsk) current(a *App, cn *conn) bool {
	r := &cn.fs.remote
	return a.conns[cn.id] == cn && a.canQuickDelete(cn) &&
		q.client == r.client && q.ssh == cn.s.Client() && q.connects == r.connects &&
		q.hostID == cn.host.ID && q.target == cn.host.Target() && q.dir == r.dir && q.home == r.home &&
		slices.Equal(q.entries, r.picked())
}

// quickDeleteSheet is the delete dialog asking msg where the quick delete
// q can be chosen; it returns whether the user confirmed.
func quickDeleteSheet(c *ui.Context, open *bool, q *quickDeleteAsk, msg string, m locales.Messages) bool {
	tok, confirmed := currentTokens(c), false
	sheet(ui.Modal(c.Key("del"), open, func() {
		ui.Column(c).Gap(theme.Space(3)).Width(theme.Space(100)).Children(func() {
			ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
				softTile(c, icons.Delete, tok.Danger, theme.Space(8))
				ui.Text(c, m.DeleteItem()).FontSize(theme.Title3).FontWeight(600).Shrink(1)
			})
			ui.Text(c, msg).Wrap()
			formCheckbox(c.Key("quick"), &q.on, m.QuickDeleteOption())
			if q.on {
				ui.Text(c, m.QuickDeleteNote()).FontSize(theme.Footnote).TextColor(tok.TextMuted).Wrap()
				formCheckbox(c.Key("progress"), &q.detailed, m.QuickDeleteProgress())
				if q.detailed {
					ui.Text(c, m.QuickDeleteHint()).FontSize(theme.Footnote).TextColor(tok.TextMuted).Wrap()
				}
			}
			ui.Row(c).Gap(theme.Space(2)).Children(func() {
				ui.Spacer(c)
				if pill(c, m.Cancel(), false, false, false) {
					*open = false
				}
				// Enter deletes, as in the dialog without the choice.
				del, clicked := pillEl(c, m.Delete(), false, true, false)
				del.AutoFocus()
				if clicked {
					confirmed, *open = true, false
				}
			})
		})
	}), tok)
	return confirmed
}

// startQuickDelete runs the quick delete q the user confirmed, once: it is
// neither retried nor canceled, which could leave the server deleting.
func (a *App) startQuickDelete(cn *conn, q *quickDeleteAsk, m locales.Messages) {
	if !q.current(a, cn) {
		a.filesErr(cn, true, errors.New(m.QuickDeleteChanged()))
		return
	}
	fs := cn.fs
	ctx, cancel := context.WithCancel(context.Background())
	progress := &quickDeleteProgress{detailed: q.detailed}
	w := &fileWork{remote: true, deletion: progress, cancel: cancel}
	fs.working, fs.archiveResult = w, nil
	a.filesErr(cn, true, nil)
	var report func(int64, int64)
	if q.detailed {
		report = func(done, total int64) {
			a.post(func() {
				if fs.working == w {
					progress.done, progress.total = done, total
				}
			})
		}
	}
	go func() {
		defer cancel()
		err := q.client.QuickDelete(ctx, q.dir, q.home, q.entries, report)
		a.post(func() {
			if fs.working != w {
				return
			}
			fs.working = nil
			if a.conns[cn.id] != cn || cn.fs != fs {
				return
			}
			r := &fs.remote
			if r.client != q.client || cn.s.Client() != q.ssh || r.connects != q.connects {
				a.toast(func(m locales.Messages) ui.Toast { return ui.Toast{Title: m.QuickDeleteUnknown(), Type: "error"} })
				return
			}
			if err != nil {
				a.filesErr(cn, true, errors.New(a.pv(quickDeleteError(m, err))))
			} else {
				a.toast(func(m locales.Messages) ui.Toast {
					label := m.QuickDeleteDone()
					if q.detailed {
						label += " · 100%"
					}
					return ui.Toast{Title: label, Type: "success"}
				})
			}
			// Of a folder left meanwhile only the listings kept go: the
			// user stays where they went.
			r.forget(q.dir, true)
			if r.dir == q.dir {
				a.listAgain(cn, true)
			}
		})
	}()
}

func quickDeleteError(m locales.Messages, err error) string {
	switch {
	case errors.Is(err, sftpsvc.ErrUnsafePath):
		if p, ok := errors.AsType[*fs.PathError](err); ok {
			return m.QuickDeleteProtected(shownName(p.Path))
		}
		return m.QuickDeleteChanged()
	case errors.Is(err, sftpsvc.ErrQuickDeleteChanged):
		return m.QuickDeleteChanged()
	case errors.Is(err, sftpsvc.ErrQuickDeleteUnknown):
		return m.QuickDeleteUnknown()
	case errors.Is(err, sftpsvc.ErrQuickDeleteUnavailable):
		return m.QuickDeleteUnavailable()
	default:
		return m.QuickDeleteFailed(shownName(err.Error()))
	}
}

type quickDeleteProgress struct {
	detailed    bool
	done, total int64
}

func (p *quickDeleteProgress) view(c *ui.Context, tok theme.Tokens, m locales.Messages) {
	col := tok.Accent
	ui.Row(c.Key("deleting")).FillWidth().Padding(theme.Space(2)).Gap(theme.Space(2)).AlignItems(ui.Center).
		Radius(theme.RadiusControl).Background(col.Alpha(0.12)).Border(1, col.Alpha(0.22)).Children(func() {
		ui.Icon(c, icons.Delete.SVG).Size(theme.Space(4), theme.Space(4)).TextColor(col)
		text := m.QuickDeleting()
		if p.detailed && p.total == 0 {
			text = m.QuickDeleteCounting()
		}
		ui.Text(c, text).FontSize(theme.Footnote).Shrink(1)
		if p.total > 0 {
			percent := min(int64(99), p.done*100/p.total)
			ui.Progress(c, float64(percent)/100).Grow(1)
			ui.Text(c, fmt.Sprintf("%d%% (%d / %d)", percent, p.done, p.total)).FontSize(theme.Caption)
		}
	})
}
