//go:build windows

// Package procgroup stops a command together with everything it started.
package procgroup

import "os/exec"

// KillOnCancel keeps the default kill on Windows; WaitDelay bounds the wait.
func KillOnCancel(*exec.Cmd) {}
