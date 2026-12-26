package app

import (
	"errors"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type snippetState struct {
	query, group, selected, err string
	// grouped filters the list by group, "" being the default group.
	grouped           bool
	form              *snippetForm
	showing, deleting bool
	deleteID          string
	hold              focusHold
	// inline shows each entry's actions as buttons, the rows being wide
	// enough for them (rowActionsFit); else a More menu holds them.
	inline bool
	// vars is the sheet asking for a body's variables before it is sent.
	vars        *snippetVarForm
	varsShowing bool
	varsHold    focusHold
}

// rowButton is a Small IconButton's width with the gap before it;
// rowTextMin the room a list row keeps for its text beside its actions,
// chosen so a panel's rows show alike with or without the scroll gutter.
const (
	rowButton  = 24 + 2
	rowTextMin = 232
)

// rowActionsFit reports whether a row w wide, of which fixed goes to its
// padding and tile, keeps rowTextMin for its text beside n buttons. A
// row not yet measured does not.
func rowActionsFit(w, fixed float32, n int) bool {
	return w > 0 && w-fixed-float32(n)*rowButton >= rowTextMin
}

// snippetHit is an entry the search matches, with its body as read.
type snippetHit struct {
	n    assets.Snippet
	body string
	err  error
}

func (a *App) snippetTarget() *conn {
	cn := a.focused()
	if cn == nil || cn.kind != layout.Terminal || cn.tv == nil || cn.s == nil || cn.s.Status().State != session.Connected {
		return nil
	}
	return cn
}

// snippetsHead is what the snippets pane's header holds after its name,
// how many there are, and its action, adding one.
func (a *App) snippetsHead(m locales.Messages, tok theme.Tokens) (lead func(), acts []barAction) {
	lead = func() {
		show(func() bool {
			n := len(a.store.Snippets())
			return n > 0
		}, func() {
			n := func() int { return len(a.store.Snippets()) }
			ui.Text(val(func() string { return strconv.Itoa(n()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.NoShrink(true))
		})
	}
	return lead, []barAction{{Key: "snippet:new", Button: IconButton{Icon: icons.Add, Label: m.SnippetNew(), Size: Tiny},
		Do: func() { a.openSnippet(m, assets.Snippet{Group: a.snippets.group}, false) }}}
}

// snippetsPanel is the snippets pane under its header: the search and
// the groups over the list, in sections by group, and at the foot the
// terminal they go to.
func (a *App) snippetsPanel(m locales.Messages, tok theme.Tokens) {
	all := func() []assets.Snippet { return a.store.Snippets() }
	ui.Column().Key("snippets").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		show(func() bool { return len(all()) == 0 }, func() {
			a.snippetIntro(m, tok)
		}, func() {
			a.snippetList(m, tok, all)
		})
		a.snippetFoot(m, tok)
	})
}

// snippetIntro takes the place of the list while there are no entries,
// in the middle of the panel; one shorter than it (under other panels)
// cuts its edges rather than run into the foot.
func (a *App) snippetIntro(m locales.Messages, tok theme.Tokens) {
	ui.Column().Key("snippet:intro").Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Overflow(style.Clip), style.Width(style.Fill), style.Padding(theme.Space(4), theme.Space(8)), style.Gap(theme.Space(3)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		softTile(icons.API, tok.Accent, 44)
		ui.Column().Style(style.Width(style.Fill), style.Gap(theme.Space(1)), style.Align(style.Center)).Children(func() {
			ui.Text(m.SnippetEmptyTitle()).Style(style.FontSize(theme.Title3), style.FontWeight(600), style.TextAlign(style.Center))
			ui.Text(m.SnippetEmptyHint()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted), style.TextAlign(style.Center))
		})
		pill(m.SnippetNew(), true, false, false, func() {
			a.openSnippet(m, assets.Snippet{}, false)
		})
	})
}

