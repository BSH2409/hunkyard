//go:build !windows

package turntests

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"syscall"
)

// shellCommand gives the command its own process group, which killTree stops.
func shellCommand(ctx context.Context, command string) *exec.Cmd {
	shell := exec.CommandContext(ctx, cmp.Or(os.Getenv("SHELL"), "/bin/sh"), "-c", command)
	shell.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return shell
}

func killTree(process *os.Process) error { return syscall.Kill(-process.Pid, syscall.SIGKILL) }

func killLeftovers(shell *os.Process) { _ = killTree(shell) }
