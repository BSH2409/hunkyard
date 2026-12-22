package session

import (
	"path/filepath"
	"testing"
	"time"
)

func TestTheDaemonsOwnSaveIsNotAnOutsideEdit(t *testing.T) {
	s := newTestSession(t)
	s.ReviewDir = filepath.Join(t.TempDir(), "review-key")
	path := s.Files[0].Path
	c, ok := s.AddComment(path, 1, 1, "", "body", "", "reviewer")
	if !ok {
		t.Fatal("comment not added")
	}
	s.AddReply(path, c.ID, "reply", "agent")
	s.AddReviewComment("general", "reviewer")
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.lastHunkyardJSONMtime = s.lastHunkyardJSONMtime.Add(-time.Second)
	s.mu.Unlock()
	if s.mergeExternalHunkyardJSON() {
		t.Error("the review was reported as changed from outside")
	}
}
