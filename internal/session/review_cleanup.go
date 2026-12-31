package session

import (
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/handoff"
	"github.com/BSH2409/hunkyard/internal/undo"
)

// Each deletion holds the review's session lock, which a daemon start also
// takes, and rechecks staleness under it.
func backgroundCleanup(keep string) {
	revDir, err := daemon.ReviewsDir()
	if err == nil {
		global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
		days := global.StaleReviewDaysOrDefault()
		stale := FindStaleReviews(revDir, days)
		deleteStaleReviewsSilent(revDir, stale, keep, days)
	}
	daemon.CleanOrphanedSessions()
	// Undo deletes its own old snapshots only while it is on.
	if home, err := os.UserHomeDir(); err == nil {
		_ = handoff.DeleteExpired(home, time.Now())
		_ = undo.Sweep(home)
	}
}

func deleteStaleReviewsSilent(revDir string, stale []StaleReview, keep string, days int) {
	sessDir, _ := daemon.SessionsDir()
	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	for _, s := range stale {
		if s.Key == keep {
			continue
		}
		_ = daemon.WithSessionLock(s.Key, func() {
			if sessDir != "" {
				if _, err := os.Stat(filepath.Join(sessDir, s.Key+".json")); err == nil {
					return
				}
			}
			if !stillStale(revDir, s, cutoff) || !removeStaleReviewPath(s.Path) {
				return
			}
			if sessDir != "" {
				os.Remove(filepath.Join(sessDir, s.Key+".log"))
			}
		})
	}
}

func stillStale(revDir string, s StaleReview, cutoff time.Time) bool {
	info, err := os.Lstat(s.Path)
	if err != nil {
		return false
	}
	de := fs.FileInfoToDirEntry(info)
	if info.IsDir() {
		_, ok := checkStaleReviewFolder(revDir, de, s.Key, cutoff)
		return ok
	}
	_, ok := checkStaleReview(revDir, de, s.Key, cutoff)
	return ok
}

func removeStaleReviewPath(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if info.IsDir() {
		if _, err := os.Lstat(filepath.Join(path, "feedback", "state.json")); err == nil {
			return removeAllButFeedback(path)
		} else if !os.IsNotExist(err) {
			return false
		}
		return os.RemoveAll(path) == nil
	}
	if err := os.Remove(path); err != nil {
		return false
	}
	_ = os.Remove(path + ".snapshots.json")
	return true
}

// Published feedback is durable user data, and closed.json tells which folder
// it was for. The copies of the reviewed files and everything else go.
func removeAllButFeedback(folder string) bool {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return false
	}
	removed := true
	for _, entry := range entries {
		if name := entry.Name(); name != "feedback" && name != closedRecordName {
			removed = os.RemoveAll(filepath.Join(folder, name)) == nil && removed
		}
	}
	return removed
}

func awaitsDelivery(reviewPath string) bool {
	if _, err := os.Lstat(filepath.Join(reviewPath, "feedback", "state.json")); err != nil {
		return false
	}
	store, err := feedback.Open(reviewPath)
	if err != nil {
		return true
	}
	_, pending, err := store.LatestDisposition()
	return err != nil || pending > 0
}

// The approving client calls it once the daemon has exited; a daemon that
// closes itself after an approval calls it last, once it has stopped serving
// and written the review. Pin screenshots are deleted on approval either way:
// they are captures of the reviewed app, kept only while the review is open.
func CleanupOnApproval(approved bool, reviewPath string, cleanupEnabled bool) {
	if !approved || reviewPath == "" {
		return
	}
	removePinScreenshots(reviewPath)
	// Feedback the agent has not handled yet can refer to images in the folder.
	if cleanupEnabled && !awaitsDelivery(reviewPath) {
		_ = removeStaleReviewPath(reviewPath)
	}
}
