package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"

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

	s.mu.RLock()
	if s.pendingRemoteDeletes != nil || s.lastLoadedPendingDeletes != nil {
		t.Error("queued remote deletes were kept")
	}
	s.mu.RUnlock()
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

// reviewWithMarksAndQuestion returns a saved review with a comment, a tool
// mark and an open question.
func reviewWithMarksAndQuestion(t *testing.T) (*Session, string) {
	t.Helper()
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
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	return s, path
}

func TestAQuestionAskedRightAfterClearingIsKept(t *testing.T) {
	s, _ := reviewWithMarksAndQuestion(t)
	if err := os.Remove(ReviewPathsFor(s.ReviewDir).Review); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDecision(feedback.DecisionRequest{Question: "And now?", Options: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	s.mergeExternalHunkyardJSON()
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	if got := s.Decisions(); len(got) != 1 || got[0].Question != "And now?" {
		t.Errorf("questions = %+v, want only the one asked after clearing", got)
	}
}

func TestADeletionIsHandledOnce(t *testing.T) {
	s, path := reviewWithMarksAndQuestion(t)
	noticed := s.lastHunkyardJSONMtime
	if err := os.Remove(ReviewPathsFor(s.ReviewDir).Review); err != nil {
		t.Fatal(err)
	}
	s.ReplaceMachineComments("rule", "", []MachineComment{{Path: path, Line: 1, EndLine: 1, Body: "finding", Author: "hunkyard"}})
	if s.clearReviewData(noticed) {
		t.Error("the same deletion cleared the review again")
	}
	if comments := s.GetComments(path); len(comments) != 1 || comments[0].Body != "finding" {
		t.Errorf("comments = %+v, want only the finding added after the deletion", comments)
	}
}

func TestAReviewStartedAgainDropsTheOldMarksAndQuestions(t *testing.T) {
	s, path := reviewWithMarksAndQuestion(t)
	again := HunkyardJSON{Files: map[string]HunkyardJSONFile{path: {Comments: []Comment{{ID: "c_new", StartLine: 1, EndLine: 1, Body: "new comment"}}}}}
	if err := saveHunkyardJSONToDisk(s.ReviewDir, again); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(ReviewPathsFor(s.ReviewDir).Review, later, later); err != nil {
		t.Fatal(err)
	}
	s.mergeExternalHunkyardJSON()
	if comments := s.GetComments(path); len(comments) != 1 || comments[0].Body != "new comment" {
		t.Errorf("comments = %+v, want only the new one", comments)
	}
	if len(s.ToolMarks()) != 0 || len(s.Decisions()) != 0 {
		t.Errorf("cleared data stayed: marks %+v, questions %+v", s.ToolMarks(), s.Decisions())
	}
}

func TestAnUnreachableReviewIsNotTakenForDeleted(t *testing.T) {
	s, path := reviewWithMarksAndQuestion(t)
	folder := s.ReviewDir
	if err := os.Rename(folder, folder+"-moved"); err != nil {
		t.Fatal(err)
	}
	// A file in place of the folder gives "not a directory", not "not found".
	if err := os.WriteFile(folder, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ReviewPathsFor(folder).Review); os.IsNotExist(err) {
		t.Skip("this system reports the file as missing")
	}
	s.mergeExternalHunkyardJSON()
	if len(s.GetComments(path)) != 1 || len(s.Decisions()) != 1 {
		t.Error("the review was cleared although its file only could not be reached")
	}
}
