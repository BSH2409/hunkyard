package comment

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/review"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestRunCommentRejectsImpossibleLineRanges(t *testing.T) {
	for _, location := range []string{"a.go:0", "a.go:10-5"} {
		dir := t.TempDir()
		if err := RunComment([]string{"--output", dir, location, "body"}); err == nil {
			t.Errorf("%s was accepted", location)
		}
		if files := loadOutputReview(t, dir).Files; len(files) != 0 {
			t.Errorf("%s was stored: %+v", location, files)
		}
	}
}

func TestNewCommentsBelongToTheCurrentRound(t *testing.T) {
	for stored, want := range map[int]int{0: 1, 3: 3} {
		cj := &session.HunkyardJSON{ReviewRound: stored, Files: map[string]session.HunkyardJSONFile{}}
		appendCommentScoped(cj, "a.go", 1, 1, "line", "bot", session.InheritedScope{})
		appendFileCommentScoped(cj, "a.go", "file", "bot", session.InheritedScope{})
		appendReviewCommentScoped(cj, "review", "bot", session.InheritedScope{})
		for _, c := range append(cj.Files["a.go"].Comments, cj.ReviewComments...) {
			if c.ReviewRound != want {
				t.Errorf("review at round %d: %s comment has round %d, want %d", stored, c.Body, c.ReviewRound, want)
			}
		}
	}
}

func TestCommentsReadFilesFromTheReviewsRoot(t *testing.T) {
	launch, elsewhere, reviewPath := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "review-key")
	docs := filepath.Join(launch, "docs")
	if err := os.Mkdir(docs, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(docs, "notes.md"):      "from the review\n",
		filepath.Join(docs, "only-here.md"):  "",
		filepath.Join(elsewhere, "notes.md"): "from the caller's folder\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(launch)
	s, err := session.NewSessionFromFiles([]string{filepath.Join("docs", "notes.md")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.ReviewDir = reviewPath
	if _, ok := s.AddComment("notes.md", 1, 1, "", "from the page", "", "reviewer"); !ok {
		t.Fatal("comment not added")
	}
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}

	t.Chdir(elsewhere)
	if err := addCommentToHunkyardJSONAtPath("notes.md", 1, 1, "body", "bot", reviewPath, session.InheritedScope{}); err != nil {
		t.Fatal(err)
	}
	cj, err := review.LoadHunkyardJSON(reviewPath)
	if err != nil {
		t.Fatal(err)
	}
	comments := cj.Files["notes.md"].Comments
	if len(comments) != 2 || comments[1].Anchor != "from the review" {
		t.Errorf("comments = %+v, want the second one anchored to the reviewed file", comments)
	}
	if !fileExistsOnDiskOrReview("only-here.md", reviewPath) {
		t.Error("a file next to the reviewed one was not found")
	}
}

func TestTheFirstCommentTakesTheRoundAndFolderOfTheRunningReview(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	launch, reviewPath := t.TempDir(), filepath.Join(t.TempDir(), "review-key")
	if err := os.WriteFile(filepath.Join(launch, "notes.md"), []byte("from the review\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	running := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			fmt.Fprint(w, `{"status":"ok"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(session.SessionInfo{Branch: "feature", BaseRef: "abc", ReviewRound: 2, Cwd: launch})
	}))
	defer running.Close()
	if err := daemon.WriteSessionFile("0123456789ab", daemon.SessionEntry{
		PID: os.Getpid(), Port: running.Listener.Addr().(*net.TCPAddr).Port, CWD: launch, ReviewPath: reviewPath,
	}); err != nil {
		t.Fatal(err)
	}

	t.Chdir(t.TempDir())
	if err := addCommentToHunkyardJSONAtPath("notes.md", 1, 1, "body", "bot", reviewPath, session.InheritedScope{}); err != nil {
		t.Fatal(err)
	}
	cj, err := review.LoadHunkyardJSON(reviewPath)
	if err != nil {
		t.Fatal(err)
	}
	if cj.ReviewRound != 2 || cj.CWD != launch || cj.Root != launch || cj.Branch != "feature" || cj.BaseRef != "abc" {
		t.Errorf("stored review = %+v, want what the daemon reports", cj)
	}
	if comments := cj.Files["notes.md"].Comments; len(comments) != 1 || comments[0].Anchor != "from the review" || comments[0].ReviewRound != 2 {
		t.Errorf("comments = %+v, want one of round 2 anchored to the reviewed file", comments)
	}
}

func TestPlanCommentsReadTheLatestVersion(t *testing.T) {
	root := filepath.Join(t.TempDir(), "release-plan")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "current.md"), []byte("# Release\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cj := &session.HunkyardJSON{Root: root, Files: map[string]session.HunkyardJSONFile{}}
	appendCommentScoped(cj, "release-plan.md", 1, 1, "body", "bot", session.InheritedScope{})
	if got := cj.Files["release-plan.md"].Comments[0].Anchor; got != "# Release" {
		t.Errorf("anchor = %q, want the plan's line", got)
	}
}

func TestBulkCommentsRefuseANegativeLine(t *testing.T) {
	cj := &session.HunkyardJSON{Files: map[string]session.HunkyardJSONFile{}}
	err := processBulkFileOrLineEntry(cj, 0, BulkCommentEntry{Path: "a.go", Line: -1, Body: "body"}, "bot", session.InheritedScope{})
	if err == nil || len(cj.Files) != 0 {
		t.Errorf("err = %v, files = %+v; want an error and nothing stored", err, cj.Files)
	}
}
