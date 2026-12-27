//go:build windows

package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// Windows refuses to rename over a file another process has open, and to open
// one that is being replaced. Both last microseconds, so trying again for a
// third of a second is enough.
func retryTransient(operation func() error) error {
	const maxAttempts = 10
	delay := time.Millisecond
	var err error
	for range maxAttempts {
		if err = operation(); err == nil || !isTransient(err) {
			return err
		}
		time.Sleep(delay)
		if delay < 50*time.Millisecond {
			delay *= 2
		}
	}
	return err
}

func rename(from, to string) error {
	return retryTransient(func() error { return os.Rename(from, to) })
}

// ReadFile reads a file that another process may be replacing.
func ReadFile(path string) ([]byte, error) {
	var data []byte
	err := retryTransient(func() error {
		var err error
		data, err = os.ReadFile(path)
		return err
	})
	return data, err
}

func isTransient(err error) bool {
	// The target can be briefly absent between its deletion and the rename.
	return errors.Is(err, fs.ErrNotExist) ||
		errors.Is(err, windows.ERROR_ACCESS_DENIED) ||
		errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}
