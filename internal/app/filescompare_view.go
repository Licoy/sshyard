package app

import (
	"slices"
	"strconv"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func compareCategory(m locales.Messages, kind sftpsvc.DiffKind) string {
	switch kind {
	case compareAll:
		return m.CompareAll()
	case compareDifferent:
		return m.CompareDifferent()
	case sftpsvc.DiffLeftOnly:
		return m.CompareLocalOnly()
	case sftpsvc.DiffRightOnly:
		return m.CompareRemoteOnly()
	case sftpsvc.DiffLeftNewer:
		return m.CompareLocalNewer()
	case sftpsvc.DiffRightNewer:
		return m.CompareRemoteNewer()
	case sftpsvc.DiffSame:
		return m.CompareSame()
	case sftpsvc.DiffConflict:
		return m.CompareConflict()
	default:
		return m.CompareBlocked()
	}
}

func compareFilter(ask *compareAsk, m locales.Messages) {
	kinds := [...]sftpsvc.DiffKind{compareDifferent, compareAll, sftpsvc.DiffLeftNewer, sftpsvc.DiffRightNewer,
		sftpsvc.DiffLeftOnly, sftpsvc.DiffRightOnly, sftpsvc.DiffConflict, sftpsvc.DiffBlocked, sftpsvc.DiffSame}
	var current string
	options := make([]string, len(kinds))
	for i, k := range kinds {
		n := len(ask.rows)
		switch k {
		case compareDifferent:
			n -= ask.kinds[sftpsvc.DiffSame]
		case compareAll:
		default:
			n = ask.kinds[k]
		}
		options[i] = compareCategory(m, k) + "  ·  " + strconv.Itoa(n)
	}
	linked(&current, func() string { return options[max(slices.Index(kinds[:], ask.filter), 0)] })
	sel := formSelect(&current, options).Label(val(func() string { return current })).Style(s.Width(theme.Space(68)), s.Shrink(1))
	new(focusHold).apply(ask, sel)
	sel.OnChange(func() {
		if i := slices.Index(options, current); i >= 0 {
			ask.setFilter(kinds[i])
		}
	})
}

func (ask *compareAsk) hasSuggestion(dir sftpsvc.Direction) bool {
	for kind, n := range ask.kinds {
		k := sftpsvc.DiffKind(kind)
		if n > 0 && (ask.filter == compareAll || ask.filter == compareDifferent || ask.filter == k) && suggestedDirection(k) == dir {
			return true
		}
	}
	return false
}

func compareActions(ask *compareAsk, m locales.Messages) {
	ui.Row().Style(s.Gap(theme.Space(2)), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		compareFilter(ask, m)
		ui.Spacer()
		up := func() int { v, _, _ := ask.selectionCounts(); return v }
		down := func() int { _, v, _ := ask.selectionCounts(); return v }
		empty := func() bool { return len(ask.visible) == 0 || up()+down() == 0 }
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.Upload, Label: m.CompareUpload(), Disabled: !ask.hasSuggestion(sftpsvc.Upload)}
		}, func() {
			ask.selectVisible(sftpsvc.Upload)
		})
		liveIconButton(func() IconButton {
			return IconButton{Icon: icons.Download, Label: m.CompareDownload(), Disabled: !ask.hasSuggestion(sftpsvc.Download)}
		}, func() {
			ask.selectVisible(sftpsvc.Download)
		})
		liveIconButton(func() IconButton { return IconButton{Icon: icons.Clear, Label: m.CompareClear(), Disabled: empty()} }, func() {
			ask.clearVisible()
		})
	})
}

func (ask *compareAsk) compareDirections(idx int, m locales.Messages) {
	row := &ask.rows[idx]
	up := func() bool { return row.can(sftpsvc.Upload) }
	down := func() bool { return row.can(sftpsvc.Download) }
	show(func() bool { return !(!up() && !down()) }, func() {
		upload := func() IconButton {
			return IconButton{Icon: icons.Upload, Size: Small, Label: m.Upload(), Disabled: !up(), Active: row.dir == sftpsvc.Upload}
		}
		download := func() IconButton {
			return IconButton{Icon: icons.Download, Size: Small, Label: m.Download(), Disabled: !down(), Active: row.dir == sftpsvc.Download}
		}
		liveIconButton(upload, func() {
			ask.choose(idx, sftpsvc.Upload)
		})
		liveIconButton(download, func() {
			ask.choose(idx, sftpsvc.Download)
		})
	})
}

