package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestMigrate_LeftoverTmpDir(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, "abc")
	tmp := identity + ".hunkyard-migrate.tmp"

	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "stale.txt"), []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(identity, []byte(`{"branch":"main","files":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := ensureReviewFolder(identity); err != nil {
		t.Fatalf("migration with leftover tmp dir failed: %v", err)
	}
	info, err := os.Stat(identity)
	if err != nil || !info.IsDir() {
		t.Fatalf("identity not folder after migration: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(identity, "stale.txt")); !os.IsNotExist(err) {
		t.Errorf("stale tmp content leaked into final folder: %v", err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Errorf("tmp dir not cleaned up: %v", err)
	}
}

func TestMigrate_MalformedFlatFile_StillMigrates(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, "abc")
	if err := os.WriteFile(identity, []byte("{not valid json"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := ensureReviewFolder(identity); err != nil {
		t.Fatalf("migration aborted on malformed JSON: %v", err)
	}
	info, err := os.Stat(identity)
	if err != nil || !info.IsDir() {
		t.Fatalf("identity not folder: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(identity, "review.json"))
	if err != nil {
		t.Fatalf("review.json missing after migration: %v", err)
	}
	if string(data) != "{not valid json" {
		t.Errorf("file content corrupted by migration: %q", data)
	}
}

func TestMigrate_LegacyDotJSONFlatFile(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, "abc")
	legacy := identity + ".json"
	if err := os.WriteFile(legacy, []byte(`{"branch":"v3","files":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy+".snapshots.json", []byte(`{"round_snapshots":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := ensureReviewFolder(identity); err != nil {
		t.Fatalf("migration: %v", err)
	}
	info, err := os.Stat(identity)
	if err != nil || !info.IsDir() {
		t.Fatalf("v4 identity %s is not a folder: %v", identity, err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Errorf("legacy %s not removed: %v", legacy, err)
	}
	cj, err := LoadHunkyardJSON(identity)
	if err != nil {
		t.Fatalf("loadHunkyardJSON: %v", err)
	}
	if cj.Branch != "v3" {
		t.Errorf("review payload lost: %+v", cj)
	}
	if _, err := os.Stat(filepath.Join(identity, "snapshots.json")); err != nil {
		t.Errorf("sidecar not moved into folder: %v", err)
	}
}

func TestMigrate_LegacyDotJSONFolder(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, "abc")
	legacy := identity + ".json"
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "review.json"), []byte(`{"branch":"midstate","files":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := ensureReviewFolder(identity); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Errorf("legacy folder %s still present: %v", legacy, err)
	}
	cj, err := LoadHunkyardJSON(identity)
	if err != nil {
		t.Fatalf("loadHunkyardJSON: %v", err)
	}
	if cj.Branch != "midstate" {
		t.Errorf("review payload lost across folder rename: %+v", cj)
	}
}

func TestMigrate_InRepoHunkyardJSON(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, ".hunkyard")
	if err := os.WriteFile(identity, []byte(`{"branch":"feat","files":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := ensureReviewFolder(identity); err != nil {
		t.Fatalf("migration: %v", err)
	}
	info, err := os.Stat(identity)
	if err != nil || !info.IsDir() {
		t.Fatalf(".hunkyard.json identity not folder: %v", err)
	}
	got, err := LoadHunkyardJSON(identity)
	if err != nil {
		t.Fatal(err)
	}
	if got.Branch != "feat" {
		t.Errorf("round-trip lost: %+v", got)
	}
}

func TestSaveHunkyardJSON_PreservesUnknownAttachments(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, "abc")
	if err := os.MkdirAll(identity, 0o755); err != nil {
		t.Fatal(err)
	}
	attach := filepath.Join(identity, "attachment.bin")
	if err := os.WriteFile(attach, []byte("opaque"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := saveHunkyardJSON(identity, HunkyardJSON{Branch: "main", Files: map[string]HunkyardJSONFile{}}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(attach); err != nil || string(data) != "opaque" {
		t.Fatalf("attachment lost or corrupted: data=%q err=%v", data, err)
	}
}

func TestWriteFiles_EmptyPreservesAttachments(t *testing.T) {
	dir := t.TempDir()
	planPath := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(planPath, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := NewSessionFromFiles([]string{planPath}, nil)
	if err != nil {
		t.Fatalf("NewSessionFromFiles: %v", err)
	}
	identity := filepath.Join(dir, ".hunkyard")
	s.ReviewDir = identity
	paths := ReviewPathsFor(identity)

	if err := os.MkdirAll(paths.Folder, 0o755); err != nil {
		t.Fatal(err)
	}
	attach := filepath.Join(paths.Folder, "future.bin")
	if err := os.WriteFile(attach, []byte("future"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := saveHunkyardJSON(identity, HunkyardJSON{Branch: s.Branch, Files: map[string]HunkyardJSONFile{}}); err != nil {
		t.Fatal(err)
	}

	quiesceSession(t, s)
	s.WriteFiles()

	if _, err := os.Stat(paths.Review); !os.IsNotExist(err) {
		t.Errorf("review.json should be removed: %v", err)
	}
	if data, err := os.ReadFile(attach); err != nil || string(data) != "future" {
		t.Errorf("attachment lost across empty WriteFiles: data=%q err=%v", data, err)
	}
}

func TestFindStaleReviews_OrphanFolder_BoundaryNotStale(t *testing.T) {
	dir := t.TempDir()
	orphan := filepath.Join(dir, "orphan")
	if err := os.MkdirAll(orphan, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphan, "snapshots.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	recent := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(orphan, recent, recent); err != nil {
		t.Fatal(err)
	}

	stale := FindStaleReviews(dir, 7)
	for _, s := range stale {
		if s.Path == orphan {
			t.Fatalf("recent orphan folder must not be collected: %+v", s)
		}
	}
}

func TestFindStaleReviews_EmptyFolder_Skipped(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "emptyfolder")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-60 * 24 * time.Hour)
	if err := os.Chtimes(empty, old, old); err != nil {
		t.Fatal(err)
	}
	stale := FindStaleReviews(dir, 7)
	for _, s := range stale {
		if s.Path == empty {
			t.Fatalf("empty folder must not be considered stale: %+v", s)
		}
	}
}

func TestFindStaleReviews_MixedFolderAndFlat(t *testing.T) {
	dir := t.TempDir()
	oldTime := time.Now().Add(-30 * 24 * time.Hour).UTC().Format(time.RFC3339)

	folder := filepath.Join(dir, "k1")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	cj := HunkyardJSON{Branch: "old1", UpdatedAt: oldTime, Files: map[string]HunkyardJSONFile{}}
	data, _ := json.MarshalIndent(cj, "", "  ")
	if err := os.WriteFile(filepath.Join(folder, "review.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	flat := filepath.Join(dir, "k2.json")
	cj2 := HunkyardJSON{Branch: "old2", UpdatedAt: oldTime, Files: map[string]HunkyardJSONFile{}}
	data2, _ := json.MarshalIndent(cj2, "", "  ")
	if err := os.WriteFile(flat, data2, 0o644); err != nil {
		t.Fatal(err)
	}

	stale := FindStaleReviews(dir, 7)
	if len(stale) != 2 {
		t.Fatalf("expected 2 stale (folder + flat), got %d: %+v", len(stale), stale)
	}
	branches := map[string]bool{}
	for _, s := range stale {
		branches[s.Branch] = true
	}
	if !branches["old1"] || !branches["old2"] {
		t.Errorf("missing branch: %+v", branches)
	}
}

func TestBackgroundCleanupRechecksCandidates(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	dir := t.TempDir()
	old := time.Now().Add(-30 * 24 * time.Hour)
	for _, key := range []string{"missing", "refreshed", "restarted", "stale"} {
		path := filepath.Join(dir, key+".json")
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	stale := FindStaleReviews(dir, 7)
	if len(stale) != 4 {
		t.Fatalf("collected %d stale candidates, want 4", len(stale))
	}

	if err := os.Remove(filepath.Join(dir, "missing.json")); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := os.Chtimes(filepath.Join(dir, "refreshed.json"), now, now); err != nil {
		t.Fatal(err)
	}
	if err := daemon.WriteSessionFile("restarted", daemon.SessionEntry{}); err != nil {
		t.Fatal(err)
	}

	deleteStaleReviewsSilent(dir, stale, "", 7)

	if _, err := os.Stat(filepath.Join(dir, "stale.json")); !os.IsNotExist(err) {
		t.Errorf("remaining stale candidate should be deleted, stat error = %v", err)
	}
	for _, key := range []string{"refreshed", "restarted"} {
		if _, err := os.Stat(filepath.Join(dir, key+".json")); err != nil {
			t.Errorf("%s candidate should be retained: %v", key, err)
		}
	}
}

func TestCleanupOnApproval_FlatFileFallback(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, "legacy.json")
	if err := os.WriteFile(identity, []byte(`{"branch":"main"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sidecar := identity + ".snapshots.json"
	if err := os.WriteFile(sidecar, []byte(`{"round_snapshots":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	CleanupOnApproval(true, identity, true)

	if _, err := os.Stat(identity); !os.IsNotExist(err) {
		t.Errorf("flat review not removed: %v", err)
	}
	if _, err := os.Stat(sidecar); !os.IsNotExist(err) {
		t.Errorf("flat sidecar not removed: %v", err)
	}
}

func TestCommentsAtOrBeforeRound_NegativeAndZero(t *testing.T) {
	cs := []Comment{{ID: "a", ReviewRound: 1}}
	if got := commentsAtOrBeforeRound(cs, 0); got != nil {
		t.Errorf("round=0 must return nil, got %v", got)
	}
	if got := commentsAtOrBeforeRound(cs, -5); got != nil {
		t.Errorf("round=-5 must return nil, got %v", got)
	}
}

func TestCommentsAtOrBeforeRound_DoesNotMutateInput(t *testing.T) {
	cs := []Comment{
		{ID: "a", ReviewRound: 1},
		{ID: "b", ReviewRound: 5},
	}
	_ = commentsAtOrBeforeRound(cs, 1)
	if cs[1].ID != "b" {
		t.Errorf("input slice mutated: %+v", cs)
	}
}

func TestSession_LoadHunkyardJSON_PostSetSessionIsNoOp(t *testing.T) {
	dir := t.TempDir()
	planPath := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(planPath, []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := NewSessionFromFiles([]string{planPath}, nil)
	if err != nil {
		t.Fatal(err)
	}
	identity := filepath.Join(dir, ".hunkyard")
	s.ReviewDir = identity

	s.sessionStarted.Store(0)
	s.reviewComments = []Comment{{ID: "in-mem", Body: "memory wins"}}

	if err := saveHunkyardJSON(identity, HunkyardJSON{
		Branch: "fromdisk",
		ReviewComments: []Comment{
			{ID: "from-disk", Body: "disk should NOT clobber"},
		},
		Files: map[string]HunkyardJSONFile{},
	}); err != nil {
		t.Fatal(err)
	}

	s.sessionStarted.Store(1)

	stderr := captureStderr(t, func() {
		s.LoadHunkyardJSON()
	})
	if !strings.Contains(stderr, "BUG: Session.loadHunkyardJSON called post-SetSession") {
		t.Errorf("expected guard log on stderr, got: %q", stderr)
	}

	if len(s.reviewComments) != 1 || s.reviewComments[0].ID != "in-mem" {
		t.Errorf("post-flag loadHunkyardJSON clobbered in-memory state: %+v", s.reviewComments)
	}
}

// The race detector is the assertion.
func TestRoundSnapshots_ConcurrentReadWrite(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping race exercise in short mode")
	}
	s := &Session{
		Mode: "files",
		Files: []*FileEntry{
			{Path: "a.md", Status: "modified", Content: "v"},
			{Path: "b.md", Status: "modified", Content: "v"},
		},
	}

	const writers, readers, iters = 2, 4, 100
	var wg sync.WaitGroup
	wg.Add(writers + readers)

	for w := 0; w < writers; w++ {
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				s.mu.Lock()
				s.captureRoundSnapshot(i + 1)
				s.mu.Unlock()
			}
		}()
	}
	for r := 0; r < readers; r++ {
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				s.mu.RLock()
				_ = s.availableRounds()
				_, _ = s.roundSnapshotForFile("a.md", 1)
				s.mu.RUnlock()
			}
		}()
	}
	wg.Wait()
}

func TestLoadSnapshotsFromSidecar_OrphanedPathsKept(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, "abc")
	if err := os.MkdirAll(identity, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := saveSnapshotsFile(ReviewPathsFor(identity).Snapshots, SnapshotsFile{
		RoundSnapshots: map[string]map[int]RoundSnapshot{
			"deleted-since.md": {1: {Content: "ghost"}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	s := &Session{Mode: "files", Files: []*FileEntry{}}
	s.loadSnapshotsFromSidecar(identity)
	if _, ok := s.RoundSnapshots["deleted-since.md"][1]; !ok {
		t.Error("orphaned snapshot path was discarded; should be preserved for timeline")
	}
}

func TestLoadSnapshotsFromSidecar_UnknownFieldsTolerated(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, "abc")
	if err := os.MkdirAll(identity, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{
  "schema_version": 99,
  "round_snapshots": {
    "a.md": {"1": {"content": "x", "future_field": "ignored"}}
  }
}`
	if err := os.WriteFile(ReviewPathsFor(identity).Snapshots, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Session{Mode: "files"}
	s.loadSnapshotsFromSidecar(identity)
	if got := s.RoundSnapshots["a.md"][1].Content; got != "x" {
		t.Errorf("content = %q, want %q (unknown fields must be ignored)", got, "x")
	}
}
