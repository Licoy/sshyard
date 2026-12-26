package app

import (
	"errors"
	"strconv"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// groupRowHeight is the height of a group's header in the sidebar, that
// of a host there, so that the guide meets either at its middle.
const groupRowHeight = 32

// groupIndent is how far in from a group its subgroups and hosts sit: past
// its arrow and a step past its folder, so that the level shows.
var groupIndent = 14 + theme.Space(4)

// groupTree is a group of the sidebar, as a folder: its header (an arrow,
// its icon, the folder unless it has its own, its name and how many hosts it holds, its subgroups'
// included), then while it is open its subgroups and hosts, which a guide
// on the left joins to it. gap sets it apart from a section above.
func (a *App) groupTree(m locales.Messages, tok theme.Tokens, g string, groups []string, byGroup map[string][]assets.Host, gap bool) {
	var subs []string
	count := 0
	for _, sub := range groups {
		if assets.GroupParent(sub) == g {
			subs = append(subs, sub)
		}
		if assets.InGroupTree(sub, g) {
			count += len(byGroup[sub])
		}
	}
	anew(func() *bool { return a.section("g:" + g) }, func(open *bool) {
		sec := ui.Column().Key("s:g:"+g).Style(s.Gap(theme.Space(0.5)), s.NoShrink(true))
		sec.Style(s.Dynamic(val(func() s.Attr {
			if gap {
				return s.Of(s.Margin(theme.Space(3), 0, 0, 0))
			}
			return s.Of()
		})))
		sec.Children(func() {
			head := ui.Row().Key("head").Style(s.Height(groupRowHeight), s.NoShrink(true), s.Padding(0, theme.Space(2)), s.Gap(theme.Space(1.5)), s.Align(s.Center), s.Radius(theme.RadiusControl)).Role(ui.RoleTreeItem)
			head.OnClick(func() {
				*open = !*open
			})
			headOver := hoverOf(head)
			head.Style(s.Dynamic(val(func() s.Attr {
				if headOver() {
					return s.Of(s.Background(tok.Hover))
				}
				return s.Of()
			})))
			head.Expanded(val(func() bool { return *open })).Children(func() {
				arrow := func() *icons.Icon {
					arrow := icons.GroupClosed
					if *open {
						arrow = icons.GroupOpen
					}
					return arrow
				}
				ui.Icon(val(func() *ui.SVG { return arrow().SVG })).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(tok.TextMuted))
				show(func() bool { return a.multi.on }, func() {
					pickBox(assets.GroupLeaf(g), func() pickState { return a.groupPick(g) }, func(on bool) { a.pickGroup(g, on) })
				})
				anew(func() assets.GroupLook { return a.store.GroupLook(g) }, func(v assets.GroupLook) {
					groupGlyph(tok, v, 16)
				})
				ui.Text(assets.GroupLeaf(g)).Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.SingleLine(true))
				ui.Text(strconv.Itoa(count)).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted), s.NoShrink(true)).Label(m.HostCount(count))
			})
			show(func() bool { return *open }, func() {
				hosts := byGroup[g]
				n, i := max(len(subs)+len(hosts), 1), 0
				branch := func(key string, fn func()) {
					i++
					first, last := i == 1, i == n
					ui.Column().Key(key).Style(s.PaddingStart(groupIndent), s.NoShrink(true)).
						DrawOver(func(p *ui.Painter, r ui.Rect) { groupGuide(p, r, tok, first, last) }).Children(fn)
				}
				for _, sub := range subs {
					branch("b:g:"+sub, func() {
						a.groupTree(m, tok, sub, groups, byGroup, false)
					})
				}
				for _, h := range hosts {
					branch("b:h:"+h.ID, func() {
						a.hostItem(m, h, "")
					})
				}
				if len(subs)+len(hosts) == 0 {
					branch("b:empty", func() {
						ui.Text(m.EmptyGroup()).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted), s.Padding(theme.Space(2)))
					})
				}
			})
		})
		a.groupMenu(m, tok, sec, g)
	})
}

