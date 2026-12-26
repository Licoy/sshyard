package app

import (
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/ai/agent"
	"github.com/Licoy/sshyard/internal/ai/policy"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// toolCard keeps the operation, approval and execution status visible while
// risk, command, output and other details stay folded until explicitly
// opened; a failure's reason also sits beside its remote/local destination.
func (a *App) toolCard(cn *conn, it func() *aiItem, tok theme.Tokens, m locales.Messages) {
	card := func() agent.ToolCard { return it().tool }
	ui.Column().Style(s.Width(s.Fill), s.Radius(theme.RadiusControl), s.Background(tok.Fill), s.BorderWidth(0.5), s.BorderColor(tok.Line), s.Overflow(s.Clip)).Children(func() {
		ui.Row().Key("toolhead").Style(s.Padding(theme.Space(1)), s.Gap(theme.Space(2)), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			liveIconButton(func() IconButton {
				if it().open {
					return IconButton{Icon: icons.Expand, Label: m.AiToolCollapse(), Active: true, Toggle: true, Size: Small}
				}
				return IconButton{Icon: icons.Collapse, Label: m.AiToolExpand(), Toggle: true, Size: Small}
			}, func() {
				it().open = !it().open
			})
			ui.Icon(icons.Skill.SVG).Style(s.Width(Small), s.Height(Small), s.NoShrink(true), s.TextColor(tok.TextMuted))
			ui.Text(val(func() string { return toolName(m, card()) })).Style(s.FontWeight(600), s.FontSize(theme.Footnote), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			ui.Spacer()
			anew(func() int {
				switch card().Verdict {
				case "auto", "full", "reviewer", "user":
					return 1
				}
				return 0
			}, func(v int) {
				switch v {
				case 1: // "auto", "full", "reviewer", "user"
					ui.Text(val(func() string { return m.AiToolApproved(verdictText(m, card().Verdict)) })).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted), s.SingleLine(true), s.NoShrink(true))
				}
			})
			status := func() string { v, _ := toolStatus(m, card(), tok); return v }
			tint := func() s.Color { _, v := toolStatus(m, card(), tok); return v }
			ui.Text(val(status)).Style(s.FontSize(theme.Caption), s.FontWeight(500), s.SingleLine(true), s.NoShrink(true), s.Dynamic(val(func() s.Attr { return s.TextColor(tint()) })))
		})
		show(func() bool { return it().open }, func() {
			anew(card, func(v agent.ToolCard) {
				a.toolDetails(cn, v, tok, m)
			})
		})
	})
}

func toolFailureText(m locales.Messages, card agent.ToolCard) string {
	if card.Phase != "done" || card.Exit == 0 || card.Status == "cancel" || card.Status == "timeout" {
		return ""
	}
	switch card.Verdict {
	case "reject", "cancel", "timeout":
		return ""
	}
	if card.Output != "" {
		return toolOutput(m, card.Output)
	}
	return m.AiToolFailureNoDetail()
}

// toolFailureReason is the one line of a failure the footer shows, the
// whole of it staying in the output above: the first line saying more
// than the exit code, shortened.
func toolFailureReason(text string) string {
	exit := ""
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
		case strings.HasPrefix(line, "exit code: "):
			if exit == "" {
				exit = line
			}
		default:
			return clipPreview(line)
		}
	}
	return clipPreview(exit)
}

func toolName(m locales.Messages, card agent.ToolCard) string {
	switch card.Name {
	case "run_command":
		return m.AiToolCommand()
	case "host_info":
		return m.AiToolHostInfo()
	case "pane_output":
		return m.AiToolPaneOutput()
	case "list_dir":
		return m.AiToolListDir()
	case "read_file":
		return m.AiToolReadFile()
	case "search_files":
		return m.AiToolSearchFiles()
	case "write_file":
		return m.AiToolWriteFile()
	case "terminal_send":
		return m.AiToolTerminalSend()
	case "terminal_key":
		return m.AiToolTerminalKey()
	}
	if card.Name != "" {
		return card.Name
	}
	return m.AiToolAction()
}

