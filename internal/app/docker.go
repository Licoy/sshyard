package app

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/scpfs"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The Docker panel: the containers and the images of the focused
// session's server, read again every dockerEvery while the panel shows,
// and what can be done to them: start, stop, restart, pause, remove,
// read a container's logs, open a shell in it.

// dockerEvery is how often the panel reads the server again.
const dockerEvery = 5 * time.Second

// dockerTimeout bounds one docker command; dockerLogLines is how much of
// a container's output the logs sheet shows.
const (
	dockerTimeout  = 30 * time.Second
	dockerLogLines = 500
)

// dockerState is what the Docker panel read, of which session, and what
// it does.
type dockerState struct {
	conn, connects, gen int
	running             bool
	at                  time.Time
	info                session.DockerInfo
	read                bool
	err                 error
	// view is the segment shown: 0 the containers, 1 the images.
	view int
	// ctrSel and imgSel are the ID of the row chosen, "" for none.
	ctrSel     string
	imgSel     string
	busy       string // the ID being acted on, "" for none
	confirm    bool   // the removal is asked about
	confirmRef string
	confirmImg bool
	logsOpen   bool
	logsRef    string
	logsName   string
	logs       string
	logsBusy   bool
	logsErr    string
	// The details sheet of the container detailRef, read again every
	// dockerEvery while it shows. A click on a row opens it, and the
	// row stays chosen only while it shows.
	detailOpen    bool
	detailRef     string
	detail        session.ContainerDetail
	detailRead    bool
	detailRunning bool
	detailAt      time.Time
	detailErr     error
	// The details sheet of the image imgRef, read as it opens.
	imgOpen    bool
	imgRef     string
	img        session.ImageDetail
	imgRead    bool
	imgRunning bool
	imgErr     error
}

// dockerErrText is a failure of the panel in words.
func dockerErrText(m locales.Messages, err error) string {
	switch {
	case errors.Is(err, session.ErrNoDocker):
		return m.DockerMissing()
	case errors.Is(err, session.ErrDockerDenied):
		return m.DockerDenied()
	}
	return m.DockerFailed(err.Error())
}

// readDocker lists tc's containers and images when it is time.
func (a *App) readDocker(tc *conn, now bool) {
	c := ui.Current()
	d := a.docker
	connects := tc.s.Status().Connects
	if d.conn != tc.id || d.connects != connects {
		d.gen++
		d.conn, d.connects, d.running, d.at = tc.id, connects, false, time.Time{}
		d.info, d.read, d.err, d.busy = session.DockerInfo{}, false, nil, ""
		d.ctrSel, d.imgSel = "", ""
		d.detailOpen, d.detailRunning = false, false
		d.imgOpen, d.imgRunning = false, false
	}
	if d.running {
		return
	}
	if wait := dockerEvery - c.Now().Sub(d.at); !now && !d.at.IsZero() && wait > 0 {
		a.wake(wait)
		return
	}
	if !now && errors.Is(d.err, session.ErrNoDocker) {
		return // no use asking again; the refresh button does
	}
	client := tc.s.Client()
	if client == nil {
		return
	}
	d.running, d.at = true, c.Now()
	gen := d.gen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
		info, err := session.DockerList(ctx, client)
		cancel()
		a.post(func() {
			if d.gen != gen {
				return
			}
			d.running, d.err = false, err
			if err == nil {
				d.info, d.read = info, true
			}
		})
	}()
}

// dockerDo does action to ref on tc's server, then reads the lists again.
func (a *App) dockerDo(tc *conn, action session.DockerAction, ref string) {
	d := a.docker
	client := tc.s.Client()
	if client == nil || d.busy != "" {
		return
	}
	d.busy = ref
	gen := d.gen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
		err := session.DockerDo(ctx, client, action, ref)
		cancel()
		a.post(func() {
			if d.gen != gen {
				return
			}
			d.busy, d.at, d.detailAt = "", time.Time{}, time.Time{} // read again at once
			if err != nil {
				a.toasts = append(a.toasts, func(m locales.Messages) ui.Toast {
					return ui.Toast{Title: dockerErrText(m, err), Type: "error"}
				})
			}
		})
	}()
}