// groupGuide draws the guide of a group beside one of its subgroups or
// hosts: down its whole height, from just under the group's arrow for the
// first, and for the last down to the middle of its first row and into it,
// round at the turn.
func groupGuide(p *ui.Painter, r ui.Rect, tok theme.Tokens, first, last bool) {
	treeGuide(p, r, tok, theme.Space(2)+7, first, last) // under the group's arrow
}

// treeGuide is groupGuide, dx in from the row's start.
func treeGuide(p *ui.Painter, r ui.Rect, tok theme.Tokens, dx float32, first, last bool) {
	x := r.X + dx
	top := r.Y - theme.Space(0.5) // across the gap above it
	if first {
		top -= theme.Space(1.5)
	}
	color := tok.TextMuted.Alpha(0.35)
	if !last {
		p.Fill(ui.Rect{X: x - 0.5, Y: top, W: 1, H: r.Y + r.H - top}, color, 0)
		return
	}
	mid := r.Y + min(r.H, groupRowHeight)/2
	var elbow ui.Path
	elbow.MoveTo(x, top).LineTo(x, mid-theme.RadiusSmall).
		QuadTo(x, mid, x+theme.RadiusSmall, mid).LineTo(r.X+groupIndent, mid)
	p.StrokePath(&elbow, 1, color)
}

// groupMenu gives a group's section its menu, and takes the hosts and
// groups dropped on it.
func (a *App) groupMenu(m locales.Messages, tok theme.Tokens, sec ui.Element, g string) {
	a.contextMenu(sec, func() []menuEntry {
		return []menuEntry{
			{Icon: icons.Add, Label: m.NewHostInGroup(), Do: func() {
				a.openEditor(nil)
				a.form.group = g
			}},
			{Icon: icons.NewFolder, Label: m.NewSubgroup(), Do: func() { a.openSubgroupForm(g) }},
			{Icon: icons.Edit, Label: m.EditGroup(), Do: func() { a.openGroupForm(g, "") }},
			menuSep,
			{Icon: icons.Delete, Label: m.DeleteGroup(), Danger: true, Do: func() { a.groupDelete, a.groupDeleting = g, true }},
		}
	})
	a.groupDragDrop(m, tok, sec, g)
}

// Separate value types keep hosts moving into groups and groups reordering.
type dragGroup struct{ Name string }
type sidebarDrop interface{ sidebarDrop() }

func (dragHost) sidebarDrop()  {}
func (dragGroup) sidebarDrop() {}

// groupDrop is where a group dropped on another's section goes: into
// that group, or beside it, before or after.
type groupDrop int

const (
	dropInto groupDrop = iota
	dropBefore
	dropAfter
)

// groupDropEdge is how near the top of a group's section, or its bottom,
// a group dropped goes beside it rather than into it.
const groupDropEdge = 8

// groupDropAt is where a group dropped at y in the section of a group,
// h high, goes.
func groupDropAt(y, h float32) groupDrop {
	switch {
	case y < groupDropEdge:
		return dropBefore
	case y >= h-groupDropEdge:
		return dropAfter
	}
	return dropInto
}

// groupDropOK reports whether group name can go where, beside or into
// target: never into itself, and into target only from another group.
func groupDropOK(name, target string, where groupDrop) bool {
	if assets.InGroupTree(target, name) {
		return false
	}
	return where != dropInto || assets.GroupParent(name) != target
}

// dropGroup moves group name where a drop on target's section put it,
// keeping the open state of its sections, and opens target when it went
// into it.
func (a *App) dropGroup(name, target string, where groupDrop) error {
	parent := assets.GroupParent(target)
	var err error
	switch where {
	case dropInto:
		parent = target
		err = a.store.NestGroup(name, target)
	default:
		err = a.store.MoveGroup(name, target, where == dropAfter)
	}
	if err != nil {
		return err
	}
	if path := assets.SubGroup(parent, assets.GroupLeaf(name)); path != name {
		a.moveSections(name, path)
	}
	if where == dropInto {
		*a.section("g:" + target) = true
	}
	return nil
}