// snippetList is the search, the groups' tabs and the entries matching.
func (a *App) snippetList(m locales.Messages, tok theme.Tokens, all func() []assets.Snippet) {
	hits := computed(func() []snippetHit {
		var hits []snippetHit
		for _, n := range all() {
			if body, err := a.snippetContent(n.ID); a.snippetMatches(m, n, body) {
				hits = append(hits, snippetHit{n, body, err})
			}
		}
		return hits
	})
	count := func(g string) int {
		n := 0
		for _, h := range hits() {
			if h.n.Group == g {
				n++
			}
		}
		return n
	}
	groups := func() []string { return a.snippetGroups() }
	ui.Column().Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(0, theme.Space(3), theme.Space(2), theme.Space(3)), style.Gap(theme.Space(2))).Children(func() {
		a.snippetSearch(m, tok)
		show(func() bool { return a.snippets.err != "" }, func() {
			ui.Row().Style(style.Width(style.Fill), style.Padding(theme.Space(2), theme.Space(2.5)), style.Gap(theme.Space(2)), style.Radius(theme.RadiusControl), style.Background(tok.Danger.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(tok.Danger.Alpha(0.3))).Children(func() {
				ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.Danger))
				ui.Text(val(func() string { return a.snippets.err })).Style(style.FontSize(theme.Footnote), style.Grow(1), style.Shrink(1))
			})
		})
	})
	show(func() bool { return len(groups()) > 0 || a.snippets.grouped }, func() {
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.NoShrink(true)).Role(ui.RoleTabList).Label(m.SnippetFilterGroup()).Children(func() {
			ui.Row().Style(style.Gap(theme.Space(1.5)), style.Padding(0, theme.Space(3), theme.Space(2), theme.Space(3))).Children(func() {
				a.snippetTab(tok, m.SnippetAll(), func() int { return len(hits()) }, func() bool { return !a.snippets.grouped }, func() { a.snippets.grouped, a.snippets.group = false, "" })
				rows(func() []string { return append([]string{""}, groups()...) }, func(_ int, g string) {
					tab := a.snippetTab(tok, snippetGroupTitle(m, g), func() int { return count(g) }, func() bool { return a.snippets.grouped && a.snippets.group == g }, func() { a.snippets.grouped, a.snippets.group = true, g })
					a.snippetGroupDragDrop(tok, tab, g, true)
					if g != "" {
						a.contextMenu(tab, func() []menuEntry { return a.snippetGroupMenu(m, g) })
					}
				})
			})
		})
	})
	ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
	// In sections by group while all of them show, and there are any.
	type line struct {
		snippetHit
		head, first bool
	}
	lines := computed(func() []line {
		sections := !a.snippets.grouped && len(groups()) > 0
		var out []line
		for _, h := range hits() {
			if a.snippets.grouped && h.n.Group != a.snippets.group {
				continue
			}
			first := len(out) == 0
			out = append(out, line{h, sections && (first || out[len(out)-1].n.Group != h.n.Group), first})
		}
		return out
	})
	gutterScroll(ui.ScrollView().Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Width(style.Fill))).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(2)), style.Gap(theme.Space(0.5))).Children(func() {
			rows(lines, func(_ int, l line) {
				if l.head {
					a.snippetSection(m, tok, l.n.Group, func() int { return count(l.n.Group) }, l.first)
				}
				a.snippetRow(m, tok, l.n, l.body, l.err)
			})
			show(func() bool { return len(lines()) == 0 }, func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(8), theme.Space(4)), style.Align(style.Center)).Children(func() {
					panelNote(tok, m.SnippetEmpty())
				})
			})
		})
	})
}

// snippetSearch is the search field of the snippets.
func (a *App) snippetSearch(m locales.Messages, tok theme.Tokens) {
	searchField(m, tok, &a.snippets.query, m.SnippetSearch())
}

// searchField is a panel's search field, as the hosts' one: a magnifier,
// the text and, while it holds any, an IconButton clearing it, as Escape
// does. It returns the text's field.
func searchField(m locales.Messages, tok theme.Tokens, q *string, placeholder string) *ui.TextInputElement {
	var in *ui.TextInputElement
	ui.Row().Style(style.Width(style.Fill), style.Height(30), style.Padding(0, theme.Space(1), 0, theme.Space(2.5)), style.Gap(theme.Space(1.5)), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Background(tok.Fill)).Children(func() {
		ui.Icon(icons.Search.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.TextMuted))
		in = ui.TextInputBase(bind(q)).Placeholder(placeholder)
		clear := func() {
			*q = ""
			changes.Changed()
			in.Focus()
		}
		in.Label(placeholder).Style(style.Grow(1), style.Shrink(1), style.MinWidth(40)).OnKey(func(ev ui.KeyEvent) bool {
			if ev.Key != ui.KeyEscape || ev.Mods != 0 || *q == "" {
				return false
			}
			clear()
			return true
		})
		show(func() bool { return *q != "" }, func() {
			IconButton{Icon: icons.ClearText, Label: m.ClearSearch(), Size: Small}.Show(clear)
		}, func() {
			// as high as with the button, so that the field keeps its size
			ui.Box().Style(style.Width(24), style.Height(24), style.NoShrink(true))
		})
	})
	return in
}

