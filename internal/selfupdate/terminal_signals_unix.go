//go:build !windows

package selfupdate

import (
	"os/exec"
	"syscall"
)

func shieldFromTerminalSignals(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
