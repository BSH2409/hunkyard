package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/daemon"
)

const pausedMarkerName = "paused.json"

const pausedPointerSuffix = ".paused"

type PausedMarker struct {
	PausedAt time.Time `json:"paused_at"`
	Port     int       `json:"port"`
	Host     string    `json:"host,omitempty"`
	// CWD and CliArgs let a review with no comments resume: such a review
	// has no review.json to record them.
	CWD     string   `json:"cwd,omitempty"`
	CliArgs []string `json:"cli_args,omitempty"`
}

func WritePausedMarker(reviewDir string, marker PausedMarker) error {
	data, err := json.Marshal(marker)
	if err != nil {
		return err
	}
	return AtomicWriteFile(filepath.Join(reviewDir, pausedMarkerName), data, 0o600)
}

func ReadPausedMarker(reviewDir string) (PausedMarker, bool) {
	var marker PausedMarker
	data, err := os.ReadFile(filepath.Join(reviewDir, pausedMarkerName))
	if err != nil || json.Unmarshal(data, &marker) != nil {
		return PausedMarker{}, false
	}
	return marker, true
}

func RemovePausedMarker(reviewDir string) error {
	err := os.Remove(filepath.Join(reviewDir, pausedMarkerName))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (s *Session) RoundBusy() bool { return s.roundBusy.Load() }

func (s *Session) SetRoundBusyForTest(busy bool) { s.roundBusy.Store(busy) }

// A paused review's marker lives in its own folder, which for plan and
// --output reviews is not ~/.hunkyard/reviews/<key>, and the session file
// that named that folder is gone once the daemon exits. A pointer in the
// sessions folder records it until the review resumes or is stopped.
func pausedPointerPath(key string) (string, error) {
	dir, err := daemon.SessionsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, key+pausedPointerSuffix), nil
}

func RecordPausedReview(key, reviewDir string) error {
	path, err := pausedPointerPath(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return AtomicWriteFile(path, []byte(reviewDir), 0o600)
}

func PausedReviewDir(key string) (string, bool) {
	if path, err := pausedPointerPath(key); err == nil {
		if data, err := os.ReadFile(path); err == nil {
			if _, paused := ReadPausedMarker(string(data)); paused {
				return string(data), true
			}
		}
	}
	dir, err := daemon.ReviewDir(key)
	if err != nil {
		return "", false
	}
	_, paused := ReadPausedMarker(dir)
	return dir, paused
}

// Reviews paused before pointers existed have only their marker.
func pausedReviewKeys() ([]string, error) {
	sessionsDir, err := daemon.SessionsDir()
	if err != nil {
		return nil, err
	}
	reviewsDir, err := daemon.ReviewsDir()
	if err != nil {
		return nil, err
	}
	pointers, err := os.ReadDir(sessionsDir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	folders, err := readReviewsDir(reviewsDir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	keys := []string{}
	for _, entry := range pointers {
		if key, ok := strings.CutSuffix(entry.Name(), pausedPointerSuffix); ok && daemon.ValidSessionKey(key) {
			keys = append(keys, key)
		}
	}
	for _, entry := range folders {
		if entry.IsDir() && daemon.ValidSessionKey(entry.Name()) {
			keys = append(keys, entry.Name())
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys), nil
}

func ForgetPausedReview(key, reviewDir string) error {
	if path, err := pausedPointerPath(key); err == nil {
		_ = os.Remove(path)
	}
	return RemovePausedMarker(reviewDir)
}

func ForgetAllPausedReviews() error {
	var errs []error
	if dir, err := daemon.SessionsDir(); err == nil {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			key, ok := strings.CutSuffix(e.Name(), pausedPointerSuffix)
			if !ok {
				continue
			}
			reviewDir, _ := PausedReviewDir(key)
			if err := ForgetPausedReview(key, reviewDir); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if dir, err := daemon.ReviewsDir(); err == nil {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() {
				if err := RemovePausedMarker(filepath.Join(dir, e.Name())); err != nil {
					errs = append(errs, err)
				}
			}
		}
	}
	return errors.Join(errs...)
}

const closedRecordName = "closed.json"

type ClosedRecord struct {
	ClosedAt time.Time `json:"closed_at"`
	CWD      string    `json:"cwd,omitempty"`
	CliArgs  []string  `json:"cli_args,omitempty"`
}

func WriteClosedRecord(reviewDir string, record ClosedRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return AtomicWriteFile(filepath.Join(reviewDir, closedRecordName), data, 0o600)
}

func ReadClosedRecord(reviewDir string) (ClosedRecord, bool) {
	var record ClosedRecord
	data, err := os.ReadFile(filepath.Join(reviewDir, closedRecordName))
	if err != nil || json.Unmarshal(data, &record) != nil {
		return ClosedRecord{}, false
	}
	return record, true
}

func RemoveClosedRecord(reviewDir string) error {
	err := os.Remove(filepath.Join(reviewDir, closedRecordName))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
