//go:build windows

package session

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// preConnectProc runs cmd without a console window of its own, with line
// as its whole command line when there is one (CMD's).
func preConnectProc(cmd *exec.Cmd, line string) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW, CmdLine: line}
}

func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
