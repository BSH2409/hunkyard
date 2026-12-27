package session

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BSH2409/hunkyard/internal/daemon"
)

// WithReviewLock runs fn while holding the review's exclusive file lock, so
// the daemon's read-merge-write of review.json and the CLI's
// load-modify-save (`hunkyard comment`) never interleave. identity is the
// review folder (what hunkyardJSONPath returns).
func WithReviewLock(identity string, fn func() error) error {
	lock, err := acquireReviewLock(identity)
	if err != nil {
		return fmt.Errorf("locking review: %w", err)
	}
	defer releaseReviewLock(lock)
	inside, err := lockReviewFolder(identity)
	if err != nil {
		return fmt.Errorf("locking review folder: %w", err)
	}
	if inside != nil {
		defer inside.Close()
	}
	return fn()
}

// RemoveReview deletes the review folder once the daemon's save in progress is
// done. It leaves review.lock inside the folder alone, because Windows does not
// delete a folder that holds an open file.
func RemoveReview(identity string) error {
	lock, err := acquireReviewLock(identity)
	if err != nil {
		return fmt.Errorf("locking review: %w", err)
	}
	defer releaseReviewLock(lock)
	return os.RemoveAll(identity)
}

// lockReviewFolder locks review.lock inside an existing review folder, or
// returns nil when there is no folder yet or the review is still one file in
// the old format. A daemon started by an earlier release takes only this lock,
// and keeps running through an update.
func lockReviewFolder(identity string) (*os.File, error) {
	folder := filepath.Dir(ReviewPathsFor(identity).Review)
	path := filepath.Join(folder, "review.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		if !isDir(folder) {
			return nil, nil
		}
		// A migration may have put the folder in place just now.
		if f, err = os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600); err != nil {
			return nil, err
		}
	}
	if err := flockExclusive(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// acquireReviewLock locks a file beside the review folder, because a first
// writer must hold the lock before that folder exists: creating it early would
// make an empty review look stored and keep a legacy review from being
// migrated into place.
func acquireReviewLock(identity string) (*os.File, error) {
	path := identity + ".lock"
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if os.IsNotExist(err) {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return nil, err
			}
			f, err = os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		}
		if err != nil {
			return nil, err
		}
		if err := flockExclusive(f); err != nil {
			f.Close()
			return nil, err
		}
		if daemon.IsFileAt(f, path) {
			return f, nil
		}
		// The previous holder deleted the file while this process waited on
		// it, and a lock on a deleted file excludes nobody.
		f.Close()
	}
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