func (ask *compareAsk) compareFile(idx int, m locales.Messages) {
	row := &ask.rows[idx]
	tok := currentTokens()
	name := func() string { return shownName(row.Rel) }
	box := ui.Row().Style(s.Align(s.Center), s.Width(s.Fill), s.Gap(theme.Space(2)), s.Padding(theme.Space(2), scrollGutter, theme.Space(2), theme.Space(2)), s.Radius(theme.RadiusSmall))
	box.Style(s.Dynamic(val(func() s.Attr {
		if row.selected {
			return s.Of(s.Background(tok.Accent.Alpha(.12)))
		}
		return s.Of()
	})))
	box.Children(func() {
		var selected bool
		linked(&selected, func() bool { return row.selected })
		check := edit(&selected, func(sig *ui.Signal[bool]) ui.Element { return ui.Checkbox(sig, "") }).Label(val(name)).OnChange(func() { ask.setSelected(idx, selected) })
		formDisabled(check, val(func() bool { return !row.can(row.dir) })).Style(s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(theme.Space(1))).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Width(s.Fill), s.Gap(theme.Space(2))).Children(func() {
				ui.Text(val(name)).Style(s.SingleLine(true), s.MinWidth(0), s.Shrink(1), s.Grow(1), s.FontWeight(500)).Tooltip(val(name))
				ui.Text(val(func() string { return compareCategory(m, row.Kind) })).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted))
			})
			show(func() bool { return !(row.Kind == sftpsvc.DiffBlocked) }, func() {
				ui.Row().Style(s.Wrap(true), s.Width(s.Fill), s.Gap(theme.Space(2))).Children(func() {
					rows(func() []string {
						return []string{compareStampText(m.Local(), row.Local), compareStampText(m.Remote(), row.Remote)}
					}, func(_ int, text string) {
						ui.Text(text).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted), s.SingleLine(true)).Tooltip(text)
					})
				})
				show(func() bool {
					return row.selected && (row.Kind == sftpsvc.DiffLeftNewer && row.dir == sftpsvc.Download ||
						row.Kind == sftpsvc.DiffRightNewer && row.dir == sftpsvc.Upload)
				}, func() {
					ui.Text(m.CompareReplaceNewer()).Style(s.FontSize(theme.Footnote), s.TextColor(tok.Danger))
				})
			})
		})
		ask.compareDirections(idx, m)
	})
}

func compareResults(ask *compareAsk, m locales.Messages) {
	tok := currentTokens()
	ui.Row().Style(s.Gap(theme.Space(2)), s.Width(s.Fill), s.Wrap(true)).Children(func() {
		for kind, n := range ask.kinds {
			label := compareCategory(m, sftpsvc.DiffKind(kind))
			ui.Text(label+" "+strconv.Itoa(n)).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted))
		}
	})
	compareActions(ask, m)
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Radius(theme.RadiusCard), s.Background(tok.Fill)).Children(func() {
		show(func() bool { return len(ask.visible) == 0 }, func() {
			ui.Column().Style(s.Align(s.Center), s.Justify(s.Center), s.Grow(1)).Children(func() {
				ui.Text(m.CompareEmpty()).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted))
			})
		}, func() {
			on(func() int { return ask.shown }, func(int) {
				ui.List(val(func() []int { return ask.visible }), func(i int) int { return i }, func(i int, _ ui.ListRow) {
					ask.compareFile(i, m)
				}).Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Label(m.CompareDirs())
			})
		})
	})
	up := func() int { v, _, _ := ask.selectionCounts(); return v }
	down := func() int { _, v, _ := ask.selectionCounts(); return v }
	reverse := func() int { _, _, v := ask.selectionCounts(); return v }
	ui.Row().Style(s.Gap(theme.Space(2)), s.Width(s.Fill), s.Wrap(true)).Children(func() {
		ui.Text(val(func() string { return m.CompareSummary(strconv.Itoa(up()), strconv.Itoa(down())) })).Style(s.FontWeight(500))
		show(func() bool { return reverse() > 0 }, func() {
			ui.Text(val(func() string { return m.CompareReverse(strconv.Itoa(reverse())) })).Style(s.TextColor(tok.Danger), s.FontWeight(600))
		})
	})
}

func (a *App) compareView(cn *conn, m locales.Messages) {
	c := ui.Current()
	anew(func() *compareAsk { return cn.fs.compare }, func(ask *compareAsk) {
		if ask == nil {
			return
		}
		tok := currentTokens()
		w := func() float32 { return c.Size().Get().Width }
		h := func() float32 { return c.Size().Get().Height }
		stickyModal(&ask.open, func(panel ui.Element) {
			sheet(panel, tok)
			body := ui.Column().Style(s.Gap(theme.Space(2)), s.Dynamic(val(func() s.Attr { return s.Width(min(float32(840), w()-theme.Space(24))) })))
			body.Style(s.Dynamic(val(func() s.Attr {
				if !ask.busy {
					return s.Of(s.Height(min(float32(680), h()-theme.Space(24))))
				}
				return s.Of()
			})))
			body.Children(func() {
				sheetTitle(m.CompareDirs())
				rows(func() []string {
					return []string{m.Local() + "  " + shownName(ask.local), m.Remote() + "  " + shownName(ask.remote)}
				}, func(_ int, text string) {
					ui.Text(text).Style(s.FontSize(theme.Footnote), s.SingleLine(true), s.Width(s.Fill)).Tooltip(text)
				})
				show(func() bool { return ask.busy }, func() {
					progress := func() string {
						progress := m.ComparingDirs()
						if ask.preparing {
							progress = m.PlanningUpload()
						}
						return progress
					}
					ui.Text(val(progress)).Style(s.TextColor(tok.TextMuted))
				}, func() {
					ui.Text(m.CompareHint()).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted))
					compareResults(ask, m)
				})
				ui.Row().Style(s.Gap(theme.Space(2)), s.Width(s.Fill)).Children(func() {
					ui.Spacer()
					pill(m.Cancel(), false, false, false, func() {
						ask.open = false
					})
					show(func() bool { return !ask.busy }, func() {
						up := func() int { v, _, _ := ask.selectionCounts(); return v }
						down := func() int { _, v, _ := ask.selectionCounts(); return v }
						pill(m.CompareTransfer(), true, false, func() bool { return up()+down() == 0 }, func() {
							a.confirmCompare(cn)
						})
					})
				})
			})
		})
		when(func() bool { return !ask.open && cn.fs.compare == ask }, func() {
			cn.fs.cancelCompare()
		})
	})
}
