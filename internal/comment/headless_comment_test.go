package comment

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BSH2409/hunkyard/internal/review"
	"github.com/BSH2409/hunkyard/internal/session"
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