// dockerLogs reads the logs of the container ref into the logs sheet.
func (a *App) dockerLogs(tc *conn, ref, name string) {
	d := a.docker
	client := tc.s.Client()
	if client == nil {
		return
	}
	d.logsOpen, d.logsRef, d.logsName, d.logsBusy, d.logsErr = true, ref, name, true, ""
	gen := d.gen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
		out, err := session.DockerLogs(ctx, client, ref, dockerLogLines)
		cancel()
		a.post(func() {
			if d.gen != gen || d.logsRef != ref {
				return
			}
			d.logsBusy, d.logs = false, out
			if err != nil {
				d.logsErr = err.Error()
			}
		})
	}()
}

// dockerShell opens a terminal on the host of tc in a new tab, which runs
// a shell in the container ref once it is connected: bash where the
// image has it, else sh.
func (a *App) dockerShell(tc *conn, ref string) {
	a.openDockerTerminal(tc, ref)
}

// dockerFiles opens the container's shell and shows its files alongside it.
func (a *App) dockerFiles(tc *conn, ref string) {
	if a.openDockerTerminal(tc, ref) {
		a.ShowTool(layout.Files)
	}
}

type dockerTarget struct {
	id, name, command string
}

func sameContainer(a, b *dockerTarget) bool {
	return a == b || a != nil && b != nil && a.id == b.id && a.command == b.command
}

// containerName identifies the container shown by a terminal, files or editor pane.
func (c *conn) containerName() string {
	if c.dockerTarget == nil {
		return ""
	}
	return c.dockerTarget.name
}

// containerBadge marks the files of a pane bound to the container name,
// so they are not taken for the host's.
func containerBadge(m locales.Messages, tok theme.Tokens, name string) {
	tip := m.DockerFilesIn(name)
	ui.Row().Key("ctrbadge").Style(style.Gap(4), style.NoShrink(true), style.MaxWidth(containerBadgeMax), style.Padding(1, 6), style.Radius(theme.Capsule), style.Align(style.Center), style.Background(tok.Accent.Alpha(0.14))).Label(tip).Tooltip(tip).Children(func() {
		ui.Icon(icons.Docker.SVG).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(tok.Accent))
		ui.Text(name).Style(style.FontSize(theme.Caption), style.FontWeight(500), style.TextColor(tok.Accent), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
	})
}

// containerBadgeWidth is the room containerBadge takes for name.
func containerBadgeWidth(name string) float32 {
	w := textWidth(name, style.FontSize(theme.Caption))
	return min(6+12+4+w+6, containerBadgeMax)
}

const containerBadgeMax = 180

// containerFilesError is what a container's files that could not be
// opened (err) say: why, in the app's words where Docker's are known, and
// Docker's own message under them ("" when the first says it all).
func containerFilesError(m locales.Messages, err error) (msg, detail string) {
	raw := err.Error()
	l := strings.ToLower(raw)
	switch {
	case errors.Is(err, scpfs.ErrContainerNoShell):
		return m.DockerFilesNoShell(), ""
	case errors.Is(err, scpfs.ErrContainerShellEncoding):
		return m.DockerFilesShellEncoding(), ""
	case strings.Contains(l, "is not running"), strings.Contains(l, "is paused"):
		return m.DockerFilesStopped(), raw
	case strings.Contains(l, "docker: command not found"), strings.Contains(l, "docker: not found"):
		return m.DockerMissing(), raw
	case strings.Contains(l, "docker daemon socket"), strings.Contains(l, "a password is required"):
		return m.DockerDenied(), raw
	case strings.Contains(l, "cannot connect to the docker daemon"):
		return m.DockerFilesUnavailable(), raw
	case strings.Contains(raw, scpfs.ErrContainerArchiveNeedsSetsid.Error()):
		return m.DockerArchiveNeedsSetsid(), ""
	case strings.Contains(raw, scpfs.ErrContainerArchiveUnconfirmed.Error()):
		return m.DockerArchiveUnconfirmed(), raw
	}
	return securityText(m, raw), ""
}

