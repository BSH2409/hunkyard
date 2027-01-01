package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestBackgroundCleanupUsesGlobalStaleReviewDays(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)

	if err := os.WriteFile(
		filepath.Join(home, ".hunkyard.config.json"),
		[]byte(`{"stale_review_days":90}`),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	reviewsDir := filepath.Join(home, ".hunkyard", "reviews")
	if err := os.MkdirAll(reviewsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeReview := func(name string, age time.Duration) string {
		t.Helper()
		path := filepath.Join(reviewsDir, name+".json")
		data, err := json.Marshal(HunkyardJSON{
			Branch:    name,
			UpdatedAt: time.Now().Add(-age).UTC().Format(time.RFC3339),
			Files:     map[string]HunkyardJSONFile{},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}

	thirtyDaysOld := writeReview("thirty-days-old", 30*24*time.Hour)
	hundredDaysOld := writeReview("hundred-days-old", 100*24*time.Hour)

	backgroundCleanup("")

	if _, err := os.Stat(thirtyDaysOld); err != nil {
		t.Fatalf("30-day-old review should remain with stale_review_days=90: %v", err)
	}
	if _, err := os.Stat(hundredDaysOld); !os.IsNotExist(err) {
		t.Fatalf("100-day-old review should be deleted with stale_review_days=90, stat error: %v", err)
	}
}

func TestBackgroundCleanupKeepsTheReviewBeingResumed(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	reviewsDir := filepath.Join(home, ".hunkyard", "reviews")
	if err := os.MkdirAll(reviewsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-100 * 24 * time.Hour).UTC().Format(time.RFC3339)
	paths := map[string]string{}
	for _, key := range []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb"} {
		data, err := json.Marshal(HunkyardJSON{Branch: key, UpdatedAt: old, Files: map[string]HunkyardJSONFile{}})
		if err != nil {
			t.Fatal(err)
		}
		paths[key] = filepath.Join(reviewsDir, key+".json")
		if err := os.WriteFile(paths[key], data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	backgroundCleanup("aaaaaaaaaaaa")

	if _, err := os.Stat(paths["aaaaaaaaaaaa"]); err != nil {
		t.Fatalf("the review being resumed was deleted: %v", err)
	}
	if _, err := os.Stat(paths["bbbbbbbbbbbb"]); !os.IsNotExist(err) {
		t.Fatalf("another stale review was kept, stat error: %v", err)
	}
}

func TestApproveRetentionPreservesPublishedFeedback(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "review")
	testutil.WriteFile(t, filepath.Join(path, "feedback", "state.json"), `{"version":1,"publications":[]}`)
	testutil.WriteFile(t, filepath.Join(path, "review.json"), `{}`)
	testutil.WriteFile(t, filepath.Join(path, "review-snapshots", "snapshot_1.json"), `{}`)
	testutil.WriteFile(t, filepath.Join(path, "closed.json"), `{"cwd":"/work/orion"}`)
	CleanupOnApproval(true, path, true)
	for _, name := range []string{"review.json", "review-snapshots"} {
		if _, err := os.Stat(filepath.Join(path, name)); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(path, "closed.json")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(path, "feedback", "state.json")); err != nil {
		t.Fatal(err)
	}
}

func TestApprovalWaitingForTheAgentKeepsItsReview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review")
	testutil.WriteFile(t, filepath.Join(path, "attachments", "pasted.png"), "x")
	store, err := feedback.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := store.Publish("request", feedback.Batch{Version: 1, ReviewID: "aaaaaaaaaaaa", SnapshotID: "snapshot_" + strings.Repeat("0", 64), Round: 1, Disposition: "approve", Comments: []feedback.Comment{}, SkillIDs: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	CleanupOnApproval(true, path, true)
	if _, err := os.Stat(filepath.Join(path, "attachments", "pasted.png")); err != nil {
		t.Fatalf("the waiting approval lost its image: %v", err)
	}
	if err := store.Ack(batch.ID); err != nil {
		t.Fatal(err)
	}
	CleanupOnApproval(true, path, true)
	if _, err := os.Stat(filepath.Join(path, "attachments")); !os.IsNotExist(err) {
		t.Fatalf("the handled approval keeps its images: %v", err)
	}
}

func TestCleanupOnApproval_RemovesFolderForm(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, ".hunkyard")
	if err := saveHunkyardJSON(identity, HunkyardJSON{Branch: "main", Files: map[string]HunkyardJSONFile{}}); err != nil {
		t.Fatal(err)
	}
	if err := saveSnapshotsFile(ReviewPathsFor(identity).Snapshots, SnapshotsFile{RoundSnapshots: map[string]map[int]RoundSnapshot{}}); err != nil {
		t.Fatal(err)
	}

	CleanupOnApproval(true, identity, true)

	if _, err := os.Stat(identity); !os.IsNotExist(err) {
		t.Errorf("folder not removed: err=%v", err)
	}
}

func TestCleanupOnApproval_DeletesReviewFile(t *testing.T) {
	dir := t.TempDir()
	reviewPath := filepath.Join(dir, "review.json")
	os.WriteFile(reviewPath, []byte(`{"branch":"main"}`), 0644)

	CleanupOnApproval(true, reviewPath, true)

	if _, err := os.Stat(reviewPath); !os.IsNotExist(err) {
		t.Error("expected review file to be deleted after approval")
	}
}

func TestCleanupOnApproval_KeepsFileWhenNotApproved(t *testing.T) {
	dir := t.TempDir()
	reviewPath := filepath.Join(dir, "review.json")
	os.WriteFile(reviewPath, []byte(`{"branch":"main"}`), 0644)

	CleanupOnApproval(false, reviewPath, true)

	if _, err := os.Stat(reviewPath); os.IsNotExist(err) {
		t.Error("expected review file to still exist when not approved")
	}
}

func TestCleanupOnApproval_KeepsFileWhenDisabled(t *testing.T) {
	dir := t.TempDir()
	reviewPath := filepath.Join(dir, "review.json")
	os.WriteFile(reviewPath, []byte(`{"branch":"main"}`), 0644)

	CleanupOnApproval(true, reviewPath, false)

	if _, err := os.Stat(reviewPath); os.IsNotExist(err) {
		t.Error("expected review file to still exist when cleanup is disabled")
	}
}

func TestCleanupOnApproval_EmptyPath(t *testing.T) {
	CleanupOnApproval(true, "", true)
}
