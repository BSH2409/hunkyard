package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// It deliberately avoids the //go:build integration tag so it runs in the default test suite
// and catches regressions in CI without an opt-in flag.
func TestRoundSnapshots_Integration(t *testing.T) {
	dir := t.TempDir()
	planPath := filepath.Join(dir, "plan.md")
	r1Body := "# Plan\n\nstep one\n"
	if err := os.WriteFile(planPath, []byte(r1Body), 0o644); err != nil {
		t.Fatal(err)
	}

	s, err := NewSessionFromFiles([]string{planPath}, nil)
	if err != nil {
		t.Fatalf("NewSessionFromFiles: %v", err)
	}
	identity := filepath.Join(dir, ".hunkyard")
	s.ReviewDir = identity

	// captureBaselineAndPersist already ran in NewSessionFromFiles, but with
	// an empty ReviewDir. Re-run now that the identity is pinned so the
	// sidecar lands in the test tempdir instead of the dev repo root.
	s.captureBaselineAndPersist()

	relPath := s.Files[0].Path
	if _, ok := s.RoundSnapshots[relPath][1]; !ok {
		t.Fatalf("R1 baseline missing after constructor: %+v", s.RoundSnapshots)
	}

	r2Body := "# Plan\n\nstep one\nstep two\nstep three\n"
	if err := os.WriteFile(planPath, []byte(r2Body), 0o644); err != nil {
		t.Fatal(err)
	}
	s.handleRoundCompleteFiles()

	s.mu.RLock()
	r1, hasR1 := s.RoundSnapshots[relPath][1]
	r2, hasR2 := s.RoundSnapshots[relPath][2]
	currentRound := s.ReviewRound
	s.mu.RUnlock()
	if !hasR1 || !hasR2 {
		t.Fatalf("expected R1 and R2 snapshots, got %+v", s.RoundSnapshots)
	}
	if r1.Content != r1Body {
		t.Errorf("R1 content lost: %q", r1.Content)
	}
	if r2.Content != r2Body {
		t.Errorf("R2 content not captured: %q", r2.Content)
	}
	if currentRound != 2 {
		t.Errorf("ReviewRound = %d, want 2", currentRound)
	}

	paths := ReviewPathsFor(identity)
	sidecar, err := loadSnapshotsFile(paths.Snapshots)
	if err != nil {
		t.Fatalf("loadSnapshotsFile: %v", err)
	}
	if _, ok := sidecar.RoundSnapshots[relPath][2]; !ok {
		t.Fatalf("sidecar missing R2 snapshot: %+v", sidecar.RoundSnapshots)
	}

	if _, err := os.Stat(paths.Folder); err != nil {
		t.Fatalf("review folder missing: %v", err)
	}
	if _, err := os.Stat(paths.Snapshots); err != nil {
		t.Fatalf("snapshots.json missing inside folder: %v", err)
	}
	flat := strings.TrimSuffix(identity, "/") + ".json"
	if _, err := os.Stat(flat); err == nil {
		t.Errorf("unexpected legacy flat file at %s", flat)
	}
}

func TestHandleRoundCompleteFiles_CapturesAfterReread(t *testing.T) {
	dir := t.TempDir()
	planPath := filepath.Join(dir, "plan.md")
	r1Body := "# Plan\n\nstep one\n"
	if err := os.WriteFile(planPath, []byte(r1Body), 0o644); err != nil {
		t.Fatal(err)
	}

	s, err := NewSessionFromFiles([]string{planPath}, nil)
	if err != nil {
		t.Fatal(err)
	}
	identity := filepath.Join(dir, ".hunkyard")
	s.ReviewDir = identity
	s.captureBaselineAndPersist()

	r2OnDisk := "# Plan\n\nstep one\nstep two\n"
	if err := os.WriteFile(planPath, []byte(r2OnDisk), 0o644); err != nil {
		t.Fatal(err)
	}
	s.handleRoundCompleteFiles()

	relPath := s.Files[0].Path
	s.mu.RLock()
	r2, ok := s.RoundSnapshots[relPath][2]
	currentContent := s.Files[0].Content
	previous := s.Files[0].PreviousContent
	s.mu.RUnlock()
	if !ok {
		t.Fatalf("R2 missing after round-complete: %+v", s.RoundSnapshots)
	}
	if r2.Content != r2OnDisk {
		t.Errorf("R2 = %q, want the new on-disk content %q", r2.Content, r2OnDisk)
	}
	if currentContent != r2OnDisk {
		t.Errorf("Files[0].Content = %q, want %q", currentContent, r2OnDisk)
	}
	if previous != r1Body {
		t.Errorf("PreviousContent = %q, want what the reviewer saw %q", previous, r1Body)
	}
}

func TestLoadHunkyardJSON_ResumedSession_DoesNotRewriteSidecar(t *testing.T) {
	dir := t.TempDir()
	planPath := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(planPath, []byte("# Plan\n\nstep one\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	s1, err := NewSessionFromFiles([]string{planPath}, nil)
	if err != nil {
		t.Fatalf("NewSessionFromFiles: %v", err)
	}
	identity := filepath.Join(dir, ".hunkyard")
	s1.ReviewDir = identity
	s1.captureBaselineAndPersist()
	s1.mu.Lock()
	s1.Files[0].Content = "# Plan\n\nstep one\nstep two\n"
	s1.Files[0].Status = "modified"
	s1.mu.Unlock()
	s1.handleRoundCompleteFiles()

	paths := ReviewPathsFor(identity)
	beforeStat, err := os.Stat(paths.Snapshots)
	if err != nil {
		t.Fatalf("first sidecar missing: %v", err)
	}

	// Pin the existing mtime back into the past so a same-second rewrite
	// would still bump it. Using a 5-second window keeps the test stable
	// on filesystems that round mtimes (HFS+, FAT).
	pastMtime := beforeStat.ModTime().Add(-5 * time.Second)
	if err := os.Chtimes(paths.Snapshots, pastMtime, pastMtime); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	beforeStat, err = os.Stat(paths.Snapshots)
	if err != nil {
		t.Fatalf("re-stat: %v", err)
	}

	// Set ReviewDir BEFORE loadHunkyardJSON (matching the cli_serve resumed-session path).
	s2, err := NewSessionFromFiles([]string{planPath}, nil)
	if err != nil {
		t.Fatalf("second NewSessionFromFiles: %v", err)
	}
	s2.ReviewDir = identity
	s2.LoadHunkyardJSON()

	afterStat, err := os.Stat(paths.Snapshots)
	if err != nil {
		t.Fatalf("after-load sidecar missing: %v", err)
	}
	if !afterStat.ModTime().Equal(beforeStat.ModTime()) {
		t.Errorf("sidecar mtime advanced on resumed-session load: before=%v after=%v",
			beforeStat.ModTime(), afterStat.ModTime())
	}

	relPath := s2.Files[0].Path
	if _, ok := s2.RoundSnapshots[relPath][2]; !ok {
		t.Errorf("R2 snapshot missing in memory after resumed-session load: %+v", s2.RoundSnapshots)
	}
}
