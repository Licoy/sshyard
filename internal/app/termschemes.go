package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// termPalette is the terminal's colors: the chosen scheme's, or the app's
// own for the appearance.
func (a *App) termPalette(tok theme.Tokens) theme.Terminal {
	if sc, ok := theme.FindScheme(a.settings.TerminalScheme, a.settings.TerminalSchemes); ok {
		return sc.Terminal(tok.Terminal)
	}
	return tok.Terminal
}

// schemeSection chooses the terminal's color scheme among the app's own
// colors, the built-in schemes and the imported ones, and imports more.
func (a *App) schemeSection(m locales.Messages, tok theme.Tokens, s *settings.Settings, changed *bool) {
	a.settingsSection(tok, icons.Appearance, m.ColorScheme(), func(g *settingsGroup) {
		grid := ui.Row().Key("schemes").Style(style.Wrap(true), style.Gap(10), style.Padding(14), style.Width(style.Fill))
		fileDrops(grid, tok, func(files []string) {
			for _, p := range files {
				data, err := readSchemeFile(p)
				a.addScheme(m, p, data, err)
			}
		})
		grid.Children(func() {
			card := func(id, name string, pal theme.Terminal) {
				schemeCard(tok, a.termFamily(), id, name, pal, func() bool { return s.TerminalScheme == id }, func() {
					s.TerminalScheme, *changed = id, true
				})
			}
			card("", m.SchemeFollowAppearance(), tok.Terminal)
			rows(func() []theme.Scheme { return append(slices.Clone(theme.Schemes), s.TerminalSchemes...) }, func(_ int, sc theme.Scheme) {
				card(sc.ID, sc.Name, sc.Terminal(tok.Terminal))
			})
		})
		g.row(m.SchemeImport(), m.SchemeImportNote(), func() {
			pill(m.SchemeImportButton(), false, false, func() bool { return a.p.PickFile == nil }, func() {
				a.pickScheme(m)
			})
		})
		rows(func() []theme.Scheme { return s.TerminalSchemes }, func(_ int, sc theme.Scheme) {
			g.row(sc.Name, m.SchemeImported(), func() {
				IconButton{Icon: icons.Delete, Label: m.SchemeDelete(), Danger: true, Size: Small}.Show(func() {
					s.RemoveTerminalScheme(sc.ID)
					*changed = true
				})
			})
		})
	})
}

// schemeCard is one scheme to choose: a little terminal in its colors and
// its name; it reports a click.
func schemeCard(tok theme.Tokens, font string, id, name string, pal theme.Terminal, on func() bool, choose func()) {
	on = val(on)
	b := ui.ButtonBase().Key("scheme:"+id).Label(name).Tooltip(name).Checked(on).Style(style.Width(148), style.Padding(4), style.Radius(theme.RadiusCard), style.Cursor(style.CursorPointer))
	bOver := hoverOf(b)
	b.Style(style.Dynamic(val(func() style.Attr {
		switch {
		case on():

			return style.Of(style.BorderWidth(2), style.BorderColor(tok.Accent))
		case bOver():

			return style.Of(style.BorderWidth(2), style.BorderColor(tok.Text.Alpha(0.25)))
		default:

			return style.Of(style.BorderWidth(2), style.BorderColor(style.Transparent))
		}
	})))
	b.Children(func() {
		ui.Column().Style(style.Gap(6), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Gap(6), style.Padding(8, 10), style.Width(style.Fill), style.Radius(theme.RadiusControl), style.Background(pal.Background), style.BorderWidth(1), style.BorderColor(tok.Line)).Children(func() {
				ui.RichText(func() {
					ui.Text("~ ").Style(style.TextColor(pal.ANSI[4]), style.Font(font))
					ui.Text("$ ls").Style(style.TextColor(pal.Foreground), style.Font(font))
					ui.Text("▍").Style(style.TextColor(pal.Cursor), style.Font(font))
				}).Style(style.FontSize(theme.Footnote), style.SingleLine(true))
				ui.Row().Style(style.Gap(4)).Children(func() {
					for i := 1; i <= 6; i++ {
						ui.Box().Style(style.Width(12), style.Height(12), style.Radius(theme.Capsule), style.Background(pal.ANSI[i]))
					}
				})
			})
			ui.Text(name).Style(style.FontSize(theme.Footnote), style.FontWeight(500), style.SingleLine(true), style.Padding(0, 4))
		})
	})
	b.OnClick(choose)
}

var errSchemeTooLarge = errors.New("color scheme file too large")

// readSchemeFile bounds the read even if the file grows after Stat.
func readSchemeFile(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, &os.PathError{Op: "read", Path: path, Err: os.ErrInvalid}
	}
	if st.Size() > theme.MaxSchemeBytes {
		return nil, errSchemeTooLarge
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, theme.MaxSchemeBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > theme.MaxSchemeBytes {
		return nil, errSchemeTooLarge
	}
	return data, nil
}

// pickScheme imports a scheme through the system's open dialog, off the
// UI thread.
func (a *App) pickScheme(m locales.Messages) {
	title := m.SchemeChooseFile()
	go func() {
		path, err := a.p.PickFile(title)
		if path == "" && err == nil {
			return
		}
		var data []byte
		if err == nil {
			data, err = readSchemeFile(path)
		}
		a.post(func() { a.addScheme(m, path, data, err) })
	}()
}

// addScheme imports the scheme read from path, named after the file, and
// chooses it; one of the same name is replaced.
func (a *App) addScheme(m locales.Messages, path string, data []byte, err error) {
	base := filepath.Base(path)
	if err == errSchemeTooLarge {
		a.toastError(m.ErrSchemeTooLarge(base, humanSize(theme.MaxSchemeBytes)))
		return
	}
	if err != nil {
		a.toastError(m.ErrReadFile(base, err.Error()))
		return
	}
	ext := filepath.Ext(base)
	parse, invalid := theme.ParseITermColors, m.ErrSchemeImport
	if strings.EqualFold(ext, ".scs") {
		parse, invalid = theme.ParseXshellColors, m.ErrXshellSchemeImport
	}
	sc, err := parse(strings.TrimSuffix(base, ext), data)
	if err != nil {
		a.toastError(invalid(base))
		return
	}
	s := a.settings
	s.AddTerminalScheme(sc)
	if err := a.ApplySettings(s); err != nil {
		a.toastError(m.ErrGeneric(err.Error()))
	}
}
