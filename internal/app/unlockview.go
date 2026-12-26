package app

import (
	"errors"
	"os"
	"strconv"
	"syscall"

	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) unlockView() {
	c := ui.Current()
	tok := currentTokens()
	m := locales.In(c.Locale())
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tok.Canvas), s.TextColor(tok.Text)).Children(func() {
		ui.Row().Key("locked-title").Style(s.Height(bandHeight()), s.Width(s.Fill)).DragWindow().Children(func() {
			ui.Spacer()
			a.windowButtons(m, tok)
		})
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space(4))).Children(func() {
			sheetTitle(m.SecretsLockedTitle())
			ui.Text(m.SecretsLockedBody()).Style(s.FontSize(theme.Body), s.TextColor(tok.TextMuted), s.MaxWidth(480))
			label := func() string {
				label := m.SecretsRetry()
				if a.unlock.busy {
					label = m.SecretsAuthorizing()
				}
				return label
			}
			show(func() bool { return !a.unlock.modal }, func() {
				pill(label, true, false, func() bool { return a.unlock.busy }, func() {
					a.retryUnlock()
				})
			})
		})
	})
	a.unlockModal(m, tok)
	a.masterPasswordView(m)
}

func (a *App) secretsBanner(m locales.Messages, tok theme.Tokens) {
	ui.Row().Key("secrets-status").Style(s.Width(s.Fill), s.Padding(theme.Space(2)), s.Gap(theme.Space(2)), s.Align(s.Center)).Children(func() {
		ui.Text(m.SecretsLockedTitle()).Style(s.FontSize(theme.Caption), s.TextColor(tok.TextMuted))
		ui.Spacer()
		label := func() string {
			label := m.SecretsRetry()
			if a.unlock.busy {
				label = m.SecretsAuthorizing()
			}
			return label
		}
		show(func() bool { return !a.unlock.modal }, func() {
			pill(label, false, false, func() bool { return a.unlock.busy }, func() {
				a.withSecrets(nil)
			})
		})
	})
}

func (a *App) unlockModal(m locales.Messages, tok theme.Tokens) {
	c := ui.Current()
	show(func() bool { return a.unlock.modal }, func() {
		modal(&a.unlock.modal, func(panel ui.Element) {
			sheet(panel, tok)
			ui.Column().Style(s.Width(440), s.Gap(theme.Space(4))).Children(func() {
				sheetTitle(m.SecretsUnlockFailed())
				ui.Text(m.SecretsUnlockSafety()).Style(s.FontSize(theme.Body))
				ui.Text(val(func() string { return unlockErrorText(m, a.unlock.err) })).Style(s.FontSize(theme.Footnote), s.TextColor(tok.Danger))
				var linux *keychain.LinuxServiceError
				diagnose := func() bool { return errors.As(a.unlock.err, &linux) }
				fallback := func() bool { return masterStage(a.unlock.err) && a.kc != nil && a.kc.CanUsePassword() }
				show(func() bool { return diagnose() || fallback() }, func() {
					ui.Row().Style(s.Gap(theme.Space(2))).Children(func() {
						// The service's own message names no secret, only why it failed.
						show(diagnose, func() {
							pill(m.CopyDiagnostics(), false, false, false, func() {
								c.WriteClipboard(linux.Err.Error())
								c.AddToast(ui.Toast{Title: m.Copied()})
							})
						})
						ui.Spacer()
						show(fallback, func() {
							pill(m.UseMasterPasswordEllipsis(), false, false, false, func() {
								a.unlock.modal = false
								a.openMasterPassword(masterPwSetup)
							})
						})
					})
				})
				ui.Row().Style(s.Gap(theme.Space(2))).Children(func() {
					ui.Spacer()
					pill(m.Cancel(), false, false, false, func() {
						a.unlock.modal = false
						a.unlock.after = nil
					})
					a.unlock.hold.apply(a.unlock.err, pill(m.SecretsRetry(), true, false, false, a.retryUnlock))
				})
			})
		})
		when(func() bool { return !a.unlock.modal && !a.unlock.busy && !a.masterPwOpen }, func() {
			a.unlock.after = nil
		})
	})
}