// snippetTab is a capsule choosing a group, or all of them, with how many
// of its entries match the search.
func (a *App) snippetTab(tok theme.Tokens, label string, count func() int, on func() bool, choose func()) ui.Element {
	b := ui.ButtonBase().Label(label).Role(ui.RoleTab).Checked(val(on)).Style(style.Padding(theme.Space(1), theme.Space(2.5)), style.Gap(theme.Space(1.5)), style.Radius(theme.Capsule), style.Align(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer))
	down, over := pressOf(b), hoverOf(b)
	// Chosen, it is raised as a segmented control's choice is.
	b.Style(style.Dynamic(val(func() style.Attr {
		switch {
		case on():
			return style.Of(style.Background(tok.Inset), tok.Card.Attr())
		case down() || over():
			return style.Background(tok.Press)
		}
		return style.Background(tok.Fill)
	})))
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(theme.Footnote), style.FontWeight(500), style.SingleLine(true), style.MaxWidth(chipLabelWidth), style.Dynamic(val(func() style.Attr {
			if on() {
				return style.TextColor(tok.Text)
			}
			return style.TextColor(tok.TextMuted)
		})))
		ui.Text(val(func() string { return strconv.Itoa(count()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
	})
	return b.OnClick(choose)
}

// accentWash is how much accent fills what is chosen, more in the dark.
func accentWash(tok theme.Tokens) float32 {
	if tok.Dark {
		return 0.22
	}
	return 0.12
}

// snippetSection heads the entries of a group in the list.
func (a *App) snippetSection(m locales.Messages, tok theme.Tokens, g string, count func() int, first bool) {
	top := theme.Space(3)
	if first {
		top = theme.Space(1)
	}
	sec := ui.Row().Key("snippet:sec:"+g).Style(style.Width(style.Fill), style.Padding(top, theme.Space(2), theme.Space(1), theme.Space(2)), style.Gap(theme.Space(1.5)), style.Align(style.Center)).Children(func() {
		dot(snippetTint(tok, g))
		ui.Text(snippetGroupTitle(m, g)).Style(style.FontSize(theme.Caption), style.FontWeight(600), style.TextColor(tok.TextMuted), style.Shrink(1), style.SingleLine(true))
		ui.Text(val(func() string { return strconv.Itoa(count()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
	})
	a.snippetGroupDragDrop(tok, sec, g, false)
	if g != "" {
		a.contextMenu(sec, func() []menuEntry { return a.snippetGroupMenu(m, g) })
	}
}

// snippetTint is a group's identity tint, the accent for the default one.
func snippetTint(tok theme.Tokens, g string) style.Color {
	if g == "" {
		return tok.Accent
	}
	return tok.Tint(g)
}

// snippetFoot is the panel's foot: the terminal the entries go to, if any.
func (a *App) snippetFoot(m locales.Messages, tok theme.Tokens) {
	ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
	ui.Row().Key("snippet:foot").Style(style.Height(statusBarHeight), style.NoShrink(true), style.Padding(0, theme.Space(4)), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
		on(func() bool { return a.snippetTarget() != nil }, func(any bool) {
			if any {
				dot(tok.Success)
			} else {
				dot(tok.TextMuted)
			}
		})
		ui.Text(val(func() string {
			if cn := a.snippetTarget(); cn != nil {
				return m.SnippetTarget(a.pv(cn.host.Label()), strconv.Itoa(cn.termNo))
			}
			return m.SnippetNoTarget()
		})).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Shrink(1), style.SingleLine(true))
	})
}

// snippetGroups returns the named groups in use; the default group, stored
// as "", always exists and is not among them.
func (a *App) snippetGroups() []string {
	out := []string{}
	seen := map[string]bool{}
	for _, n := range a.store.Snippets() {
		if n.Group != "" && !seen[n.Group] && snippetGroupName(n.Group) != "" {
			out = append(out, n.Group)
			seen[n.Group] = true
		}
	}
	return out
}

// snippetGroupTitle names a group, "" being the default group.
func snippetGroupTitle(m locales.Messages, g string) string {
	if g == "" {
		return m.SnippetDefaultGroup()
	}
	return g
}

// snippetGroupName maps the default group's name, in any language, to the
// stored "", so that the choice survives a change of language.
func snippetGroupName(g string) string {
	g = strings.TrimSpace(g)
	for _, l := range settings.Languages {
		if strings.EqualFold(g, locales.In(l).SnippetDefaultGroup()) {
			return ""
		}
	}
	return g
}

// snippetMatches reports whether the search matches an entry, by name,
// group or body; the group chosen filters apart.
func (a *App) snippetMatches(m locales.Messages, n assets.Snippet, body string) bool {
	return strings.Contains(strings.ToLower(n.Name+"\n"+snippetGroupTitle(m, n.Group)+"\n"+body), strings.ToLower(strings.TrimSpace(a.snippets.query)))
}

// snippetRow is an entry: its tile, name and first line, with its action
// and, as wide as the panel allows, its other actions or a More menu of
// them. Chosen, it opens on the whole body, its group and its mode; only
// its action sends it, never a click on the row.
func (a *App) snippetRow(m locales.Messages, tok theme.Tokens, n assets.Snippet, body string, err error) {
	sel := func() bool { return a.snippets.selected == n.ID }
	label, ic, mode := m.SnippetInsertAction(n.Name), icons.Paste, m.SnippetInsert()
	if n.SendEnter {
		label, ic, mode = m.SnippetSendAction(n.Name), icons.Send, m.SnippetSendEnter()
	}
	disabled := func() bool {
		target := a.snippetTarget()
		return (err != nil && !errors.Is(err, keychain.ErrLocked)) || target == nil || target.tv.snippetSending
	}
	preview := strings.SplitN(body, "\n", 2)[0]
	if err != nil {
		body = snippetErrorText(m, err)
		preview = body
	}
	more := "snippet:more:" + n.ID
	box := ui.Column().Key("snippet:row:"+n.ID).Style(style.Width(style.Fill), style.Radius(theme.RadiusControl))
	// Measured with the most actions an entry has, so all rows show alike.
	ui.Watch(box.Size().Get, func(size, _ ui.Size) {
		if fit := rowActionsFit(size.Width, theme.Space(1)+theme.Space(4)+28+theme.Space(2.5), 5); fit != a.snippets.inline {
			a.snippets.inline = fit
			changes.Changed()
		}
	})
	boxOver := hoverOf(box)
	box.Style(style.Dynamic(val(func() style.Attr {
		switch {
		case sel():

			return style.Of(style.Background(tok.Accent.Alpha(accentWash(tok))))
		case boxOver() || a.menu.key == more:

			return style.Of(style.Background(tok.Hover))
		}
		return style.Of()
	})))
	box.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(0, theme.Space(1), 0, 0), style.Gap(theme.Space(0.5)), style.Align(style.Center)).Children(func() {
			row := ui.ButtonBase().Key("snippet:select:"+n.ID).Label(m.SnippetPreview(n.Name)).Checked(val(sel)).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Padding(theme.Space(2)), style.Gap(theme.Space(2.5)), style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer))
			// The row around it shows the choice, in place of the list's fill.
			row.Style(style.Background(tok.Accent.Alpha(0)), style.TextColor(tok.Text))
			row.DragFrom(func() any {
				if !a.snippetDragOK() {
					return nil
				}
				return dragSnippet{n.ID}
			})
			row.Children(func() {
				softTile(icons.API, snippetTint(tok, n.Group), 28)
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(theme.Space(0.5))).Children(func() {
					ui.Text(n.Name).Style(style.FontSize(theme.Body), style.FontWeight(600), style.SingleLine(true))
					// Chosen, the whole body shows below instead.
					show(func() bool { return !sel() }, func() {
						tx := ui.Text(preview).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Dynamic(val(func() style.Attr { return style.Font(a.termFamily()) })))
						tx.Style(style.Dynamic(val(func() style.Attr {
							if err != nil {
								return style.Of(style.TextColor(tok.Warning))
							}
							return style.Of()
						})))
					})
				})
			})
			row.OnClick(func() {
				a.withSecrets(func() { a.snippets.selected = n.ID })
			})
			liveIconButton(func() IconButton { return IconButton{Icon: ic, Label: label, Disabled: disabled(), Size: Small} }, func() {
				a.startSnippet(m, n.ID, n.SendEnter)
			})
			show(func() bool { return a.snippets.inline }, func() {
				anew(disabled, func(v bool) {
					a.snippetActions(m, n, v)
				})
			}, func() {
				a.menuButton(more, func() IconButton { return IconButton{Icon: icons.More, Label: m.SnippetMore(n.Name), Size: Small} }, func() []menuEntry { return a.snippetMenu(m, n, disabled()) })
			})
		})
		show(sel, func() {
			// Under the name, past the tile.
			ui.Column().Key("snippet:detail").Style(style.Width(style.Fill), style.Padding(0, theme.Space(3), theme.Space(3), theme.Space(11.5)), style.Gap(theme.Space(2))).Children(func() {
				ui.ScrollView().Key("snippet:body").Style(style.Width(style.Fill), style.MaxHeight(theme.Space(40)), style.Radius(theme.RadiusSmall), style.BorderWidth(1), style.BorderColor(tok.Line), style.Dynamic(val(func() style.Attr { return style.Background(a.contentSurfaceFill(tok.Inset)) }))).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(theme.Space(2), theme.Space(2.5))).Children(func() {
						ui.Text(body).Style(style.FontSize(theme.Footnote), style.Dynamic(val(func() style.Attr { return style.Font(a.termFamily()) })))
					})
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(theme.Space(1.5)), style.Align(style.Center)).Children(func() {
					ui.Icon(icons.Folder.SVG).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(tok.TextMuted))
					ui.Text(snippetGroupTitle(m, n.Group)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Shrink(1), style.SingleLine(true))
					ui.Box().Style(style.Width(3), style.Height(3), style.NoShrink(true), style.Radius(1.5), style.Background(tok.TextMuted))
					ui.Icon(ic.SVG).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(tok.TextMuted))
					ui.Text(mode).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Shrink(1), style.SingleLine(true))
				})
			})
		})
	})
	a.snippetRowDragDrop(tok, box, n)
	a.contextMenu(box, func() []menuEntry { return a.snippetMenu(m, n, disabled()) })
}

