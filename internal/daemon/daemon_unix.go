//go:build !windows

package daemon

import "syscall"

// The daemon detaches into its own session so it survives a terminal hang-up.
func daemonSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		Setsid: true,
	}
}
