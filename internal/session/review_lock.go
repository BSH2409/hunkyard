package session

import (
	"crypto/sha256"
	"encoding/hex"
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

// lockReviewFolder locks review.lock inside an existing review folder, or
// returns nil when there is no folder yet or the review is still one file in
// the old format. A daemon started by an earlier release takes only this lock,
// and keeps running through an update.
func lockReviewFolder(identity string) (*os.File, error) {
	folder := filepath.Dir(ReviewPathsFor(identity).Review)
	if !isDir(folder) {
		return nil, nil
	}
	f, err := os.OpenFile(filepath.Join(folder, "review.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := flockExclusive(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func acquireReviewLock(identity string) (*os.File, error) {
	path, err := reviewLockPath(identity)
	if err != nil {
		return nil, err
	}
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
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

// reviewLockPath returns the lock file for identity. It lies outside the
// review folder, because a first writer must hold the lock before that folder
// exists: creating it early would make an empty review look stored and keep a
// legacy review from being migrated into place.
func reviewLockPath(identity string) (string, error) {
	reviews, err := daemon.ReviewsDir()
	if err != nil {
		return "", err
	}
	locks := filepath.Join(filepath.Dir(reviews), "locks")
	parent := filepath.Dir(identity)
	for _, dir := range []string{locks, parent} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	}
	if parent, err = filepath.EvalSymlinks(parent); err != nil {
		return "", err
	}
	if parent, err = filepath.Abs(parent); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(filepath.Join(parent, filepath.Base(identity))))
	return filepath.Join(locks, hex.EncodeToString(sum[:])[:12]+".lock"), nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
