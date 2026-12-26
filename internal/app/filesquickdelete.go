package app

import (
	"context"
	"errors"

	"io/fs"
	"slices"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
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
// q can be chosen; do runs as the user confirms.
func quickDeleteSheet(open *bool, q *quickDeleteAsk, msg string, m locales.Messages, do func()) {
	tok := currentTokens()
	modal(open, func(panel ui.Element) {
		sheet(panel, tok)
		ui.Column().Style(style.Gap(theme.Space(3)), style.Width(theme.Space(100))).Children(func() {
			ui.Row().Style(style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
				softTile(icons.Delete, tok.Danger, theme.Space(8))
				ui.Text(m.DeleteItem()).Style(style.FontSize(theme.Title3), style.FontWeight(600), style.Shrink(1))
			})
			ui.Text(msg)
			formCheckbox(&q.on, m.QuickDeleteOption())
			show(func() bool { return q.on }, func() {
				ui.Text(m.QuickDeleteNote()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
				formCheckbox(&q.detailed, m.QuickDeleteProgress())
				show(func() bool { return q.detailed }, func() {
					ui.Text(m.QuickDeleteHint()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
				})
			})
			ui.Row().Style(style.Gap(theme.Space(2))).Children(func() {
				ui.Spacer()
				pill(m.Cancel(), false, false, false, func() {
					*open = false
				})
				// Enter deletes, as in the dialog without the choice.
				pill(m.Delete(), false, true, false, func() {
					*open = false
					do()
				}).AutoFocus()
			})
		})
	})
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

func (p *quickDeleteProgress) view(tok theme.Tokens, m locales.Messages) {
	col := tok.Accent
	ui.Row().Key("deleting").Style(style.Width(style.Fill), style.Padding(theme.Space(2)), style.Gap(theme.Space(2)), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Background(col.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(col.Alpha(0.22))).Children(func() {
		ui.Icon(icons.Delete.SVG).Style(style.Width(theme.Space(4)), style.Height(theme.Space(4)), style.TextColor(col))
		text := func() string {
			text := m.QuickDeleting()
			if p.detailed && p.total == 0 {
				text = m.QuickDeleteCounting()
			}
			return text
		}
		ui.Text(val(text)).Style(style.FontSize(theme.Footnote), style.Shrink(1))
		show(func() bool { return p.total > 0 }, func() {
			percent := func() int64 { return min(int64(99), p.done*100/p.total) }
			ui.ProgressBar(val(func() float64 { return float64(percent()) / 100 })).Style(style.Grow(1))
			{
				type made struct {
					a int64
					b int64
					c int64
				}
				anew(func() made { return made{percent(), p.done, p.total} }, func(v made) {
					ui.Textf("%d%% (%d / %d)", percent(), p.done, p.total).Style(style.FontSize(theme.Caption))
				})
			}
		})
	})
}
