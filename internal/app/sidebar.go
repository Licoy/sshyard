package app

import (
	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/rdp"
	"github.com/Licoy/sshyard/internal/rdplaunch"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
	"slices"
	"strings"
	"time"
)

// addEntries are the entries of the sidebar's "+": a new host or group,
// quick connect, a local terminal, import.
func (a *App) addEntries(m locales.Messages) []menuEntry {
	return []menuEntry{
		{Icon: icons.Host, Label: m.NewHost(), Do: func() { a.openEditor(nil) }},
		{Icon: icons.NewFolder, Label: m.NewGroup(), Do: func() { a.openGroupForm("", "") }},
		a.bound(actQuickConnect, menuEntry{Icon: icons.Quick, Label: m.QuickConnectMenu(), Do: a.OpenQuickConnect}),
		{Icon: icons.Forward, Label: m.NewForwardMenu(), Disabled: a.store.Len() == 0, Do: func() { a.openFwdForm(m, nil, a.selectedHost()) }},
		a.localEntry(m),
		menuSep,
		{Icon: icons.Import, Label: m.ImportSSHConfigMenu(), Do: func() { a.OpenImport(m, "") }},
	}
}

// dragHost is a host dragged from the sidebar onto a pane.
type dragHost struct{ ID string }

func (a *App) section(key string) *bool {
	if b, ok := a.sections[key]; ok {
		return b
	}
	b := true
	a.sections[key] = &b
	return &b
}

