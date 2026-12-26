package app

import (
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/rdplaunch"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// rdpSecurities are the security choices of an RDP host, in the editor's
// order.
var rdpSecurities = []string{"", "nla", "tls", "rdp"}

// rdpForm is the editor's fields for an RDP host.
type rdpForm struct {
	rdpDomain string
	// rdpSecurity is the index of rdpSecurities; rdpCustom whether the
	// desktop has a fixed size in either client.
	rdpSecurity            int
	rdpCustom              bool
	rdpWidth, rdpHeight    string
	rdpAdmin, rdpClipboard bool
}

// loadRDP fills the RDP fields from h, or the defaults for a new host.
func (f *hostForm) loadRDP(h *assets.Host) {
	f.rdpClipboard, f.rdpWidth, f.rdpHeight = true, "1920", "1080"
	if h == nil || h.RDP == nil {
		return
	}
	o := *h.RDP
	f.rdpDomain, f.rdpAdmin, f.rdpClipboard = o.Domain, o.Admin, !o.NoClipboard
	for i, s := range rdpSecurities {
		if s == o.Security {
			f.rdpSecurity = i
		}
	}
	if o.Width > 0 && o.Height > 0 {
		f.rdpCustom = true
		f.rdpWidth, f.rdpHeight = strconv.Itoa(o.Width), strconv.Itoa(o.Height)
	}
}

// applyRDP puts the RDP fields into h; false with the size not a number.
func (f *hostForm) applyRDP(h *assets.Host) bool {
	if !h.IsRDP() {
		h.RDP = nil
		return true
	}
	o := assets.RDPOptions{
		Domain:      strings.TrimSpace(f.rdpDomain),
		Security:    rdpSecurities[min(max(0, f.rdpSecurity), len(rdpSecurities)-1)],
		Admin:       f.rdpAdmin,
		NoClipboard: !f.rdpClipboard,
	}
	if f.rdpCustom {
		w, err1 := strconv.Atoi(strings.TrimSpace(f.rdpWidth))
		ht, err2 := strconv.Atoi(strings.TrimSpace(f.rdpHeight))
		if err1 != nil || err2 != nil {
			return false
		}
		o.Width, o.Height = w, ht
	}
	h.RDP = &o
	return true
}

// rdpFields are an RDP host's domain and desktop settings.
func (a *App) rdpFields(m locales.Messages, tok theme.Tokens, f *hostForm) {
	show(func() bool { return a.systemDesktop() }, func() {
		sideField("", func() {
			ui.Text(m.RdpSystemHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	})
	sideField(m.FieldRdpDomain(), func() {
		ui.Column().Style(style.Gap(4), style.Width(style.Fill)).Children(func() {
			formTextInput(&f.rdpDomain).Placeholder("CORP").Label(m.FieldRdpDomain()).Style(style.Width(style.Fill))
			ui.Text(m.RdpDomainHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	})
	sideField(m.FieldRdpSecurity(), func() {
		ui.Column().Style(style.Gap(4), style.Width(style.Fill)).Children(func() {
			formSegmented(&f.rdpSecurity, false, m.RdpSecurityAuto(), "NLA", "TLS", "RDP").Label(m.FieldRdpSecurity())
			hint := func() string {
				hint := m.RdpSecurityHint()
				if f.rdpSecurity >= 0 && f.rdpSecurity < len(rdpSecurities) && rdpSecurities[f.rdpSecurity] == "rdp" {
					hint = m.RdpSecurityStandardHint()
				}
				return hint
			}
			ui.Text(val(hint)).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	})
	sideField(m.FieldRdpResolution(), func() {
		ui.Column().Style(style.Gap(6), style.Width(style.Fill)).Children(func() {
			var size int
			linked(&size, func() int {
				size := 0
				if f.rdpCustom {
					size = 1
				}
				return size
			})
			formSegmented(&size, false, m.RdpResolutionFit(), m.RdpResolutionCustom()).Label(m.FieldRdpResolution()).OnChange(func() {
				f.rdpCustom = size == 1
			})
			hint := m.RdpResolutionFitHint()
			show(func() bool { return f.rdpCustom }, func() {
				hint = m.RdpResolutionCustomHint()
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					formTextInput(&f.rdpWidth).Label(m.RdpWidth()).Style(style.Width(80))
					ui.Text("×").Style(style.FontSize(theme.Footnote), style.TextColor(tok.TextMuted))
					formTextInput(&f.rdpHeight).Label(m.RdpHeight()).Style(style.Width(80))
				})
			}, func() {
				if rdplaunch.Supported {
					// The context menu can use either client, whatever the default.
					hint = m.RdpResolutionWindowsHint()
				}
			})
			ui.Text(hint).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	})
	sideField("", func() {
		ui.Column().Style(style.Gap(6)).Children(func() {
			formCheckbox(&f.rdpClipboard, m.RdpClipboard())
			ui.Text(m.RdpClipboardHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
			formCheckbox(&f.rdpAdmin, m.RdpAdminSession())
			ui.Text(m.RdpAdminSessionHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	})
}