// snippetActions are an entry's actions beside its own, each an
// IconButton: inserting one that sends Enter, editing, duplicating and
// deleting it. Its More menu and the right click list them too
// (snippetMenu).
func (a *App) snippetActions(m locales.Messages, n assets.Snippet, disabled bool) {
	if n.SendEnter {
		IconButton{Icon: icons.Paste, Label: m.SnippetInsertAction(n.Name), Disabled: disabled, Size: Small}.Show(func() {
			a.startSnippet(m, n.ID, false)
		})
	}
	IconButton{Icon: icons.Edit, Label: m.SnippetEditAction(n.Name), Size: Small}.Show(func() {
		a.openSnippet(m, n, false)
	})
	IconButton{Icon: icons.Copy, Label: m.SnippetDuplicateAction(n.Name), Size: Small}.Show(func() {
		a.openSnippet(m, n, true)
	})
	IconButton{Icon: icons.Delete, Label: m.SnippetDeleteAction(n.Name), Danger: true, Size: Small}.Show(func() {
		a.snippets.deleteID, a.snippets.deleting = n.ID, true
	})
}

// snippetMenu is an entry's actions beside its own, in snippetActions'
// order.
func (a *App) snippetMenu(m locales.Messages, n assets.Snippet, disabled bool) []menuEntry {
	var out []menuEntry
	if n.SendEnter {
		out = append(out, menuEntry{Icon: icons.Paste, Label: m.SnippetInsert(), Disabled: disabled, Do: func() { a.startSnippet(m, n.ID, false) }}, menuSep)
	}
	out = append(out, menuEntry{Icon: icons.Edit, Label: m.Edit(), Do: func() { a.openSnippet(m, n, false) }}, menuEntry{Icon: icons.Copy, Label: m.SnippetDuplicate(), Do: func() { a.openSnippet(m, n, true) }}, menuSep)
	out = append(out, a.snippetOrderEntries(m, n)...)
	return append(out, menuSep, menuEntry{Icon: icons.Delete, Label: m.Delete(), Danger: true, Do: func() { a.snippets.deleteID = n.ID; a.snippets.deleting = true }})
}
func (a *App) startSnippet(m locales.Messages, id string, enter bool) {
	if !a.unlocked() {
		a.withSecrets(func() { a.startSnippet(m, id, enter) })
		return
	}

	a.snippets.err = ""
	if err := a.sendSnippet(id, enter); err != nil {
		a.snippets.err = snippetErrorText(m, err)
	}
}
func (a *App) snippetSendResult(err error) {
	a.toast(func(m locales.Messages) ui.Toast {
		if err != nil {
			return ui.Toast{Title: snippetErrorText(m, err), Type: "error"}
		}
		return ui.Toast{Title: m.SnippetSent()}
	})
}
