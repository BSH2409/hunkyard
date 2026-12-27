//go:build !windows

package session

import (
	"os"
	"syscall"
)

func flockExclusive(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
}

func funlock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

// releaseReviewLock deletes the lock file before unlocking it, so a waiting
// process sees that its file is gone and opens a new one.
func releaseReviewLock(f *os.File) {
	os.Remove(f.Name())
	_ = funlock(f)
	f.Close()
}
