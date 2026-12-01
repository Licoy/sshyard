//go:build !windows

package session

import (
	"os/exec"
	"syscall"
)

// preConnectProc runs cmd in a process group of its own, which killGroup
// ends with everything in it.
func preConnectProc(cmd *exec.Cmd, _ string) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
}
