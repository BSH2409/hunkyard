package review

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestRunCleanup_NoStale(t *testing.T) {
	dir := t.TempDir()
	testutil.SetHome(t, dir)
	revDir := filepath.Join(dir, ".hunkyard", "reviews")
	if err := os.MkdirAll(revDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := RunCleanup([]string{"--days", "7", "--force"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExportedReviewAPIs(t *testing.T) {
	dir := t.TempDir()
	hunkyardPath := filepath.Join(dir, ".hunkyard")
	cj := HunkyardJSON{Branch: "main", Files: map[string]session.HunkyardJSONFile{}}
	if err := session.EnsureReviewFolder(hunkyardPath); err != nil {
		t.Fatal(err)
	}
	if err := SaveHunkyardJSON(hunkyardPath, cj); err != nil {
		t.Fatal(err)
	}
	got, err := LoadHunkyardJSON(hunkyardPath)
	if err != nil {
		t.Fatal(err)
	}
	if got.Branch != "main" {
		t.Errorf("branch = %q", got.Branch)
	}
	if err := session.RemoveReview(hunkyardPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(hunkyardPath); !os.IsNotExist(err) {
		t.Errorf("review folder still there: %v", err)
	}
}

func TestCleanupDaysRequiresValue(t *testing.T) {
	err := RunCleanup([]string{"--days"})
	var exitErr clicmd.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 1 {
		t.Fatalf("cleanup --days = %v, want exit code 1", err)
	}
}
