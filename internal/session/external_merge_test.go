package session

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestTheDaemonsOwnSaveIsNotAnOutsideEdit(t *testing.T) {
	for name, general := range map[string]bool{"with a review comment": true, "without one": false} {
		t.Run(name, func(t *testing.T) {
			s := newTestSession(t)
			s.ReviewDir = filepath.Join(t.TempDir(), "review-key")
			path := s.Files[0].Path
			c, ok := s.AddComment(path, 1, 1, "", "body", "", "reviewer")
			if !ok {
				t.Fatal("comment not added")
			}
			s.AddReply(path, c.ID, "reply", "agent")
			if general {
				s.AddReviewComment("general", "reviewer")
			}
			if err := s.SyncWriteFiles(); err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			s.lastHunkyardJSONMtime = s.lastHunkyardJSONMtime.Add(-time.Second)
			s.mu.Unlock()
			if s.mergeExternalHunkyardJSON() {
				t.Error("the review was reported as changed from outside")
			}
		})
	}
}

func TestCommentsDeletedOutsideStayDeletedDuringAnEdit(t *testing.T) {
	previous := writeDebounce
	writeDebounce = time.Hour
	t.Cleanup(func() { writeDebounce = previous })
	s := newTestSession(t)
	s.ReviewDir = filepath.Join(t.TempDir(), "review-key")
	path := s.Files[0].Path
	s.AddComment(path, 1, 1, "", "cleared", "", "reviewer")
	s.AddReviewComment("cleared too", "reviewer")
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	s.AddComment(path, 1, 1, "", "being saved", "", "reviewer")

	outside := HunkyardJSON{Files: map[string]HunkyardJSONFile{path: {Comments: []Comment{{ID: "c_outside", StartLine: 1, EndLine: 1, Body: "from outside"}}}}}
	if err := saveHunkyardJSONToDisk(s.ReviewDir, outside); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(ReviewPathsFor(s.ReviewDir).Review, later, later); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	cj, err := readHunkyardJSONFromDisk(s.ReviewDir)
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, c := range append(cj.Files[path].Comments, cj.ReviewComments...) {
		bodies = append(bodies, c.Body)
	}
	slices.Sort(bodies)
	if want := []string{"being saved", "from outside"}; !slices.Equal(bodies, want) {
		t.Errorf("stored comments = %q, want %q", bodies, want)
	}
}