func (a *App) sidebarView(m locales.Messages, tok theme.Tokens) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		// Choosing several and the search, each opening into its own bar
		// across the row, then measuring the hosts, folding the groups and
		// adding: a new host or group, a host typed on the spot, or the
		// hosts of ~/.ssh/config.
		ui.Row().Key("sbtools").Style(style.Padding(8, 8, 6, 8), style.Gap(4), style.Align(style.Center)).Children(func() {
			// as high as the field, so that the row keeps its size
			ui.Box().Style(style.Width(0), style.Height(30), style.NoShrink(true))
			anew(func() int {
				switch {
				case a.multi.on:
					return 1
				case a.searchOpen || a.search != "":
					return 2
				}
				return 0
			}, func(v int) {
				switch v {
				case 1: // a.multi.on
					a.multiSelectBar(m, tok)
				case 2: // a.searchOpen || a.search != ""
					a.searchBox(m, tok)
				case 0:
					liveIconButton(func() IconButton {
						return IconButton{Icon: icons.MultiSelect, Label: m.MultiSelect(), Disabled: a.store.Len()+len(a.store.Groups()) == 0}
					}, func() {
						a.OpenMultiSelect()
					})
					search := IconButton{Icon: icons.Search, Label: m.SearchHosts()}.Show(a.OpenSearch)
					when(func() bool { return a.searchFocus }, func() {
						search.Focus()
						a.searchFocus = false
					})
					ui.Spacer()
					liveIconButton(func() IconButton {
						return IconButton{Icon: icons.TestLatency, Label: m.TestLatency(), Disabled: a.store.Len() == 0 || a.pinging()}
					}, func() {
						a.PingAll()
					})
					a.sidebarSectionsButton(m)
					a.menuButton("newhost", func() IconButton { return IconButton{Icon: icons.Add, Label: m.AddMenu()} }, func() []menuEntry {
						return a.addEntries(m)
					})
				}
			})
		})
		show(func() bool { return a.store.Len() == 0 && len(a.store.Groups()) == 0 }, func() {
			ui.Column().Style(style.Padding(16), style.Gap(6)).Children(func() {
				ui.Text(m.NoHosts()).Style(style.FontWeight(600))
				ui.Text(m.NoHostsHint()).Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
			})
			ui.Spacer()
		}, func() {
			favs := func() []assets.Host { v, _, _ := a.sideHosts.get(a.store, a.search); return v }
			groups := func() []string { _, v, _ := a.sideHosts.get(a.store, a.search); return v }
			byGroup := func() map[string][]assets.Host { _, _, v := a.sideHosts.get(a.store, a.search); return v }
			sb := ui.Sidebar(bind(&a.selected), func() {
				show(func() bool { return len(favs()) > 0 }, func() {
					ui.SidebarSection(m.Favorites(), bind(a.section("fav")), func() {
						sharedRows(favs, func(_ int, h assets.Host) {
							a.hostItem(m, h, "fav:")
						})
					}).Key("s:fav")
				})
				tops := func() []string {
					return slices.DeleteFunc(slices.Clone(groups()), func(g string) bool { return assets.GroupParent(g) != "" })
				}
				each(tops, func(g string) string { return g }, func(g string) {
					type made struct {
						groups  []string
						byGroup map[string][]assets.Host
						gap     bool
					}
					anewValue(func() made {
						return made{groups(), byGroup(), len(favs()) > 0 && slices.Index(tops(), g) == 0}
					}, func(v made) {
						a.groupTree(m, tok, g, v.groups, v.byGroup, v.gap)
					})
				})
				show(func() bool {
					hs := byGroup()[""]
					return len(hs) > 0
				}, func() {
					hs := func() []assets.Host { return byGroup()[""] }
					title := func() string {
						title := m.Ungrouped()
						if len(groups()) == 0 {
							title = m.Hosts()
						}
						return title
					}
					sec := ui.SidebarSection(val(title), bind(a.section("none")), func() {
						sharedRows(hs, func(_ int, h assets.Host) {
							a.hostItem(m, h, "")
						})
					}).Key("s:none")
					sectionGap(sec, func() bool { return len(favs()) > 0 || len(groups()) > 0 })
					a.ungroupedDrops(m, sec, tok)
				})
				a.forwardsSection(m, tok, func() bool { return len(favs()) > 0 || len(groups()) > 0 || len(byGroup()[""]) > 0 })
			}).Key("hosts").Style(style.Grow(1), style.Width(style.Fill))
			sb.Style(style.Dynamic(val(func() style.Attr {
				if a.hasBackground() {
					return style.Of(style.Background(style.Transparent))
				}
				return style.Of()
			})))
		})
		// The foot of the sidebar: host count and live SSH connections.
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Width(style.Fill), style.Background(tok.Line))
		ui.Row().Key("sbfoot").Style(style.Height(statusBarHeight), style.NoShrink(true), style.Padding(0, 6, 0, 12), style.Gap(theme.Space(2)), style.Align(style.Center)).Children(func() {
			ui.Text(val(func() string { return m.HostCount(a.store.Len()) })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.Shrink(1))
			ui.Spacer()
			n := func() int { return a.connectedCount() }
			color := func() style.Color {
				color := tok.TextMuted
				if n() > 0 {
					color = tok.Success
				}
				return color
			}
			ui.Row().Key("sbconnections").Style(style.NoShrink(true), style.Gap(theme.Space(1)), style.Align(style.Center)).Children(func() {
				anew(color, func(v style.Color) {
					dot(v)
				})
				ui.Text(val(func() string { return m.ConnectionCount(n()) })).Style(style.FontSize(theme.Caption), style.SingleLine(true), style.Dynamic(val(func() style.Attr { return style.TextColor(color()) })))
			})
			IconButton{Icon: icons.HideSidebar, Label: m.HideSidebar(), Size: Small}.Show(func() {
				a.setSidebarHidden(true)
			})
		})
	})
}

// connectedCount counts shared SSH clients once, excluding local shells,
// and the remote desktops connected.
func (a *App) connectedCount() int {
	clients := make(map[*ssh.Client]struct{})
	desktops := 0
	for _, cn := range a.conns {
		if cn.rd != nil && cn.rd.s.Status().State == rdp.Connected {
			desktops++
		}
		if cn.s != nil {
			if client := cn.s.Client(); client != nil {
				clients[client] = struct{}{}
			}
		}
	}
	return len(clients) + desktops
}

