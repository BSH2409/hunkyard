package session

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A crash between moving review.json into the temp folder and renaming that
// folder into place leaves the review only in the temp folder.
func TestOpeningAReviewRecoversAnInterruptedMigration(t *testing.T) {
	identity := filepath.Join(t.TempDir(), "abcdefabcdef")
	tmp := identity + ".hunkyard-migrate.tmp"
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "review.json"), []byte(`{"branch":"main","files":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(identity+".json.snapshots.json", []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readHunkyardJSONFromDisk(identity); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(identity, "review.json"))
	if err != nil || string(data) != `{"branch":"main","files":{}}` {
		t.Fatalf("review not recovered: %q %v", data, err)
	}
	if isMissing(ReviewPathsFor(identity).Snapshots) {
		t.Error("the snapshots were left beside the review")
	}
}

func TestMigrationNeverWipesATempFolderHoldingTheReview(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, "abcdefabcdef")
	tmp := identity + ".hunkyard-migrate.tmp"
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "review.json"), []byte(`{"only":"copy"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(identity+".json", []byte(`{"other":"copy"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = ensureReviewFolder(identity)
	for _, p := range []string{filepath.Join(tmp, "review.json"), filepath.Join(identity, "review.json")} {
		if data, err := os.ReadFile(p); err == nil && string(data) == `{"only":"copy"}` {
			return
		}
	}
	t.Fatal("the only copy of the interrupted review was deleted")
}

func TestResumingAReviewRecoversAnInterruptedMigration(t *testing.T) {
	revDir := filepath.Join(t.TempDir(), "abcdefabcdef")
	tmp := revDir + migrateTmpSuffix
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "review.json"), []byte(`{"branch":"feature","files":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cj, err := readReconnectReview("abcdefabcdef", revDir)
	if err != nil || cj.Branch != "feature" {
		t.Fatalf("resume did not recover the review: %+v %v", cj, err)
	}
}

func TestSimultaneousMigrationsKeepTheReview(t *testing.T) {
	for range 200 {
		identity := filepath.Join(t.TempDir(), "review")
		if err := os.WriteFile(identity+".json", []byte(`{"files":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		var done sync.WaitGroup
		for range 4 {
			done.Go(func() {
				<-start
				if err := ensureReviewFolder(identity); err != nil {
					t.Error(err)
				}
			})
		}
		close(start)
		done.Wait()
		if _, err := os.Stat(filepath.Join(identity, "review.json")); err != nil {
			t.Fatalf("the review was lost: %v", err)
		}
	}
}

func TestAReviewBeingMigratedIsNotTakenForMissing(t *testing.T) {
	for name, open := range map[string]func(string) error{
		"write": openReviewFolder,
		"read": func(identity string) error {
			cj, err := readHunkyardJSONFromDisk(identity)
			if err == nil && cj.Branch != "feature" {
				err = fmt.Errorf("read %+v, want the migrated review", cj)
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			identity := filepath.Join(t.TempDir(), "abcdefabcdef")
			tmp := identity + migrateTmpSuffix
			if err := os.Mkdir(tmp, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(tmp, "review.json"), []byte(`{"branch":"feature","files":{}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			migration, err := acquireReviewLock(tmp)
			if err != nil {
				t.Fatal(err)
			}
			finished := make(chan error, 1)
			go func() { finished <- open(identity) }()
			select {
			case <-finished:
				t.Error("the review was opened before its migration ended")
				finished <- nil
			case <-time.After(200 * time.Millisecond):
			}
			if err := os.WriteFile(filepath.Join(tmp, "snapshots.json"), []byte(`{}`), 0o600); err != nil {
				t.Error("the folder moved before the snapshots were in it")
			}
			if err := finishMigration(identity+".json", identity); err != nil {
				t.Error(err)
			}
			releaseReviewLock(migration)
			if err := <-finished; err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(identity, "snapshots.json")); err != nil {
				t.Fatal(err)
			}
		})
	}
}
