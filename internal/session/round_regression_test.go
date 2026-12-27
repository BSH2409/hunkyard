package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Snapshots must live exclusively in <folder>/snapshots.json so that AI agents
// reading review.json never load megabytes of historical file content.
func TestReviewFile_DoesNotContainRoundSnapshots(t *testing.T) {
	s := newTestSession(t)
	s.RoundSnapshots = map[string]map[int]RoundSnapshot{
		"plan.md": {
			1: {Content: "v1", Status: "modified", CapturedAt: time.Now()},
			2: {Content: "v2", Status: "modified", CapturedAt: time.Now()},
		},
	}
	s.AddComment("plan.md", 1, 1, "", "fix", "", "")

	quiesceSession(t, s)
	s.WriteFiles()

	data, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatalf("review.json not written: %v", err)
	}
	if strings.Contains(string(data), "round_snapshots") {
		t.Fatalf("review.json must not contain round_snapshots key:\n%s", data)
	}
	var generic map[string]any
	if err := json.Unmarshal(data, &generic); err != nil {
		t.Fatal(err)
	}
	if _, ok := generic["round_snapshots"]; ok {
		t.Fatal("round_snapshots leaked into review.json")
	}
}

func TestWriteFiles_EmptyDoesNotDeleteSidecar(t *testing.T) {
	dir := t.TempDir()
	planPath := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(planPath, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	s, err := NewSessionFromFiles([]string{planPath}, nil)
	if err != nil {
		t.Fatalf("NewSessionFromFiles: %v", err)
	}
	// Pin the review identity to the test tempdir so this test does not
	// touch the dev-machine's repo root via the hunkyardJSONPath fallback.
	identity := filepath.Join(dir, ".hunkyard")
	s.ReviewDir = identity
	paths := ReviewPathsFor(identity)

	s.RoundSnapshots = map[string]map[int]RoundSnapshot{
		"plan.md": {
			1: {Content: "v1", CapturedAt: time.Now()},
			2: {Content: "v2", CapturedAt: time.Now()},
		},
	}
	if err := SaveSnapshotsFile(paths.Snapshots, SnapshotsFile{
		RoundSnapshots: CloneRoundSnapshots(s.RoundSnapshots),
	}); err != nil {
		t.Fatalf("SaveSnapshotsFile: %v", err)
	}

	if err := saveHunkyardJSONToDisk(identity, HunkyardJSON{
		Branch: s.Branch,
		Files:  map[string]HunkyardJSONFile{},
	}); err != nil {
		t.Fatalf("saveHunkyardJSONToDisk: %v", err)
	}

	if _, err := os.Stat(paths.Review); err != nil {
		t.Fatalf("review.json missing pre-call: %v", err)
	}
	if _, err := os.Stat(paths.Snapshots); err != nil {
		t.Fatalf("snapshots.json missing pre-call: %v", err)
	}

	quiesceSession(t, s)
	s.WriteFiles()

	if _, err := os.Stat(paths.Review); !os.IsNotExist(err) {
		t.Fatalf("review.json should be removed by empty-write branch, err=%v", err)
	}
	if _, err := os.Stat(paths.Snapshots); err != nil {
		t.Fatalf("snapshots.json must be preserved across empty WriteFiles, err=%v", err)
	}
	if _, err := os.Stat(paths.Folder); err != nil {
		t.Fatalf("review folder must remain, err=%v", err)
	}
}