var dockerIdentityWord = regexp.MustCompile(`[a-zA-Z0-9_.-]+`)

func (a *App) containerFilesText(cn *conn, m locales.Messages, err error) (string, string) {
	msg, detail := containerFilesError(m, err)
	if d := cn.dockerTarget; a.settings.Privacy && d != nil {
		mask := func(text string) string {
			return dockerIdentityWord.ReplaceAllStringFunc(text, func(word string) string {
				if word == d.id || word == d.name {
					return "•••"
				}
				id := strings.TrimRight(word, ".")
				if id == d.id || id == shortID(d.id) || id == d.name {
					return "•••" + strings.TrimPrefix(word, id)
				}
				return word
			})
		}
		msg, detail = mask(msg), mask(detail)
	}
	return a.pv(m.ErrGeneric(msg)), a.pv(detail)
}

func (d *dockerTarget) shellCommand() string {
	return d.command + " exec -it " + d.id + ` sh -c "command -v bash >/dev/null && exec bash || exec sh"`
}

func (a *App) openDockerTerminal(tc *conn, ref string) bool {
	if !session.DockerRefOK(ref) {
		return false
	}
	target := &dockerTarget{id: ref, name: ref, command: "docker"}
	if d := a.docker; d != nil && d.conn == tc.id {
		if d.info.Sudo {
			target.command = "sudo -n docker"
		}
		for _, ct := range d.info.Containers {
			if (ct.ID == ref || ct.Name == ref) && session.DockerRefOK(ct.ID) {
				target.id, target.name = ct.ID, ct.Name
				break
			}
		}
	}
	_, err := a.openTerminal(tc.host.ID, func(cn *conn) {
		cn.container = true
		cn.dockerTarget = target
		if cn.start != nil {
			cn.start.host = ""
		}
	})
	return err == nil
}

// dockerPanel is the Docker panel's body.
func (a *App) dockerPanel(m locales.Messages, tok theme.Tokens) {
	when(func() bool { return a.docker == nil }, func() {
		a.docker = &dockerState{}
	})
	anew(func() *dockerState { return a.docker }, func(d *dockerState) {
		anew(func() *conn { return a.focused() }, func(cn *conn) {
			anew(func() *conn { return a.sshConn(cn) }, func(tc *conn) {
				show(func() bool {
					note := a.usageNote(m, cn, tc)
					return note != ""
				}, func() {
					note := func() string { return a.usageNote(m, cn, tc) }
					anew(note, func(v string) {
						panelNote(tok, v)
					})
				}, func() {
					always(func() { a.readDocker(tc, false) })
					ui.Row().Key("dockertools").Style(style.Gap(8), style.Width(style.Fill), style.Align(style.Center)).Children(func() {
						{
							type made struct {
								a string
								b string
							}
							anew(func() made {
								return made{m.DockerContainers(strconv.Itoa(len(d.info.Containers))), m.DockerImages(strconv.Itoa(len(d.info.Images)))}
							}, func(v made) {
								formSegmented(&d.view, false, m.DockerContainers(strconv.Itoa(len(d.info.Containers))), m.DockerImages(strconv.Itoa(len(d.info.Images)))).
									Label(m.DockerManager()).Style(style.Grow(1))
							})
						}
						show(func() bool { return d.running }, func() {
							ui.Spinner()
						})
						liveIconButton(func() IconButton { return IconButton{Icon: icons.Refresh, Label: m.Refresh(), Disabled: d.running} }, func() {
							d.err = nil
							a.readDocker(tc, true)
						})
					})
					anew(func() int {
						switch {
						case d.err != nil:
							return 1
						case !d.read:
							return 2
						}
						return 0
					}, func(v int) {
						switch v {
						case 1: // d.err != nil
							ui.Row().Key("dockererr").Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Radius(theme.RadiusControl), style.Background(tok.Warning.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(tok.Warning.Alpha(0.3))).Children(func() {
								ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.Warning))
								ui.Text(val(func() string { return a.pv(dockerErrText(m, d.err)) })).Style(style.FontSize(theme.Footnote), style.Shrink(1))
							})
						case 2: // !d.read
							ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
								ui.Spinner()
								panelNote(tok, m.MonitorWaiting())
							})
						}
					})
					show(func() bool { return d.read }, func() {
						show(func() bool { return d.view == 0 }, func() {
							a.containersView(m, tok, tc)
						}, func() {
							a.imagesView(m, tok, tc)
						})
						a.dockerImageView(m, tok, tc)
						a.dockerDetailView(m, tok, tc)
						a.dockerConfirm(m, tc)
						a.dockerLogsView(m, tok, tc)
					})
				})
			})
		})
	})
}