// ungroupedDrops takes the hosts and groups dropped on the ungrouped
// section: a host leaves its group, a group goes to the top level.
func (a *App) ungroupedDrops(m locales.Messages, sec ui.Element, tok theme.Tokens) {
	c := ui.Current()
	movable := func(v sidebarDrop) bool {
		switch d := v.(type) {
		case dragHost:
			h, ok := a.store.Get(d.ID)
			return ok && h.Group != ""
		case dragGroup:
			return a.search == "" && assets.GroupParent(d.Name) != ""
		}
		return false
	}
	dropZone(sec, func(p *ui.Painter, r ui.Rect, v sidebarDrop, _ dropAt) {
		if movable(v) {
			p.Fill(r, tok.Accent.Alpha(0.08), 0)
		}
	}, func(v sidebarDrop, _ dropAt) {
		if !movable(v) {
			return
		}
		var err error
		switch d := v.(type) {
		case dragHost:
			err = a.store.SetGroup(d.ID, "")
		case dragGroup:
			err = a.store.NestGroup(d.Name, "")
			if err == nil {
				a.moveSections(d.Name, assets.GroupLeaf(d.Name))
			}
		}
		if err != nil {
			c.AddToast(ui.Toast{Title: groupMoveError(m, err), Type: "error"})
		}
	})
}

// searchBox is the hosts' search, open across the toolbar: the text, then
// an IconButton giving the field the keyboard and one closing the search
// (as Escape does), which empties it. MyGo's
// SearchField draws its clear button's cross in the theme's background,
// which the sidebar's clear material makes invisible: hence a field of
// the app's own.
func (a *App) searchBox(m locales.Messages, tok theme.Tokens) {
	row := ui.Row().Key("hostsearch").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(30), style.Padding(0, 3, 0, 10), style.Gap(6), style.Align(style.Center), style.Radius(theme.RadiusControl), style.Background(tok.Fill))
	row.Children(func() {
		in := ui.TextInputBase(bind(&a.search)).Placeholder(m.SearchHosts()).Label(m.SearchHosts()).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0)).OnShortcut(0, ui.KeyEscape, a.CloseSearch)
		when(func() bool { return a.searchFocus }, func() {
			in.Focus()
			a.searchFocus = false
		})
		IconButton{Icon: icons.Search, Label: m.SearchHosts(), Size: Small}.Show(func() {
			a.searchFocus = true
		})
		IconButton{Icon: icons.Close, Label: m.CloseSearch(), Size: Small}.Show(a.CloseSearch)
	})
}

// OpenSearch opens the hosts' search and focuses its field.
func (a *App) OpenSearch() {
	a.searchOpen, a.searchFocus = true, true
}

// CloseSearch empties the hosts' search and closes it, giving its button
// the keyboard.
func (a *App) CloseSearch() {
	a.search, a.searchOpen, a.searchFocus = "", false, true
}

// selectedHost is the ID of the host chosen in the sidebar, if it still is.
func (a *App) selectedHost() string {
	id := a.selected
	if len(id) > 4 && id[:4] == "fav:" {
		id = id[4:]
	}
	if _, ok := a.store.Get(id); !ok {
		return ""
	}
	return id
}

// hostActionsWidth is the room the actions of a sidebar host take at the
// end of its row: two small IconButtons and the gap between them.
const hostActionsWidth = 2*24 + 2 + 4

// pathFoldWidth is the room the arrow of a host's path favorites takes at
// the end of its row.
const pathFoldWidth = 20 + 2

// renewalMarkWidth is the room the mark of a renewal soon takes at the
// end of a sidebar host's row, beside its latency, in place of its
// actions.
var renewalMarkWidth = 14 + theme.Space(1)

