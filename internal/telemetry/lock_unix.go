//go:build !windows

package telemetry

import (
	"errors"
	"os"
	"syscall"
)

// tryLockFile takes an exclusive lock on file without waiting. It reports
// false when another process holds the lock.
func tryLockFile(file *os.File) (bool, error) {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}
