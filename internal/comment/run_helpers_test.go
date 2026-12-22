package comment

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BSH2409/hunkyard/internal/review"
	"github.com/BSH2409/hunkyard/internal/session"
)

func TestLooksLikeLineSpec(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"42", true},
		{"10-25", true},
		{"abc", false},
		{"10-abc", false},
	}
	for _, c := range cases {
		if got := looksLikeLineSpec(c.in); got != c.want {
			t.Errorf("looksLikeLineSpec(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestPlural(t *testing.T) {
	if plural(1) != "" {
		t.Errorf("plural(1) = %q, want empty", plural(1))
	}
	if plural(2) != "s" {
		t.Errorf("plural(2) = %q, want s", plural(2))
	}
}

func TestFileExistsOnDiskOrReview_OnDisk(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "exists.go")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !fileExistsOnDiskOrReview(path, dir) {
		t.Error("expected true for file on disk")
	}
}

func TestFileExistsOnDiskOrReview_InReviewFile(t *testing.T) {
	dir := t.TempDir()
	cj := HunkyardJSON{Files: map[string]session.HunkyardJSONFile{
		"review-only.go": {Status: "modified"},
	}}
	hunkyardPath, err := review.ResolveReviewPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := review.SaveHunkyardJSON(hunkyardPath, cj); err != nil {
		t.Fatal(err)
	}
	if !fileExistsOnDiskOrReview("review-only.go", hunkyardPath) {
		t.Error("expected true for path in review file")
	}
}

func TestFileExistsOnDiskOrReview_Missing(t *testing.T) {
	dir := t.TempDir()
	if fileExistsOnDiskOrReview("missing.go", dir) {
		t.Error("expected false for missing path")
	}
}
