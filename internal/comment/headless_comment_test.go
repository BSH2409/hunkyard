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

func TestCommentsReadFilesFromTheReviewsFolder(t *testing.T) {
	repo, elsewhere, reviewPath := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "review-key")
	for path, content := range map[string]string{
		filepath.Join(repo, "a.go"):      "from the repository\n",
		filepath.Join(elsewhere, "a.go"): "from the caller's folder\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	subfolder := filepath.Join(repo, "sub")
	for _, dir := range []string{filepath.Join(repo, ".git"), subfolder} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "only-here.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(elsewhere)
	if err := review.SaveHunkyardJSON(reviewPath, HunkyardJSON{CWD: subfolder, Files: map[string]HunkyardJSONFile{}}); err != nil {
		t.Fatal(err)
	}

	if err := addCommentToHunkyardJSONAtPath("a.go", 1, 1, "body", "bot", reviewPath, session.InheritedScope{}); err != nil {
		t.Fatal(err)
	}
	cj, err := review.LoadHunkyardJSON(reviewPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := cj.Files["a.go"].Comments[0].Anchor; got != "from the repository" {
		t.Errorf("anchor = %q, want the line in the reviewed repository", got)
	}
	if !fileExistsOnDiskOrReview("only-here.go", reviewPath) {
		t.Error("a file of the reviewed repository was not found")
	}
}
