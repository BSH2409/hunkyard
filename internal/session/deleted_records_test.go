package session

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

func restoreSession(t *testing.T) (*Session, []Comment) {
	t.Helper()
	previous := writeDebounce
	writeDebounce = time.Hour
	t.Cleanup(func() { writeDebounce = previous })
	s := &Session{
		Mode:        "files",
		ReviewRound: 1,
		ReviewDir:   t.TempDir(),
		Files:       []*FileEntry{{Path: "a.go", Comments: []Comment{}}},
	}
	var added []Comment
	for _, body := range []string{"first", "second", "third"} {
		c, ok := s.AddComment("a.go", 1, 1, "", body, "", "Ann")
		if !ok {
			t.Fatal("add comment")
		}
		added = append(added, c)
	}
	return s, added
}

func writtenBodies(t *testing.T, s *Session) []string {
	t.Helper()
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	cj, err := readHunkyardJSONFromDisk(s.hunkyardJSONPath())
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, c := range cj.Files["a.go"].Comments {
		bodies = append(bodies, c.Body)
	}
	return bodies
}

func TestRestoreCommentPutsTheWholeRecordBack(t *testing.T) {
	for _, written := range []bool{false, true} {
		s, added := restoreSession(t)
		s.AddReply("a.go", added[1].ID, "answer", "Bea")
		s.SetCommentResolved("a.go", added[1].ID, true)
		before := s.GetComments("a.go")
		writtenBodies(t, s)

		s.DeleteComment("a.go", added[1].ID)
		if written {
			writtenBodies(t, s)
		}
		if _, ok := s.RestoreComment(added[1].ID); !ok {
			t.Fatalf("written=%v: restore failed", written)
		}
		if got := s.GetComments("a.go"); !reflect.DeepEqual(got, before) {
			t.Errorf("written=%v: comments = %+v, want %+v", written, got, before)
		}
		if got := writtenBodies(t, s); !slices.Equal(got, []string{"first", "second", "third"}) {
			t.Errorf("written=%v: review file = %v", written, got)
		}
		if _, ok := s.RestoreComment(added[1].ID); ok {
			t.Errorf("written=%v: restored twice", written)
		}
	}
}

func TestRestoreCommentUnqueuesItsRemoteDelete(t *testing.T) {
	s, added := restoreSession(t)
	s.Files[0].Comments[0].GitHubID = 42
	s.DeleteComment("a.go", added[0].ID)
	if len(s.pendingRemoteDeletes) != 1 {
		t.Fatalf("queued = %+v", s.pendingRemoteDeletes)
	}
	writtenBodies(t, s)
	s.RestoreComment(added[0].ID)
	writtenBodies(t, s)
	cj, err := readHunkyardJSONFromDisk(s.hunkyardJSONPath())
	if err != nil {
		t.Fatal(err)
	}
	if len(cj.PendingRemoteDeletes) != 0 || len(s.pendingRemoteDeletes) != 0 {
		t.Errorf("remote delete still queued: %+v", cj.PendingRemoteDeletes)
	}
}

func TestRestoreCommentFollowsARename(t *testing.T) {
	s, added := restoreSession(t)
	s.DeleteComment("a.go", added[0].ID)
	s.Files[0].Path, s.Files[0].OldPath = "b.go", "a.go"
	s.RestoreComment(added[0].ID)
	if got := s.GetComments("b.go"); len(got) != 3 || got[0].ID != added[0].ID {
		t.Errorf("renamed file comments = %+v", got)
	}
}

func TestRestoreReplyNeedsItsComment(t *testing.T) {
	s, added := restoreSession(t)
	reply, _ := s.AddReply("a.go", added[0].ID, "answer", "Bea")
	s.DeleteReply("a.go", added[0].ID, reply.ID)
	s.DeleteComment("a.go", added[0].ID)
	if _, ok := s.RestoreReply(added[0].ID, reply.ID); ok {
		t.Fatal("reply restored without its comment")
	}
	s.RestoreComment(added[0].ID)
	if got, ok := s.RestoreReply(added[0].ID, reply.ID); !ok || got != reply {
		t.Errorf("restored reply = %+v, %v", got, ok)
	}
}