// stateTint is the color of a container's state.
func stateTint(tok theme.Tokens, state string) style.Color {
	switch state {
	case "running":
		return tok.Success
	case "paused", "restarting", "created":
		return tok.Warning
	case "dead":
		return tok.Danger
	}
	return tok.TextMuted
}

// openChosen has the row of a table chosen, whose key is sel, open its
// details, and lets it go as they close or it leaves the table.
func openChosen[T any](sel *string, opened *bool, rows func() []T, key func(T) string, open func(T)) {
	last := *sel
	always(func() {
		all := rows()
		i := slices.IndexFunc(all, func(v T) bool { return key(v) == *sel })
		if i >= 0 && *sel != last {
			open(all[i])
			changes.Changed()
		}
		if i < 0 || !*opened {
			*sel = ""
		}
		last = *sel
	})
}

func (a *App) containersView(m locales.Messages, tok theme.Tokens, tc *conn) {
	d := a.docker
	show(func() bool { return len(d.info.Containers) == 0 }, func() {
		panelNote(tok, m.DockerNoContainers())
	}, func() {
		openChosen(&d.ctrSel, &d.detailOpen, func() []session.Container { return d.info.Containers }, func(v session.Container) string { return v.ID }, a.openContainer)
		cols := []ui.TableColumn{{Title: m.ColName(), MinWidth: 90}, {Title: m.DockerColImage(), Width: 120}, {Title: m.DockerColStatus(), Width: 120}}
		keepAccent(ui.Table(val(func() []session.Container { return d.info.Containers }), func(v session.Container) string { return v.ID }, cols, func(ct session.Container, col int) {
			muted := style.Dynamic(val(func() style.Attr {
				if d.ctrSel == ct.ID {
					return style.TextColor(tok.AccentText)
				}
				return style.TextColor(tok.TextMuted)
			}))
			cell := ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(0), style.AlignSelf(style.Stretch)).Children(func() {
				switch col {
				case 0:
					anew(func() style.Color { return stateTint(tok, ct.State) }, func(v style.Color) {
						dot(v)
					})
					ui.Text(ct.Name).Style(style.FontSize(theme.Footnote), style.SingleLine(true))
				case 1:
					ui.Text(ct.Image).Style(style.FontSize(theme.Footnote), style.SingleLine(true), muted)
				case 2:
					ui.Text(ct.Status).Style(style.FontSize(theme.Footnote), style.SingleLine(true), muted)
				}
			})
			a.contextMenu(cell, func() []menuEntry { return a.containerEntries(m, tc, ct.ID) })
		}).Select(bind(&d.ctrSel)).OnActivate(func(v session.Container) { a.openContainer(v) }).RoundRows()).Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Width(style.Fill))
		show(func() bool { return d.ctrSel == "" }, func() {
			panelNote(tok, m.DockerPickContainer())
		})
	})
}

