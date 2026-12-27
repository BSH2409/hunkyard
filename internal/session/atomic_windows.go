//go:build windows

package session

import (
	"errors"
	"io/fs"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// On Windows os.Rename uses MoveFileEx with MOVEFILE_REPLACE_EXISTING, which
// fails with ERROR_ACCESS_DENIED or ERROR_SHARING_VIOLATION if another
// process has dst open without FILE_SHARE_DELETE. Most short-lived readers
// hold the handle for only microseconds, so a brief retry loop recovers
// reliably.
func renameAtomic(src, dst string) error {
	const maxAttempts = 10
	delay := 1 * time.Millisecond
	var err error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err = os.Rename(src, dst)
		if err == nil {
			return nil
		}
		if !isWindowsTransientIOErr(err) {
			return err
		}
		time.Sleep(delay)
		if delay < 50*time.Millisecond {
			delay *= 2
		}
	}
	return err
}

// os.ReadFile fails with ERROR_SHARING_VIOLATION / ERROR_LOCK_VIOLATION when
// a writer is mid-rename over the destination. MoveFileEx with
// MOVEFILE_REPLACE_EXISTING can also briefly surface ERROR_FILE_NOT_FOUND on
// the destination between delete-and-replace; retry that the same way.
func ReadFileShared(path string) ([]byte, error) {
	const maxAttempts = 10
	delay := 1 * time.Millisecond
	var (
		data []byte
		err  error
	)
	for attempt := 0; attempt < maxAttempts; attempt++ {
		data, err = os.ReadFile(path)
		if err == nil || !isWindowsTransientIOErr(err) {
			return data, err
		}
		time.Sleep(delay)
		if delay < 50*time.Millisecond {
			delay *= 2
		}
	}
	return data, err
}

func isWindowsTransientIOErr(err error) bool {
	// errors.Is unwraps %w chains, and syscall.Errno maps
	// ERROR_FILE_NOT_FOUND and ERROR_PATH_NOT_FOUND to fs.ErrNotExist.
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	var errno windows.Errno
	if errors.As(err, &errno) {
		return isTransientWinErrno(errno)
	}
	return false
}

func isTransientWinErrno(errno windows.Errno) bool {
	switch errno {
	case windows.ERROR_ACCESS_DENIED,
		windows.ERROR_SHARING_VIOLATION,
		windows.ERROR_LOCK_VIOLATION:
		return true
	}
	return false
}