// hostItem is a host of the sidebar: its tile, then its name, and while
// the pointer is over it or it is chosen, what to do with it at the end
// (files, and the rest in its menu, as on a right click; a double click
// connects). A dot on the tile's corner tells how its sessions are, a
// mark at the end that its subscription renews soon. Resting the pointer
// on it shows its card; its latency shows at the end while its actions
// do not. The item lays its children out reversed, so that
// the tile it is given (after its label, as a badge) comes first. Its path
// favorites follow it, until folded.
func (a *App) hostItem(m locales.Messages, h assets.Host, prefix string) {
	c := ui.Current()
	tok := currentTokens()
	more := "more:" + prefix + h.ID
	// What the row shows is read at once: there are as many rows as hosts,
	// and each change of the app has them all look.
	type state struct {
		label, tip      string
		multi           bool
		chosen, menu    bool
		connected, soon bool
		days            int
		lat             pingResult
		measured        bool
	}
	row := memo(func() state {
		st := state{label: a.hostRowLabel(h, prefix != ""), tip: a.pv(a.hostTip(m, h)), multi: a.multi.on, menu: a.menu.key == more}
		st.chosen = !st.multi && a.selected == prefix+h.ID
		_, st.connected = a.hostState(h.ID)
		st.days, st.soon = h.Renewal.Reminding(c.Now())
		st.lat, st.measured = a.pingOf(h)
		return st
	})
	label := func() string { return row().label }
	it := ui.SidebarItem(prefix+h.ID, nil, label).Key(prefix + h.ID).Style(style.Reverse(true)).Description(func() string { return row().tip }).Drag(dragHost{h.ID})
	it.Style(style.Dynamic(func() style.Attr {
		if row().chosen {
			return style.Of(style.Background(tok.Press), style.TextColor(tok.Text))
		}
		return style.Of()
	}))
	if prefix == "" {
		a.locateMark(tok, it, h.ID)
	}
	// A host with path favorites has the arrow showing them at its end,
	// after its marks and its actions.
	fold := func() bool { return len(h.PathFavorites) > 0 && !row().multi }
	end := func() float32 {
		end := float32(0)
		if fold() {
			end = pathFoldWidth
		}
		return end
	}
	itOver := hoverOf(it)
	shown := func() bool { st := row(); return st.chosen || !st.multi && itOver() || st.menu }
	soon := func() bool { return row().soon }
	measured := func() bool { return row().measured }
	marks := func() float32 {
		var marks float32
		if soon() {
			marks += renewalMarkWidth
		}
		if measured() {
			marks += pingWidth
		}
		return marks
	}
	it.Style(style.Dynamic(func() style.Attr {
		switch {
		case shown():
			return style.Of(style.Padding(theme.Space(1.5), hostActionsWidth+end(), theme.Space(1.5), theme.Space(2)))
		case marks()+end() > 0:
			return style.Of(style.Padding(theme.Space(1.5), marks()+end()+theme.Space(3), theme.Space(1.5), theme.Space(2)))
		}
		return style.Of()
	}))
	it.Children(func() {
		// Laid out reversed: the check box comes before the tile.
		ui.Box().Key("avatar").Style(style.NoShrink(true)).Children(func() {
			hostAvatar(tok, h, 20)
			showOf(func() bool { return row().connected }, func() {
				st := func() session.State { v, _ := a.hostState(h.ID); return v }
				anew(func() style.Color { return stateColor(tok, st()) }, func(v style.Color) {
					dot(stateColor(tok, st())).Style(style.Position(style.Absolute), style.Top(-2), style.Right(-2), style.BorderWidth(1.5), style.BorderColor(tok.Sidebar), style.Width(9), style.Height(9), style.Radius(4.5)).
						Label(val(func() string { return a.statusText(m, h, session.Status{State: st()}, c.Now()) }))
				})
			})
		})
		showOf(func() bool { return row().multi }, func() {
			state := func() pickState {
				state := pickNone
				if a.multi.hosts[h.ID] {
					state = pickFull
				}
				return state
			}
			on(label, func(label string) { pickBox(label, state, func(on bool) { a.pickHost(h.ID, on) }) })
		})
		showOf(func() bool { return marks() > 0 && !shown() }, func() {
			ui.Row().Key("marks").Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Gap(theme.Space(1)), style.Align(style.Center), style.Dynamic(func() style.Attr { return style.Right(theme.Space(2) + end()) })).Children(func() {
				showOf(soon, func() {
					ui.Box().Key("renewal").Style(style.NoShrink(true)).Label(func() string { return m.RenewalSoon(renewWhen(m, row().days)) }).Children(func() {
						ui.Icon(icons.Renewal.SVG).Style(style.Width(14), style.Height(14), style.Dynamic(val(func() style.Attr { return style.TextColor(renewalColor(tok, h.Renewal, c.Now())) })))
					})
				})
				showOf(measured, func() {
					anew(func() pingResult { return row().lat }, func(v pingResult) {
						pingText(m, tok, v)
					})
				})
			})
		})
		// Shown while its menu is open, which outlives the hover.
		acts := ui.Row().Key("acts").Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Gap(2), style.Align(style.Center), style.Dynamic(func() style.Attr { return style.Right(4 + end()) }))
		acts.Style(style.Invisible(func() bool { return !shown() }))
		acts.Children(func() {
			IconButton{Icon: icons.Folder, Label: m.OpenFiles(), Size: Small, Disabled: !h.SSH()}.Show(func() {
				a.OpenFiles(h.ID, openAt{}, nil)
			})
			a.menuButton(more, func() IconButton { return IconButton{Icon: icons.More, Label: m.MoreActions(), Size: Small} }, func() []menuEntry {
				return a.hostEntries(m, h)
			})
		})
		showOf(fold, func() {
			anew(func() *bool { return a.section(pathSection(h.ID)) }, func(open *bool) {
				b := func() IconButton {
					b := IconButton{Icon: icons.GroupClosed, Label: m.PathFavoritesShow(), Size: Tiny}
					if *open {
						b.Icon, b.Label = icons.GroupOpen, m.PathFavoritesHide()
					}
					return b
				}
				ui.Row().Key("fold").Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Right(4), style.Align(style.Center)).Children(func() {
					liveIconButton(b, func() {
						*open = !*open
					})
				})
			})
		})
	})
	a.hostCardOn(m, tok, it, prefix+h.ID, h)
	it.OnClick(part(func() {
		if a.multi.on {
			a.pickHost(h.ID, !a.multi.hosts[h.ID])
			return
		}
		a.selected = prefix + h.ID
	}))
	onDoubleClick(it, part(func() {
		if !a.multi.on {
			a.Connect(h.ID, openAt{})
		}
	}))
	a.contextMenu(it, func() []menuEntry { return a.hostEntries(m, h) })
	a.hostPaths(m, tok, h, prefix)
}

