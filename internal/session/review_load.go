package session

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
)

func readHunkyardJSONFromDisk(hunkyardPath string) (HunkyardJSON, error) {
	var cj HunkyardJSON
	reviewPath := reviewJSONPath(hunkyardPath)
	data, err := atomicfile.ReadFile(reviewPath)
	if err != nil && os.IsNotExist(err) && recoverInterruptedMigration(hunkyardPath) {
		data, err = atomicfile.ReadFile(reviewPath)
	}
	if err != nil {
		if os.IsNotExist(err) {
			return cj, nil
		}
		return cj, err
	}
	if err := json.Unmarshal(data, &cj); err != nil {
		return cj, err
	}
	return cj, nil
}

// The single write path for review.json, so every writer gets the same
// folder-normalization guard and atomic write.
func SaveHunkyardJSON(hunkyardPath string, cj HunkyardJSON) error {
	return saveHunkyardJSONToDisk(hunkyardPath, cj)
}

func saveHunkyardJSONToDisk(hunkyardPath string, cj HunkyardJSON) error {
	// Defense-in-depth: if a code path stat-tests <identity> and finds a flat
	// file (e.g. an external tool dropped one in, or a v3 downgrade
	// reintroduced the layout), normalize to the folder form before writing.
	if err := ensureReviewFolder(hunkyardPath); err != nil {
		return fmt.Errorf("ensuring review folder: %w", err)
	}
	data, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling review file: %w", err)
	}
	return AtomicWriteFile(reviewJSONPath(hunkyardPath), append(data, '\n'), 0o644)
}

type SnapshotsFile struct {
	RoundSnapshots map[string]map[int]RoundSnapshot `json:"round_snapshots"`
}

func loadSnapshotsFromDisk(snapshotsPath string) (SnapshotsFile, error) {
	sf := SnapshotsFile{RoundSnapshots: map[string]map[int]RoundSnapshot{}}
	data, err := atomicfile.ReadFile(snapshotsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return sf, nil
		}
		return sf, fmt.Errorf("reading snapshots file: %w", err)
	}
	if err := json.Unmarshal(data, &sf); err != nil {
		return sf, fmt.Errorf("invalid snapshots file: %w", err)
	}
	if sf.RoundSnapshots == nil {
		sf.RoundSnapshots = map[string]map[int]RoundSnapshot{}
	}
	return sf, nil
}

func SaveSnapshotsFile(snapshotsPath string, sf SnapshotsFile) error {
	data, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling snapshots file: %w", err)
	}
	return AtomicWriteFile(snapshotsPath, append(data, '\n'), 0o644)
}

// Live pins have no line anchors and cannot round-trip through PR review
// comments.
func CheckGitHubSyncAllowed(cj HunkyardJSON, op string) error {
	if cj.ReviewType == "live" {
		return fmt.Errorf("%s is not supported for live reviews", op)
	}
	return nil
}