func TestResetsForgetDeletedComments(t *testing.T) {
	for name, reset := range map[string]func(*Session){
		"clear all":      (*Session).ClearAllComments,
		"round complete": func(s *Session) { _ = s.SignalRoundComplete() },
		"review removed": func(s *Session) { s.clearReviewData(s.lastHunkyardJSONMtime) },
		"shutdown":       (*Session).ForgetDeletedComments,
	} {
		s, added := restoreSession(t)
		s.DeleteComment("a.go", added[0].ID)
		reset(s)
		if _, ok := s.RestoreComment(added[0].ID); ok {
			t.Errorf("%s: deleted comment still restorable", name)
		}
	}
}

func TestRestoreCommentWhoseFileLeftTheReview(t *testing.T) {
	s, added := restoreSession(t)
	s.DeleteComment("a.go", added[0].ID)
	s.Files = nil
	s.RestoreComment(added[0].ID)
	if len(s.Files) != 1 || !s.Files[0].Orphaned || s.Files[0].Path != "a.go" || len(s.Files[0].Comments) != 1 {
		t.Errorf("files = %+v", s.Files)
	}
}

func TestARestorablePinKeepsItsNumber(t *testing.T) {
	s, _ := restoreSession(t)
	addPin := func(body string) Comment {
		c, ok := s.AddLivePin("/", body, "Ann", &DOMAnchor{Pathname: "/", CSSSelector: "#" + body})
		if !ok {
			t.Fatal("add pin")
		}
		return c
	}
	addPin("one")
	deleted := addPin("two")
	if !s.DeleteComment("/", deleted.ID) {
		t.Fatal("delete pin")
	}
	added := addPin("three")
	restored, ok := s.RestoreComment(deleted.ID)
	if !ok || restored.PinNumber != deleted.PinNumber || added.PinNumber == restored.PinNumber {
		t.Fatalf("restored pin #%d (was #%d) beside new pin #%d", restored.PinNumber, deleted.PinNumber, added.PinNumber)
	}
}

func TestRemovingAnEmptiedReviewKeepsItsDeletionsRestorable(t *testing.T) {
	for round := range 20 {
		s, _ := restoreSession(t)
		s.Files[0].Comments = []Comment{}
		c := s.AddReviewComment("note", "Ann")
		if err := s.SyncWriteFiles(); err != nil {
			t.Fatal(err)
		}
		s.DeleteReviewComment(c.ID)
		stop, stopped := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(stopped)
			for {
				select {
				case <-stop:
					return
				default:
					s.mergeExternalHunkyardJSON()
				}
			}
		}()
		err := s.SyncWriteFiles()
		close(stop)
		<-stopped
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := s.RestoreReviewComment(c.ID); !ok {
			t.Fatalf("round %d: the comment cannot be restored", round)
		}
	}
}

func TestARestoredCommentStaysWhenAnAgentWritesFirst(t *testing.T) {
	s, _ := restoreSession(t)
	s.Files[0].Comments = []Comment{}
	c := s.AddReviewComment("note", "Ann")
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	s.DeleteReviewComment(c.ID)
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	s.RestoreReviewComment(c.ID)
	agent := HunkyardJSON{ReviewRound: 1, ReviewComments: []Comment{{ID: "r_agent", Body: "from the agent"}}}
	if err := SaveHunkyardJSON(s.hunkyardJSONPath(), agent); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, c := range s.GetReviewComments() {
		bodies = append(bodies, c.Body)
	}
	if !slices.Equal(bodies, []string{"note", "from the agent"}) {
		t.Fatalf("comments = %v", bodies)
	}
}
