//go:build !windows

package selfupdate

import (
	"os/exec"
	"syscall"
)

func detachProcess(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// shieldFromTerminalSignals keeps Ctrl+C at the terminal from reaching
// command, which still writes to the terminal.
func shieldFromTerminalSignals(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
