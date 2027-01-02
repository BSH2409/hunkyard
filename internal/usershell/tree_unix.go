//go:build !windows

package usershell

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"syscall"
)

// inOwnTree gives the command its own process group, which killTree stops.
func inOwnTree(ctx context.Context, command string) *exec.Cmd {
	shell := exec.CommandContext(ctx, cmp.Or(os.Getenv("SHELL"), "/bin/sh"), "-c", command)
	shell.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return shell
}

func killTree(process *os.Process) error { return syscall.Kill(-process.Pid, syscall.SIGKILL) }

// KillLeftovers stops what a command left running after it ended.
func KillLeftovers(shell *os.Process) { _ = killTree(shell) }
