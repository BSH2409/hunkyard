package comment

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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

// serveReview registers a daemon that stores its review at reviewPath and
// answers /api/session with info, or with an error when info is nil.
func serveReview(t *testing.T, launch, reviewPath string, info *session.SessionInfo) {
	t.Helper()
	testutil.SetHome(t, t.TempDir())
	running := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/health":
			fmt.Fprint(w, `{"status":"ok"}`)
		case info == nil:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			_ = json.NewEncoder(w).Encode(info)
		}
	}))
	t.Cleanup(running.Close)
	if err := daemon.WriteSessionFile("0123456789ab", daemon.SessionEntry{
		PID: os.Getpid(), Port: running.Listener.Addr().(*net.TCPAddr).Port, CWD: launch, Args: []string{"notes.md"}, ReviewPath: reviewPath,
	}); err != nil {
		t.Fatal(err)
	}
}

func firstComment(t *testing.T, reviewPath string) (session.HunkyardJSON, session.Comment) {
	t.Helper()
	if err := addCommentToHunkyardJSONAtPath("notes.md", 1, 1, "body", "bot", reviewPath, session.InheritedScope{}); err != nil {
		t.Fatal(err)
	}
	cj, err := review.LoadHunkyardJSON(reviewPath)
	if err != nil {
		t.Fatal(err)
	}
	if comments := cj.Files["notes.md"].Comments; len(comments) != 1 {
		t.Fatalf("comments = %+v, want one", comments)
	}
	return cj, cj.Files["notes.md"].Comments[0]
}

func TestTheFirstCommentStartsFromTheRunningReview(t *testing.T) {
	launch, reviewPath := t.TempDir(), filepath.Join(t.TempDir(), "review-key")
	if err := os.WriteFile(filepath.Join(launch, "notes.md"), []byte("from the review\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	serveReview(t, launch, reviewPath, &session.SessionInfo{Branch: "feature", BaseRef: "abc", ReviewRound: 2, Cwd: launch})
	t.Chdir(t.TempDir())
	cj, c := firstComment(t, reviewPath)
	if cj.ReviewRound != 2 || cj.CWD != launch || cj.Root != launch || cj.Branch != "feature" || cj.BaseRef != "abc" || !slices.Equal(cj.CliArgs, []string{"notes.md"}) {
		t.Errorf("stored review = %+v, want what the daemon reports", cj)
	}
	if c.Anchor != "from the review" || c.ReviewRound != 2 {
		t.Errorf("comment = %+v, want one of round 2 anchored to the reviewed file", c)
	}
}

func TestTheFirstCommentClaimsNoRoundWithoutAnAnswer(t *testing.T) {
	repo, reviewPath := testutil.InitTestRepo(t), filepath.Join(t.TempDir(), "review-key")
	if err := os.WriteFile(filepath.Join(repo, "notes.md"), []byte("from the review\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(repo, "folder")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	serveReview(t, repo, reviewPath, nil)
	t.Chdir(folder)
	cj, c := firstComment(t, reviewPath)
	if cj.ReviewRound != 0 || cj.CWD != repo {
		t.Errorf("round %d in %s, want no round in %s", cj.ReviewRound, cj.CWD, repo)
	}
	if c.Anchor != "from the review" {
		t.Errorf("anchor = %q, want the line of the file in the repository", c.Anchor)
	}
}

func TestPlanCommentsReadTheLatestVersion(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	plan, err := session.PlanStorageDir("release")
	if err != nil {
		t.Fatal(err)
	}
	repository := filepath.Join(t.TempDir(), "release")
	for root, want := range map[string]string{plan: "# Release", repository: ""} {
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "current.md"), []byte("# Release\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cj := &session.HunkyardJSON{Root: root, Files: map[string]session.HunkyardJSONFile{}}
		appendCommentScoped(cj, "release.md", 1, 1, "body", "bot", session.InheritedScope{})
		if got := cj.Files["release.md"].Comments[0].Anchor; got != want {
			t.Errorf("%s: anchor = %q, want %q", root, got, want)
		}
	}
}

func TestBulkCommentsRefuseANegativeLine(t *testing.T) {
	for _, entry := range []BulkCommentEntry{{Path: "a.go", Line: -1, Body: "body"}, {Line: -1, Body: "body"}} {
		cj := &session.HunkyardJSON{Files: map[string]session.HunkyardJSONFile{}}
		err := processBulkEntry(cj, 0, entry, "bot", session.InheritedScope{}, livePageCache{})
		if err == nil || len(cj.Files)+len(cj.ReviewComments) != 0 {
			t.Errorf("%+v: err = %v, stored %+v; want an error and nothing stored", entry, err, cj)
		}
	}
}