// hostEntries are what can be done with a sidebar host: its context
// menu, and the menu of its "more" button.
func (a *App) hostEntries(m locales.Messages, h assets.Host) []menuEntry {
	noTab := a.ws.ActiveTab() == nil
	// Telnet and serial hosts have a terminal only, RDP hosts a desktop.
	noSSH := !h.SSH()
	beside := func(open func(at openAt)) func() {
		return func() {
			if t := a.ws.ActiveTab(); t != nil {
				open(openAt{pane: t.Focus, edge: layout.Right})
			}
		}
	}
	groups := []menuEntry{
		{Icon: icons.Folder, Label: m.NoGroup(), Checked: h.Group == "", Do: func() {
			if h.Group != "" {
				a.store.SetGroup(h.ID, "")
			}
		}},
	}
	groupNames := a.store.Groups()
	if len(groupNames) > 0 {
		groups = append(groups, menuSep)
	}
	for _, g := range groupNames {
		groups = append(groups, menuEntry{Icon: icons.Folder, Label: g, Checked: h.Group == g, Do: func() {
			if h.Group != g {
				a.store.SetGroup(h.ID, g)
			}
		}})
	}
	groups = append(groups, menuSep, menuEntry{Icon: icons.NewFolder, Label: m.NewGroupEllipsis(), Do: func() { a.openGroupForm("", h.ID) }})
	connect := []menuEntry{{Icon: icons.Run, Label: m.Connect(), Do: func() { a.Connect(h.ID, openAt{}) }}}
	sysDesktop := h.IsRDP() && a.systemDesktop()
	if h.IsRDP() && rdplaunch.Supported {
		// The other way to open it than Connect's.
		if sysDesktop {
			connect = append(connect, menuEntry{Icon: icons.Desktop, Label: m.RdpOpenBuiltIn(), Do: func() { a.OpenDesktop(h.ID, false) }})
		} else {
			connect = append(connect, menuEntry{Icon: icons.OpenWith, Label: m.RdpOpenInSystem(), Do: func() { a.OpenDesktop(h.ID, true) }})
		}
	}
	if h.SSH() && h.Tmux != "" {
		// A way in should the host's tmux session not start.
		connect = append(connect, menuEntry{Icon: icons.Terminal, Label: m.ConnectWithoutTmux(), Do: func() { a.ConnectWithoutTmux(h.ID) }})
	}
	if h.SSH() && h.PreConnect {
		// A way in when what the pre-connect command sets up is there, or it fails.
		connect = append(connect, menuEntry{Icon: icons.Terminal, Label: m.ConnectWithoutPreConnect(), Do: func() { a.ConnectWithoutPreConnect(h.ID) }})
	}
	if h.SSH() && h.Startup {
		// A way in should the host's startup commands keep its shell from starting.
		connect = append(connect, menuEntry{Icon: icons.Terminal, Label: m.ConnectWithoutStartup(), Do: func() { a.ConnectWithoutStartup(h.ID) }})
	}
	return append(connect, []menuEntry{
		{Icon: icons.SplitRight, Label: m.SplitRight(), Disabled: noTab || sysDesktop, Do: beside(func(at openAt) { a.Connect(h.ID, at) })},
		{Icon: icons.Folder, Label: m.OpenFiles(), Disabled: noSSH, Do: func() { a.OpenFiles(h.ID, openAt{}, nil) }},
		{Icon: icons.Robot, Label: m.OpenAI(), Disabled: h.IsRDP(), Do: func() { a.OpenAIFor(h.ID) }},
		{Icon: icons.OpenFile, Label: openFilesLabel(m, a.filesEdge()), Disabled: noTab || noSSH, Do: beside(func(at openAt) {
			at.edge = a.filesEdge()
			a.OpenFiles(h.ID, at, nil)
		})},
		menuSep,
		{Icon: icons.Star, Label: m.Favorite(), Checked: h.Favorite, Do: func() { a.store.SetFavorite(h.ID, !h.Favorite) }},
		{Icon: icons.MoveTo, Label: m.MoveToGroup(), Sub: groups},
		{Icon: icons.Edit, Label: m.Edit(), Do: func() {
			hh := h
			a.openEditor(&hh)
		}},
		{Icon: icons.Copy, Label: m.CloneHost(), Do: func() { a.openClone(h) }},
		{Icon: icons.InstallKey, Label: m.InstallPublicKey(), Disabled: noSSH, Do: func() { a.openInstall(h.ID) }},
		{Icon: icons.HostKey, Label: m.ForgetHostKey(), Disabled: !a.knowsHostKey(h), Do: func() { a.forgetHostKey(h) }},
		{Icon: icons.Forward, Label: m.NewForwardMenu(), Disabled: noSSH, Do: func() { a.openFwdForm(m, nil, h.ID) }},
		{Icon: icons.Delete, Label: m.Delete(), Danger: true, Do: func() { a.deleteID, a.deleting = h.ID, true }},
	}...)
}