func toolStatus(m locales.Messages, card agent.ToolCard, tok theme.Tokens) (string, s.Color) {
	switch card.Status {
	case "cancel":
		return m.AiVerdictCancel(), tok.TextMuted
	case "timeout":
		return m.AiVerdictTimeout(), tok.Warning
	}
	switch card.Verdict {
	case "cancel":
		return m.AiVerdictCancel(), tok.TextMuted
	case "timeout":
		return m.AiVerdictTimeout(), tok.Warning
	case "reject":
		return m.AiVerdictReject(), tok.Warning
	}
	if card.Phase != "done" {
		return m.AiToolRunning(), tok.Accent
	}
	if card.Exit == 0 {
		return m.AiToolSucceeded(), tok.Success
	}
	return m.AiToolFailed(), tok.Danger
}

func (a *App) toolDetails(cn *conn, card agent.ToolCard, tok theme.Tokens, m locales.Messages) {
	// An ACP agent's own tools are not graded: no risk to show for them.
	if card.Risk != "" || card.Command != "" {
		ui.Row().Style(s.Padding(theme.Space(1), theme.Space(2)), s.Gap(theme.Space(2)), s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			if card.Risk != "" {
				ui.Text(riskText(m, card.Risk)).Style(s.FontSize(theme.Caption), s.TextColor(riskTint(tok, card.Risk)))
			}
			ui.Spacer()
			if card.Command != "" {
				a.codeActions(cn, func() string { return card.Command }, true, func() bool { return false }, m)
			}
		})
	}
	what := card.Command
	if what == "" {
		what = card.Path
	}
	if what != "" {
		toolDetailText(what, tok.Text, theme.Footnote)
	}
	if card.Dir != "" {
		toolDetailText(card.Dir, tok.TextMuted, theme.Caption)
	}
	if card.Review != "" {
		ui.Text(m.AiReviewNote()+": "+reviewNoteText(m, card.Review)).Key("review").Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted), s.Padding(theme.Space(1), theme.Space(2)))
	}
	if !card.Run && card.Refusal != "" {
		toolDetailText(toolOutput(m, card.Refusal), tok.TextMuted, theme.Caption)
	}
	if card.Diff != "" {
		toolDetailText(card.Diff, tok.Text, theme.Caption)
	}
	if card.Output != "" && card.Phase == "done" {
		gutterScroll(ui.ScrollView().Key("out").Style(s.MaxHeight(220), s.Width(s.Fill))).Children(func() {
			toolDetailText(toolOutput(m, card.Output), tok.Text, theme.Caption)
		})
	}
	where := func() string {
		where := m.AiWhereRemote(a.pv(cn.host.Label()))
		if card.Where == string(policy.Local) {
			where = m.AiWhereLocal()
		}
		return where
	}
	reason := toolFailureReason(toolFailureText(m, card))
	ui.Row().Key("toolfoot").Style(s.Padding(theme.Space(1), theme.Space(2)), s.Gap(theme.Space(2)), s.Width(s.Fill)).Children(func() {
		ui.Text(val(where)).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted), s.SingleLine(true), s.Shrink(1)).Tooltip(val(where))
		if reason != "" {
			ui.Text(reason).Style(s.FontSize(theme.Caption), s.TextColor(tok.Danger), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).Tooltip(reason)
		}
		if card.Phase == "done" && card.Run {
			ui.Spacer()
			// What is typed into a terminal has no exit code to show.
			if card.Exit >= 0 && card.Name != "terminal_send" && card.Name != "terminal_key" {
				tint := tok.TextMuted
				if card.Exit != 0 {
					tint = tok.Danger
				}
				ui.Text(m.AiExit(strconv.Itoa(card.Exit))).Style(s.FontSize(theme.Caption), s.TextColor(tint), s.SingleLine(true))
			}
			ui.Text(m.AiDuration(strconv.FormatInt(card.DurMS, 10))).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted), s.SingleLine(true))
		}
	})
}

func toolDetailText(text string, tint s.Color, size float32) {
	ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space(1), theme.Space(2))).Selectable().Children(func() {
		ui.Text(text).Style(s.Font("monospace"), s.FontSize(size), s.TextColor(tint))
	})
}
