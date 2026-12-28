package session_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/review"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestStaleReviewRetention(t *testing.T) {
	for _, caller := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"cleanup command", func(t *testing.T) {
			if err := review.RunCleanup([]string{"--days", "14", "--force"}); err != nil {
				t.Fatal(err)
			}
		}},
		{"background sweep", func(t *testing.T) {
			session.BackgroundCleanupForTest("")
		}},
	} {
		t.Run(caller.name, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			reviews, err := daemon.ReviewsDir()
			if err != nil {
				t.Fatal(err)
			}

			health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, `{"status":"ok"}`)
			}))
			t.Cleanup(health.Close)
			port, err := strconv.Atoi(health.URL[strings.LastIndex(health.URL, ":")+1:])
			if err != nil {
				t.Fatal(err)
			}
			if err := daemon.WriteSessionFile("active", daemon.SessionEntry{PID: os.Getpid(), Port: port}); err != nil {
				t.Fatal(err)
			}

			now := time.Now().UTC()
			old := now.Add(-30 * 24 * time.Hour)
			oldReview := fmt.Sprintf(`{"updated_at":%q}`, old.Format(time.RFC3339))
			for _, fixture := range []struct {
				file, contents string
				ageFolder      bool
			}{
				{"legacy.json", oldReview, false},
				{"legacy.json.snapshots.json", "{}", false},
				{"folder/review.json", oldReview, false},
				{"folder/snapshots.json", "{}", false},
				{"orphan/snapshots.json", "{}", true},
				{"paused/paused.json", "{}", true},
				{"active.json/review.json", oldReview, false},
				{"archived/review.json", oldReview, false},
				{"archived/review-snapshots/s.json", "{}", false},
				{"archived/feedback/state.json", "{}", false},
				{"approved/review-snapshots/s.json", "{}", false},
				{"approved/feedback/state.json", "{}", false},
				{"approved/activity", "", true},
				{"recent/paused.json", "{}", false},
			} {
				path := filepath.Join(reviews, fixture.file)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(fixture.contents), 0o600); err != nil {
					t.Fatal(err)
				}
				if fixture.ageFolder {
					if err := os.Chtimes(filepath.Dir(path), old, old); err != nil {
						t.Fatal(err)
					}
				}
			}

			caller.run(t)

			for _, name := range []string{"legacy.json", "legacy.json.snapshots.json", "folder", "orphan", "paused", "archived/review.json", "archived/review-snapshots", "approved/review-snapshots"} {
				if _, err := os.Stat(filepath.Join(reviews, name)); !os.IsNotExist(err) {
					t.Errorf("%s should be deleted, stat error = %v", name, err)
				}
			}
			for _, name := range []string{"active.json/review.json", "archived/feedback/state.json", "approved/feedback/state.json", "recent/paused.json"} {
				if _, err := os.Stat(filepath.Join(reviews, name)); err != nil {
					t.Errorf("%s should be retained, stat error = %v", name, err)
				}
			}
			if left := session.FindStaleReviews(reviews, -1); slices.ContainsFunc(left, func(r session.StaleReview) bool { return r.Key == "archived" || r.Key == "approved" }) {
				t.Errorf("a cleaned review is offered again: %+v", left)
			}
			if _, err := daemon.ReadSessionFile("active"); err != nil {
				t.Errorf("active session should be retained: %v", err)
			}
		})
	}
}