// masterStage is a failure to read, create or check the system keychain's
// master key, which a local master password may stand in for.
func masterStage(err error) bool {
	var op *keychain.OpError
	if !errors.As(err, &op) {
		return false
	}
	switch op.Op {
	case "master-read", "master-write", "master-verify":
		return !errors.Is(err, keychain.ErrMasterMissing) && !errors.Is(err, keychain.ErrMasterInvalid)
	}
	return false
}

// Only known reasons and operation names enter the interface, never raw errors.
func unlockErrorText(m locales.Messages, err error) string {
	reason := unlockErrorReason(m, err)
	stage := m.SecretsStageOpen()
	var op *keychain.OpError
	if errors.As(err, &op) {
		switch op.Op {
		case "lock":
			stage = m.SecretsStageLock()
		case "master-read":
			stage = m.SecretsStageReadMaster()
		case "master-write":
			stage = m.SecretsStageWriteMaster()
		case "master-verify":
			stage = m.SecretsStageVerifyMaster()
		case "master-password":
			stage = m.SecretsStageMasterPassword()
		case "master-password-write":
			stage = m.SecretsStageWriteMasterPassword()
		case "file-read":
			stage = m.SecretsStageReadFile()
		case "file-decrypt":
			stage = m.SecretsStageDecrypt()
		case "file-write":
			stage = m.SecretsStageWriteFile()
		}
	}
	return m.SecretsFailureDetail(stage, reason)
}

func unlockErrorReason(m locales.Messages, err error) string {
	var linux *keychain.LinuxServiceError
	if errors.As(err, &linux) {
		return linuxServiceReason(m, linux.Kind)
	}
	reason := m.SecretsReasonSystem()
	switch {
	case errors.Is(err, os.ErrPermission):
		reason = m.SecretsReasonPermission()
	case errors.Is(err, os.ErrNotExist):
		reason = m.SecretsReasonNotFound()
	case errors.Is(err, syscall.ENOSPC):
		reason = m.SecretsReasonDiskFull()
	case errors.Is(err, keychain.ErrBusy):
		reason = m.SecretsReasonBusy()
	case errors.Is(err, keychain.ErrMasterMissing):
		reason = m.SecretsReasonMasterMissing()
	case errors.Is(err, keychain.ErrMasterInvalid):
		reason = m.SecretsReasonMasterInvalid()
	case errors.Is(err, keychain.ErrCorrupt):
		reason = m.SecretsReasonCorrupt()
	case errors.Is(err, keychain.ErrVersion):
		reason = m.SecretsReasonVersion()
	case errors.Is(err, keychain.ErrUnavailable):
		reason = m.SecretsReasonUnavailable()
	case errors.Is(err, keychain.ErrPasswordRequired):
		reason = m.SecretsReasonPasswordRequired()
	case errors.Is(err, keychain.ErrPasswordSetup):
		reason = m.SecretsReasonPasswordSetup()
	}
	var system *keychain.SystemError
	if errors.As(err, &system) {
		switch system.Code {
		case -128:
			reason = m.SecretsReasonCancelled()
		case -25293:
			reason = m.SecretsReasonAuthentication()
		case -25308:
			reason = m.SecretsReasonInteraction()
		case -25291:
			reason = m.SecretsReasonUnavailable()
		}
		reason = m.SecretsSystemCode(reason, strconv.Itoa(system.Code))
	}
	return reason
}

func linuxServiceReason(m locales.Messages, kind keychain.LinuxServiceErrorKind) string {
	switch kind {
	case keychain.LinuxServiceDependency:
		return m.SecretsReasonLinuxDependency()
	case keychain.LinuxServiceSessionBus:
		return m.SecretsReasonLinuxSessionBus()
	case keychain.LinuxServiceAccessDenied:
		return m.SecretsReasonLinuxAccessDenied()
	case keychain.LinuxServiceStartFailed:
		return m.SecretsReasonLinuxStartFailed()
	case keychain.LinuxServiceLocked:
		return m.SecretsReasonLinuxLocked()
	case keychain.LinuxServiceMissing:
		return m.SecretsReasonLinuxMissing()
	case keychain.LinuxServiceTimeout:
		return m.SecretsReasonLinuxTimeout()
	default:
		return m.SecretsReasonLinuxUnknown()
	}
}