// hostState is how the sessions open on host id are, the best of them
// (connected, then on the way, then failed), and false with none.
func (a *App) hostState(id string) (session.State, bool) {
	rank := func(st session.State) int {
		switch st {
		case session.Connected:
			return 3
		case session.Connecting, session.Reconnecting:
			return 2
		case session.Failed, session.Disconnected:
			return 1
		}
		return 0
	}
	if a.sysDesktops[id] > 0 {
		// Open in the Windows client, as far as the app can tell.
		return session.Connected, true
	}
	best, ok := session.State(0), false
	for _, cn := range a.conns {
		if cn.host.ID != id || cn.fw != nil {
			continue
		}
		var st session.State
		switch {
		case cn.s != nil:
			st = cn.s.Status().State
		case cn.rd != nil:
			st = desktopState(cn.rd.s.Status().State)
		default:
			continue
		}
		if rank(st) > 0 && (!ok || rank(st) > rank(best)) {
			best, ok = st, true
		}
	}
	return best, ok
}

// hostTip is a sidebar host's tooltip: where it logs in, and the proxy
// and jump hosts it is reached through ("via A → B").
func (a *App) hostTip(m locales.Messages, h assets.Host) string {
	var chain []string
	path, _ := a.store.JumpPath(h.ID)
	if px, ok := a.proxyOn(h, path); ok {
		chain = append(chain, px.Name)
	}
	for _, j := range path {
		chain = append(chain, a.hostLabel(j.ID))
	}
	if len(chain) == 0 {
		return h.Target()
	}
	return m.ViaJumps(h.Target(), strings.Join(chain, " → "))
}

