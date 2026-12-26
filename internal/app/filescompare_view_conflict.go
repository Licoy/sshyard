package app

import (
	"path"
	"path/filepath"
	"strconv"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Show exact bytes: two files of different sizes may round to the same KB.
func compareStampText(label string, stamp sftpsvc.Stamp) string {
	if !stamp.Exists {
		return label + "  —"
	}
	when := "—"
	if !stamp.ModTime.IsZero() {
		when = stamp.ModTime.Local().Format("2006-01-02 15:04:05")
	}
	return label + "  " + strconv.FormatInt(stamp.Size, 10) + " B  ·  " + when
}

func conflictDetails(ask *conflictAsk, m locales.Messages) {
	it := func() sftpsvc.Item { return ask.items[ask.at] }
	where := func() string {
		where := path.Dir(it().Dst)
		if ask.dir == sftpsvc.Download {
			where = filepath.Dir(it().Dst)
		}
		return where
	}
	ui.Text(val(func() string { return m.ConflictMessage(shownName(it().Rel), shownName(where())) }))
	tok := currentTokens()
	ui.Column().Style(s.Padding(theme.Space(3)), s.Gap(theme.Space(1)), s.Width(s.Fill), s.Background(tok.Fill), s.Radius(theme.RadiusCard)).Children(func() {
		status := func() string {
			status := m.CompareConflict()
			switch sftpsvc.CompareStamps(it().Source, it().Target) {
			case sftpsvc.DiffLeftNewer:
				status = m.CompareSourceNewer()
			case sftpsvc.DiffRightNewer:
				status = m.CompareTargetNewer()
			case sftpsvc.DiffSame:
				status = m.CompareSame()
			}
			return status
		}
		ui.Text(val(status)).Style(s.FontWeight(600))
		ui.Text(val(func() string { return compareStampText(m.CompareSource(), it().Source) })).Style(s.FontSize(theme.Footnote))
		ui.Text(val(func() string { return compareStampText(m.CompareTarget(), it().Target) })).Style(s.FontSize(theme.Footnote))
	})
	show(func() bool { return ask.smart }, func() {
		ui.Text(m.CompareManual()).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted))
	}, func() {
		show(func() bool {
			n := ask.left()
			return n > 1
		}, func() {
			n := func() int { return ask.left() }
			anew(func() string { return m.ApplyToAll(strconv.Itoa(n() - 1)) }, func(v string) {
				formCheckbox(&ask.all, v)
			})
		})
	})
}

func (a *App) conflictView(cn *conn, m locales.Messages) {
	c := ui.Current()
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		anew(func() *conflictAsk { return fs.conflict }, func(ask *conflictAsk) {
			when(func() bool { return ask != nil && ask.at >= len(ask.items) }, func() { fs.conflict = nil })
			show(func() bool { return ask != nil && ask.at < len(ask.items) }, func() {
				tok := currentTokens()
				w := func() float32 { return c.Size().Get().Width }
				h := func() float32 { return c.Size().Get().Height }
				modal(&fs.conflictOpen, func(panel ui.Element) {
					sheet(panel, tok)
					ui.Column().Style(s.Gap(theme.Space(3)), s.Dynamic(val(func() s.Attr { return s.Width(min(float32(600), w()-theme.Space(24))) }))).Children(func() {
						ui.Row().Style(s.Gap(theme.Space(2)), s.Align(s.Center)).Children(func() {
							softTile(icons.Warning, tok.Warning, 30)
							ui.Text(m.ConflictTitle()).Style(s.FontSize(theme.Title3), s.FontWeight(600))
						})
						gutterScroll(ui.ScrollView().Style(s.Dynamic(val(func() s.Attr { return s.MaxHeight(max(float32(80), h()-theme.Space(60))) })))).Children(func() {
							ui.Column().Style(s.Gap(theme.Space(3)), s.Width(s.Fill)).Children(func() {
								conflictDetails(ask, m)
							})
						})
						a.conflictActions(cn, m)
					})
				})
				when(func() bool { return !fs.conflictOpen && fs.conflict == ask }, func() {
					fs.conflict = nil
					fs.clearPlanSkips(ask)
				})
			})
		})
	})
}

func (a *App) conflictActions(cn *conn, m locales.Messages) {
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		anew(func() *conflictAsk { return fs.conflict }, func(ask *conflictAsk) {
			// An answer can advance past the last item while building this row.
			smart := func() bool { return ask.canUseOlder() }
			canStart := func() bool { return smart() || (ask.all && ask.left() > 1) }
			ui.Row().Style(s.Gap(theme.Space(2)), s.Width(s.Fill), s.Wrap(true)).Children(func() {
				pill(m.Cancel(), false, false, false, func() {
					fs.conflictOpen = false
				})
				ui.Spacer()
				pill(m.Skip(), false, false, false, func() {
					a.answerConflict(cn, ask, resSkip)
				})
				pill(m.KeepBoth(), false, false, false, func() {
					a.answerConflict(cn, ask, resRename)
				})
				show(func() bool { return ask.dir != sftpsvc.Relay && !ask.smart }, func() {
					pill(m.OverwriteOlder(), false, false, func() bool { return !canStart() }, func() {
						if smart() {
							a.answerConflict(cn, ask, resOlder)
						} else {
							ask.startOlder()
						}
					})
				})
				pill(m.Overwrite(), true, false, false, func() {
					a.answerConflict(cn, ask, resOverwrite)
				})
			})
		})
	})
}
