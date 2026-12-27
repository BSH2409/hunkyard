package comment

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/review"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

// writeWhileLocked holds hunkyardPath's review lock, as the daemon does
// while it writes, and adds a marker file entry before releasing it. write
// starts while the lock is held; it must wait and keep the marker.
func writeWhileLocked(t *testing.T, hunkyardPath string, write func() error) {
	t.Helper()
	finished := make(chan error, 1)
	err := session.WithReviewLock(hunkyardPath, func() error {
		cj, err := review.LoadHunkyardJSON(hunkyardPath)
		if err != nil {
			return err
		}
		go func() { finished <- write() }()
		select {
		case <-finished:
			t.Fatal("the write did not wait for the review lock")
		case <-time.After(200 * time.Millisecond):
		}
		cj.Files["daemon-write.md"] = session.HunkyardJSONFile{Status: "added", Comments: []session.Comment{}}
		return review.SaveHunkyardJSON(hunkyardPath, cj)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	cj, err := review.LoadHunkyardJSON(hunkyardPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cj.Files["daemon-write.md"]; !ok {
		t.Fatal("the write ignored the review lock and dropped the daemon's change")
	}
}

func TestTheFirstCommentWaitsForAnotherFirstWriter(t *testing.T) {
	hunkyardPath := filepath.Join(t.TempDir(), "review-key")
	writeWhileLocked(t, hunkyardPath, func() error {
		return addCommentToHunkyardJSONAtPath("a.go", 1, 1, "first", "bot", hunkyardPath, session.InheritedScope{})
	})
	cj, err := review.LoadHunkyardJSON(hunkyardPath)
	if err != nil {
		t.Fatal(err)
	}
	if comments := cj.Files["a.go"].Comments; len(comments) != 1 {
		t.Fatalf("comments = %+v, want the first comment", comments)
	}
}

func TestClearWaitsForTheReviewLock(t *testing.T) {
	reviewPath := filepath.Join(t.TempDir(), "review-key")
	if err := review.SaveHunkyardJSON(reviewPath, HunkyardJSON{}); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	err := session.WithReviewLock(reviewPath, func() error {
		go func() { finished <- runCommentClear(reviewPath) }()
		select {
		case <-finished:
			t.Fatal("the clear did not wait for the review lock")
		case <-time.After(200 * time.Millisecond):
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if left, err := filepath.Glob(reviewPath + "*"); err != nil || len(left) != 0 {
		t.Fatalf("after the clear %v remains, %v", left, err)
	}
}

func TestAddPinCommentWaitsForTheReviewLock(t *testing.T) {
	dir := t.TempDir()
	htmlPath := writePreviewPage(t, dir)
	seedPinReview(t, dir, HunkyardJSON{ReviewType: "preview", Origin: htmlPath, ReviewRound: 1, Files: map[string]session.HunkyardJSONFile{}})
	hunkyardPath, err := review.ResolveReviewPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	writeWhileLocked(t, hunkyardPath, func() error {
		_, err := addPinComment(hunkyardPath, "h1", "/", "body", "bot")
		return err
	})
	if pins := loadOutputReview(t, dir).Files["/preview-content"].Comments; len(pins) != 1 {
		t.Fatalf("pin lost: %+v", pins)
	}
}

func TestRedirectedBulkReplyWaitsForTheTargetReviewLock(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	reviews := filepath.Join(home, ".hunkyard", "reviews")
	primary := filepath.Join(reviews, "aaaaaaaaaaaa")
	target := filepath.Join(reviews, "bbbbbbbbbbbb")
	if err := review.SaveHunkyardJSON(primary, HunkyardJSON{Files: map[string]session.HunkyardJSONFile{}}); err != nil {
		t.Fatal(err)
	}
	if err := review.SaveHunkyardJSON(target, HunkyardJSON{Files: map[string]session.HunkyardJSONFile{
		"a.go": {Status: "modified", Comments: []session.Comment{{ID: "c_target", Body: "fix this", StartLine: 1, EndLine: 1}}},
	}}); err != nil {
		t.Fatal(err)
	}
	writeWhileLocked(t, target, func() error {
		return bulkAddCommentsToHunkyardJSONAtPath([]BulkCommentEntry{{ReplyTo: "c_target", Body: "done"}}, "bot", primary, session.InheritedScope{})
	})
	cj, err := review.LoadHunkyardJSON(target)
	if err != nil {
		t.Fatal(err)
	}
	if replies := cj.Files["a.go"].Comments[0].Replies; len(replies) != 1 {
		t.Fatalf("reply lost: %+v", cj.Files["a.go"].Comments[0])
	}
}
