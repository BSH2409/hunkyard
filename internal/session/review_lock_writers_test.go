package session

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

// holdReviewLockWhileWriting holds the review lock, as `hunkyard comment`
// does, and adds a marker file before releasing it; write starts while the
// lock is held and must keep the marker.
func holdReviewLockWhileWriting(t *testing.T, hunkyardPath string, write func() error) {
	t.Helper()
	finished := make(chan error, 1)
	err := WithReviewLock(hunkyardPath, func() error {
		cj, err := readHunkyardJSONFromDisk(hunkyardPath)
		if err != nil {
			return err
		}
		go func() { finished <- write() }()
		select {
		case <-finished:
			t.Fatal("the write did not wait for the review lock")
		case <-time.After(200 * time.Millisecond):
		}
		cj.Files["cli-write.md"] = HunkyardJSONFile{Status: "added", Comments: []Comment{}}
		return saveHunkyardJSONToDisk(hunkyardPath, cj)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	cj, err := readHunkyardJSONFromDisk(hunkyardPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cj.Files["cli-write.md"]; !ok {
		t.Fatal("the write ignored the review lock and dropped the CLI's change")
	}
}

func seedLockedReview(t *testing.T) string {
	t.Helper()
	hunkyardPath := t.TempDir() + "/review-key"
	if err := saveHunkyardJSONToDisk(hunkyardPath, HunkyardJSON{Files: map[string]HunkyardJSONFile{
		"old.go": {Status: "modified", Comments: []Comment{{ID: "c1", Body: "x", StartLine: 1, EndLine: 1}}},
	}}); err != nil {
		t.Fatal(err)
	}
	return hunkyardPath
}

func TestRenameRewriteWaitsForTheReviewLock(t *testing.T) {
	hunkyardPath := seedLockedReview(t)
	holdReviewLockWhileWriting(t, hunkyardPath, func() error {
		rewriteReviewJSONRenames(hunkyardPath, []pathRename{{from: "old.go", to: "new.go"}})
		return nil
	})
	cj, _ := readHunkyardJSONFromDisk(hunkyardPath)
	if _, ok := cj.Files["new.go"]; !ok {
		t.Fatalf("rename not applied: %+v", cj.Files)
	}
}

func TestPersistActiveDiffScopeWaitsForTheReviewLock(t *testing.T) {
	hunkyardPath := seedLockedReview(t)
	s := &Session{ReviewDir: hunkyardPath}
	holdReviewLockWhileWriting(t, hunkyardPath, func() error { return s.persistActiveDiffScope("layer") })
	if cj, _ := readHunkyardJSONFromDisk(hunkyardPath); cj.ActiveDiffScope != "layer" {
		t.Fatalf("active diff scope lost: %q", cj.ActiveDiffScope)
	}
}

func TestWriteSnapshotOwnsItsReplies(t *testing.T) {
	s := &Session{
		Files:          []*FileEntry{{Path: "a.go", Comments: []Comment{{ID: "c1", Body: "x", Replies: []Reply{{ID: "r1", Body: "before"}}}}}},
		reviewComments: []Comment{{ID: "g1", Body: "y", Replies: []Reply{{ID: "r2", Body: "before"}}}},
		subscribers:    map[chan SSEEvent]struct{}{},
	}
	snap := s.snapshotForWrite(t.TempDir() + "/review-key")
	s.mu.Lock()
	s.Files[0].Comments[0].Replies[0].Body = "after"
	s.reviewComments[0].Replies[0].Body = "after"
	s.mu.Unlock()
	if got := snap.files[0].comments[0].Replies[0].Body; got != "before" {
		t.Errorf("file reply in the snapshot changed to %q", got)
	}
	if got := snap.reviewComments[0].Replies[0].Body; got != "before" {
		t.Errorf("review-level reply in the snapshot changed to %q", got)
	}
}

func TestCommitDiffOfAnAddedFileShowsThatCommitsContent(t *testing.T) {
	dir := initTestRepo(t)
	commitAt(t, dir, "added.txt", "first version\n", "add file")
	added := gitT(t, dir, "rev-parse", "HEAD")
	commitAt(t, dir, "added.txt", "today's version\n", "edit file")
	hunks := computeScopedDiffHunks("added.txt", "all", added, "added", "", "today's version\n", "", dir, &vcs.GitVCS{}, false)
	var lines []string
	for _, h := range hunks {
		for _, l := range h.Lines {
			lines = append(lines, l.Content)
		}
	}
	if len(lines) != 1 || lines[0] != "first version" {
		t.Fatalf("commit diff lines = %q, want the content the commit added", lines)
	}
}

func TestSignalRoundCompleteKeepsTheLastDebouncedChange(t *testing.T) {
	s := newTestSession(t)
	s.ReviewDir = t.TempDir() + "/review-key"
	if _, ok := s.AddComment(s.Files[0].Path, 1, 1, "", "last-second comment", "", "reviewer"); !ok {
		t.Fatal("comment not added")
	}
	s.SignalRoundComplete()
	cj, err := readHunkyardJSONFromDisk(s.ReviewDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cj.Files[s.Files[0].Path].Comments) != 1 {
		t.Fatalf("the comment added just before round complete was not written: %+v", cj.Files)
	}
}

func TestSignalRoundCompleteKeepsCommentsItCannotSave(t *testing.T) {
	previous := writeDebounce
	writeDebounce = time.Hour
	t.Cleanup(func() { writeDebounce = previous })
	unwritable := map[string]func(t *testing.T, s *Session){
		"review folder cannot be created": func(t *testing.T, s *Session) {
			blocker := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(blocker, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			s.ReviewDir = filepath.Join(blocker, "review-key")
		},
		"review file is unreadable": func(t *testing.T, s *Session) {
			s.ReviewDir = t.TempDir()
			if err := os.WriteFile(ReviewPathsFor(s.ReviewDir).Review, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, block := range unwritable {
		t.Run(name, func(t *testing.T) {
			s := newTestSession(t)
			block(t, s)
			path := s.Files[0].Path
			if _, ok := s.AddComment(path, 1, 1, "", "unsaved comment", "", "reviewer"); !ok {
				t.Fatal("comment not added")
			}
			if err := s.SignalRoundComplete(); err == nil {
				t.Fatal("the round started although the review could not be saved")
			}
			if len(s.GetComments(path)) != 1 {
				t.Fatal("the unsaved comment was cleared")
			}
			if len(s.roundComplete) != 0 {
				t.Fatal("the watcher was told to start a round")
			}

			s.ReviewDir = filepath.Join(t.TempDir(), "review-key")
			if err := s.SignalRoundComplete(); err != nil {
				t.Fatal(err)
			}
			cj, err := readHunkyardJSONFromDisk(s.ReviewDir)
			if err != nil {
				t.Fatal(err)
			}
			if len(cj.Files[path].Comments) != 1 {
				t.Fatalf("the retry did not save the comment: %+v", cj.Files)
			}
		})
	}
}

func TestSignalRoundCompleteLosesNoCommentAddedWhileItSaves(t *testing.T) {
	for range 20 {
		s := newTestSession(t)
		s.ReviewDir = filepath.Join(t.TempDir(), "review-key")
		path := s.Files[0].Path
		underway := make(chan struct{})
		stop := make(chan struct{})
		added := make(chan []string)
		go func() {
			var ids []string
			defer func() { added <- ids }()
			for len(ids) < 500 {
				if c, ok := s.AddComment(path, 1, 1, "", "body", "", "reviewer"); ok {
					ids = append(ids, c.ID)
				}
				if len(ids) == 1 {
					close(underway)
				}
				select {
				case <-stop:
					return
				default:
				}
			}
		}()
		<-underway
		err := s.SignalRoundComplete()
		close(stop)
		ids := <-added
		if err != nil {
			t.Fatal(err)
		}
		cj, err := readHunkyardJSONFromDisk(s.ReviewDir)
		if err != nil {
			t.Fatal(err)
		}
		stored := map[string]bool{}
		for _, c := range append(s.GetComments(path), cj.Files[path].Comments...) {
			stored[c.ID] = true
		}
		for _, id := range ids {
			if !stored[id] {
				t.Fatalf("comment %s of %d was cleared without being saved", id, len(ids))
			}
		}
	}
}

func TestRepeatedMergesKeepLaterEditsOnBothSides(t *testing.T) {
	previous := writeDebounce
	writeDebounce = time.Hour
	t.Cleanup(func() { writeDebounce = previous })
	s := newTestSession(t)
	s.ReviewDir = filepath.Join(t.TempDir(), "review-key")
	path := s.Files[0].Path
	c, _ := s.AddComment(path, 1, 1, "", "first", "", "reviewer")
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	cj, err := readHunkyardJSONFromDisk(s.ReviewDir)
	if err != nil {
		t.Fatal(err)
	}
	cj.Files[path].Comments[0].Replies = []Reply{{ID: "agent", Body: "agent reply"}}
	if err := saveHunkyardJSONToDisk(s.ReviewDir, cj); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"second", "third"} {
		s.UpdateCommentWithAnchor(path, c.ID, body, nil)
		if err := s.mergePendingIntoChangedFile(); err != nil {
			t.Fatal(err)
		}
	}
	cj, err = readHunkyardJSONFromDisk(s.ReviewDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := cj.Files[path].Comments[0]; got.Body != "third" || len(got.Replies) != 1 {
		t.Fatalf("comment = %+v, want the last edit and the agent's reply", got)
	}
}

func TestMergeTakesEveryFieldChangedOnOneSide(t *testing.T) {
	was := Comment{ID: "c1", Label: "nit", DOMAnchor: &DOMAnchor{CSSSelector: "#old"}, PinCaptures: []PinCapture{}}
	base := newWrittenState(HunkyardJSON{ReviewComments: []Comment{was}})
	was.DOMAnchor.CSSSelector = "#changed-in-place"
	mem := []Comment{was}
	mem[0].Verdict = "confirmed"
	mem[0].Label = "question"
	disk := []Comment{{ID: "c1", Label: "blocker", GitHubID: 7, DOMAnchor: &DOMAnchor{CSSSelector: "#old"}}}
	if !base.mergeChanges(&disk, mem, nil) {
		t.Fatal("no change reported")
	}
	got := disk[0]
	if got.Verdict != "confirmed" || got.DOMAnchor.CSSSelector != "#changed-in-place" {
		t.Errorf("changes from memory were not taken: %+v", got)
	}
	if got.GitHubID != 7 || got.Label != "blocker" {
		t.Errorf("the file's own changes were replaced: %+v", got)
	}
}

func TestSignalRoundCompleteStopsAtAnUnreadableReview(t *testing.T) {
	s := newTestSession(t)
	s.ReviewDir = t.TempDir()
	path := s.Files[0].Path
	if _, ok := s.AddComment(path, 1, 1, "", "kept", "", "reviewer"); !ok {
		t.Fatal("comment not added")
	}
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ReviewPathsFor(s.ReviewDir).Review, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.SignalRoundComplete(); err == nil || len(s.GetComments(path)) != 1 {
		t.Fatalf("err = %v with %d comments in memory, want an error and the comment", err, len(s.GetComments(path)))
	}
}

func TestSignalRoundCompleteMergesEditsToExistingComments(t *testing.T) {
	previous := writeDebounce
	writeDebounce = time.Hour
	t.Cleanup(func() { writeDebounce = previous })
	s := newTestSession(t)
	s.ReviewDir = filepath.Join(t.TempDir(), "review-key")
	path := s.Files[0].Path
	add := func(body string) string {
		c, ok := s.AddComment(path, 1, 1, "", body, "", "reviewer")
		if !ok {
			t.Fatal("comment not added")
		}
		return c.ID
	}
	edited, resolved, deleted := add("edited"), add("resolved"), add("deleted")
	dropped, _ := s.AddReply(path, edited, "dropped reply", "reviewer")
	general := s.AddReviewComment("deleted review comment", "reviewer")
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}

	cj, err := readHunkyardJSONFromDisk(s.ReviewDir)
	if err != nil {
		t.Fatal(err)
	}
	for i := range cj.Files[path].Comments {
		c := &cj.Files[path].Comments[i]
		c.GitHubID = 7
		c.Replies = append(c.Replies, Reply{ID: "agent-" + c.ID, Body: "agent reply"})
	}
	if err := saveHunkyardJSONToDisk(s.ReviewDir, cj); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(ReviewPathsFor(s.ReviewDir).Review, later, later); err != nil {
		t.Fatal(err)
	}

	s.UpdateCommentWithAnchor(path, edited, "new body", nil)
	s.AddReply(path, edited, "reviewer reply", "reviewer")
	s.DeleteReply(path, edited, dropped.ID)
	s.SetCommentResolved(path, resolved, true)
	s.DeleteComment(path, deleted)
	s.DeleteReviewComment(general.ID)
	if err := s.SignalRoundComplete(); err != nil {
		t.Fatal(err)
	}

	cj, err = readHunkyardJSONFromDisk(s.ReviewDir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Comment{}
	for _, c := range cj.Files[path].Comments {
		got[c.ID] = c
	}
	var replies []string
	for _, r := range got[edited].Replies {
		replies = append(replies, r.Body)
	}
	slices.Sort(replies)
	if got[edited].Body != "new body" || !slices.Equal(replies, []string{"agent reply", "reviewer reply"}) {
		t.Errorf("edited comment = %q with replies %q", got[edited].Body, replies)
	}
	if !got[resolved].Resolved || got[resolved].GitHubID != 7 || len(got[resolved].Replies) != 1 {
		t.Errorf("resolved comment = %+v", got[resolved])
	}
	if _, ok := got[deleted]; ok || len(cj.ReviewComments) != 0 {
		t.Errorf("deleted comments came back: %+v %+v", got[deleted], cj.ReviewComments)
	}
}

func TestAnUnreachableReviewFileIsNotADeletedOne(t *testing.T) {
	s := newTestSession(t)
	parent := filepath.Join(t.TempDir(), "reviews")
	s.ReviewDir = filepath.Join(parent, "review-key")
	path := s.Files[0].Path
	if _, ok := s.AddComment(path, 1, 1, "", "kept", "", "reviewer"); !ok {
		t.Fatal("comment not added")
	}
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	// A path with a NUL byte fails for a reason other than a missing file.
	s.ReviewDir = parent + "\x00"
	if s.mergeExternalHunkyardJSON() || len(s.GetComments(path)) != 1 {
		t.Fatal("comments were cleared although the review file was not deleted")
	}
	s.ReviewDir = filepath.Join(parent, "review-key")
	if err := os.RemoveAll(parent); err != nil {
		t.Fatal(err)
	}
	if !s.mergeExternalHunkyardJSON() || len(s.GetComments(path)) != 0 {
		t.Fatal("deleting the review file did not clear the comments")
	}
}

// An edit another writer made to review.json while a write is pending (for
// example hunkyard pull stamping a github_id) survives round complete.
func TestSignalRoundCompleteLeavesAnExternallyEditedReviewFile(t *testing.T) {
	// Keep every debounced write pending until round complete: a 200 ms timer
	// (the first comment's, or the second's) firing after the external edit
	// on a slow runner writes memory over it before round complete runs.
	previous := writeDebounce
	writeDebounce = time.Hour
	t.Cleanup(func() { writeDebounce = previous })
	s := newTestSession(t)
	s.ReviewDir = t.TempDir() + "/review-key"
	path := s.Files[0].Path
	if _, ok := s.AddComment(path, 1, 1, "", "first", "", "reviewer"); !ok {
		t.Fatal("comment not added")
	}
	s.WriteFiles()
	cj, err := readHunkyardJSONFromDisk(s.ReviewDir)
	if err != nil {
		t.Fatal(err)
	}
	file := cj.Files[path]
	file.Comments[0].GitHubID = 12345
	cj.Files[path] = file
	if err := saveHunkyardJSONToDisk(s.ReviewDir, cj); err != nil {
		t.Fatal(err)
	}
	// File timestamps are coarse; make the other writer's change visibly newer.
	later := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(ReviewPathsFor(s.ReviewDir).Review, later, later); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.AddComment(path, 1, 1, "", "second", "", "reviewer"); !ok {
		t.Fatal("second comment not added")
	}
	s.SignalRoundComplete()
	after, err := readHunkyardJSONFromDisk(s.ReviewDir)
	if err != nil {
		t.Fatal(err)
	}
	stamped, second := false, false
	for _, c := range after.Files[path].Comments {
		stamped = stamped || c.GitHubID == 12345
		second = second || c.Body == "second"
	}
	if !stamped {
		t.Fatalf("the externally written github_id was overwritten: %+v", after.Files[path].Comments)
	}
	if !second {
		t.Fatalf("the comment still waiting for its write was lost: %+v", after.Files[path].Comments)
	}
}

func TestSignalRoundCompleteSavesADecisionIntoAChangedFile(t *testing.T) {
	previous := writeDebounce
	writeDebounce = time.Hour
	t.Cleanup(func() { writeDebounce = previous })
	s := newTestSession(t)
	s.ReviewDir = filepath.Join(t.TempDir(), "review-key")
	s.AddComment(s.Files[0].Path, 1, 1, "", "first", "", "reviewer")
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.decisions = []feedback.DecisionRequest{{ID: "d_1", Question: "Which one?"}}
	s.scheduleWrite()
	s.mu.Unlock()
	later := time.Now().Add(4 * time.Second)
	if err := os.Chtimes(ReviewPathsFor(s.ReviewDir).Review, later, later); err != nil {
		t.Fatal(err)
	}
	if err := s.SignalRoundComplete(); err != nil {
		t.Fatal(err)
	}
	cj, err := readHunkyardJSONFromDisk(s.ReviewDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cj.Decisions) != 1 {
		t.Errorf("decisions = %+v, want the pending one", cj.Decisions)
	}
}
