package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BSH2409/hunkyard/internal/feedback"
)

func TestADeletedReviewDoesNotComeBack(t *testing.T) {
	s := newTestSession(t)
	s.ReviewDir = filepath.Join(t.TempDir(), "review-key")
	path := s.Files[0].Path
	if _, ok := s.AddComment(path, 1, 1, "", "old comment", "", "reviewer"); !ok {
		t.Fatal("comment not added")
	}
	s.SetToolMarks("lint", map[string][]MarkRange{path: {{Start: 1, End: 1, Kind: "finding"}}})
	if _, err := s.AddDecision(feedback.DecisionRequest{Question: "Which one?", Options: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.pendingRemoteDeletes = []RemoteRef{{Forge: "github", CommentID: 7}}
	s.mu.Unlock()
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	if len(s.ToolMarks()) == 0 {
		t.Fatal("precondition: no tool marks")
	}
	events := s.Subscribe()
	defer s.Unsubscribe(events)

	if err := os.RemoveAll(s.ReviewDir); err != nil {
		t.Fatal(err)
	}
	s.mergeExternalHunkyardJSON()

	announced := map[string]bool{}
	for len(events) > 0 {
		announced[(<-events).Type] = true
	}
	for _, event := range []string{"comments-changed", "annotations-changed", "decisions-changed"} {
		if !announced[event] {
			t.Errorf("the page was not told: %s", event)
		}
	}

	if _, ok := s.AddComment(path, 1, 1, "", "new comment", "", "reviewer"); !ok {
		t.Fatal("comment not added")
	}
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	cj, err := readHunkyardJSONFromDisk(s.ReviewDir)
	if err != nil {
		t.Fatal(err)
	}
	if comments := cj.Files[path].Comments; len(comments) != 1 || comments[0].Body != "new comment" {
		t.Errorf("comments = %+v, want only the new one", comments)
	}
	if len(cj.ToolMarks) != 0 || len(cj.Decisions) != 0 || len(cj.PendingRemoteDeletes) != 0 {
		t.Errorf("deleted data came back: marks %+v, decisions %+v, remote deletes %+v", cj.ToolMarks, cj.Decisions, cj.PendingRemoteDeletes)
	}
}