// locateFlashes and locateBlink: a host revealed in the sidebar blinks
// three times, lit, then not, for locateBlink each.
const (
	locateFlashes = 3
	locateBlink   = 250 * time.Millisecond
)

// hostLocate is the host revealed in the sidebar: to scroll to the next
// time it is drawn, then blinking from at.
type hostLocate struct {
	id     string
	scroll bool
	at     time.Time
}

// locateHost reveals saved host id in the sidebar: shows the sidebar,
// empties the search, unfolds the host's groups, chooses it and has it
// scrolled to and blink.
func (a *App) locateHost(id string) {
	h, ok := a.store.Get(id)
	if !ok {
		return
	}
	if a.settings.SidebarHidden {
		a.setSidebarHidden(false)
	}
	a.search, a.searchOpen = "", false
	if h.Group == "" {
		*a.section("none") = true
	}
	for g := h.Group; g != ""; g = assets.GroupParent(g) {
		*a.section("g:" + g) = true
	}
	a.selected, a.page = id, pageWorkspace
	a.locate = hostLocate{id: id, scroll: true}
	a.invalidate()
}

// locateMark scrolls to it, the sidebar item of host id, when the host
// was just revealed, and lights it while it blinks.
func (a *App) locateMark(tok theme.Tokens, it ui.Element, id string) {
	c := ui.Current()
	l := &a.locate
	lit := ui.NewSignal(false)
	it.Style(style.Dynamic(func() style.Attr {
		if lit.Get() {
			return style.Background(tok.Accent.Alpha(0.24))
		}
		return style.Of()
	}))
	run, n := here(), 0
	locate := func() {
		if l.id != id {
			lit.Set(false)
			return
		}
		now := c.Now()
		if l.scroll {
			it.ScrollIntoView(ui.ScrollIntoViewOptions{})
			l.scroll, l.at = false, now
		}
		gone := now.Sub(l.at)
		if gone >= 2*locateFlashes*locateBlink {
			*l = hostLocate{}
			lit.Set(false)
			return
		}
		lit.Set(gone/locateBlink%2 == 0)
		a.wake(locateBlink - gone%locateBlink)
	}
	// As always, but only while it is this host's row, or no longer is.
	ui.WatchFunc(func() int {
		changes.Track()
		if l.id != id {
			return 0
		}
		n++
		return n
	}, func(_, _ int) {
		run(func() { ui.Untrack(func() int { locate(); return 0 }) })
	}, nil)
}

// sectionGap sets a sidebar's section apart from what is above it, while
// there is something. MyGo does so only for sections built directly in the
// sidebar, not for those a show or rows holds.
func sectionGap(sec ui.Element, below func() bool) {
	sec.Style(style.Dynamic(val(func() style.Attr {
		if below() {
			return style.Of(style.Padding(theme.Space(3), 0, 0, 0))
		}
		return style.Of()
	})))
}