// containerActions are the buttons doing to the container ct what its
// menu does.
func (a *App) containerActions(m locales.Messages, tc *conn, ct session.Container) {
	anew(func() *dockerState { return a.docker }, func(d *dockerState) {
		ui.Row().Key("ctracts").Style(style.Gap(2), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
			busy := func() bool { return d.busy != "" }
			if ct.Running() {
				liveIconButton(func() IconButton { return IconButton{Icon: icons.Halt, Label: m.DockerStop(), Disabled: busy()} }, func() {
					a.dockerDo(tc, session.DockerStop, ct.ID)
				})
			} else {
				liveIconButton(func() IconButton { return IconButton{Icon: icons.Resume, Label: m.DockerStart(), Disabled: busy()} }, func() {
					a.dockerDo(tc, session.DockerStart, ct.ID)
				})
			}
			liveIconButton(func() IconButton {
				return IconButton{Icon: icons.Reconnect, Label: m.DockerRestart(), Disabled: busy()}
			}, func() {
				a.dockerDo(tc, session.DockerRestart, ct.ID)
			})
			if ct.State == "paused" {
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Resume, Label: m.DockerUnpause(), Disabled: busy(), Active: true}
				}, func() {
					a.dockerDo(tc, session.DockerUnpause, ct.ID)
				})
			} else {
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Pause, Label: m.DockerPause(), Disabled: busy() || ct.State != "running"}
				}, func() {
					a.dockerDo(tc, session.DockerPause, ct.ID)
				})
			}
			IconButton{Icon: icons.Logs, Label: m.DockerLogs()}.Show(func() {
				a.dockerLogs(tc, ct.ID, ct.Name)
			})
			IconButton{Icon: icons.Terminal, Label: m.DockerShell(), Disabled: ct.State != "running"}.Show(func() {
				d.detailOpen = false
				a.dockerShell(tc, ct.ID)
			})
			IconButton{Icon: icons.ContainerFiles, Label: m.DockerFiles(), Disabled: ct.State != "running"}.Show(func() {
				d.detailOpen = false
				a.dockerFiles(tc, ct.ID)
			})
			ui.Spacer()
			show(busy, func() {
				ui.Spinner()
			})
			liveIconButton(func() IconButton {
				return IconButton{Icon: icons.Delete, Label: m.DockerRemove(), Danger: true, Disabled: busy()}
			}, func() {
				d.confirm, d.confirmRef, d.confirmImg = true, ct.ID, false
			})
		})
	})
}

// containerEntries are the menu of the container id: what the buttons
// of its details do. None once it is gone.
func (a *App) containerEntries(m locales.Messages, tc *conn, id string) []menuEntry {
	d := a.docker
	i := slices.IndexFunc(d.info.Containers, func(ct session.Container) bool { return ct.ID == id })
	if i < 0 {
		return nil
	}
	ct := d.info.Containers[i]
	busy := d.busy != ""
	do := func(action session.DockerAction) func() { return func() { a.dockerDo(tc, action, ct.ID) } }
	es := []menuEntry{{Icon: icons.Info, Label: m.DockerDetails(), Do: func() {
		d.imgOpen = false
		a.openContainer(ct)
	}}, menuSep}
	if ct.Running() {
		es = append(es, menuEntry{Icon: icons.Halt, Label: m.DockerStop(), Disabled: busy, Do: do(session.DockerStop)})
	} else {
		es = append(es, menuEntry{Icon: icons.Resume, Label: m.DockerStart(), Disabled: busy, Do: do(session.DockerStart)})
	}
	es = append(es, menuEntry{Icon: icons.Reconnect, Label: m.DockerRestart(), Disabled: busy, Do: do(session.DockerRestart)})
	if ct.State == "paused" {
		es = append(es, menuEntry{Icon: icons.Resume, Label: m.DockerUnpause(), Disabled: busy, Do: do(session.DockerUnpause)})
	} else {
		es = append(es, menuEntry{Icon: icons.Pause, Label: m.DockerPause(), Disabled: busy || ct.State != "running", Do: do(session.DockerPause)})
	}
	return append(es, menuSep,
		menuEntry{Icon: icons.Logs, Label: m.DockerLogs(), Do: func() { a.dockerLogs(tc, ct.ID, ct.Name) }},
		menuEntry{Icon: icons.Terminal, Label: m.DockerShell(), Disabled: ct.State != "running", Do: func() {
			d.detailOpen, d.imgOpen = false, false
			a.dockerShell(tc, ct.ID)
		}},
		menuEntry{Icon: icons.ContainerFiles, Label: m.DockerFiles(), Disabled: ct.State != "running", Do: func() {
			d.detailOpen, d.imgOpen = false, false
			a.dockerFiles(tc, ct.ID)
		}},
		menuSep,
		menuEntry{Icon: icons.Delete, Label: m.DockerRemove(), Danger: true, Disabled: busy, Do: func() {
			d.confirm, d.confirmRef, d.confirmImg = true, ct.ID, false
		}},
	)
}

