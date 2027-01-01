//go:build !windows

// Package procgroup stops a command together with everything it started.
package procgroup

import (
	"os/exec"
	"syscall"
)

// KillOnCancel gives the command its own process group and makes the end of its context
// kill that group, so that what the command started (a shell's `sleep`, a CLI's
// subprocesses) stops too instead of holding the output pipe open. Call it before Start.
func KillOnCancel(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
}
