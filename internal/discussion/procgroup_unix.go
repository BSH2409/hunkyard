//go:build !windows

package discussion

import (
	"os/exec"
	"syscall"
)

// StopWithChildren makes the end of the context also stop what the command started.
func StopWithChildren(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
}