func (a *App) groupDragDrop(m locales.Messages, tok theme.Tokens, sec ui.Element, g string) {
	c := ui.Current()
	sec.DragFrom(func() any {
		if a.search != "" {
			return nil
		}
		return dragGroup{g}
	})
	where := func(at dropAt) groupDrop { return groupDropAt(at.Y, sec.Bounds().H) }
	ok := func(v sidebarDrop, at dropAt) bool {
		switch d := v.(type) {
		case dragGroup:
			return a.search == "" && groupDropOK(d.Name, g, where(at))
		case dragHost:
			h, ok := a.store.Get(d.ID)
			return ok && h.Group != g
		}
		return false
	}
	dropZone(sec, func(p *ui.Painter, r ui.Rect, v sidebarDrop, at dropAt) {
		if !ok(v, at) {
			return
		}
		if _, host := v.(dragHost); host {
			p.Fill(r, tok.Accent.Alpha(0.08), 0)
			return
		}
		switch where(at) {
		case dropInto:
			r.H = groupRowHeight
			p.Fill(r, tok.Accent.Alpha(0.12), theme.RadiusControl)
			return
		case dropAfter:
			r.Y += r.H - 2
		}
		r.H = 2
		p.Fill(r, tok.Accent, 1)
	}, func(v sidebarDrop, at dropAt) {
		if !ok(v, at) {
			return
		}
		var err error
		switch d := v.(type) {
		case dragGroup:
			err = a.dropGroup(d.Name, g, where(at))
		case dragHost:
			err = a.store.SetGroup(d.ID, g)
		}
		if err != nil {
			c.AddToast(ui.Toast{Title: groupMoveError(m, err), Type: "error"})
		}
	})
}

// groupMoveError is the toast of a group or host that could not move.
func groupMoveError(m locales.Messages, err error) string {
	var fe *assets.FieldError
	switch {
	case errors.As(err, &fe) && fe.Reason == "taken":
		return m.GroupTaken()
	case errors.As(err, &fe) && fe.Reason == "inside":
		return m.GroupIntoItself()
	}
	return m.ErrGeneric(err.Error())
}

// Include sections hidden by search, but ignore stale state of deleted groups.
func (a *App) sidebarSectionKeys() []string {
	var keys []string
	for _, g := range a.store.Groups() {
		keys = append(keys, "g:"+g)
	}
	return append(keys, a.sidebarBuiltinSectionKeys()...)
}

func (a *App) sidebarBuiltinSectionKeys() []string {
	var keys []string
	if len(a.store.Favorites()) > 0 {
		keys = append(keys, "fav")
	}
	if len(a.store.InGroup("")) > 0 {
		keys = append(keys, "none")
	}
	if len(a.store.Forwards()) > 0 {
		keys = append(keys, "fwd")
	}
	return keys
}

func (a *App) sidebarSectionsButton(m locales.Messages) {
	keys := func() []string { return a.sidebarSectionKeys() }
	anyOpen := func() bool {
		anyOpen := false
		for _, key := range keys() {
			anyOpen = anyOpen || *a.section(key)
		}
		return anyOpen
	}
	liveIconButton(func() IconButton {
		icon, label := icons.ExpandAll, m.ExpandAllGroups()
		if anyOpen() {
			icon, label = icons.CollapseAll, m.CollapseAllGroups()
		}
		return IconButton{Icon: icon, Label: label, Size: Small, Disabled: len(keys()) == 0}
	}, func() {
		open := !anyOpen()
		for _, key := range keys() {
			*a.section(key) = open
		}
	})
}
