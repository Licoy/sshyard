package app

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The details sheet of an image: what docker image inspect says of it,
// the steps that built it and the containers made from it, read as it
// opens and again on Refresh.

// openImage shows the details sheet of the image id and reads them.
func (a *App) openImage(tc *conn, id string) {
	d := a.docker
	if d.imgRef != id {
		d.img, d.imgRead, d.imgErr = session.ImageDetail{}, false, nil
	}
	d.imgOpen, d.imgRef, d.imgRunning = true, id, false
	a.readImage(tc)
}

// readImage reads the details of the image shown.
func (a *App) readImage(tc *conn) {
	d := a.docker
	client := tc.s.Client()
	if client == nil || d.imgRunning {
		return
	}
	d.imgRunning = true
	gen, ref := d.gen, d.imgRef
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
		det, err := session.DockerImageInspect(ctx, client, ref)
		cancel()
		a.post(func() {
			if d.gen != gen || d.imgRef != ref {
				return
			}
			d.imgRunning, d.imgErr = false, err
			if err == nil {
				d.img, d.imgRead = det, true
			}
		})
	}()
}

// dockerImageView is the details sheet of the image chosen.
func (a *App) dockerImageView(m locales.Messages, tok theme.Tokens, tc *conn) {
	c := ui.Current()
	anew(func() *dockerState { return a.docker }, func(d *dockerState) {
		show(func() bool { return d.imgOpen }, func() {
			i := func() int {
				return slices.IndexFunc(d.info.Images, func(im session.Image) bool { return im.ID == d.imgRef })
			}
			// The image may be removed while its details show.
			when(func() bool { return i() < 0 }, func() { d.imgOpen = false })
			show(func() bool { return i() >= 0 }, func() {
				im := func() session.Image { return d.info.Images[i()] }
				w := func() float32 { return c.Size().Get().Width }
				h := func() float32 { return c.Size().Get().Height }
				fam := func() string { return a.termFamily() }
				modal(&d.imgOpen, func(panel ui.Element) {
					sheet(panel, tok)
					ui.Column().Style(style.Gap(14), style.Dynamic(val(func() style.Attr {
						return style.Of(style.Width(min(880, w()-theme.Space(20))), style.Height(min(760, h()-theme.Space(24))))
					}))).Children(func() {
						ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
							tile(icons.Docker, theme.Brand, 36)
							ui.Column().Style(style.Gap(2), style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
								anew(func() string { return im().Ref() }, func(v string) {
									sheetTitle(v)
								})
								ui.Text(val(func() string { return im().Size + " · " + im().Created })).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true))
							})
							show(func() bool { return d.imgRunning }, func() {
								ui.Spinner()
							})
							liveIconButton(func() IconButton { return IconButton{Icon: icons.Refresh, Label: m.Refresh(), Disabled: d.imgRunning} }, func() {
								d.imgErr = nil
								a.readImage(tc)
							})
							show(func() bool { return d.busy != "" }, func() {
								ui.Spinner()
							})
							liveIconButton(func() IconButton {
								return IconButton{Icon: icons.Delete, Label: m.DockerRemoveImage(), Danger: true, Disabled: d.busy != ""}
							}, func() {
								d.confirm, d.confirmRef, d.confirmImg = true, im().ID, true
							})
						})
						sheetScroll(ui.ScrollView().Key("imgdetail").Style(style.Grow(1), style.Shrink(1), style.MinHeight(0))).Children(func() {
							ui.Column().Style(style.Gap(12), style.Width(style.Fill)).Children(func() {
								show(func() bool { return d.imgErr != nil }, func() {
									ui.Row().Key("imgerr").Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Radius(theme.RadiusControl), style.Background(tok.Warning.Alpha(0.12)), style.BorderWidth(1), style.BorderColor(tok.Warning.Alpha(0.3))).Children(func() {
										ui.Icon(icons.Warning.SVG).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tok.Warning))
										ui.Text(val(func() string { return dockerErrText(m, d.imgErr) })).Style(style.FontSize(theme.Footnote), style.Shrink(1))
									})
								})
								show(func() bool { return !d.imgRead }, func() {
									show(func() bool { return d.imgErr == nil }, func() {
										panelNote(tok, m.Loading())
									})
								}, func() {
									in := func() session.ImageInspect { return d.img.Inspect }
									{
										type made struct {
											a string
											b session.Image
										}
										anew(func() made { return made{fam(), im()} }, func(v made) {
											a.imgOverview(m, tok, v.a, v.b)
										})
									}
									a.imgContainers(m, tok, tc)
									{
										type made struct {
											a string
											b [][2]string
										}
										anewValue(func() made { return made{fam(), envPairs(in().Config.Env)} }, func(v made) {
											a.ctrPairs(tok, v.a, "env", icons.LocalShell, m.DockerEnv(), v.b, true)
										})
									}
									{
										type made struct {
											a string
											b [][2]string
										}
										anewValue(func() made { return made{fam(), labelPairs(in().Config.Labels)} }, func(v made) {
											a.ctrPairs(tok, v.a, "labels", icons.FileCode, m.DockerLabels(), v.b, false)
										})
									}
									anew(fam, func(v string) {
										a.imgHistory(m, tok, v)
									})
								})
							})
						})
						ui.Row().Style(style.Gap(8)).Children(func() {
							ui.Spacer()
							pill(m.Close(), true, false, false, func() {
								d.imgOpen = false
							})
						})
					})
				})
			})
		})
	})
}