// imageEntries are the menu of the image id. None once it is gone.
func (a *App) imageEntries(m locales.Messages, tc *conn, id string) []menuEntry {
	d := a.docker
	i := slices.IndexFunc(d.info.Images, func(im session.Image) bool { return im.ID == id })
	if i < 0 {
		return nil
	}
	return []menuEntry{
		{Icon: icons.Info, Label: m.DockerDetails(), Do: func() { a.openImage(tc, id) }},
		menuSep,
		{Icon: icons.Delete, Label: m.DockerRemoveImage(), Danger: true, Disabled: d.busy != "", Do: func() {
			d.confirm, d.confirmRef, d.confirmImg = true, id, true
		}},
	}
}

func (a *App) imagesView(m locales.Messages, tok theme.Tokens, tc *conn) {
	d := a.docker
	show(func() bool { return len(d.info.Images) == 0 }, func() {
		panelNote(tok, m.DockerNoImages())
	}, func() {
		open := func(v session.Image) { a.openImage(tc, v.ID) }
		openChosen(&d.imgSel, &d.imgOpen, func() []session.Image { return d.info.Images }, func(v session.Image) string { return v.ID }, open)
		cols := []ui.TableColumn{{Title: m.DockerColImage(), MinWidth: 120}, {Title: m.ColSize(), Width: 72, Align: style.End}, {Title: m.DockerColCreated(), Width: 110}}
		keepAccent(ui.Table(val(func() []session.Image { return d.info.Images }), func(v session.Image) string { return v.ID }, cols, func(im session.Image, col int) {
			muted := style.Dynamic(val(func() style.Attr {
				if d.imgSel == im.ID {
					return style.TextColor(tok.AccentText)
				}
				return style.TextColor(tok.TextMuted)
			}))
			cell := ui.Row().Style(style.Align(style.Center), style.Grow(1), style.MinWidth(0), style.AlignSelf(style.Stretch)).Children(func() {
				switch col {
				case 0:
					ui.Text(im.Ref()).Style(style.FontSize(theme.Footnote), style.SingleLine(true)).Tooltip(im.Ref() + " · " + shortID(im.ID))
				case 1:
					ui.Spacer()
					ui.Text(im.Size).Style(style.FontSize(theme.Footnote), style.SingleLine(true), muted)
				case 2:
					ui.Text(im.Created).Style(style.FontSize(theme.Footnote), style.SingleLine(true), muted)
				}
			})
			a.contextMenu(cell, func() []menuEntry { return a.imageEntries(m, tc, im.ID) })
		}).Select(bind(&d.imgSel)).OnActivate(open).RoundRows()).Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Width(style.Fill))
		show(func() bool { return d.imgSel == "" }, func() {
			panelNote(tok, m.DockerPickImage())
		})
	})
}

