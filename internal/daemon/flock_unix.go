//go:build !windows

package daemon

import (
	"os"
	"syscall"
)

func flockExclusiveNB(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

// Deletes the lock file before releasing it, so a process waiting on the file
// cannot lock it just before it goes.
func unlockAndRemove(f *os.File) {
	os.Remove(f.Name())
	_ = Funlock(f)
	f.Close()
}

func Funlock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}
