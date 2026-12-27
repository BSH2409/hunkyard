//go:build windows

package daemon

import "syscall"

// A new process group, so Ctrl+C in the parent console doesn't propagate to the
// daemon. We deliberately do NOT set DETACHED_PROCESS: combining it with handle
// inheritance for the readiness pipe is fragile and breaks the port handshake.
//
// CREATE_NEW_PROCESS_GROUP = 0x00000200.
func daemonSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		CreationFlags: 0x00000200,
	}
}
