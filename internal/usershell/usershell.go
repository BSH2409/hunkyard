// Package usershell runs a command that the user wrote, with everything it starts.
package usershell

import (
	"context"
	"os/exec"
	"time"

	"github.com/BSH2409/hunkyard/internal/localonly"
)

// Command stops the command and its children when ctx ends.
func Command(ctx context.Context, command, dir string) *exec.Cmd {
	shell := inOwnTree(ctx, command)
	shell.Dir = dir
	shell.Env = localonly.UserEnvironment()
	shell.Cancel = func() error { return killTree(shell.Process) }
	// A child the command left behind can hold the output open.
	shell.WaitDelay = time.Second
	return shell
}