// imgOverview is what the image is and what it runs.
func (a *App) imgOverview(m locales.Messages, tok theme.Tokens, fam string, im session.Image) {
	in := func() session.ImageInspect { return a.docker.img.Inspect }
	a.panelCard(tok, "overview", icons.Info, tok.TintAt(1), m.DockerOverview(), "", func() {
		{
			type made struct {
				a string
				b string
				c string
				d string
				e string
				f string
				g string
			}
			anew(func() made {
				return made{shortID(in().ID), orDash(m, dockerTime(in().Created)), orDash(m, in().Platform()), strconv.Itoa(len(in().RootFS.Layers)), orDash(m, in().Config.User), orDash(m, in().DockerVersion), orDash(m, in().Author)}
			}, func(v made) {
				facts(tok, fam,
					"ID", v.a, m.ColSize(), orDash(m, im.Size),
					m.DockerColCreated(), v.b, m.DockerPlatform(), v.c,
					m.DockerLayers(), v.d, m.DockerUser(), v.e,
					m.DockerBuiltWith(), v.f, m.DockerAuthor(), v.g,
				)
			})
		}
		anew(func() string { return orDash(m, strings.Join(in().RepoTags, ", ")) }, func(v string) {
			wideFact(tok, fam, m.DockerRepoTags(), v)
		})
		anew(func() string { return orDash(m, strings.Join(in().RepoDigests, "\n")) }, func(v string) {
			wideFact(tok, fam, m.DockerDigests(), v)
		})
		anew(func() string { return orDash(m, strings.Join(in().Config.Entrypoint, " ")) }, func(v string) {
			wideFact(tok, fam, m.DockerEntrypoint(), v)
		})
		anew(func() string { return orDash(m, strings.Join(in().Config.Cmd, " ")) }, func(v string) {
			wideFact(tok, fam, m.DockerCommand(), v)
		})
		anew(func() string { return orDash(m, in().Config.WorkingDir) }, func(v string) {
			wideFact(tok, fam, m.DockerWorkDir(), v)
		})
		anew(func() string {
			return orDash(m, strings.Join(slices.Sorted(maps.Keys(in().Config.ExposedPorts)), ", "))
		}, func(v string) {
			wideFact(tok, fam, m.DockerExposed(), v)
		})
		anew(func() string { return orDash(m, strings.Join(slices.Sorted(maps.Keys(in().Config.Volumes)), ", ")) }, func(v string) {
			wideFact(tok, fam, m.DockerVolumes(), v)
		})
	})
}

// imgContainers are the containers made from the image; a right click on
// one opens its menu.
func (a *App) imgContainers(m locales.Messages, tok theme.Tokens, tc *conn) {
	cs := func() []session.Container { return a.docker.img.Containers }
	anew(func() string { return m.DockerContainers(strconv.Itoa(len(cs()))) }, func(v string) {
		a.panelCard(tok, "imgctrs", icons.Docker, tok.TintAt(2), v, "", func() {
			show(func() bool { return len(cs()) == 0 }, func() {
				panelNote(tok, m.DockerImageUnused())
			}, func() {
				rows(cs, func(i int, ct session.Container) {
					row := ui.Row().Key(i).Style(style.Gap(8), style.Width(style.Fill), style.Align(style.Center)).Children(func() {
						dot(stateTint(tok, ct.State))
						ui.Text(ct.Name).Style(style.FontSize(theme.Footnote), style.FontWeight(500), style.SingleLine(true), style.Shrink(1))
						ui.Spacer()
						ui.Text(ct.Status).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.SingleLine(true), style.NoShrink(true))
					})
					a.contextMenu(row, func() []menuEntry { return a.containerEntries(m, tc, ct.ID) })
				})
			})
		})
	})
}

// imgHistory are the steps that built the image, the last first.
func (a *App) imgHistory(m locales.Messages, tok theme.Tokens, fam string) {
	ls := func() []session.ImageLayer { return a.docker.img.History }
	show(func() bool { return !(len(ls()) == 0) }, func() {
		anew(func() string { return strconv.Itoa(len(ls())) }, func(v string) {
			a.panelCard(tok, "history", icons.History, tok.TintAt(5), m.DockerHistory(), v, func() {
				rows(ls, func(i int, l session.ImageLayer) {
					if i > 0 {
						ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(tok.Line))
					}
					ui.Row().Key(i).Style(style.Gap(10), style.Width(style.Fill), style.Align(style.Start)).Children(func() {
						ui.Text(l.Size).Style(style.Font(fam), style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Width(64), style.NoShrink(true), style.SingleLine(true))
						ui.Text(l.Created).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted), style.Width(96), style.NoShrink(true), style.SingleLine(true))
						ui.Text(l.Step()).Style(style.Font(fam), style.FontSize(theme.Caption), style.Grow(1), style.Shrink(1), style.MinWidth(0)).Selectable()
					})
				})
			})
		})
	})
}
