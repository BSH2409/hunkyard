package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/daemon"
)

// StaleReview describes a review past the retention cutoff.
type StaleReview struct {
	Key        string
	Path       string
	Branch     string
	ReviewType string
	Origin     string
	Age        time.Duration
	Comments   int
}

// FindStaleReviews lists review identities older than days and skips live sessions.
func FindStaleReviews(revDir string, days int) []StaleReview {
	entries, err := os.ReadDir(revDir)
	if err != nil {
		return nil
	}

	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	activeSessions := buildActiveSessionSet()

	var stale []StaleReview
	for _, de := range entries {
		name := de.Name()

		if de.IsDir() {
			// Early v4 folders could keep the legacy .json suffix.
			key := strings.TrimSuffix(name, ".json")
			if activeSessions[key] {
				continue
			}
			if sr, ok := checkStaleReviewFolder(revDir, de, key, cutoff); ok {
				stale = append(stale, sr)
			}
			continue
		}

		// Legacy v3 flat reviews also expire.
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		key := strings.TrimSuffix(name, ".json")
		if activeSessions[key] {
			continue
		}
		if sr, ok := checkStaleReview(revDir, de, key, cutoff); ok {
			stale = append(stale, sr)
		}
	}
	return stale
}

func checkStaleReviewFolder(revDir string, de os.DirEntry, key string, cutoff time.Time) (StaleReview, bool) {
	folder := filepath.Join(revDir, de.Name())
	reviewPath := filepath.Join(folder, "review.json")

	if data, readErr := os.ReadFile(reviewPath); readErr == nil {
		var cj HunkyardJSON
		var updatedAt time.Time
		var branch string
		var reviewType string
		var origin string
		var commentCount int
		if json.Unmarshal(data, &cj) == nil {
			branch = cj.Branch
			reviewType = cj.ReviewType
			origin = cj.Origin
			if t, parseErr := time.Parse(time.RFC3339, cj.UpdatedAt); parseErr == nil {
				updatedAt = t
			}
			for _, f := range cj.Files {
				commentCount += len(f.Comments)
			}
			commentCount += len(cj.ReviewComments)
		}
		if updatedAt.IsZero() {
			if info, statErr := os.Stat(reviewPath); statErr == nil {
				updatedAt = info.ModTime()
			}
		}
		if !updatedAt.Before(cutoff) {
			return StaleReview{}, false
		}
		return StaleReview{
			Key:        key,
			Path:       folder,
			Branch:     branch,
			ReviewType: reviewType,
			Origin:     origin,
			Age:        time.Since(updatedAt),
			Comments:   commentCount,
		}, true
	}

	// Without review.json, only a folder Hunkyard left behind is a
	// candidate: orphan snapshots, or a review paused before any comment.
	_, snapErr := os.Stat(filepath.Join(folder, "snapshots.json"))
	_, pausedErr := os.Stat(filepath.Join(folder, "paused.json"))
	if snapErr != nil && pausedErr != nil {
		return StaleReview{}, false
	}
	info, err := de.Info()
	if err != nil {
		return StaleReview{}, false
	}
	if !info.ModTime().Before(cutoff) {
		return StaleReview{}, false
	}
	return StaleReview{
		Key:  key,
		Path: folder,
		Age:  time.Since(info.ModTime()),
	}, true
}

func buildActiveSessionSet() map[string]bool {
	sessDir, _ := daemon.SessionsDir()
	active := make(map[string]bool)
	sessEntries, err := os.ReadDir(sessDir)
	if err != nil {
		return active
	}
	for _, se := range sessEntries {
		if !strings.HasSuffix(se.Name(), ".json") {
			continue
		}
		key := strings.TrimSuffix(se.Name(), ".json")
		data, err := os.ReadFile(filepath.Join(sessDir, se.Name()))
		if err != nil {
			continue
		}
		var entry daemon.SessionEntry
		if json.Unmarshal(data, &entry) == nil && daemon.IsDaemonAlive(entry) {
			active[key] = true
		}
	}
	return active
}

func checkStaleReview(revDir string, de os.DirEntry, key string, cutoff time.Time) (StaleReview, bool) {
	path := filepath.Join(revDir, de.Name())
	info, err := de.Info()
	if err != nil {
		return StaleReview{}, false
	}

	var updatedAt time.Time
	var branch string
	var commentCount int
	if data, readErr := os.ReadFile(path); readErr == nil {
		var cj HunkyardJSON
		if json.Unmarshal(data, &cj) == nil {
			branch = cj.Branch
			if t, parseErr := time.Parse(time.RFC3339, cj.UpdatedAt); parseErr == nil {
				updatedAt = t
			}
			for _, f := range cj.Files {
				commentCount += len(f.Comments)
			}
			commentCount += len(cj.ReviewComments)
		}
	}
	if updatedAt.IsZero() {
		updatedAt = info.ModTime()
	}

	if !updatedAt.Before(cutoff) {
		return StaleReview{}, false
	}
	return StaleReview{
		Key:      key,
		Path:     path,
		Branch:   branch,
		Age:      time.Since(updatedAt),
		Comments: commentCount,
	}, true
}
