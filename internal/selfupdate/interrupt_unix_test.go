//go:build !windows

package selfupdate

import (
	"syscall"
	"testing"
)

func interruptSelf(t *testing.T) {
	t.Helper()
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGINT); err != nil {
		t.Error(err)
	}
}
