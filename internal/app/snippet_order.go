package app

import (
	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

// Snippets and their named groups are dragged apart: an entry onto
// another, before or after it, or onto a group, last in it; a group onto
// another, before or after it. The default group stays first.
type dragSnippet struct{ ID string }
type dragSnippetGroup struct{ Name string }
type snippetDrop interface{ snippetDrop() }

func (dragSnippet) snippetDrop()      {}
func (dragSnippetGroup) snippetDrop() {}

// snippetMoved tells of a move that failed.
func (a *App) snippetMoved(err error) {
	if err != nil {
		a.toast(func(m locales.Messages) ui.Toast {
			return ui.Toast{Title: m.SnippetMoveFailed(snippetErrorText(m, err)), Type: "error"}
		})
	}
}

// snippetDragOK reports whether entries and groups can be dragged: not
// while a search leaves some out.
func (a *App) snippetDragOK() bool { return a.snippets.query == "" }

// snippetRowDragDrop makes the row box of entry n take an entry dropped
// on it, before it in its top half and after it in its bottom one.
func (a *App) snippetRowDragDrop(tok theme.Tokens, box ui.Element, n assets.Snippet) {
	other := func(v snippetDrop) (dragSnippet, bool) {
		d, ok := v.(dragSnippet)
		return d, ok && d.ID != n.ID && a.snippetDragOK()
	}
	dropZone(box, func(p *ui.Painter, r ui.Rect, v snippetDrop, at dropAt) {
		if _, ok := other(v); !ok {
			return
		}
		if at.Down {
			r.Y += r.H - 2
		}
		r.H = 2
		p.Fill(r, tok.Accent, 1)
	}, func(v snippetDrop, at dropAt) {
		if d, ok := other(v); ok {
			a.snippetMoved(a.store.MoveSnippet(d.ID, n.ID, at.Down))
		}
	})
}

// snippetGroupDragDrop makes el, which stands for group g (a section of
// the list, or a tab across when across), a source of g when it is named,
// and takes an entry dropped on it, last in g, or a named group, before or
// after g.
func (a *App) snippetGroupDragDrop(tok theme.Tokens, el ui.Element, g string, across bool) {
	if g != "" {
		el.DragFrom(func() any {
			if !a.snippetDragOK() {
				return nil
			}
			return dragSnippetGroup{g}
		})
	}
	// ok is what is dropped on el that goes into it (an entry), or beside
	// it (a group).
	ok := func(v snippetDrop) bool {
		switch d := v.(type) {
		case dragSnippet:
			n, ok := a.store.Snippet(d.ID)
			return ok && n.Group != g && a.snippetDragOK()
		case dragSnippetGroup:
			return g != "" && d.Name != g && a.snippetDragOK()
		}
		return false
	}
	dropZone(el, func(p *ui.Painter, r ui.Rect, v snippetDrop, at dropAt) {
		if !ok(v) {
			return
		}
		if _, entry := v.(dragSnippet); entry {
			p.Fill(r, tok.Accent.Alpha(0.12), theme.RadiusControl)
			return
		}
		switch {
		case across && at.Right:
			r.X += r.W - 2
			r.W = 2
		case across:
			r.W = 2
		case at.Down:
			r.Y += r.H - 2
			r.H = 2
		default:
			r.H = 2
		}
		p.Fill(r, tok.Accent, 1)
	}, func(v snippetDrop, at dropAt) {
		if !ok(v) {
			return
		}
		switch d := v.(type) {
		case dragSnippet:
			a.snippetMoved(a.store.MoveSnippetToGroup(d.ID, g))
		case dragSnippetGroup:
			a.snippetMoved(a.store.MoveSnippetGroup(d.Name, g, across && at.Right || !across && at.Down))
		}
	})
}

// snippetNeighbor is the entry step (-1 or 1) from n in its group.
func (a *App) snippetNeighbor(n assets.Snippet, step int) (assets.Snippet, bool) {
	var group []assets.Snippet
	for _, x := range a.store.Snippets() {
		if x.Group == n.Group {
			group = append(group, x)
		}
	}
	for i, x := range group {
		if x.ID == n.ID {
			if j := i + step; j >= 0 && j < len(group) {
				return group[j], true
			}
		}
	}
	return assets.Snippet{}, false
}

// snippetGroupNeighbor is the named group step (-1 or 1) from g.
func (a *App) snippetGroupNeighbor(g string, step int) (string, bool) {
	groups := a.snippetGroups()
	for i, x := range groups {
		if x == g {
			if j := i + step; j >= 0 && j < len(groups) {
				return groups[j], true
			}
		}
	}
	return "", false
}

// snippetOrderEntries move entry n up or down in its group, as dragging
// does, for those who do not drag.
func (a *App) snippetOrderEntries(m locales.Messages, n assets.Snippet) []menuEntry {
	up, hasUp := a.snippetNeighbor(n, -1)
	down, hasDown := a.snippetNeighbor(n, 1)
	return []menuEntry{
		{Icon: icons.MoveUp, Label: m.SnippetMoveUp(), Disabled: !hasUp, Do: func() { a.snippetMoved(a.store.MoveSnippet(n.ID, up.ID, false)) }},
		{Icon: icons.MoveDown, Label: m.SnippetMoveDown(), Disabled: !hasDown, Do: func() { a.snippetMoved(a.store.MoveSnippet(n.ID, down.ID, true)) }},
	}
}

// snippetGroupMenu moves the named group g up or down among the named
// ones; the default group has none.
func (a *App) snippetGroupMenu(m locales.Messages, g string) []menuEntry {
	if g == "" {
		return nil
	}
	up, hasUp := a.snippetGroupNeighbor(g, -1)
	down, hasDown := a.snippetGroupNeighbor(g, 1)
	return []menuEntry{
		{Icon: icons.MoveUp, Label: m.SnippetGroupMoveUp(), Disabled: !hasUp, Do: func() { a.snippetMoved(a.store.MoveSnippetGroup(g, up, false)) }},
		{Icon: icons.MoveDown, Label: m.SnippetGroupMoveDown(), Disabled: !hasDown, Do: func() { a.snippetMoved(a.store.MoveSnippetGroup(g, down, true)) }},
	}
}
