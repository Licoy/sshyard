package app

import (
	"strings"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// snippetVarsFor is where a snippet's filled-in body goes: the label of
// the sheet's button and, when the sheet takes the place of another, the
// owner of that one, leave hiding it and back showing it again.
type snippetVarsFor struct {
	submit func(locales.Messages) string
	owner  any
	leave  func()
	back   func()
}

// snippetVarForm is the sheet asking for the variables of a snippet's
// body. The body and the values stay in memory, for this one run.
type snippetVarForm struct {
	name, body string
	vars       []assets.SnippetVar
	vals       []string
	err        string
	to         snippetVarsFor
	// run takes the filled-in body; an error keeps the sheet open.
	run func(text string) error
}

// fillSnippet runs run with the body of the snippet name, its variables
// filled in: at once when it has none, else once the sheet asking for them
// is filled in. The error is run's, or why the body cannot be filled in.
func (a *App) fillSnippet(name, body string, to snippetVarsFor, run func(text string) error) error {
	vars := assets.SnippetVars(body)
	if len(vars) == 0 {
		text, err := assets.ExpandSnippet(body, nil)
		if err != nil {
			return err
		}
		return run(text)
	}
	a.closeSnippetVars()
	f := &snippetVarForm{name: name, body: body, vars: vars, vals: make([]string, len(vars)), to: to, run: run}
	for i, v := range vars {
		f.vals[i] = v.Default
	}
	if to.leave != nil {
		to.leave()
	}
	a.snippets.vars, a.snippets.varsShowing = f, true
	return nil
}

// values are the sheet's values by variable name.
func (f *snippetVarForm) values() map[string]string {
	out := make(map[string]string, len(f.vars))
	for i, v := range f.vars {
		out[v.Name] = f.vals[i]
	}
	return out
}

// submitSnippetVars runs the sheet's body as filled in, closing it unless
// that fails.
func (a *App) submitSnippetVars(m locales.Messages) {
	f := a.snippets.vars
	if f == nil {
		return
	}
	text, err := assets.ExpandSnippet(f.body, f.values())
	if err == nil {
		err = f.run(text)
	}
	if err != nil {
		f.err = snippetErrorText(m, err)
		return
	}
	a.closeSnippetVars()
}

// closeSnippetVars closes the sheet, forgetting what was typed in it, and
// shows the sheet it took the place of again.
func (a *App) closeSnippetVars() {
	f := a.snippets.vars
	if f == nil {
		return
	}
	a.snippets.vars, a.snippets.varsShowing = nil, false
	if f.to.back != nil {
		f.to.back()
	}
}

// snippetVarsKeep reports whether the variables sheet stands in for the
// sheet of owner, which is to stay.
func (a *App) snippetVarsKeep(owner any) bool {
	return a.snippets.vars != nil && a.snippets.vars.to.owner == owner
}

// snippetModeLabel names the action sending a snippet, as it sends.
func snippetModeLabel(enter bool) func(locales.Messages) string {
	if enter {
		return locales.Messages.SnippetSendEnter
	}
	return locales.Messages.SnippetInsert
}

// snippetVarsSheet asks for the variables of a snippet's body, one field
// each, showing the body as it will be.
func (a *App) snippetVarsSheet(m locales.Messages) {
	anew(func() *snippetVarForm { return a.snippets.vars }, func(f *snippetVarForm) {
		if f == nil {
			return
		}
		tok := currentTokens()
		modal(&a.snippets.varsShowing, func(panel ui.Element) {
			sheet(panel, tok)
			ui.Column().Style(s.Width(440), s.Gap(theme.Space(3)), s.Shrink(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Gap(theme.Space(0.5))).Children(func() {
					sheetTitle(m.SnippetVarsTitle())
					ui.Text(val(func() string { return f.name })).Style(s.FontSize(theme.Footnote), s.TextColor(tok.TextMuted), s.SingleLine(true))
				})
				sheetScroll(ui.ScrollView().Key("snippet:vars").Style(s.Shrink(1), s.MinHeight(0))).Children(func() {
					ui.Form(func() {
						rows(func() []assets.SnippetVar { return f.vars }, func(i int, v assets.SnippetVar) {
							ui.Field(v.Name, func() {
								in := formTextInput(&f.vals[i]).OnSubmit(func() {
									a.submitSnippetVars(m)
								}).Label(v.Name).Style(s.Font(a.termFamily()))
								if !v.HasDefault {
									in.Placeholder(m.SnippetVarRequired())
								}
								if i == 0 {
									in.AutoFocus()
									a.snippets.varsHold.apply(f, in)
								}
							})
						})
						ui.Field(m.SnippetVarsPreview(), func() {
							ui.ScrollView().Key("snippet:vars:preview").Style(s.Width(s.Fill), s.MaxHeight(theme.Space(30)), s.Radius(theme.RadiusSmall), s.BorderWidth(1), s.BorderColor(tok.Line), s.Dynamic(val(func() s.Attr { return s.Background(a.contentSurfaceFill(tok.Inset)) }))).Children(func() {
								ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space(2), theme.Space(2.5))).Children(func() {
									ui.Text(val(func() string { return assets.PreviewSnippet(f.body, f.values()) })).Style(s.FontSize(theme.Footnote), s.Dynamic(val(func() s.Attr { return s.Font(a.termFamily()) })))
								})
							})
						})
					})
				})
				show(func() bool { return f.err != "" }, func() {
					ui.Text(val(func() string { return f.err })).Style(s.FontSize(theme.Footnote), s.TextColor(tok.Danger))
				})
				ui.Row().Style(s.Gap(theme.Space(2))).Children(func() {
					ui.Spacer()
					pill(m.Cancel(), false, false, false, func() {
						a.snippets.varsShowing = false
					})
					pill(f.to.submit(m), true, false, false, func() {
						a.submitSnippetVars(m)
					})
				})
			})
		})
		when(func() bool { return !a.snippets.varsShowing && a.snippets.vars == f }, func() {
			a.closeSnippetVars()
		})
	})
}

// snippetVarsNote is the line under a snippet's body in its sheet: the
// variables it has, or how to write one.
func snippetVarsNote(m locales.Messages, body string) string {
	vars := assets.SnippetVars(body)
	if len(vars) == 0 {
		return m.SnippetVarsHint("{{host}}", "{{port:22}}", `\{{`)
	}
	names := make([]string, len(vars))
	for i, v := range vars {
		names[i] = v.Name
	}
	return m.SnippetVarsFound(strings.Join(names, ", "))
}
