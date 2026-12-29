//go:build !windows

package detached

import (
	"os/exec"
	"syscall"
)

func separate(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
