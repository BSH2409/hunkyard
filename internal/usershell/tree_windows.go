//go:build windows

package usershell

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// inOwnTree passes the command line as it is: cmd does not read the quoting
// Go adds to arguments.
func inOwnTree(ctx context.Context, command string) *exec.Cmd {
	shell := exec.CommandContext(ctx, "cmd")
	shell.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd /s /c "` + command + `"`}
	return shell
}

func killTree(process *os.Process) error {
	return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(process.Pid)).Run()
}

// KillLeftovers does nothing: once the shell has ended, Windows can neither name
// its children nor keep another process from taking its ID.
func KillLeftovers(*os.Process) {}
