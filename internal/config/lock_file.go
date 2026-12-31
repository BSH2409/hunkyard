package config

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// LockFile waits up to 5 seconds for other processes and returns the release.
func LockFile(lockPath string) (func(), error) {
	f, err := openLockFile(lockPath)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(5 * time.Second)
	backoff := 50 * time.Millisecond
	for {
		if err := flockExclusiveNB(f); err == nil {
			return releaseOf(f), nil
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return nil, fmt.Errorf("could not acquire lock on %s within 5s", lockPath)
		}
		time.Sleep(backoff)
		if backoff < 500*time.Millisecond {
			backoff *= 2
		}
	}
}

// TryLockFile returns a nil release when another process holds the lock.
func TryLockFile(lockPath string) (func(), error) {
	f, err := openLockFile(lockPath)
	if err != nil {
		return nil, err
	}
	if flockExclusiveNB(f) != nil {
		return nil, f.Close()
	}
	return releaseOf(f), nil
}

func openLockFile(lockPath string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, fmt.Errorf("creating the lock folder: %w", err)
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", lockPath, err)
	}
	return f, nil
}

func releaseOf(f *os.File) func() {
	return func() {
		_ = funlock(f)
		_ = f.Close()
	}
}