// dockerConfirm asks before a container or an image is removed.
func (a *App) dockerConfirm(m locales.Messages, tc *conn) {
	anew(func() *dockerState { return a.docker }, func(d *dockerState) {
		show(func() bool { return d.confirm }, func() {
			title := func() string {
				if d.confirmImg {
					return m.DockerRemoveImage()
				}
				return m.DockerRemove()
			}
			msg := func() string {
				if d.confirmImg {
					return m.DockerRemoveImageConfirm(a.dockerName(d.confirmRef))
				}
				return m.DockerRemoveConfirm(a.dockerName(d.confirmRef))
			}
			confirm(&d.confirm, title, msg, m.Cancel(), m.Delete(), func() {
				action := session.DockerRemove
				if d.confirmImg {
					action = session.DockerRemoveImage
				}
				a.dockerDo(tc, action, d.confirmRef)
			})
		})
	})
}

// dockerName is how the panel names the container or image id.
func (a *App) dockerName(id string) string {
	for _, ct := range a.docker.info.Containers {
		if ct.ID == id {
			return ct.Name
		}
	}
	for _, im := range a.docker.info.Images {
		if im.ID == id {
			return im.Ref()
		}
	}
	return shortID(id)
}

// shortID is a Docker ID as docker shows it: 12 hex digits, without the
// "sha256:".
func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// dockerLogsView is the sheet of a container's last lines of output.
func (a *App) dockerLogsView(m locales.Messages, tok theme.Tokens, tc *conn) {
	c := ui.Current()
	anew(func() *dockerState { return a.docker }, func(d *dockerState) {
		show(func() bool { return d.logsOpen }, func() {
			modal(&d.logsOpen, func(panel ui.Element) {
				sheet(panel, tok)
				ui.Column().Style(style.Gap(12), style.Width(720)).Children(func() {
					ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
						tile(icons.Logs, theme.Brand, 36)
						ui.Column().Style(style.Gap(2), style.Grow(1), style.Shrink(1)).Children(func() {
							anew(func() string { return m.DockerLogsOf(d.logsName) }, func(v string) {
								sheetTitle(v)
							})
							ui.Text(m.DockerLogsNote(strconv.Itoa(dockerLogLines))).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
						})
						show(func() bool { return d.logsBusy }, func() {
							ui.Spinner()
						})
						liveIconButton(func() IconButton { return IconButton{Icon: icons.Refresh, Label: m.Refresh(), Disabled: d.logsBusy} }, func() {
							a.dockerLogs(tc, d.logsRef, d.logsName)
						})
					})
					ui.ScrollView().Key("logs").Style(style.Height(420), style.Width(style.Fill), style.Radius(theme.RadiusControl), style.Background(tok.Fill)).Children(func() {
						text := func() string {
							text := d.logs
							switch {
							case d.logsErr != "":
								text = d.logsErr
							case !d.logsBusy && strings.TrimSpace(text) == "":
								text = m.DockerNoLogs()
							}
							return text
						}
						t := ui.Text(val(text)).Style(style.FontSize(theme.Caption), style.Padding(10, 12)).Selectable()
						t.Style(style.Dynamic(val(func() style.Attr {
							if a.fonts.term != "" {
								return style.Of(style.Font(a.fonts.term))
							}
							return style.Of()
						})))
					})
					ui.Row().Style(style.Gap(8)).Children(func() {
						ui.Spacer()
						pill(m.Copy(), false, false, func() bool { return d.logsBusy || d.logs == "" }, func() {
							c.WriteClipboard(d.logs)
							c.AddToast(ui.Toast{Title: m.Copied(), Type: "success"})
						})
						pill(m.Close(), true, false, false, func() {
							d.logsOpen = false
						})
					})
				})
			})
		})
	})
}
