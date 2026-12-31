package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/vcs"
)

func newTestSession(t *testing.T) *Session {
	t.Helper()
	dir := t.TempDir()
	mdPath := filepath.Join(dir, "plan.md")
	writeFile(t, mdPath, "# Plan\n\n## Step 1\n\nDo the thing\n")
	goPath := filepath.Join(dir, "main.go")
	writeFile(t, goPath, "package main\n\nfunc main() {}\n")

	s := &Session{
		RepoRoot:    dir,
		ReviewRound: 1,

		subscribers:   make(map[chan SSEEvent]struct{}),
		roundComplete: make(chan struct{}, 1),
		Files: []*FileEntry{
			{
				Path:     "plan.md",
				AbsPath:  mdPath,
				Status:   "added",
				FileType: "markdown",
				Content:  "# Plan\n\n## Step 1\n\nDo the thing\n",
				FileHash: "sha256:test1",
				Comments: []Comment{},
			},
			{
				Path:     "main.go",
				AbsPath:  goPath,
				Status:   "modified",
				FileType: "code",
				Content:  "package main\n\nfunc main() {}\n",
				FileHash: "sha256:test2",
				Comments: []Comment{},
			},
		},
	}
	// AddComment arms a 200ms debounced disk write. Quiesce before t.TempDir's
	// cleanup so a delayed WriteFiles doesn't race with RemoveAll — on Windows
	// that manifests as "directory is not empty".
	t.Cleanup(func() { quiesceSession(t, s) })
	return s
}

func TestSession_FileByPath(t *testing.T) {
	s := newTestSession(t)
	f := s.fileByPathLocked("plan.md")
	if f == nil {
		t.Fatal("expected to find plan.md")
	}
	if f.FileType != "markdown" {
		t.Errorf("FileType = %q, want markdown", f.FileType)
	}
	if s.fileByPathLocked("nonexistent.txt") != nil {
		t.Error("expected nil for nonexistent file")
	}
}

func TestSession_AddComment(t *testing.T) {
	s := newTestSession(t)
	c, ok := s.AddComment("plan.md", 1, 3, "", "Rethink this", "", "")
	if !ok {
		t.Fatal("AddComment failed")
	}
	if !strings.HasPrefix(c.ID, "c_") || len(c.ID) != 8 {
		t.Errorf("ID = %q, want c_ prefix + 6 hex chars", c.ID)
	}
	if c.Body != "Rethink this" {
		t.Errorf("Body = %q", c.Body)
	}
	c2, ok := s.AddComment("plan.md", 2, 2, "", "Another comment", "", "")
	if !ok {
		t.Fatal("second AddComment failed")
	}
	if c.ID == c2.ID {
		t.Errorf("two comments got the same ID: %q", c.ID)
	}

	comments := s.GetComments("plan.md")
	if len(comments) != 2 {
		t.Errorf("expected 2 comments, got %d", len(comments))
	}
}

func TestSession_AddComment_NonexistentFile(t *testing.T) {
	s := newTestSession(t)
	_, ok := s.AddComment("nonexistent.go", 1, 1, "", "test", "", "")
	if ok {
		t.Error("expected AddComment to fail for nonexistent file")
	}
}

func TestSession_UpdateComment(t *testing.T) {
	s := newTestSession(t)
	c, _ := s.AddComment("plan.md", 1, 1, "", "original", "", "")
	updated, ok, _ := s.UpdateCommentWithAnchor("plan.md", c.ID, "updated body", nil)
	if !ok {
		t.Fatal("UpdateComment failed")
	}
	if updated.Body != "updated body" {
		t.Errorf("Body = %q", updated.Body)
	}
}

func TestSession_UpdateComment_NotFound(t *testing.T) {
	s := newTestSession(t)
	_, ok, _ := s.UpdateCommentWithAnchor("plan.md", "c999", "body", nil)
	if ok {
		t.Error("expected update to fail for nonexistent comment")
	}
}

func TestSession_DeleteComment(t *testing.T) {
	s := newTestSession(t)
	c, _ := s.AddComment("plan.md", 1, 1, "", "to delete", "", "")
	if !s.DeleteComment("plan.md", c.ID) {
		t.Fatal("DeleteComment failed")
	}
	if len(s.GetComments("plan.md")) != 0 {
		t.Error("comment should be deleted")
	}
}

func TestSession_DeleteComment_NotFound(t *testing.T) {
	s := newTestSession(t)
	if s.DeleteComment("plan.md", "c999") {
		t.Error("expected delete to fail for nonexistent comment")
	}
}

func TestSession_DeleteComment_WithGitHubID_QueuesPendingDelete(t *testing.T) {
	s := newTestSession(t)
	c, _ := s.AddComment("plan.md", 1, 1, "", "pushed", "", "")
	s.mu.Lock()
	for _, f := range s.Files {
		for i := range f.Comments {
			if f.Comments[i].ID == c.ID {
				f.Comments[i].GitHubID = 12345
			}
		}
	}
	s.mu.Unlock()

	if !s.DeleteComment("plan.md", c.ID) {
		t.Fatal("DeleteComment failed")
	}
	if len(s.GetComments("plan.md")) != 0 {
		t.Error("comment should be removed from in-memory list")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.pendingRemoteDeletes) != 1 || s.pendingRemoteDeletes[0] != (RemoteRef{Forge: "github", CommentID: 12345}) {
		t.Errorf("pendingRemoteDeletes = %v, want GitHub comment 12345", s.pendingRemoteDeletes)
	}
}

func TestSession_DeleteComment_WithoutGitHubID_NoPending(t *testing.T) {
	s := newTestSession(t)
	c, _ := s.AddComment("plan.md", 1, 1, "", "local-only", "", "")
	if !s.DeleteComment("plan.md", c.ID) {
		t.Fatal("DeleteComment failed")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.pendingRemoteDeletes) != 0 {
		t.Errorf("pendingRemoteDeletes leaked: %v", s.pendingRemoteDeletes)
	}
}

func TestSession_DeleteComment_PendingDeleteIsIdempotent(t *testing.T) {
	s := newTestSession(t)
	s.mu.Lock()
	ref := RemoteRef{Forge: "github", CommentID: 99}
	s.appendPendingRemoteDelete(ref)
	s.appendPendingRemoteDelete(ref)
	s.appendPendingRemoteDelete(ref)
	got := append([]RemoteRef{}, s.pendingRemoteDeletes...)
	s.mu.Unlock()
	if len(got) != 1 || got[0] != ref {
		t.Errorf("appendPendingRemoteDelete not idempotent: %v", got)
	}
}

func TestSession_DeleteReply_WithGitHubID_QueuesPendingDelete(t *testing.T) {
	s := newTestSession(t)
	c, _ := s.AddComment("plan.md", 1, 1, "", "parent", "", "")
	r, _ := s.AddReply("plan.md", c.ID, "reply body", "")
	s.mu.Lock()
	for _, f := range s.Files {
		for i := range f.Comments {
			if f.Comments[i].ID == c.ID {
				for j := range f.Comments[i].Replies {
					if f.Comments[i].Replies[j].ID == r.ID {
						f.Comments[i].Replies[j].GitHubID = 7777
					}
				}
			}
		}
	}
	s.mu.Unlock()

	if !s.DeleteReply("plan.md", c.ID, r.ID) {
		t.Fatal("DeleteReply failed")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.pendingRemoteDeletes) != 1 || s.pendingRemoteDeletes[0] != (RemoteRef{Forge: "github", CommentID: 7777}) {
		t.Errorf("pendingRemoteDeletes = %v, want GitHub comment 7777", s.pendingRemoteDeletes)
	}
}

func TestSession_PendingGHDeletes_NotResurrectedAfterPushDrain(t *testing.T) {
	s := newTestSession(t)

	s.AddComment("plan.md", 3, 3, "", "keep me", "", "")

	c, _ := s.AddComment("plan.md", 1, 1, "", "pushed", "", "")
	s.mu.Lock()
	for _, f := range s.Files {
		for i := range f.Comments {
			if f.Comments[i].ID == c.ID {
				f.Comments[i].GitHubID = 12345
			}
		}
	}
	s.mu.Unlock()
	if !s.DeleteComment("plan.md", c.ID) {
		t.Fatal("DeleteComment failed")
	}

	quiesceSession(t, s)
	s.WriteFiles()

	reviewPath := ReviewPathsFor(s.hunkyardJSONPath()).Review
	data, err := os.ReadFile(reviewPath)
	if err != nil {
		t.Fatalf("read review: %v", err)
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatal(err)
	}
	if len(cj.PendingRemoteDeletes) != 1 || cj.PendingRemoteDeletes[0].CommentID != 12345 {
		t.Fatalf("setup: PendingRemoteDeletes = %v, want GitHub comment 12345", cj.PendingRemoteDeletes)
	}

	ReplaceGitHubRemoteDeletes(&cj, nil)
	out, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(reviewPath, out, 0644); err != nil {
		t.Fatal(err)
	}

	s.AddComment("plan.md", 2, 2, "", "another edit", "", "")
	quiesceSession(t, s)
	s.WriteFiles()

	data, err = os.ReadFile(reviewPath)
	if err != nil {
		t.Fatalf("re-read review: %v", err)
	}
	var after HunkyardJSON
	if err := json.Unmarshal(data, &after); err != nil {
		t.Fatal(err)
	}
	if len(after.PendingRemoteDeletes) != 0 {
		t.Errorf("PendingRemoteDeletes resurrected: %v; push had drained the queue", after.PendingRemoteDeletes)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.pendingRemoteDeletes) != 0 {
		t.Errorf("in-memory pendingRemoteDeletes leaked: %v", s.pendingRemoteDeletes)
	}
}

func TestSession_PendingGHDeletes_FreshlyAddedSurvivesConcurrentDrain(t *testing.T) {
	s := newTestSession(t)

	c, _ := s.AddComment("plan.md", 1, 1, "", "pushed", "", "")
	s.mu.Lock()
	for _, f := range s.Files {
		for i := range f.Comments {
			if f.Comments[i].ID == c.ID {
				f.Comments[i].GitHubID = 999
			}
		}
	}
	s.mu.Unlock()
	if !s.DeleteComment("plan.md", c.ID) {
		t.Fatal("DeleteComment failed")
	}

	s.AddComment("plan.md", 2, 2, "", "keep", "", "")

	quiesceSession(t, s)
	s.WriteFiles()

	data, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatalf("read review: %v", err)
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatal(err)
	}
	if len(cj.PendingRemoteDeletes) != 1 || cj.PendingRemoteDeletes[0].CommentID != 999 {
		t.Errorf("freshly-queued delete dropped: %v, want GitHub comment 999", cj.PendingRemoteDeletes)
	}
}

func TestSession_GetComments_ReturnsCopy(t *testing.T) {
	s := newTestSession(t)
	s.AddComment("plan.md", 1, 1, "", "test", "", "")
	comments := s.GetComments("plan.md")
	comments[0].Body = "mutated"
	if s.GetComments("plan.md")[0].Body == "mutated" {
		t.Error("GetComments should return a copy")
	}
}

func TestSession_GetVisibleComments(t *testing.T) {
	s := newTestSession(t)
	s.AddComment("plan.md", 1, 1, "", "md comment", "", "")
	s.AddComment("main.go", 1, 1, "", "go comment", "", "")

	all := s.GetVisibleComments()
	if len(all) != 2 {
		t.Errorf("expected 2 files with comments, got %d", len(all))
	}
	if len(all["plan.md"]) != 1 {
		t.Errorf("plan.md comments = %d", len(all["plan.md"]))
	}
}

func TestSession_TotalCommentCount(t *testing.T) {
	s := newTestSession(t)
	s.AddComment("plan.md", 1, 1, "", "one", "", "")
	s.AddComment("plan.md", 2, 2, "", "two", "", "")
	s.AddComment("main.go", 1, 1, "", "three", "", "")

	if s.TotalCommentCount() != 3 {
		t.Errorf("TotalCommentCount = %d, want 3", s.TotalCommentCount())
	}
}

func TestSession_NewCommentCount(t *testing.T) {
	s := newTestSession(t)
	s.AddComment("plan.md", 1, 1, "", "new one", "", "")
	s.AddComment("plan.md", 2, 2, "", "new two", "", "")

	s.mu.Lock()
	f := s.fileByPathLocked("main.go")
	f.Comments = append(f.Comments, Comment{
		ID:             "c1",
		StartLine:      1,
		EndLine:        1,
		Body:           "carried",
		CarriedForward: true,
	})
	s.mu.Unlock()

	if got := s.TotalCommentCount(); got != 3 {
		t.Errorf("TotalCommentCount = %d, want 3", got)
	}
	if got := s.NewCommentCount(); got != 2 {
		t.Errorf("NewCommentCount = %d, want 2", got)
	}
}

func TestSession_NewCommentCount_AllCarriedForward(t *testing.T) {
	s := newTestSession(t)
	s.mu.Lock()
	f := s.fileByPathLocked("plan.md")
	f.Comments = []Comment{
		{ID: "c1", StartLine: 1, EndLine: 1, Body: "resolved", CarriedForward: true, Resolved: true},
		{ID: "c2", StartLine: 2, EndLine: 2, Body: "open", CarriedForward: true},
	}
	s.mu.Unlock()

	if got := s.TotalCommentCount(); got != 2 {
		t.Errorf("TotalCommentCount = %d, want 2", got)
	}
	if got := s.NewCommentCount(); got != 0 {
		t.Errorf("NewCommentCount = %d, want 0", got)
	}
}

func TestSession_UnresolvedCommentCount(t *testing.T) {
	s := newTestSession(t)
	s.mu.Lock()
	f := s.fileByPathLocked("plan.md")
	f.Comments = []Comment{
		{ID: "c1", StartLine: 1, EndLine: 1, Body: "resolved one", Resolved: true},
		{ID: "c2", StartLine: 2, EndLine: 2, Body: "open one"},
		{ID: "c3", StartLine: 3, EndLine: 3, Body: "resolved two", Resolved: true},
	}
	g := s.fileByPathLocked("main.go")
	g.Comments = []Comment{
		{ID: "c4", StartLine: 1, EndLine: 1, Body: "open two"},
	}
	s.mu.Unlock()

	if got := s.UnresolvedCommentCount(); got != 2 {
		t.Errorf("UnresolvedCommentCount = %d, want 2", got)
	}
	if got := s.TotalCommentCount(); got != 4 {
		t.Errorf("TotalCommentCount = %d, want 4", got)
	}
}

func TestSession_WriteFiles(t *testing.T) {
	s := newTestSession(t)
	s.AddComment("plan.md", 1, 1, "", "fix", "", "")

	quiesceSession(t, s)
	s.WriteFiles()

	data, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatalf("hunkyard.json not written: %v", err)
	}

	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatal(err)
	}
	if cj.ReviewRound != 1 {
		t.Errorf("review_round = %d, want 1", cj.ReviewRound)
	}
	if len(cj.Files) != 1 {
		t.Errorf("expected 1 file (only files with comments), got %d", len(cj.Files))
	}
	if len(cj.Files["plan.md"].Comments) != 1 {
		t.Errorf("plan.md comments = %d, want 1", len(cj.Files["plan.md"].Comments))
	}
}

func TestSession_WriteFiles_NoCommentsSkips(t *testing.T) {
	s := newTestSession(t)
	s.WriteFiles()

	if _, err := os.Stat(s.hunkyardJSONPath()); !os.IsNotExist(err) {
		t.Error("expected .hunkyard.json to not be written with no comments")
	}
}

func TestSession_LoadHunkyardJSON(t *testing.T) {
	s := newTestSession(t)
	s.AddComment("plan.md", 1, 1, "", "persisted comment", "", "")

	quiesceSession(t, s)
	s.WriteFiles()

	s2 := newTestSession(t)
	s2.RepoRoot = s.RepoRoot
	s2.Files[0].FileHash = s.Files[0].FileHash
	s2.loadHunkyardJSON()

	comments := s2.GetComments("plan.md")
	if len(comments) != 1 {
		t.Fatalf("expected 1 loaded comment, got %d", len(comments))
	}
	if comments[0].Body != "persisted comment" {
		t.Errorf("Body = %q", comments[0].Body)
	}
}

func TestSession_LoadHunkyardJSON_NoHash(t *testing.T) {
	s := newTestSession(t)

	cj := `{
		"branch": "test",
		"base_ref": "",
		"updated_at": "2025-01-01T00:00:00Z",
		"review_round": 1,
		"files": {
			"plan.md": {
				"status": "added",
				"comments": [
					{
						"id": "c1",
						"start_line": 1,
						"end_line": 1,
						"body": "agent review comment",
						"created_at": "2025-01-01T00:00:00Z",
						"resolved": false
					}
				]
			}
		}
	}`
	if err := os.WriteFile(mustMkdirAll(ReviewPathsFor(s.hunkyardJSONPath()).Review), []byte(cj), 0644); err != nil {
		t.Fatalf("write .hunkyard.json: %v", err)
	}

	s.loadHunkyardJSON()

	comments := s.GetComments("plan.md")
	if len(comments) != 1 {
		t.Fatalf("expected 1 loaded comment, got %d", len(comments))
	}
	if comments[0].Body != "agent review comment" {
		t.Errorf("Body = %q, want %q", comments[0].Body, "agent review comment")
	}
}

func TestSession_WriteFiles_PreservesNonSessionFiles(t *testing.T) {
	s := newTestSession(t)

	cj := `{
		"branch": "test",
		"base_ref": "",
		"review_round": 1,
		"files": {
			"unrelated.go": {
				"status": "modified",
				"comments": [{"id": "c1", "start_line": 5, "end_line": 5, "body": "external comment", "resolved": false}]
			}
		}
	}`
	if err := os.WriteFile(mustMkdirAll(ReviewPathsFor(s.hunkyardJSONPath()).Review), []byte(cj), 0644); err != nil {
		t.Fatalf("write .hunkyard.json: %v", err)
	}

	s.AddComment("plan.md", 1, 1, "", "session comment", "", "")
	s.WriteFiles()

	data, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatalf("read .hunkyard.json: %v", err)
	}
	var written HunkyardJSON
	if err := json.Unmarshal(data, &written); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := written.Files["unrelated.go"]; !ok {
		t.Error("unrelated.go comments should be preserved after WriteFiles")
	}
	if _, ok := written.Files["plan.md"]; !ok {
		t.Error("plan.md comments should be written")
	}
}

func TestSession_LoadHunkyardJSON_MismatchedHash(t *testing.T) {
	s := newTestSession(t)

	cj := `{
		"branch": "test",
		"base_ref": "",
		"updated_at": "2025-01-01T00:00:00Z",
		"review_round": 1,
		"files": {
			"plan.md": {
				"status": "added",
				"file_hash": "sha256:0000000000000000000000000000000000000000000000000000000000000000",
				"comments": [
					{
						"id": "c1",
						"start_line": 1,
						"end_line": 1,
						"body": "stale hash comment",
						"created_at": "2025-01-01T00:00:00Z",
						"resolved": false
					}
				]
			}
		}
	}`
	if err := os.WriteFile(mustMkdirAll(ReviewPathsFor(s.hunkyardJSONPath()).Review), []byte(cj), 0644); err != nil {
		t.Fatalf("write .hunkyard.json: %v", err)
	}

	s.loadHunkyardJSON()

	comments := s.GetComments("plan.md")
	if len(comments) != 1 {
		t.Fatalf("expected 1 loaded comment, got %d", len(comments))
	}
	if comments[0].Body != "stale hash comment" {
		t.Errorf("Body = %q, want %q", comments[0].Body, "stale hash comment")
	}
}

func TestSession_SignalRoundComplete(t *testing.T) {
	s := newTestSession(t)
	s.AddComment("plan.md", 1, 1, "", "fix this", "", "")
	s.AddComment("main.go", 1, 1, "", "and this", "", "")
	s.IncrementEdits()
	s.IncrementEdits()

	s.SignalRoundComplete()

	if s.GetPendingEdits() != 0 {
		t.Errorf("pending edits = %d after round-complete", s.GetPendingEdits())
	}
	// ReviewRound is NOT incremented by SignalRoundComplete — it is deferred
	// to the watcher's handleRoundComplete* handler to prevent a race where
	// GetSessionInfo could observe the new round before carry-forward completes.
	if s.GetReviewRound() != 1 {
		t.Errorf("review round = %d, want 1 (deferred to watcher)", s.GetReviewRound())
	}
	if len(s.GetComments("plan.md")) != 0 {
		t.Error("plan.md comments should be cleared")
	}
	if len(s.GetComments("main.go")) != 0 {
		t.Error("main.go comments should be cleared")
	}
}

func TestSession_ConcurrentAccess(t *testing.T) {
	s := newTestSession(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, _ := s.AddComment("plan.md", 1, 1, "", "concurrent", "", "")
			s.UpdateCommentWithAnchor("plan.md", c.ID, "updated", nil)
			s.GetComments("plan.md")
			s.DeleteComment("plan.md", c.ID)
		}()
	}
	wg.Wait()
}

func TestSession_Subscribe(t *testing.T) {
	s := newTestSession(t)
	ch := s.Subscribe()
	defer s.Unsubscribe(ch)

	event := SSEEvent{Type: "file-changed", Content: "test"}
	s.notify(event)

	received := <-ch
	if received.Type != "file-changed" {
		t.Errorf("unexpected event type: %s", received.Type)
	}
}

func TestSession_GetSessionInfo(t *testing.T) {
	s := newTestSession(t)
	s.AddComment("plan.md", 1, 1, "", "note", "", "")
	s.Files[1].DiffHunks = []DiffHunk{
		{Lines: []DiffLine{
			{Type: "add"},
			{Type: "add"},
			{Type: "del"},
			{Type: "context"},
		}},
	}

	info := s.GetSessionInfo()
	if info.ReviewRound != 1 {
		t.Errorf("ReviewRound = %d", info.ReviewRound)
	}
	if len(info.Files) != 2 {
		t.Fatalf("expected 2 files, got %d", len(info.Files))
	}

	if info.Files[0].CommentCount != 1 {
		t.Errorf("plan.md comment count = %d", info.Files[0].CommentCount)
	}
	if info.Files[1].Additions != 2 {
		t.Errorf("main.go additions = %d, want 2", info.Files[1].Additions)
	}
	if info.Files[1].Deletions != 1 {
		t.Errorf("main.go deletions = %d, want 1", info.Files[1].Deletions)
	}
}

func TestDetectFileType(t *testing.T) {
	tests := []struct {
		path     string
		expected string
	}{
		{"plan.md", "markdown"},
		{"README.MD", "markdown"},
		{"doc.markdown", "markdown"},
		{"main.go", "code"},
		{"server.py", "code"},
		{"index.html", "code"},
		{"Makefile", "code"},
	}
	for _, tc := range tests {
		got := fileTypeFromPath(tc.path)
		if got != tc.expected {
			t.Errorf("fileTypeFromPath(%q) = %q, want %q", tc.path, got, tc.expected)
		}
	}
}

func TestSession_HunkyardJSONPath_Default(t *testing.T) {
	s := newTestSession(t)
	want := filepath.Join(s.RepoRoot, ".hunkyard")
	if got := s.hunkyardJSONPath(); got != want {
		t.Errorf("hunkyardJSONPath() = %q, want %q", got, want)
	}
}

func TestSession_HunkyardJSONPath_OutputDir(t *testing.T) {
	s := newTestSession(t)
	outDir := t.TempDir()
	s.OutputDir = outDir

	want := filepath.Join(outDir, ".hunkyard")
	if got := s.hunkyardJSONPath(); got != want {
		t.Errorf("hunkyardJSONPath() = %q, want %q", got, want)
	}
}

func TestSession_WriteFiles_OutputDir(t *testing.T) {
	s := newTestSession(t)
	outDir := t.TempDir()
	s.OutputDir = outDir

	s.AddComment("plan.md", 1, 1, "", "output dir comment", "", "")
	quiesceSession(t, s)
	s.WriteFiles()

	outPath := filepath.Join(outDir, ".hunkyard")
	data, err := os.ReadFile(ReviewPathsFor(outPath).Review)
	if err != nil {
		t.Fatalf(".hunkyard.json not written to output dir: %v", err)
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatal(err)
	}
	if len(cj.Files["plan.md"].Comments) != 1 {
		t.Errorf("expected 1 comment, got %d", len(cj.Files["plan.md"].Comments))
	}

	repoPath := filepath.Join(s.RepoRoot, ".hunkyard")
	if _, err := os.Stat(ReviewPathsFor(repoPath).Review); !os.IsNotExist(err) {
		t.Error("expected review.json to NOT be written to RepoRoot when OutputDir is set")
	}
}

func TestSession_LoadHunkyardJSON_OutputDir(t *testing.T) {
	s := newTestSession(t)
	outDir := t.TempDir()
	s.OutputDir = outDir

	s.AddComment("plan.md", 1, 1, "", "persisted in output dir", "", "")
	quiesceSession(t, s)
	s.WriteFiles()

	s2 := newTestSession(t)
	s2.OutputDir = outDir
	s2.Files[0].FileHash = s.Files[0].FileHash
	s2.loadHunkyardJSON()

	comments := s2.GetComments("plan.md")
	if len(comments) != 1 {
		t.Fatalf("expected 1 loaded comment, got %d", len(comments))
	}
	if comments[0].Body != "persisted in output dir" {
		t.Errorf("Body = %q", comments[0].Body)
	}
}

func TestGetFileDiffSnapshotScoped_AddedFileUnstagedScope(t *testing.T) {
	dir := initTestRepo(t)
	gitT(t, dir, "checkout", "-b", "feature")
	path := filepath.Join(dir, "main.go")
	committedContent := "package main\n\nfunc main() {}\n"
	workingContent := "package main\n\nfunc renamed() {}\n"
	writeFile(t, path, committedContent)
	gitT(t, dir, "add", "main.go")
	gitT(t, dir, "commit", "-m", "add main")
	writeFile(t, path, workingContent)

	s := &Session{
		Mode:        "git",
		RepoRoot:    dir,
		BaseRef:     "main",
		VCS:         &vcs.GitVCS{},
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
		Files: []*FileEntry{{
			Path:     "main.go",
			AbsPath:  path,
			Status:   "added",
			FileType: "code",
			Content:  workingContent,
			Comments: []Comment{},
		}},
	}

	result, ok := s.GetFileDiffSnapshotScoped("main.go", "unstaged", "", false)
	if !ok {
		t.Fatal("expected ok=true")
	}
	hunks := result["hunks"].([]vcs.DiffHunk)

	additions, deletions := countHunkStats(hunks)
	if additions != 1 || deletions != 1 {
		t.Errorf(
			"unstaged diff for branch-added file = +%d/-%d, want +1/-1",
			additions,
			deletions,
		)
	}
}

func TestGetFileDiffSnapshotScoped_AddedFileStagedScope(t *testing.T) {
	dir := initTestRepo(t)
	gitT(t, dir, "checkout", "-b", "feature")
	path := filepath.Join(dir, "main.go")
	committedContent := "package main\n\nfunc main() {}\n"
	stagedContent := "package main\n\nfunc renamed() {}\n"
	writeFile(t, path, committedContent)
	gitT(t, dir, "add", "main.go")
	gitT(t, dir, "commit", "-m", "add main")
	writeFile(t, path, stagedContent)
	gitT(t, dir, "add", "main.go")

	s := &Session{
		Mode:        "git",
		RepoRoot:    dir,
		BaseRef:     "main",
		VCS:         &vcs.GitVCS{},
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
		Files: []*FileEntry{{
			Path:     "main.go",
			AbsPath:  path,
			Status:   "added",
			FileType: "code",
			Content:  stagedContent,
			Comments: []Comment{},
		}},
	}

	result, ok := s.GetFileDiffSnapshotScoped("main.go", "staged", "", false)
	if !ok {
		t.Fatal("expected ok=true")
	}
	hunks := result["hunks"].([]vcs.DiffHunk)

	additions, deletions := countHunkStats(hunks)
	if additions != 1 || deletions != 1 {
		t.Errorf(
			"staged diff for branch-added file = +%d/-%d, want +1/-1",
			additions,
			deletions,
		)
	}
}

func TestGetFileDiffSnapshotScoped_UntrackedFileUnstagedScope(t *testing.T) {
	s := newTestSession(t)
	s.Files[1].Status = "untracked"
	s.Files[1].Content = "package main\n\nfunc main() {}\n"

	result, ok := s.GetFileDiffSnapshotScoped("main.go", "unstaged", "", false)
	if !ok {
		t.Fatal("expected ok=true")
	}
	hunks := result["hunks"].([]vcs.DiffHunk)

	if len(hunks) != 1 {
		t.Fatalf("expected 1 hunk for untracked file, got %d", len(hunks))
	}
	addCount := 0
	for _, l := range hunks[0].Lines {
		if l.Type == "add" {
			addCount++
		}
	}
	if addCount != 3 {
		t.Errorf("expected 3 added lines, got %d", addCount)
	}
}

func TestGetFileDiffSnapshotScoped_UnstagedDeletionHasEmptyContent(t *testing.T) {
	dir := initTestRepo(t)
	gitT(t, dir, "checkout", "-b", "feature")
	path := filepath.Join(dir, "main.go")
	committedContent := "package main\n\nfunc main() {}\n"
	writeFile(t, path, committedContent)
	gitT(t, dir, "add", "main.go")
	gitT(t, dir, "commit", "-m", "add main")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	s := &Session{
		Mode:     "git",
		RepoRoot: dir,
		BaseRef:  "main",
		VCS:      &vcs.GitVCS{},
		Files: []*FileEntry{{
			Path:     "main.go",
			AbsPath:  path,
			Status:   "deleted",
			FileType: "code",
			Content:  committedContent,
		}},
	}

	result, ok := s.GetFileDiffSnapshotScoped("main.go", "unstaged", "", false)
	if !ok {
		t.Fatal("expected snapshot")
	}
	if result["previous_content"] != committedContent {
		t.Errorf("previous_content = %q, want index content", result["previous_content"])
	}
	if result["content"] != "" {
		t.Errorf("content = %q, want empty deleted-file content", result["content"])
	}
}

func TestGetFileDiffSnapshotScoped_CodeMoveAfterRound(t *testing.T) {
	dir := initTestRepo(t)
	gitT(t, dir, "checkout", "-b", "feature")

	round1 := "package main\n\nfunc helper() {\n\t// helper body\n}\n\nfunc foo() {\n\thelper()\n\t// foo body\n}\n\nfunc bar() {\n\t// bar body\n}\n"
	writeFile(t, filepath.Join(dir, "main.go"), round1)
	gitT(t, dir, "add", "main.go")
	gitT(t, dir, "commit", "-m", "round 1")

	round2Staged := "package main\n\nfunc foo() {\n\thelper()\n\t// foo body\n}\n\nfunc helper() {\n\t// helper body\n}\n\nfunc bar() {\n\t// bar body\n}\n"
	writeFile(t, filepath.Join(dir, "main.go"), round2Staged)
	gitT(t, dir, "add", "main.go")

	round2Working := "package main\n\nfunc foo() {\n\thelper()\n\t// foo body tweaked\n}\n\nfunc helper() {\n\t// helper body\n}\n\nfunc bar() {\n\t// bar body\n}\n"
	writeFile(t, filepath.Join(dir, "main.go"), round2Working)

	s := &Session{
		Mode:        "git",
		RepoRoot:    dir,
		BaseRef:     "main",
		VCS:         &vcs.GitVCS{},
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
		Files: []*FileEntry{{
			Path:     "main.go",
			AbsPath:  filepath.Join(dir, "main.go"),
			Status:   "added",
			FileType: "code",
			Content:  round1,
			Comments: []Comment{},
		}},
	}

	s.handleRoundCompleteGit()

	for _, scope := range []string{"unstaged", "staged"} {
		result, ok := s.GetFileDiffSnapshotScoped("main.go", scope, "", false)
		if !ok {
			t.Fatalf("scope=%s: expected snapshot", scope)
		}
		hunks := result["hunks"].([]vcs.DiffHunk)

		wantHunks, err := vcs.FileDiffScoped("main.go", scope, "main", dir, false)
		if err != nil {
			t.Fatalf("scope=%s: real git diff failed: %v", scope, err)
		}
		if !hunksEqual(hunks, wantHunks) {
			t.Errorf("scope=%s: scoped diff does not match real git diff\nscoped: %s\ngit:    %s", scope, formatHunks(hunks), formatHunks(wantHunks))
		}
	}

	stagedResult, ok := s.GetFileDiffSnapshotScoped("main.go", "staged", "", false)
	if !ok {
		t.Fatal("scope=staged: expected snapshot")
	}
	if stagedResult["previous_content"] != round1 {
		t.Errorf("scope=staged: expected previous_content to be HEAD (Round 1) content for correct context expansion; got %q", stagedResult["previous_content"])
	}
	if stagedResult["content"] != round2Staged {
		t.Errorf("scope=staged: expected content to be the index (Round 2 staged) content; got %q", stagedResult["content"])
	}

	unstagedResult, ok := s.GetFileDiffSnapshotScoped("main.go", "unstaged", "", false)
	if !ok {
		t.Fatal("scope=unstaged: expected snapshot")
	}
	if unstagedResult["previous_content"] != round2Staged {
		t.Errorf("scope=unstaged: expected previous_content to be index content for correct context expansion; got %q", unstagedResult["previous_content"])
	}
	if unstagedResult["content"] != round2Working {
		t.Errorf("scope=unstaged: expected content to be current worktree content; got %q", unstagedResult["content"])
	}
}

func hunksEqual(a, b []vcs.DiffHunk) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Header != b[i].Header || a[i].OldStart != b[i].OldStart || a[i].OldCount != b[i].OldCount || a[i].NewStart != b[i].NewStart || a[i].NewCount != b[i].NewCount {
			return false
		}
		if len(a[i].Lines) != len(b[i].Lines) {
			return false
		}
		for j := range a[i].Lines {
			if a[i].Lines[j].Type != b[i].Lines[j].Type || a[i].Lines[j].Content != b[i].Lines[j].Content {
				return false
			}
		}
	}
	return true
}

func formatHunks(hunks []vcs.DiffHunk) string {
	var b strings.Builder
	for _, h := range hunks {
		b.WriteString(h.Header)
		b.WriteString("\n")
		for _, l := range h.Lines {
			switch l.Type {
			case "add":
				b.WriteString("+")
			case "del":
				b.WriteString("-")
			default:
				b.WriteString(" ")
			}
			b.WriteString(l.Content)
			b.WriteString("\n")
		}
	}
	return b.String()
}

func TestSession_GlobalCommentIDs(t *testing.T) {
	s := newTestSession(t)
	c1, _ := s.AddComment("plan.md", 1, 1, "", "md comment", "", "")
	c2, _ := s.AddComment("main.go", 1, 1, "", "go comment", "", "")

	if !strings.HasPrefix(c1.ID, "c_") || len(c1.ID) != 8 {
		t.Errorf("plan.md first comment ID = %q, want c_ prefix + 6 hex chars", c1.ID)
	}
	if !strings.HasPrefix(c2.ID, "c_") || len(c2.ID) != 8 {
		t.Errorf("main.go first comment ID = %q, want c_ prefix + 6 hex chars", c2.ID)
	}
	if c1.ID == c2.ID {
		t.Errorf("comment IDs should be unique across files, both = %q", c1.ID)
	}
}

func TestNewSessionFromGit_SubdirectoryCwd(t *testing.T) {
	dir := initTestRepo(t)

	resetDefaultBranchOnce()

	writeFile(t, filepath.Join(dir, "src", "main.go"), "package main\n")
	gitT(t, dir, "add", ".")
	gitT(t, dir, "commit", "-m", "add src/main.go")

	writeFile(t, filepath.Join(dir, "src", "main.go"), "package main\n\nfunc main() {}\n")

	origDir, _ := os.Getwd()
	os.Chdir(filepath.Join(dir, "src"))
	defer os.Chdir(origDir)

	session, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, f := range session.Files {
		if strings.HasSuffix(f.Path, "main.go") {
			if len(f.DiffHunks) == 0 {
				t.Errorf("file %s has empty diff hunks — git diff pathspec likely failed to resolve from subdirectory cwd", f.Path)
			}
			return
		}
	}
	t.Error("expected to find main.go in session files")
}

func TestNewSessionFromGit_SubdirectoryCwd_UntrackedFiles(t *testing.T) {
	dir := initTestRepo(t)

	resetDefaultBranchOnce()

	writeFile(t, filepath.Join(dir, "src", "new.go"), "package main\n\nfunc New() {}\n")

	// Also make a tracked change so NewGitSession doesn't fail with "no changed files"
	writeFile(t, filepath.Join(dir, "README.md"), "# Modified\n")

	origDir, _ := os.Getwd()
	os.Chdir(filepath.Join(dir, "src"))
	defer os.Chdir(origDir)

	session, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, f := range session.Files {
		if f.Path == "src/new.go" {
			if len(f.DiffHunks) == 0 {
				t.Error("expected diff hunks for untracked file src/new.go")
			}
			return
		}
	}

	var paths []string
	for _, f := range session.Files {
		paths = append(paths, f.Path)
	}
	t.Errorf("expected to find src/new.go in session files, got: %v", paths)
}

func TestUnstagedScopeFromASubfolderShowsTheWholeRepository(t *testing.T) {
	dir := initTestRepo(t)
	resetDefaultBranchOnce()
	writeFile(t, filepath.Join(dir, "top.txt"), "top\n")
	writeFile(t, filepath.Join(dir, "sub", "new.txt"), "new\n")
	t.Chdir(filepath.Join(dir, "sub"))
	s, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.QuiesceForTest)

	for _, scope := range []string{"all", "unstaged"} {
		additions := map[string]int{}
		for _, f := range s.GetSessionInfoScoped(context.Background(), scope, "").Files {
			additions[f.Path] = f.Additions
		}
		if want := map[string]int{"top.txt": 1, "sub/new.txt": 1}; !reflect.DeepEqual(additions, want) {
			t.Errorf("%s: added lines per file = %v, want %v", scope, additions, want)
		}
	}
}

func TestNewSessionFromGit_BaseBranchParam(t *testing.T) {
	dir := initTestRepo(t)

	resetDefaultBranchOnce()
	vcs.SetDefaultBranchOverride("")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer func() {
		os.Chdir(origDir)
		vcs.SetDefaultBranchOverride("")
		resetDefaultBranchOnce()
	}()

	gitT(t, dir, "checkout", "-b", "base")
	writeFile(t, filepath.Join(dir, "base.go"), "package main\n")
	gitT(t, dir, "add", "base.go")
	gitT(t, dir, "commit", "-m", "base branch commit")

	gitT(t, dir, "checkout", "-b", "feature")
	writeFile(t, filepath.Join(dir, "feature.go"), "package main\n")
	gitT(t, dir, "add", "feature.go")
	gitT(t, dir, "commit", "-m", "feature commit")

	vcs.SetDefaultBranchOverride("base")

	session, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var paths []string
	for _, f := range session.Files {
		paths = append(paths, f.Path)
	}

	found := false
	for _, p := range paths {
		if p == "feature.go" {
			found = true
		}
		if p == "base.go" {
			t.Errorf("base.go should not appear — it was committed before the base branch point")
		}
	}
	if !found {
		t.Errorf("feature.go not found in session files: %v", paths)
	}

	if session.BaseRef == "" {
		t.Error("session.BaseRef should be set when diffing against a custom base branch")
	}
}

func TestChangeBaseBranch(t *testing.T) {
	dir := initTestRepo(t)

	resetDefaultBranchOnce()
	vcs.SetDefaultBranchOverride("")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer func() {
		os.Chdir(origDir)
		vcs.SetDefaultBranchOverride("")
		resetDefaultBranchOnce()
	}()

	gitT(t, dir, "checkout", "-b", "production")
	writeFile(t, filepath.Join(dir, "prod.go"), "package main\n")
	gitT(t, dir, "add", "prod.go")
	gitT(t, dir, "commit", "-m", "production commit")

	gitT(t, dir, "checkout", "-b", "feature")
	writeFile(t, filepath.Join(dir, "feature.go"), "package main\n")
	gitT(t, dir, "add", "feature.go")
	gitT(t, dir, "commit", "-m", "feature commit")

	session, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	hasProd := false
	hasFeature := false
	for _, f := range session.Files {
		if f.Path == "prod.go" {
			hasProd = true
		}
		if f.Path == "feature.go" {
			hasFeature = true
		}
	}
	if !hasProd {
		t.Error("expected prod.go in file list when diffing against main")
	}
	if !hasFeature {
		t.Error("expected feature.go in file list when diffing against main")
	}
	session.mu.RLock()
	baseName := session.BaseBranchName
	session.mu.RUnlock()
	if baseName != "main" {
		t.Errorf("BaseBranchName = %q, want %q", baseName, "main")
	}

	err = session.ChangeBaseBranch("production")
	if err != nil {
		t.Fatalf("ChangeBaseBranch: %v", err)
	}

	hasProd = false
	hasFeature = false
	session.mu.RLock()
	for _, f := range session.Files {
		if f.Path == "prod.go" {
			hasProd = true
		}
		if f.Path == "feature.go" {
			hasFeature = true
		}
	}
	baseName = session.BaseBranchName
	baseRef := session.BaseRef
	session.mu.RUnlock()
	if hasProd {
		t.Error("prod.go should NOT appear when diffing against production")
	}
	if !hasFeature {
		t.Error("expected feature.go in file list when diffing against production")
	}
	if baseName != "production" {
		t.Errorf("BaseBranchName = %q, want %q", baseName, "production")
	}
	if baseRef == "" {
		t.Error("BaseRef should be set after changing base branch")
	}

	session.mu.Lock()
	session.Focus = Focus{Kind: FocusWorkingTree}
	session.mu.Unlock()
	commits := session.GetCompareCommits()
	if len(commits) != 2 {
		t.Errorf("GetCompareCommits() after resetting focus = %+v, want both branch commits", commits)
	}
}

func TestChangeBaseBranch_CommentsPreserved(t *testing.T) {
	dir := initTestRepo(t)

	resetDefaultBranchOnce()
	vcs.SetDefaultBranchOverride("")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer func() {
		os.Chdir(origDir)
		vcs.SetDefaultBranchOverride("")
		resetDefaultBranchOnce()
	}()

	gitT(t, dir, "checkout", "-b", "production")
	writeFile(t, filepath.Join(dir, "prod.go"), "package main\n")
	writeFile(t, filepath.Join(dir, "gone.go"), "package main\n")
	gitT(t, dir, "add", "prod.go", "gone.go")
	gitT(t, dir, "commit", "-m", "production commit")

	gitT(t, dir, "checkout", "-b", "feature")
	writeFile(t, filepath.Join(dir, "feature.go"), "package main\nfunc Feature() {}\n")
	gitT(t, dir, "add", "feature.go")
	gitT(t, dir, "commit", "-m", "feature commit")

	session, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatalf("NewGitSession: %v", err)
	}
	// AddComment arms a 200ms debounced disk write. Drain it before t.TempDir's
	// RemoveAll runs — on Windows the lingering write races cleanup and fails
	// with "directory is not empty".
	t.Cleanup(func() { quiesceSession(t, session) })

	_, ok := session.AddComment("feature.go", 1, 1, "", "keep this comment", "", "")
	if !ok {
		t.Fatal("AddComment on feature.go failed")
	}
	deletedComment, ok := session.AddComment("feature.go", 2, 2, "", "delete before switching", "", "")
	if !ok {
		t.Fatal("AddComment to delete on feature.go failed")
	}
	_, ok = session.AddComment("prod.go", 1, 1, "", "keep while orphaned", "", "")
	if !ok {
		t.Fatal("AddComment on prod.go failed")
	}
	goneComment, ok := session.AddComment("gone.go", 1, 1, "", "delete before file drops", "", "")
	if !ok {
		t.Fatal("AddComment on gone.go failed")
	}
	if err := session.SyncWriteFiles(); err != nil {
		t.Fatalf("SyncWriteFiles: %v", err)
	}

	if !session.DeleteComment("feature.go", deletedComment.ID) {
		t.Fatal("DeleteComment on feature.go failed")
	}
	if !session.DeleteComment("gone.go", goneComment.ID) {
		t.Fatal("DeleteComment on gone.go failed")
	}
	// Keep the stale disk copy deterministic while leaving writeMu available to
	// restoreOrphanedComments, which serializes its disk read with writers.
	session.mu.Lock()
	if session.writeTimer != nil {
		session.writeTimer.Stop()
	}
	session.mu.Unlock()

	err = session.ChangeBaseBranch("production")
	if err != nil {
		t.Fatalf("ChangeBaseBranch(production): %v", err)
	}

	featureComments := session.GetComments("feature.go")
	if len(featureComments) != 1 {
		t.Fatalf("expected 1 comment on feature.go, got %d", len(featureComments))
	}
	if featureComments[0].Body != "keep this comment" {
		t.Errorf("comment body = %q, want %q", featureComments[0].Body, "keep this comment")
	}

	prod := session.fileByPathLocked("prod.go")
	if prod == nil {
		t.Fatal("prod.go should remain as an orphaned file when base is production")
	}
	if !prod.Orphaned {
		t.Error("prod.go should be marked orphaned when base is production")
	}
	if prod.Status != "removed" {
		t.Errorf("prod.go status = %q, want %q", prod.Status, "removed")
	}
	prodComments := session.GetComments("prod.go")
	if len(prodComments) != 1 || prodComments[0].Body != "keep while orphaned" {
		t.Fatalf("prod.go orphaned comments = %+v, want preserved comment", prodComments)
	}
	if gone := session.fileByPathLocked("gone.go"); gone != nil {
		t.Fatalf("gone.go should not have a phantom after its sole comment was deleted: %+v", gone)
	}
	if err := session.SyncWriteFiles(); err != nil {
		t.Fatalf("SyncWriteFiles after base change: %v", err)
	}
	var persisted HunkyardJSON
	data, err := os.ReadFile(ReviewPathsFor(session.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatalf("read review JSON: %v", err)
	}
	if err := json.Unmarshal(data, &persisted); err != nil {
		t.Fatalf("unmarshal review JSON: %v", err)
	}
	if _, ok := persisted.Files["gone.go"]; ok {
		t.Error("gone.go deleted comment remained in review JSON")
	}
	session.restoreOrphanedComments()
	if gone := session.fileByPathLocked("gone.go"); gone != nil {
		t.Fatalf("gone.go was restored after its deletion was persisted: %+v", gone)
	}

	if err := session.ChangeBaseBranch("main"); err != nil {
		t.Fatalf("ChangeBaseBranch(main): %v", err)
	}
	prod = session.fileByPathLocked("prod.go")
	if prod == nil {
		t.Fatal("prod.go should reappear when base is main")
	}
	if prod.Orphaned {
		t.Error("prod.go should no longer be orphaned when base is main")
	}
	prodComments = session.GetComments("prod.go")
	if len(prodComments) != 1 || prodComments[0].Body != "keep while orphaned" {
		t.Fatalf("prod.go reattached comments = %+v, want preserved comment", prodComments)
	}

	session.mu.RLock()
	baseBefore := session.BaseBranchName
	session.mu.RUnlock()

	err = session.ChangeBaseBranch("nonexistent-branch")
	if err == nil {
		t.Fatal("expected error for nonexistent branch")
	}

	session.mu.RLock()
	baseAfter := session.BaseBranchName
	session.mu.RUnlock()
	if baseAfter != baseBefore {
		t.Errorf("BaseBranchName changed to %q after failed switch, want %q", baseAfter, baseBefore)
	}
}

type changeBaseVCS struct {
	vcs.VCS
	changes  []vcs.FileChange
	override string
}

func (f *changeBaseVCS) MergeBase(string) (string, error) { return "base-sha", nil }
func (f *changeBaseVCS) Name() string                     { return "fake" }
func (f *changeBaseVCS) WorkingTreeFingerprint() string   { return "" }
func (f *changeBaseVCS) GetDefaultBranchOverride() string { return f.override }
func (f *changeBaseVCS) SetDefaultBranchOverride(branch string) {
	f.override = branch
}
func (f *changeBaseVCS) ChangedFilesFromBaseInDir(string, string) ([]vcs.FileChange, error) {
	return f.changes, nil
}
func (f *changeBaseVCS) FileDiffUnified(string, string, string, bool) ([]vcs.DiffHunk, error) {
	return nil, nil
}

func TestChangeBaseBranch_RenameReattachesOldPathComments(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "new.go"), "package renamed\n")
	comment := Comment{ID: "c1", Body: "follow rename", Scope: "line"}
	v := &changeBaseVCS{changes: []vcs.FileChange{
		{Path: "new.go", OldPath: "old.go", Status: "renamed"},
	}}
	s := &Session{
		VCS:      v,
		Mode:     "git",
		Branch:   "feature",
		RepoRoot: dir,
		Files: []*FileEntry{
			{Path: "old.go", Comments: []Comment{comment}},
		},
		subscribers: make(map[chan SSEEvent]struct{}),
	}
	review := HunkyardJSON{Files: map[string]HunkyardJSONFile{
		"old.go": {Status: "modified", Comments: []Comment{comment}},
	}}
	data, err := json.Marshal(review)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mustMkdirAll(ReviewPathsFor(s.hunkyardJSONPath()).Review), data, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := s.ChangeBaseBranch("main"); err != nil {
		t.Fatalf("ChangeBaseBranch(main): %v", err)
	}
	renamed := s.fileByPathLocked("new.go")
	if renamed == nil {
		t.Fatal("new.go missing after base change")
	}
	if renamed.OldPath != "old.go" {
		t.Errorf("new.go OldPath = %q, want old.go", renamed.OldPath)
	}
	if renamed.Orphaned {
		t.Error("renamed live file should not be orphaned")
	}
	if len(renamed.Comments) != 1 || renamed.Comments[0].ID != "c1" {
		t.Fatalf("new.go comments = %+v, want old-path comment", renamed.Comments)
	}
	if old := s.fileByPathLocked("old.go"); old != nil {
		t.Fatalf("old.go should not remain as a phantom: %+v", old)
	}
	data, err = os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatal(err)
	}
	review = HunkyardJSON{}
	if err := json.Unmarshal(data, &review); err != nil {
		t.Fatal(err)
	}
	if _, ok := review.Files["old.go"]; ok {
		t.Error("review JSON retained stale old.go key after rename")
	}
	if got := review.Files["new.go"].Comments; len(got) != 1 || got[0].ID != "c1" {
		t.Fatalf("review JSON new.go comments = %+v, want c1", got)
	}

	if !s.DeleteComment("new.go", "c1") {
		t.Fatal("DeleteComment(new.go, c1) failed")
	}
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatalf("SyncWriteFiles after renamed comment deletion: %v", err)
	}
	data, err = os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err == nil {
		review = HunkyardJSON{}
		if err := json.Unmarshal(data, &review); err != nil {
			t.Fatal(err)
		}
		if _, ok := review.Files["old.go"]; ok {
			t.Error("review JSON resurrected old.go after deleting renamed comment")
		}
		if _, ok := review.Files["new.go"]; ok {
			t.Error("review JSON retained new.go after deleting its sole comment")
		}
	}
}

func TestClearWrittenDeletedCommentIDs_PreservesNewerTombstones(t *testing.T) {
	s := &Session{deletedCommentIDs: map[string]map[string]struct{}{
		"main.go":  {"old": {}, "new": {}},
		"later.go": {"later": {}},
	}}
	written := map[string]map[string]struct{}{
		"main.go": {"old": {}},
	}

	s.mu.Lock()
	s.clearWrittenDeletedCommentIDs(written)
	s.mu.Unlock()

	if _, ok := s.deletedCommentIDs["main.go"]["old"]; ok {
		t.Error("written tombstone was not cleared")
	}
	if _, ok := s.deletedCommentIDs["main.go"]["new"]; !ok {
		t.Error("newer same-path tombstone was cleared")
	}
	if _, ok := s.deletedCommentIDs["later.go"]["later"]; !ok {
		t.Error("newer other-path tombstone was cleared")
	}
}

func TestNewSessionFromFiles_BaseBranch(t *testing.T) {
	dir := initTestRepo(t)

	resetDefaultBranchOnce()
	vcs.SetDefaultBranchOverride("")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer func() {
		os.Chdir(origDir)
		vcs.SetDefaultBranchOverride("")
		resetDefaultBranchOnce()
	}()

	gitT(t, dir, "checkout", "-b", "base")
	writeFile(t, filepath.Join(dir, "base.go"), "package main\n")
	gitT(t, dir, "add", "base.go")
	gitT(t, dir, "commit", "-m", "base branch commit")

	gitT(t, dir, "checkout", "-b", "feature")
	writeFile(t, filepath.Join(dir, "feature.go"), "package main\n")
	gitT(t, dir, "add", "feature.go")
	gitT(t, dir, "commit", "-m", "feature commit")

	vcs.SetDefaultBranchOverride("base")

	session, err := NewSessionFromFiles([]string{filepath.Join(dir, "feature.go")}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if session.BaseRef == "" {
		t.Error("session.BaseRef should be set when defaultBranchOverride points to a different branch")
	}
}

func TestNewSessionFromFiles_UsesRepoRelativePaths(t *testing.T) {
	dir := initTestRepo(t)
	writeFile(t, filepath.Join(dir, "plan.md"), "# Plan\n")
	writeFile(t, filepath.Join(dir, "main.go"), "package main\n")
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-m", "init")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	session, err := NewSessionFromFiles([]string{"plan.md", "main.go"}, nil)
	if err != nil {
		t.Fatalf("NewSessionFromFiles: %v", err)
	}
	if len(session.Files) != 2 {
		t.Fatalf("files = %d, want 2", len(session.Files))
	}
	for _, f := range session.Files {
		if filepath.IsAbs(f.Path) {
			t.Errorf("file path %q should be repo-relative, not absolute", f.Path)
		}
		if strings.Contains(f.Path, "..") {
			t.Errorf("file path %q contains parent hops", f.Path)
		}
	}
}

func TestParseUnifiedDiff_WithANSIColors(t *testing.T) {
	coloredDiff := "" +
		"\033[1mdiff --git a/file.go b/file.go\033[m\n" +
		"\033[1mindex abc..def 100644\033[m\n" +
		"\033[1m--- a/file.go\033[m\n" +
		"\033[1m+++ b/file.go\033[m\n" +
		"\033[36m@@ -1,3 +1,3 @@\033[m\n" +
		" line1\n" +
		"\033[31m-old line\033[m\n" +
		"\033[32m+new line\033[m\n" +
		" line3\n"

	hunks := ParseUnifiedDiff(coloredDiff)

	if len(hunks) != 0 {
		t.Skip("ANSI-colored @@ headers parsed successfully (unexpected) — --no-color is still good defense")
	}

	cleanDiff := "" +
		"diff --git a/file.go b/file.go\n" +
		"index abc..def 100644\n" +
		"--- a/file.go\n" +
		"+++ b/file.go\n" +
		"@@ -1,3 +1,3 @@\n" +
		" line1\n" +
		"-old line\n" +
		"+new line\n" +
		" line3\n"

	hunks = ParseUnifiedDiff(cleanDiff)
	if len(hunks) != 1 {
		t.Errorf("clean diff: expected 1 hunk, got %d", len(hunks))
	}
}

func TestSession_CarryForward_PreservesAuthor(t *testing.T) {
	s := newTestSession(t)

	cj := HunkyardJSON{
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Status: "modified",
				Comments: []Comment{
					{
						ID:        "c1",
						StartLine: 2,
						EndLine:   2,
						Body:      "missing error check",
						Author:    "reviewer-bot",
						CreatedAt: "2026-01-01T00:00:00Z",
						UpdatedAt: "2026-01-01T00:00:00Z",
					},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	if err := os.WriteFile(mustMkdirAll(ReviewPathsFor(s.hunkyardJSONPath()).Review), data, 0644); err != nil {
		t.Fatalf("writing .hunkyard.json: %v", err)
	}

	s.loadResolvedComments()
	s.handleRoundCompleteFiles()

	comments := s.GetComments("main.go")
	if len(comments) != 1 {
		t.Fatalf("expected 1 carried comment, got %d", len(comments))
	}
	if comments[0].Author != "reviewer-bot" {
		t.Errorf("Author = %q, want %q", comments[0].Author, "reviewer-bot")
	}
	if comments[0].Body != "missing error check" {
		t.Errorf("Body = %q", comments[0].Body)
	}
	if !comments[0].CarriedForward {
		t.Error("expected CarriedForward = true")
	}
}

func TestCarryForward_FileScopeComments_NoDuplicates(t *testing.T) {
	s := newTestSession(t)

	fileComment := Comment{
		ID:        "c2",
		Body:      "file-level observation",
		Author:    "Alex",
		Scope:     "file",
		CreatedAt: "2026-01-01T00:00:00Z",
		UpdatedAt: "2026-01-01T00:00:00Z",
	}

	for _, f := range s.Files {
		if f.Path == "plan.md" {
			f.Comments = []Comment{fileComment}
			f.PreviousComments = []Comment{fileComment}
			f.PreviousContent = f.Content
			break
		}
	}

	s.carryForwardComments()

	comments := s.GetComments("plan.md")
	if len(comments) != 1 {
		t.Errorf("expected 1 comment after carry-forward, got %d (duplicates!)", len(comments))
	}
	if len(comments) > 0 && comments[0].Body != "file-level observation" {
		t.Errorf("Body = %q", comments[0].Body)
	}
}

func TestCarryForward_FileScopeComments_NoDuplicatesAcrossRounds(t *testing.T) {
	s := newTestSession(t)

	fileComment := Comment{
		ID:        "c2",
		Body:      "file-level observation",
		Author:    "Alex",
		Scope:     "file",
		CreatedAt: "2026-01-01T00:00:00Z",
		UpdatedAt: "2026-01-01T00:00:00Z",
	}

	cj := HunkyardJSON{
		Files: map[string]HunkyardJSONFile{
			"plan.md": {
				Status:   "added",
				Comments: []Comment{fileComment},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	if err := os.WriteFile(mustMkdirAll(ReviewPathsFor(s.hunkyardJSONPath()).Review), data, 0644); err != nil {
		t.Fatalf("writing .hunkyard.json: %v", err)
	}

	for _, f := range s.Files {
		if f.Path == "plan.md" {
			f.PreviousContent = f.Content
			break
		}
	}

	s.loadResolvedComments()
	s.carryForwardComments()
	s.carryForwardAllComments()

	comments := s.GetComments("plan.md")
	if len(comments) != 1 {
		t.Fatalf("round 1: expected 1 comment, got %d", len(comments))
	}

	cj.Files = map[string]HunkyardJSONFile{
		"plan.md": {
			Status:   "added",
			Comments: comments,
		},
	}
	data, _ = json.MarshalIndent(cj, "", "  ")
	os.WriteFile(mustMkdirAll(ReviewPathsFor(s.hunkyardJSONPath()).Review), data, 0644)

	for _, f := range s.Files {
		if f.Path == "plan.md" {
			f.PreviousContent = f.Content
			break
		}
	}

	s.loadResolvedComments()
	s.carryForwardComments()
	s.carryForwardAllComments()

	comments = s.GetComments("plan.md")
	if len(comments) != 1 {
		t.Errorf("round 2: expected 1 comment, got %d (duplicates!)", len(comments))
	}
}

func TestCarryForward_MixedScopeComments(t *testing.T) {
	s := newTestSession(t)

	fileComment := Comment{
		ID:        "c1",
		Body:      "file-level note",
		Scope:     "file",
		CreatedAt: "2026-01-01T00:00:00Z",
		UpdatedAt: "2026-01-01T00:00:00Z",
	}
	lineComment := Comment{
		ID:        "c2",
		StartLine: 3,
		EndLine:   3,
		Body:      "line-level note",
		Scope:     "line",
		CreatedAt: "2026-01-01T00:00:00Z",
		UpdatedAt: "2026-01-01T00:00:00Z",
	}

	for _, f := range s.Files {
		if f.Path == "plan.md" {
			f.Comments = []Comment{fileComment, lineComment}
			f.PreviousComments = []Comment{fileComment, lineComment}
			f.PreviousContent = f.Content
			break
		}
	}

	s.carryForwardComments()

	comments := s.GetComments("plan.md")
	if len(comments) != 2 {
		t.Errorf("expected 2 comments (one file, one line), got %d", len(comments))
	}
	scopes := map[string]int{}
	for _, c := range comments {
		scopes[c.Scope]++
	}
	if scopes["file"] != 1 {
		t.Errorf("expected 1 file-scope comment, got %d", scopes["file"])
	}
	if scopes["line"] != 1 {
		t.Errorf("expected 1 line-scope comment, got %d", scopes["line"])
	}
}

func TestAddCommentSetsReviewRound(t *testing.T) {
	s := newTestSession(t)
	s.ReviewRound = 2

	c, ok := s.AddComment("plan.md", 1, 1, "", "test body", "", "user")
	if !ok {
		t.Fatal("AddComment failed")
	}
	if c.ReviewRound != 2 {
		t.Errorf("ReviewRound = %d, want 2", c.ReviewRound)
	}
}

func TestCarryForwardPreservesReviewRound(t *testing.T) {
	s := newTestSession(t)

	cj := HunkyardJSON{
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Status: "modified",
				Comments: []Comment{
					{
						ID:          "c1",
						StartLine:   2,
						EndLine:     2,
						Body:        "round 1 feedback",
						Author:      "reviewer",
						CreatedAt:   "2026-01-01T00:00:00Z",
						UpdatedAt:   "2026-01-01T00:00:00Z",
						ReviewRound: 1,
					},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	if err := os.WriteFile(mustMkdirAll(ReviewPathsFor(s.hunkyardJSONPath()).Review), data, 0644); err != nil {
		t.Fatalf("writing .hunkyard.json: %v", err)
	}

	s.loadResolvedComments()
	s.handleRoundCompleteFiles()

	comments := s.GetComments("main.go")
	if len(comments) != 1 {
		t.Fatalf("expected 1 carried comment, got %d", len(comments))
	}
	if comments[0].ReviewRound != 1 {
		t.Errorf("ReviewRound = %d, want 1", comments[0].ReviewRound)
	}
	if !comments[0].CarriedForward {
		t.Error("expected CarriedForward = true")
	}
}

func TestFileDiffUnified_ColorConfigDoesNotBreakParsing(t *testing.T) {
	dir := initTestRepo(t)
	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	gitT(t, dir, "config", "color.diff", "always")

	writeFile(t, filepath.Join(dir, "README.md"), "# Modified\n\nNew content\n")

	hunks, err := fileDiffUnified("README.md", "HEAD", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(hunks) == 0 {
		t.Error("expected non-empty diff hunks even with color.diff=always configured")
	}
}

func TestSession_WriteFiles_MergesExternalComments(t *testing.T) {
	dir := t.TempDir()
	s := &Session{
		RepoRoot:    dir,
		Branch:      "main",
		BaseRef:     "abc123",
		ReviewRound: 1,

		Files: []*FileEntry{
			{Path: "main.go", Status: "modified", FileHash: "hash1", Comments: []Comment{
				{ID: "c1", StartLine: 1, EndLine: 1, Body: "from browser", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"},
			}},
		},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	cj := HunkyardJSON{
		Branch: "main", BaseRef: "abc123", ReviewRound: 1,
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Status: "modified", FileHash: "hash1",
				Comments: []Comment{
					{ID: "c1", StartLine: 1, EndLine: 1, Body: "from browser", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"},
					{ID: "c2", StartLine: 10, EndLine: 10, Body: "from CLI", Author: "Claude", CreatedAt: "2026-01-01T00:00:01Z", UpdatedAt: "2026-01-01T00:00:01Z"},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(mustMkdirAll(filepath.Join(dir, ".hunkyard", "review.json")), data, 0644)

	s.WriteFiles()

	result, _ := os.ReadFile(filepath.Join(dir, ".hunkyard", "review.json"))
	var got HunkyardJSON
	json.Unmarshal(result, &got)

	if len(got.Files["main.go"].Comments) != 2 {
		t.Fatalf("expected 2 comments, got %d", len(got.Files["main.go"].Comments))
	}

	found := false
	for _, c := range got.Files["main.go"].Comments {
		if c.ID == "c2" && c.Body == "from CLI" {
			found = true
		}
	}
	if !found {
		t.Error("external comment c2 was lost during WriteFiles")
	}
}

func TestSession_MergeExternalHunkyardJSON_NewComment(t *testing.T) {
	dir := t.TempDir()
	s := &Session{
		RepoRoot:    dir,
		Branch:      "main",
		BaseRef:     "abc123",
		ReviewRound: 1,

		Files: []*FileEntry{
			{Path: "main.go", Status: "modified", Comments: []Comment{}},
		},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	ch := s.Subscribe()
	defer s.Unsubscribe(ch)

	cj := HunkyardJSON{
		Branch: "main", BaseRef: "abc123", ReviewRound: 1,
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c1", StartLine: 5, EndLine: 5, Body: "from CLI", Author: "Claude", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(mustMkdirAll(filepath.Join(dir, ".hunkyard", "review.json")), data, 0644)

	changed := s.mergeExternalHunkyardJSON()
	if !changed {
		t.Fatal("expected mergeExternalHunkyardJSON to detect changes")
	}

	comments := s.GetComments("main.go")
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(comments))
	}
	if comments[0].Body != "from CLI" || comments[0].Author != "Claude" {
		t.Errorf("unexpected comment: %+v", comments[0])
	}

	select {
	case event := <-ch:
		if event.Type != "comments-changed" {
			t.Errorf("expected comments-changed, got %q", event.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SSE event")
	}
}

func TestSession_MergeExternalHunkyardJSON_NoChange(t *testing.T) {
	dir := t.TempDir()
	s := &Session{
		RepoRoot:    dir,
		ReviewRound: 1,
		Files:       []*FileEntry{},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	changed := s.mergeExternalHunkyardJSON()
	if changed {
		t.Error("expected no change when .hunkyard.json doesn't exist")
	}
}

func TestSession_MergeExternalHunkyardJSON_IgnoresOwnWrites(t *testing.T) {
	dir := t.TempDir()
	s := &Session{
		RepoRoot:    dir,
		Branch:      "main",
		BaseRef:     "abc123",
		ReviewRound: 1,

		Files: []*FileEntry{
			{Path: "main.go", Status: "modified", Comments: []Comment{
				{ID: "c1", StartLine: 1, EndLine: 1, Body: "existing"},
			}},
		},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	s.WriteFiles()

	changed := s.mergeExternalHunkyardJSON()
	if changed {
		t.Error("expected no change after our own write")
	}
}

func TestSession_MergeExternalHunkyardJSON_ClearDetected(t *testing.T) {
	dir := t.TempDir()
	s := &Session{
		RepoRoot:    dir,
		Branch:      "main",
		ReviewRound: 1,

		Files: []*FileEntry{
			{Path: "main.go", Status: "modified", Comments: []Comment{
				{ID: "c1", StartLine: 1, EndLine: 1, Body: "existing"},
			}},
		},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	cj := HunkyardJSON{Branch: "main", ReviewRound: 1, Files: map[string]HunkyardJSONFile{}}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(mustMkdirAll(filepath.Join(dir, ".hunkyard", "review.json")), data, 0644)

	changed := s.mergeExternalHunkyardJSON()
	if !changed {
		t.Fatal("expected change detected on clear")
	}

	comments := s.GetComments("main.go")
	if len(comments) != 0 {
		t.Errorf("expected 0 comments after clear, got %d", len(comments))
	}
}

func TestComment_RepliesJSON(t *testing.T) {
	c := Comment{
		ID:        "c1",
		StartLine: 10,
		EndLine:   15,
		Body:      "Fix this",
		CreatedAt: "2025-01-01T00:00:00Z",
		UpdatedAt: "2025-01-01T00:00:00Z",
		Replies: []Reply{
			{
				ID:        "c1-r1",
				Body:      "Done, split the function",
				Author:    "agent",
				CreatedAt: "2025-01-01T00:01:00Z",
			},
		},
	}

	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}

	var decoded Comment
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}

	if len(decoded.Replies) != 1 {
		t.Fatalf("expected 1 reply, got %d", len(decoded.Replies))
	}
	if decoded.Replies[0].ID != "c1-r1" {
		t.Errorf("reply ID = %q, want %q", decoded.Replies[0].ID, "c1-r1")
	}
	if decoded.Replies[0].Body != "Done, split the function" {
		t.Errorf("reply body = %q, want %q", decoded.Replies[0].Body, "Done, split the function")
	}
}

func TestComment_NoRepliesBackwardCompat(t *testing.T) {
	data := `{"id":"c1","start_line":5,"end_line":5,"body":"Fix","created_at":"2025-01-01T00:00:00Z","updated_at":"2025-01-01T00:00:00Z","resolution_note":"Done"}`

	var c Comment
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		t.Fatal(err)
	}
	if c.Replies != nil {
		t.Errorf("expected nil replies, got %v", c.Replies)
	}
}

func TestSession_AddReply(t *testing.T) {
	s := &Session{
		ReviewRound: 1,

		Files: []*FileEntry{
			{
				Path:     "test.md",
				Comments: []Comment{{ID: "c1", StartLine: 1, EndLine: 1, Body: "Fix this"}},
			},
		},
	}

	reply, ok := s.AddReply("test.md", "c1", "Done, fixed it", "agent")
	if !ok {
		t.Fatal("AddReply returned false")
	}
	if !strings.HasPrefix(reply.ID, "rp_") || len(reply.ID) != 9 {
		t.Errorf("reply ID = %q, want rp_ prefix + 6 hex chars", reply.ID)
	}
	if reply.Body != "Done, fixed it" {
		t.Errorf("reply body = %q", reply.Body)
	}
	if reply.Author != "agent" {
		t.Errorf("reply author = %q", reply.Author)
	}

	comments := s.GetComments("test.md")
	if len(comments[0].Replies) != 1 {
		t.Fatalf("expected 1 reply, got %d", len(comments[0].Replies))
	}
}

func TestSession_AddReply_UnresolvesComment(t *testing.T) {
	s := &Session{
		ReviewRound: 1,

		Files: []*FileEntry{
			{
				Path:     "test.md",
				Comments: []Comment{{ID: "c1", StartLine: 1, EndLine: 1, Body: "Fix this", Resolved: true}},
			},
		},
	}

	comments := s.GetComments("test.md")
	if !comments[0].Resolved {
		t.Fatal("expected comment to be resolved before reply")
	}

	_, ok := s.AddReply("test.md", "c1", "Actually, this needs more work", "reviewer")
	if !ok {
		t.Fatal("AddReply returned false")
	}

	comments = s.GetComments("test.md")
	if comments[0].Resolved {
		t.Error("expected comment to be unresolved after reply, but it is still resolved")
	}
}

func TestSession_UpdateReply(t *testing.T) {
	s := &Session{
		ReviewRound: 1,
		Files: []*FileEntry{
			{
				Path: "test.md",
				Comments: []Comment{{
					ID: "c1", StartLine: 1, EndLine: 1, Body: "Fix",
					Replies: []Reply{{ID: "c1-r1", Body: "Done", Author: "agent"}},
				}},
			},
		},
	}

	reply, ok := s.UpdateReply("test.md", "c1", "c1-r1", "Actually, refactored instead")
	if !ok {
		t.Fatal("UpdateReply returned false")
	}
	if reply.Body != "Actually, refactored instead" {
		t.Errorf("reply body = %q", reply.Body)
	}
}

func TestSession_DeleteReply(t *testing.T) {
	s := &Session{
		ReviewRound: 1,
		Files: []*FileEntry{
			{
				Path: "test.md",
				Comments: []Comment{{
					ID: "c1", StartLine: 1, EndLine: 1, Body: "Fix",
					Replies: []Reply{
						{ID: "c1-r1", Body: "Done", Author: "agent"},
						{ID: "c1-r2", Body: "More changes", Author: "user"},
					},
				}},
			},
		},
	}

	ok := s.DeleteReply("test.md", "c1", "c1-r1")
	if !ok {
		t.Fatal("DeleteReply returned false")
	}
	comments := s.GetComments("test.md")
	if len(comments[0].Replies) != 1 {
		t.Fatalf("expected 1 reply, got %d", len(comments[0].Replies))
	}
	if comments[0].Replies[0].ID != "c1-r2" {
		t.Errorf("remaining reply ID = %q", comments[0].Replies[0].ID)
	}
}

func TestSession_AddReply_SequentialIDs(t *testing.T) {
	s := &Session{
		ReviewRound: 1,
		Files: []*FileEntry{
			{
				Path:     "test.md",
				Comments: []Comment{{ID: "c1", StartLine: 1, EndLine: 1, Body: "Fix"}},
			},
		},
	}

	r1, _ := s.AddReply("test.md", "c1", "First reply", "agent")
	r2, _ := s.AddReply("test.md", "c1", "Second reply", "user")
	r3, _ := s.AddReply("test.md", "c1", "Third reply", "agent")

	for _, r := range []Reply{r1, r2, r3} {
		if !strings.HasPrefix(r.ID, "rp_") || len(r.ID) != 9 {
			t.Errorf("reply ID = %q, want rp_ prefix + 6 hex chars", r.ID)
		}
	}
	if r1.ID == r2.ID || r2.ID == r3.ID || r1.ID == r3.ID {
		t.Errorf("reply IDs should be unique: %q, %q, %q", r1.ID, r2.ID, r3.ID)
	}
}

func TestSession_LoadHunkyardJSON_RestoresReviewRound(t *testing.T) {
	s := newTestSession(t)

	cj := HunkyardJSON{
		ReviewRound: 3,
		Files: map[string]HunkyardJSONFile{
			"plan.md": {
				Status: "added",
				Comments: []Comment{
					{
						ID:          "c1",
						StartLine:   1,
						EndLine:     1,
						Body:        "round 1 feedback",
						CreatedAt:   "2026-01-01T00:00:00Z",
						UpdatedAt:   "2026-01-01T00:00:00Z",
						ReviewRound: 1,
					},
					{
						ID:          "c2",
						StartLine:   3,
						EndLine:     3,
						Body:        "round 2 feedback",
						CreatedAt:   "2026-01-02T00:00:00Z",
						UpdatedAt:   "2026-01-02T00:00:00Z",
						ReviewRound: 2,
					},
				},
			},
		},
	}
	identity := filepath.Join(s.RepoRoot, ".hunkyard")
	if err := saveHunkyardJSON(identity, cj); err != nil {
		t.Fatal(err)
	}

	s.loadHunkyardJSON()

	if s.GetReviewRound() != 3 {
		t.Errorf("ReviewRound = %d after loadHunkyardJSON, want 3 (value from .hunkyard.json)", s.GetReviewRound())
	}

	comments := s.GetComments("plan.md")
	if len(comments) != 2 {
		t.Fatalf("expected 2 comments, got %d", len(comments))
	}
	if comments[0].ReviewRound != 1 {
		t.Errorf("first comment ReviewRound = %d, want 1", comments[0].ReviewRound)
	}
	if comments[1].ReviewRound != 2 {
		t.Errorf("second comment ReviewRound = %d, want 2", comments[1].ReviewRound)
	}

	c, ok := s.AddComment("plan.md", 5, 5, "", "round 3 feedback", "", "")
	if !ok {
		t.Fatal("AddComment failed")
	}
	if c.ReviewRound != 3 {
		t.Errorf("new comment ReviewRound = %d, want 3", c.ReviewRound)
	}
}

func TestCarryForwardComment(t *testing.T) {
	old := Comment{
		ID:             "original-id",
		StartLine:      5,
		EndLine:        10,
		Side:           "RIGHT",
		Body:           "needs refactoring",
		Quote:          "func foo() {}",
		Author:         "reviewer-bot",
		CreatedAt:      "2026-01-01T00:00:00Z",
		UpdatedAt:      "2026-01-01T00:00:00Z",
		Resolved:       true,
		CarriedForward: false,
		ReviewRound:    1,
		GitHubID:       98765,
	}

	carried := carryForwardComment(old, "2026-02-01T00:00:00Z")

	if carried.ID != "original-id" {
		t.Errorf("ID = %q, want original-id", carried.ID)
	}
	if carried.StartLine != 5 {
		t.Errorf("StartLine = %d, want 5", carried.StartLine)
	}
	if carried.EndLine != 10 {
		t.Errorf("EndLine = %d, want 10", carried.EndLine)
	}
	if carried.Side != "RIGHT" {
		t.Errorf("Side = %q, want RIGHT", carried.Side)
	}
	if carried.Body != "needs refactoring" {
		t.Errorf("Body = %q", carried.Body)
	}
	if carried.Author != "reviewer-bot" {
		t.Errorf("Author = %q, want reviewer-bot", carried.Author)
	}
	if carried.CreatedAt != "2026-01-01T00:00:00Z" {
		t.Errorf("CreatedAt = %q, want original timestamp", carried.CreatedAt)
	}
	if carried.UpdatedAt != "2026-02-01T00:00:00Z" {
		t.Errorf("UpdatedAt = %q, want new timestamp", carried.UpdatedAt)
	}
	if !carried.Resolved {
		t.Error("Resolved should be preserved as true")
	}
	if !carried.CarriedForward {
		t.Error("CarriedForward should be true")
	}
	if carried.ReviewRound != 1 {
		t.Errorf("ReviewRound = %d, want 1", carried.ReviewRound)
	}
	if carried.Quote != "func foo() {}" {
		t.Errorf("Quote = %q, want %q", carried.Quote, "func foo() {}")
	}
	if carried.GitHubID != 98765 {
		t.Errorf("GitHubID = %d, want 98765", carried.GitHubID)
	}
}

func TestSession_CarryForward_PreservesReplies(t *testing.T) {
	c := Comment{
		ID: "c1", StartLine: 5, EndLine: 5, Body: "Fix this",
		CreatedAt: "2025-01-01T00:00:00Z", UpdatedAt: "2025-01-01T00:00:00Z",
		Replies: []Reply{
			{ID: "c1-r1", Body: "Done", Author: "agent", CreatedAt: "2025-01-01T00:01:00Z"},
		},
	}

	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var carried Comment
	if err := json.Unmarshal(data, &carried); err != nil {
		t.Fatal(err)
	}
	carried.CarriedForward = true

	if len(carried.Replies) != 1 {
		t.Fatalf("replies lost during carry-forward: got %d", len(carried.Replies))
	}
	if carried.Replies[0].Body != "Done" {
		t.Errorf("reply body = %q after carry-forward", carried.Replies[0].Body)
	}
	if carried.Replies[0].ID != "c1-r1" {
		t.Errorf("reply ID = %q after carry-forward", carried.Replies[0].ID)
	}
}

func TestSession_MergeExternalHunkyardJSON_SkippedDuringPendingWrite(t *testing.T) {
	dir := t.TempDir()
	s := &Session{
		RepoRoot:    dir,
		Branch:      "main",
		ReviewRound: 1,

		Files: []*FileEntry{
			{Path: "main.go", Status: "modified", Comments: []Comment{
				{ID: "c1", StartLine: 1, EndLine: 1, Body: "existing"},
			}},
		},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	s.WriteFiles()

	s.DeleteComment("main.go", "c1")

	cj := HunkyardJSON{
		Branch: "main", ReviewRound: 1,
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c1", StartLine: 1, EndLine: 1, Body: "existing"},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	overwriteWithNewerMtime(t, filepath.Join(dir, ".hunkyard", "review.json"), data)

	changed := s.mergeExternalHunkyardJSON()
	if changed {
		t.Error("expected merge to be skipped during pending write")
	}

	comments := s.GetComments("main.go")
	if len(comments) != 0 {
		t.Errorf("expected 0 comments, got %d — deleted comment was re-added", len(comments))
	}
}

func TestSession_MergeExternalHunkyardJSON_SyncsResolvedState(t *testing.T) {
	dir := t.TempDir()
	s := &Session{
		RepoRoot:    dir,
		Branch:      "main",
		ReviewRound: 1,

		Files: []*FileEntry{
			{Path: "main.go", Status: "modified", Comments: []Comment{
				{ID: "c1", StartLine: 1, EndLine: 1, Body: "fix this", Resolved: false},
			}},
		},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	s.WriteFiles()

	cj := HunkyardJSON{
		Branch: "main", ReviewRound: 1,
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c1", StartLine: 1, EndLine: 1, Body: "fix this", Resolved: true},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	overwriteWithNewerMtime(t, filepath.Join(dir, ".hunkyard", "review.json"), data)

	changed := s.mergeExternalHunkyardJSON()
	if !changed {
		t.Fatal("expected change detected")
	}

	comments := s.GetComments("main.go")
	if !comments[0].Resolved {
		t.Error("expected comment to be resolved after external edit")
	}
}

func TestSession_EnsureFileEntry_NewFile(t *testing.T) {
	dir := t.TempDir()
	newFilePath := filepath.Join(dir, "newfile.py")
	writeFile(t, newFilePath, "def hello():\n    print('hi')\n")

	s := &Session{
		Mode:        "git",
		RepoRoot:    dir,
		ReviewRound: 1,
		Files: []*FileEntry{
			{
				Path:     "existing.go",
				AbsPath:  filepath.Join(dir, "existing.go"),
				Status:   "modified",
				FileType: "code",
				Content:  "package main\n",
				FileHash: "sha256:test",
				Comments: []Comment{},
			},
		},

		subscribers:   make(map[chan SSEEvent]struct{}),
		roundComplete: make(chan struct{}, 1),
	}

	if s.fileByPathLocked("newfile.py") != nil {
		t.Fatal("file should not exist in session yet")
	}

	ok := s.EnsureFileEntry("newfile.py")
	if !ok {
		t.Fatal("EnsureFileEntry returned false")
	}

	f := s.fileByPathLocked("newfile.py")
	if f == nil {
		t.Fatal("file not found after EnsureFileEntry")
	}
	if f.Content != "def hello():\n    print('hi')\n" {
		t.Errorf("unexpected content: %q", f.Content)
	}
	if f.FileType != "code" {
		t.Errorf("FileType = %q, want code", f.FileType)
	}
	if f.FileHash == "" {
		t.Error("FileHash should be set")
	}
	if len(f.Comments) != 0 {
		t.Errorf("expected 0 comments, got %d", len(f.Comments))
	}
}

func TestSession_EnsureFileEntry_AlreadyExists(t *testing.T) {
	s := newTestSession(t)

	ok := s.EnsureFileEntry("plan.md")
	if !ok {
		t.Fatal("EnsureFileEntry returned false for existing file")
	}

	s.mu.RLock()
	count := len(s.Files)
	s.mu.RUnlock()
	if count != 2 {
		t.Errorf("expected 2 files, got %d (duplicate may have been added)", count)
	}
}

func TestSession_EnsureFileEntry_NonexistentFile(t *testing.T) {
	s := newTestSession(t)

	ok := s.EnsureFileEntry("does-not-exist.txt")
	if ok {
		t.Error("EnsureFileEntry should return false for file that doesn't exist on disk")
	}
}

func TestSession_EnsureFileEntry_ThenAddComment(t *testing.T) {
	dir := t.TempDir()
	newFilePath := filepath.Join(dir, "runtime.py")
	writeFile(t, newFilePath, "# Runtime file\ndef greet():\n    pass\n")

	s := &Session{
		Mode:        "git",
		RepoRoot:    dir,
		ReviewRound: 1,

		Files:         []*FileEntry{},
		subscribers:   make(map[chan SSEEvent]struct{}),
		roundComplete: make(chan struct{}, 1),
	}

	ok := s.EnsureFileEntry("runtime.py")
	if !ok {
		t.Fatal("EnsureFileEntry failed")
	}

	c, ok := s.AddComment("runtime.py", 2, 2, "", "Add docstring", "", "reviewer")
	if !ok {
		t.Fatal("AddComment failed after EnsureFileEntry")
	}
	if !strings.HasPrefix(c.ID, "c_") || len(c.ID) != 8 {
		t.Errorf("comment ID = %q, want c_ prefix + 6 hex chars", c.ID)
	}
	if c.Body != "Add docstring" {
		t.Errorf("comment body = %q", c.Body)
	}

	comments := s.GetComments("runtime.py")
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(comments))
	}
}

func TestGetFileDiffSnapshotScoped_RuntimeFile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "newfile.py"), "line1\nline2\nline3\n")

	s := &Session{
		Mode:        "git",
		RepoRoot:    dir,
		ReviewRound: 1,
		Files:       []*FileEntry{},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	result, ok := s.GetFileDiffSnapshotScoped("newfile.py", "unstaged", "", false)
	if !ok {
		t.Fatal("expected ok=true")
	}
	hunks := result["hunks"].([]vcs.DiffHunk)
	// The key thing is we don't panic or return !ok.
	_ = hunks
}

func TestSession_MergeExternalHunkyardJSON_SyncsUnresolve(t *testing.T) {
	dir := t.TempDir()
	s := &Session{
		RepoRoot:    dir,
		Branch:      "main",
		ReviewRound: 1,

		Files: []*FileEntry{
			{Path: "main.go", Status: "modified", Comments: []Comment{
				{ID: "c1", StartLine: 1, EndLine: 1, Body: "fix this", Resolved: true},
			}},
		},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	s.WriteFiles()

	cj := HunkyardJSON{
		Branch: "main", ReviewRound: 1,
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c1", StartLine: 1, EndLine: 1, Body: "fix this", Resolved: false},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	overwriteWithNewerMtime(t, filepath.Join(dir, ".hunkyard", "review.json"), data)

	changed := s.mergeExternalHunkyardJSON()
	if !changed {
		t.Fatal("expected change detected")
	}

	comments := s.GetComments("main.go")
	if comments[0].Resolved {
		t.Error("expected comment to be unresolved after external edit")
	}
}

func TestCommentScopeDefault(t *testing.T) {
	s := newTestSession(t)
	c, ok := s.AddComment("plan.md", 1, 1, "", "test body", "", "")
	if !ok {
		t.Fatal("AddComment failed")
	}
	if c.Scope != "line" {
		t.Errorf("expected scope 'line', got %q", c.Scope)
	}
}

func TestAddFileComment(t *testing.T) {
	s := newTestSession(t)
	c, ok := s.AddFileComment("plan.md", "this file needs work", "")
	if !ok {
		t.Fatal("AddFileComment failed")
	}
	if c.Scope != "file" {
		t.Errorf("expected scope 'file', got %q", c.Scope)
	}
	if c.StartLine != 0 || c.EndLine != 0 {
		t.Errorf("expected zero lines for file comment, got %d-%d", c.StartLine, c.EndLine)
	}
	comments := s.GetComments("plan.md")
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(comments))
	}
}

func TestAddReviewComment(t *testing.T) {
	s := newTestSession(t)
	c := s.AddReviewComment("please address all issues", "")
	if c.Scope != "review" {
		t.Errorf("expected scope 'review', got %q", c.Scope)
	}
	if c.ID == "" {
		t.Error("expected non-empty ID")
	}
	comments := s.GetReviewComments()
	if len(comments) != 1 {
		t.Fatalf("expected 1 review comment, got %d", len(comments))
	}
}

func TestGetReviewComments_DedupesByID(t *testing.T) {
	s := &Session{
		reviewComments: []Comment{
			{ID: "r1", Body: "first"},
			{ID: "r1", Body: "duplicate"},
			{ID: "r2", Body: "second"},
		},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	comments := s.GetReviewComments()
	if len(comments) != 2 {
		t.Fatalf("expected 2 deduped comments, got %d", len(comments))
	}
	if comments[0].ID != "r1" || comments[1].ID != "r2" {
		t.Fatalf("expected IDs [r1 r2], got [%s %s]", comments[0].ID, comments[1].ID)
	}
}

func TestDeleteReviewComment(t *testing.T) {
	s := newTestSession(t)
	c := s.AddReviewComment("temp", "")
	if !s.DeleteReviewComment(c.ID) {
		t.Fatal("DeleteReviewComment failed")
	}
	if len(s.GetReviewComments()) != 0 {
		t.Error("expected 0 review comments after delete")
	}
}

func TestUpdateReviewComment(t *testing.T) {
	s := newTestSession(t)
	c := s.AddReviewComment("original", "")
	updated, ok := s.UpdateReviewComment(c.ID, "revised")
	if !ok {
		t.Fatal("UpdateReviewComment failed")
	}
	if updated.Body != "revised" {
		t.Errorf("expected 'revised', got %q", updated.Body)
	}
}

func TestHunkyardJSONIncludesReviewComments(t *testing.T) {
	s := newTestSession(t)
	s.AddReviewComment("general feedback", "")
	s.AddComment("plan.md", 1, 1, "", "line comment", "", "")
	s.AddFileComment("plan.md", "file comment", "")
	s.WriteFiles()
	data, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatal(err)
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatal(err)
	}
	if len(cj.ReviewComments) != 1 {
		t.Fatalf("expected 1 review comment, got %d", len(cj.ReviewComments))
	}
	if cj.ReviewComments[0].Scope != "review" {
		t.Errorf("expected scope 'review', got %q", cj.ReviewComments[0].Scope)
	}
	fc := cj.Files["plan.md"]
	if len(fc.Comments) != 2 {
		t.Fatalf("expected 2 comments on plan.md, got %d", len(fc.Comments))
	}
}

func TestLoadHunkyardJSONRestoresReviewComments(t *testing.T) {
	s := newTestSession(t)
	s.AddReviewComment("restored comment", "")
	s.WriteFiles()
	s.reviewComments = nil

	s.loadHunkyardJSON()
	rc := s.GetReviewComments()
	if len(rc) != 1 {
		t.Fatalf("expected 1 review comment after reload, got %d", len(rc))
	}
	if rc[0].Body != "restored comment" {
		t.Errorf("unexpected body: %q", rc[0].Body)
	}
}

func TestCommentCountsIncludeReviewComments(t *testing.T) {
	s := newTestSession(t)
	s.AddComment("plan.md", 1, 1, "", "line", "", "")
	s.AddFileComment("plan.md", "file", "")
	s.AddReviewComment("review", "")
	if got := s.TotalCommentCount(); got != 3 {
		t.Errorf("TotalCommentCount: expected 3, got %d", got)
	}
	if got := s.UnresolvedCommentCount(); got != 3 {
		t.Errorf("UnresolvedCommentCount: expected 3, got %d", got)
	}
}

func TestReviewCommentsSurviveRound(t *testing.T) {
	s := newTestSession(t)
	s.AddReviewComment("carry me forward", "")
	s.WriteFiles()

	s.reviewComments = nil

	s.loadHunkyardJSON()

	comments := s.GetReviewComments()
	if len(comments) != 1 {
		t.Fatalf("expected 1 review comment after round, got %d", len(comments))
	}
	if comments[0].Body != "carry me forward" {
		t.Errorf("unexpected body: %q", comments[0].Body)
	}
}

func TestFileCommentsSurviveRoundWithoutLineMutation(t *testing.T) {
	s := newTestSession(t)
	s.AddFileComment("plan.md", "restructure this", "")
	s.AddComment("plan.md", 1, 1, "", "line comment", "", "")

	s.mu.Lock()
	f := s.fileByPathLocked("plan.md")
	s.mu.Unlock()
	f.PreviousContent = f.Content
	f.PreviousComments = make([]Comment, len(f.Comments))
	copy(f.PreviousComments, f.Comments)
	f.Comments = nil

	s.carryForwardComments()

	comments := s.GetComments("plan.md")
	var fileComment *Comment
	for i := range comments {
		if comments[i].Scope == "file" {
			fileComment = &comments[i]
			break
		}
	}
	if fileComment == nil {
		t.Fatal("file-level comment was not carried forward")
	}
	if fileComment.StartLine != 0 || fileComment.EndLine != 0 {
		t.Errorf("file comment lines mutated: got %d-%d, want 0-0", fileComment.StartLine, fileComment.EndLine)
	}
}

func TestLoadHunkyardJSONDefaultsScope(t *testing.T) {
	s := newTestSession(t)
	cj := HunkyardJSON{
		Files: map[string]HunkyardJSONFile{
			"plan.md": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c0", StartLine: 1, EndLine: 1, Body: "old comment"},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(mustMkdirAll(ReviewPathsFor(s.hunkyardJSONPath()).Review), data, 0644)

	s.loadHunkyardJSON()
	comments := s.GetComments("plan.md")
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(comments))
	}
	if comments[0].Scope != "line" {
		t.Errorf("expected default scope 'line', got %q", comments[0].Scope)
	}
}

func TestResolveReviewComment(t *testing.T) {
	s := newTestSession(t)
	c := s.AddReviewComment("needs work", "")
	if c.Resolved {
		t.Error("new review comment should not be resolved")
	}

	resolved, ok := s.ResolveReviewComment(c.ID, true)
	if !ok {
		t.Fatal("ResolveReviewComment failed")
	}
	if !resolved.Resolved {
		t.Error("expected comment to be resolved")
	}

	unresolved, ok := s.ResolveReviewComment(c.ID, false)
	if !ok {
		t.Fatal("ResolveReviewComment (unresolve) failed")
	}
	if unresolved.Resolved {
		t.Error("expected comment to be unresolved")
	}

	_, ok = s.ResolveReviewComment("nonexistent", true)
	if ok {
		t.Error("expected ResolveReviewComment to return false for unknown ID")
	}
}

func TestResolveReviewCommentAffectsUnresolvedCount(t *testing.T) {
	s := newTestSession(t)
	c := s.AddReviewComment("review", "")
	if got := s.UnresolvedCommentCount(); got != 1 {
		t.Fatalf("expected 1 unresolved, got %d", got)
	}
	s.ResolveReviewComment(c.ID, true)
	if got := s.UnresolvedCommentCount(); got != 0 {
		t.Fatalf("expected 0 unresolved after resolve, got %d", got)
	}
}

func TestFileCommentHasReviewRound(t *testing.T) {
	s := newTestSession(t)
	s.ReviewRound = 3
	c, ok := s.AddFileComment("plan.md", "file-level feedback", "")
	if !ok {
		t.Fatal("AddFileComment failed")
	}
	if c.ReviewRound != 3 {
		t.Errorf("expected ReviewRound 3, got %d", c.ReviewRound)
	}
}

func TestReviewCommentHasReviewRound(t *testing.T) {
	s := newTestSession(t)
	s.ReviewRound = 2
	c := s.AddReviewComment("general feedback", "")
	if c.ReviewRound != 2 {
		t.Errorf("expected ReviewRound 2, got %d", c.ReviewRound)
	}
}

func TestAddReviewCommentReply(t *testing.T) {
	s := newTestSession(t)
	c := s.AddReviewComment("needs work", "reviewer")
	reply, ok := s.AddReviewCommentReply(c.ID, "fixed it", "author")
	if !ok {
		t.Fatal("AddReviewCommentReply failed")
	}
	if reply.Body != "fixed it" {
		t.Errorf("expected body 'fixed it', got %q", reply.Body)
	}
	if reply.Author != "author" {
		t.Errorf("expected author 'author', got %q", reply.Author)
	}
	if !strings.HasPrefix(reply.ID, "rp_") || len(reply.ID) != 9 {
		t.Errorf("reply ID = %q, want rp_ prefix + 6 hex chars", reply.ID)
	}
	comments := s.GetReviewComments()
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(comments))
	}
	if len(comments[0].Replies) != 1 {
		t.Fatalf("expected 1 reply, got %d", len(comments[0].Replies))
	}
}

func TestAddReviewCommentReply_NotFound(t *testing.T) {
	s := newTestSession(t)
	_, ok := s.AddReviewCommentReply("nonexistent", "body", "author")
	if ok {
		t.Error("expected AddReviewCommentReply to return false for nonexistent comment")
	}
}

func TestUpdateReviewCommentReply(t *testing.T) {
	s := newTestSession(t)
	c := s.AddReviewComment("needs work", "reviewer")
	reply, _ := s.AddReviewCommentReply(c.ID, "initial reply", "author")
	updated, ok := s.UpdateReviewCommentReply(c.ID, reply.ID, "updated reply")
	if !ok {
		t.Fatal("UpdateReviewCommentReply failed")
	}
	if updated.Body != "updated reply" {
		t.Errorf("expected body 'updated reply', got %q", updated.Body)
	}
}

func TestUpdateReviewCommentReply_NotFound(t *testing.T) {
	s := newTestSession(t)
	c := s.AddReviewComment("needs work", "reviewer")
	_, ok := s.UpdateReviewCommentReply(c.ID, "nonexistent", "body")
	if ok {
		t.Error("expected UpdateReviewCommentReply to return false for nonexistent reply")
	}
}

func TestDeleteReviewCommentReply(t *testing.T) {
	s := newTestSession(t)
	c := s.AddReviewComment("needs work", "reviewer")
	reply, _ := s.AddReviewCommentReply(c.ID, "to delete", "author")
	if !s.DeleteReviewCommentReply(c.ID, reply.ID) {
		t.Fatal("DeleteReviewCommentReply failed")
	}
	comments := s.GetReviewComments()
	if len(comments[0].Replies) != 0 {
		t.Errorf("expected 0 replies after delete, got %d", len(comments[0].Replies))
	}
}

func TestDeleteReviewCommentReply_NotFound(t *testing.T) {
	s := newTestSession(t)
	c := s.AddReviewComment("needs work", "reviewer")
	if s.DeleteReviewCommentReply(c.ID, "nonexistent") {
		t.Error("expected DeleteReviewCommentReply to return false for nonexistent reply")
	}
}

func TestEnsureLoaded(t *testing.T) {
	dir := initTestRepo(t)

	writeFile(t, filepath.Join(dir, "lazy.go"), "package main\n\nfunc lazy() {}\n")
	gitT(t, dir, "add", "lazy.go")
	gitT(t, dir, "commit", "-m", "add lazy.go")
	gitT(t, dir, "checkout", "-b", "feature-lazy")
	writeFile(t, filepath.Join(dir, "lazy.go"), "package main\n\nfunc lazy() {\n\tfmt.Println(\"loaded\")\n}\n")
	gitT(t, dir, "add", "lazy.go")
	gitT(t, dir, "commit", "-m", "modify lazy.go")

	base := strings.TrimSpace(gitT(t, dir, "merge-base", "main", "HEAD"))

	fe := &FileEntry{
		Path:    "lazy.go",
		AbsPath: filepath.Join(dir, "lazy.go"),
		Status:  "modified",
		Lazy:    true,
	}

	if fe.Content != "" {
		t.Fatal("expected empty content before ensureLoaded")
	}
	if len(fe.DiffHunks) != 0 {
		t.Fatal("expected no diff hunks before ensureLoaded")
	}

	s := &Session{RepoRoot: dir}
	err := fe.ensureLoaded(s, dir, base, nil)
	if err != nil {
		t.Fatalf("ensureLoaded failed: %v", err)
	}

	if fe.Content == "" {
		t.Fatal("expected non-empty content after ensureLoaded")
	}
	if !strings.Contains(fe.Content, "loaded") {
		t.Fatalf("content should contain 'loaded', got: %s", fe.Content)
	}
	if len(fe.DiffHunks) == 0 {
		t.Fatal("expected diff hunks after ensureLoaded")
	}
	if fe.Lazy {
		t.Fatal("expected Lazy=false after ensureLoaded")
	}

	err = fe.ensureLoaded(s, dir, base, nil)
	if err != nil {
		t.Fatalf("second ensureLoaded should not fail: %v", err)
	}
}

func TestEnsureLoadedNotLazy(t *testing.T) {
	fe := &FileEntry{
		Path:    "eager.go",
		Content: "already loaded",
		Lazy:    false,
	}
	err := fe.ensureLoaded(&Session{}, "/tmp", "abc123", nil)
	if err != nil {
		t.Fatalf("ensureLoaded on non-lazy file should be no-op, got: %v", err)
	}
	if fe.Content != "already loaded" {
		t.Fatal("content should be unchanged for non-lazy file")
	}
}

func TestNewSessionFromGitLazyThreshold(t *testing.T) {
	// DefaultBranch is cached process-wide, while this test creates a fresh
	// repository whose branch is renamed to main after its initial commit.
	// Reset the cache so an earlier test cannot make the merge-base lookup use
	// a stale branch name and accidentally include README.md in the change set.
	vcs.ResetDefaultBranchOnceForTest()
	dir := initTestRepo(t)
	vcs.SetDefaultBranchOverride("main")
	defer func() {
		vcs.SetDefaultBranchOverride("")
		vcs.ResetDefaultBranchOnceForTest()
	}()

	gitT(t, dir, "checkout", "-b", "feature-many-files")
	for i := 0; i < 120; i++ {
		name := fmt.Sprintf("file%03d.go", i)
		writeFile(t, filepath.Join(dir, name), fmt.Sprintf("package main\n// file %d\n", i))
	}
	gitT(t, dir, "add", ".")
	gitT(t, dir, "commit", "-m", "add 120 files")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)
	// Isolate git commands from ambient config (e.g. runner-level .gitconfig,
	// credentials helpers, or external diff tools) that can leak extra files into
	// the detected change set on CI.
	t.Setenv("HOME", dir)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	s, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatalf("NewGitSession failed: %v", err)
	}

	if len(s.Files) != 120 {
		want := make(map[string]bool, 120)
		for i := 0; i < 120; i++ {
			want[fmt.Sprintf("file%03d.go", i)] = true
		}
		var unexpected []string
		for _, f := range s.Files {
			if !want[f.Path] {
				unexpected = append(unexpected, f.Path)
			}
		}
		t.Fatalf("expected 120 files, got %d; unexpected: %v", len(s.Files), unexpected)
	}

	eagerCount, lazyCount := 0, 0
	for _, f := range s.Files {
		if f.Lazy {
			lazyCount++
			if f.Content != "" {
				t.Errorf("lazy file %s should not have content loaded", f.Path)
			}
		} else {
			eagerCount++
			if f.Content == "" && f.Status != "deleted" {
				t.Errorf("eager file %s should have content", f.Path)
			}
		}
	}

	if eagerCount != lazyFileThreshold {
		t.Errorf("expected %d eager files, got %d", lazyFileThreshold, eagerCount)
	}
	if lazyCount != 120-lazyFileThreshold {
		t.Errorf("expected %d lazy files, got %d", 120-lazyFileThreshold, lazyCount)
	}
}

func TestNewSessionFromGitUnderThreshold(t *testing.T) {
	dir := initTestRepo(t)
	vcs.SetDefaultBranchOverride("")
	defer func() { vcs.SetDefaultBranchOverride("") }()

	gitT(t, dir, "checkout", "-b", "feature-few-files")
	for i := 0; i < 5; i++ {
		writeFile(t, filepath.Join(dir, fmt.Sprintf("small%d.go", i)), "package main\n")
	}
	gitT(t, dir, "add", ".")
	gitT(t, dir, "commit", "-m", "add 5 files")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	s, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatalf("NewGitSession failed: %v", err)
	}

	for _, f := range s.Files {
		if f.Lazy {
			t.Errorf("file %s should not be lazy when under threshold", f.Path)
		}
		if f.Content == "" && f.Status != "deleted" {
			t.Errorf("file %s should have content loaded", f.Path)
		}
	}
}

func TestDeletedFileHasRemovedLineHunks(t *testing.T) {
	dir := initTestRepo(t)
	vcs.SetDefaultBranchOverride("")
	defer func() { vcs.SetDefaultBranchOverride("") }()

	writeFile(t, filepath.Join(dir, "gone.txt"), "first line\nsecond line\n")
	gitT(t, dir, "add", "gone.txt")
	gitT(t, dir, "commit", "-m", "add gone.txt")
	gitT(t, dir, "checkout", "-b", "feature-delete")
	gitT(t, dir, "rm", "-q", "gone.txt")
	gitT(t, dir, "commit", "-m", "delete gone.txt")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	s, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatalf("NewGitSession failed: %v", err)
	}
	removed := func(hunks []vcs.DiffHunk) []string {
		var out []string
		for _, h := range hunks {
			for _, l := range h.Lines {
				if l.Type == "del" {
					out = append(out, l.Content)
				}
			}
		}
		return out
	}
	want := []string{"first line", "second line"}

	eager := s.fileByPathLocked("gone.txt")
	if eager == nil || eager.Status != "deleted" || eager.Lazy {
		t.Fatalf("gone.txt = %+v, want an eager deleted entry", eager)
	}
	if got := removed(eager.DiffHunks); !reflect.DeepEqual(got, want) {
		t.Errorf("eager deleted hunks = %q, want %q", got, want)
	}

	lazy := &FileEntry{Path: "gone.txt", AbsPath: filepath.Join(dir, "gone.txt"), Status: "deleted", FileType: "code", Lazy: true}
	s.Files = append(s.Files, lazy)
	if err := s.ensureFileLoaded(lazy); err != nil {
		t.Fatalf("ensureFileLoaded: %v", err)
	}
	if got := removed(lazy.DiffHunks); !reflect.DeepEqual(got, want) {
		t.Errorf("lazy deleted hunks = %q, want %q", got, want)
	}
}

func TestGetFileSnapshotLazy(t *testing.T) {
	dir := initTestRepo(t)

	gitT(t, dir, "checkout", "-b", "feature-snap")
	writeFile(t, filepath.Join(dir, "snap.go"), "package main\nfunc snap() {}\n")
	gitT(t, dir, "add", "snap.go")
	gitT(t, dir, "commit", "-m", "add snap.go")

	base := strings.TrimSpace(gitT(t, dir, "merge-base", "main", "HEAD"))

	s := &Session{
		Mode:     "git",
		BaseRef:  base,
		RepoRoot: dir,
		Files: []*FileEntry{
			{
				Path:          "snap.go",
				AbsPath:       filepath.Join(dir, "snap.go"),
				Status:        "added",
				FileType:      "code",
				Lazy:          true,
				LazyAdditions: 2,
				Comments:      []Comment{},
			},
		},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	snapshot, ok := s.GetFileSnapshot("snap.go")
	if !ok {
		t.Fatal("expected file to be found")
	}
	content, _ := snapshot["content"].(string)
	if content == "" {
		t.Fatal("expected content to be loaded on demand")
	}
	if !strings.Contains(content, "func snap") {
		t.Fatalf("unexpected content: %s", content)
	}

	diffSnap, ok := s.GetFileDiffSnapshot("snap.go", false)
	if !ok {
		t.Fatal("expected diff snapshot to be found")
	}
	hunks, _ := diffSnap["hunks"].([]vcs.DiffHunk)
	if len(hunks) == 0 {
		t.Fatal("expected diff hunks after lazy load")
	}

	info := s.GetSessionInfo()
	for _, fi := range info.Files {
		if fi.Path == "snap.go" && fi.Lazy {
			t.Error("expected Lazy=false in session info after file was loaded")
		}
	}
}

func TestDeleteComment_NotReAddedFromDisk(t *testing.T) {
	dir := t.TempDir()
	s := &Session{
		RepoRoot:    dir,
		Branch:      "main",
		BaseRef:     "abc123",
		ReviewRound: 1,

		Files: []*FileEntry{
			{Path: "main.go", Status: "modified", FileHash: "hash1", Comments: []Comment{
				{ID: "c1", StartLine: 1, EndLine: 1, Body: "delete me", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"},
			}},
		},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	s.WriteFiles()

	data, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatalf("read .hunkyard.json: %v", err)
	}
	var cj HunkyardJSON
	json.Unmarshal(data, &cj)
	if len(cj.Files["main.go"].Comments) != 1 {
		t.Fatalf("expected 1 comment on disk before delete, got %d", len(cj.Files["main.go"].Comments))
	}

	if !s.DeleteComment("main.go", "c1") {
		t.Fatal("DeleteComment failed")
	}

	quiesceSession(t, s)
	s.WriteFiles()

	data, err = os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		// If .hunkyard.json was removed (empty), that's also correct
		return
	}
	json.Unmarshal(data, &cj)
	if fileData, ok := cj.Files["main.go"]; ok {
		for _, c := range fileData.Comments {
			if c.ID == "c1" {
				t.Error("deleted comment c1 reappeared in .hunkyard.json after WriteFiles")
			}
		}
	}
}

func TestDeleteReviewComment_NotReAddedFromDisk(t *testing.T) {
	dir := t.TempDir()
	s := &Session{
		RepoRoot:    dir,
		Branch:      "main",
		ReviewRound: 1,

		Files:       []*FileEntry{},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	rc := s.AddReviewComment("delete this review comment", "")
	s.WriteFiles()

	data, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatalf("read .hunkyard.json: %v", err)
	}
	var cj HunkyardJSON
	json.Unmarshal(data, &cj)
	if len(cj.ReviewComments) != 1 {
		t.Fatalf("expected 1 review comment on disk, got %d", len(cj.ReviewComments))
	}

	if !s.DeleteReviewComment(rc.ID) {
		t.Fatal("DeleteReviewComment failed")
	}

	quiesceSession(t, s)
	s.WriteFiles()

	data, err = os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		// File removed is also acceptable
		return
	}
	json.Unmarshal(data, &cj)
	for _, c := range cj.ReviewComments {
		if c.ID == rc.ID {
			t.Error("deleted review comment reappeared in .hunkyard.json after WriteFiles")
		}
	}
}

func TestDeleteReply_NotReAddedFromDisk(t *testing.T) {
	dir := t.TempDir()
	s := &Session{
		RepoRoot:    dir,
		Branch:      "main",
		ReviewRound: 1,

		Files: []*FileEntry{
			{Path: "main.go", Status: "modified", FileHash: "hash1", Comments: []Comment{
				{
					ID: "c1", StartLine: 1, EndLine: 1, Body: "parent comment",
					CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z",
					Replies: []Reply{
						{ID: "c1-r1", Body: "delete this reply", Author: "agent", CreatedAt: "2026-01-01T00:00:01Z"},
					},
				},
			}},
		},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	s.WriteFiles()

	if !s.DeleteReply("main.go", "c1", "c1-r1") {
		t.Fatal("DeleteReply failed")
	}

	if err := s.SyncWriteFiles(); err != nil {
		t.Fatalf("SyncWriteFiles after delete: %v", err)
	}

	data, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatalf("read .hunkyard.json: %v", err)
	}
	var cj HunkyardJSON
	json.Unmarshal(data, &cj)
	for _, c := range cj.Files["main.go"].Comments {
		if c.ID == "c1" {
			for _, r := range c.Replies {
				if r.ID == "c1-r1" {
					t.Error("deleted reply c1-r1 reappeared in .hunkyard.json after WriteFiles")
				}
			}
		}
	}
}

func TestDeleteReviewCommentReply_NotReAddedFromDisk(t *testing.T) {
	dir := t.TempDir()
	s := &Session{
		RepoRoot:    dir,
		Branch:      "main",
		ReviewRound: 1,

		Files:       []*FileEntry{},
		subscribers: make(map[chan SSEEvent]struct{}),
	}
	t.Cleanup(func() { quiesceSession(t, s) })

	rc := s.AddReviewComment("parent review comment", "")
	reply, ok := s.AddReviewCommentReply(rc.ID, "delete this reply", "agent")
	if !ok {
		t.Fatal("AddReviewCommentReply failed")
	}
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatalf("initial SyncWriteFiles: %v", err)
	}

	if !s.DeleteReviewCommentReply(rc.ID, reply.ID) {
		t.Fatal("DeleteReviewCommentReply failed")
	}

	if err := s.SyncWriteFiles(); err != nil {
		t.Fatalf("SyncWriteFiles after delete: %v", err)
	}

	data, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatalf("read .hunkyard.json: %v", err)
	}
	var cj HunkyardJSON
	json.Unmarshal(data, &cj)
	for _, c := range cj.ReviewComments {
		if c.ID == rc.ID {
			for _, r := range c.Replies {
				if r.ID == reply.ID {
					t.Error("deleted review reply reappeared in .hunkyard.json after WriteFiles")
				}
			}
		}
	}
}

func TestExternalCommentStillMerged(t *testing.T) {
	dir := t.TempDir()
	s := &Session{
		RepoRoot:    dir,
		Branch:      "main",
		BaseRef:     "abc123",
		ReviewRound: 1,

		Files: []*FileEntry{
			{Path: "main.go", Status: "modified", FileHash: "hash1", Comments: []Comment{
				{ID: "c1", StartLine: 1, EndLine: 1, Body: "from browser", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"},
			}},
		},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	cj := HunkyardJSON{
		Branch: "main", BaseRef: "abc123", ReviewRound: 1,
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Status: "modified", FileHash: "hash1",
				Comments: []Comment{
					{ID: "c1", StartLine: 1, EndLine: 1, Body: "from browser", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"},
					{ID: "c2", StartLine: 10, EndLine: 10, Body: "from CLI", Author: "Claude", CreatedAt: "2026-01-01T00:00:01Z", UpdatedAt: "2026-01-01T00:00:01Z"},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(mustMkdirAll(filepath.Join(dir, ".hunkyard", "review.json")), data, 0644)

	s.WriteFiles()

	result, _ := os.ReadFile(filepath.Join(dir, ".hunkyard", "review.json"))
	var got HunkyardJSON
	json.Unmarshal(result, &got)

	if len(got.Files["main.go"].Comments) != 2 {
		t.Fatalf("expected 2 comments (browser + external), got %d", len(got.Files["main.go"].Comments))
	}

	foundExternal := false
	for _, c := range got.Files["main.go"].Comments {
		if c.ID == "c2" && c.Body == "from CLI" {
			foundExternal = true
		}
	}
	if !foundExternal {
		t.Error("external comment c2 was lost during WriteFiles — merge is broken")
	}
}

func TestSession_SetCommentResolved(t *testing.T) {
	s := newTestSession(t)
	c, _ := s.AddComment("plan.md", 1, 1, "", "needs fix", "", "")

	resolved, ok := s.SetCommentResolved("plan.md", c.ID, true)
	if !ok {
		t.Fatal("SetCommentResolved returned false")
	}
	if !resolved.Resolved {
		t.Error("expected comment to be resolved")
	}

	comments := s.GetComments("plan.md")
	if !comments[0].Resolved {
		t.Error("resolved state not persisted in GetComments")
	}

	unresolved, ok := s.SetCommentResolved("plan.md", c.ID, false)
	if !ok {
		t.Fatal("SetCommentResolved returned false on unresolve")
	}
	if unresolved.Resolved {
		t.Error("expected comment to be unresolved")
	}

	comments = s.GetComments("plan.md")
	if comments[0].Resolved {
		t.Error("unresolve not persisted in GetComments")
	}
}

func TestSession_SetCommentResolved_NotFound(t *testing.T) {
	s := newTestSession(t)
	_, ok := s.SetCommentResolved("plan.md", "c999", true)
	if ok {
		t.Error("expected false for nonexistent comment")
	}
	_, ok = s.SetCommentResolved("nonexistent.go", "c1", true)
	if ok {
		t.Error("expected false for nonexistent file")
	}
}

func TestSession_SetCommentResolved_WrongPathHint(t *testing.T) {
	s := newTestSession(t)
	s.Files = append(s.Files, &FileEntry{
		Path: "index.html",
		Comments: []Comment{{
			ID:        "web-1",
			Body:      "imported preview pin",
			DOMAnchor: &DOMAnchor{Pathname: "/preview-content", CSSSelector: "h1"},
		}},
	})
	resolved, ok := s.SetCommentResolved("/preview-content", "web-1", true)
	if !ok {
		t.Fatal("SetCommentResolved with route hint should find comment stored under index.html")
	}
	if !resolved.Resolved {
		t.Error("comment not resolved")
	}
}

func TestSession_FindCommentByID(t *testing.T) {
	s := newTestSession(t)
	c1, _ := s.AddComment("plan.md", 1, 1, "", "md comment", "", "")
	c2, _ := s.AddComment("main.go", 5, 5, "", "go comment", "", "")

	found, path, ok := s.FindCommentByID(c1.ID, "plan.md")
	if !ok {
		t.Fatal("FindCommentByID with hint returned false")
	}
	if path != "plan.md" {
		t.Errorf("path = %q, want plan.md", path)
	}
	if found.Body != "md comment" {
		t.Errorf("body = %q, want md comment", found.Body)
	}

	found2, path2, ok2 := s.FindCommentByID(c2.ID, "")
	if !ok2 {
		t.Fatal("FindCommentByID without hint returned false")
	}
	if path2 != "main.go" {
		t.Errorf("path = %q, want main.go", path2)
	}
	if found2.Body != "go comment" {
		t.Errorf("body = %q, want go comment", found2.Body)
	}

	_, _, ok3 := s.FindCommentByID("nonexistent", "")
	if ok3 {
		t.Error("expected false for nonexistent comment ID")
	}
}

func TestSession_ClearAllComments_RemovesHunkyardJSONFromFileList(t *testing.T) {
	s := newTestSession(t)

	s.mu.Lock()
	s.Files = append(s.Files, &FileEntry{
		Path:     ".hunkyard.json",
		AbsPath:  filepath.Join(s.RepoRoot, ".hunkyard.json"),
		Status:   "untracked",
		FileType: "code",
		Comments: []Comment{},
	})
	s.mu.Unlock()

	s.AddComment("plan.md", 1, 1, "", "test", "", "")
	s.AddReviewComment("review", "")

	if len(s.GetReviewComments()) != 1 {
		t.Fatal("expected 1 review comment before clear")
	}

	s.ClearAllComments()

	for _, f := range s.Files {
		if filepath.Base(f.Path) == ".hunkyard.json" {
			t.Error(".hunkyard.json should be removed from file list after ClearAllComments")
		}
	}

	if s.TotalCommentCount() != 0 {
		t.Errorf("expected 0 total comments, got %d", s.TotalCommentCount())
	}
	if len(s.GetReviewComments()) != 0 {
		t.Errorf("expected 0 review comments, got %d", len(s.GetReviewComments()))
	}

	if s.GetReviewRound() != 1 {
		t.Errorf("ReviewRound = %d, want 1 after clear", s.GetReviewRound())
	}
}

func TestSession_ClearAllComments_DeletesHunkyardJSONFromDisk(t *testing.T) {
	s := newTestSession(t)
	s.AddComment("plan.md", 1, 1, "", "test", "", "")
	quiesceSession(t, s)
	s.WriteFiles()

	if _, err := os.Stat(s.hunkyardJSONPath()); err != nil {
		t.Fatalf(".hunkyard.json should exist before clear: %v", err)
	}

	s.ClearAllComments()

	if _, err := os.Stat(s.hunkyardJSONPath()); !os.IsNotExist(err) {
		t.Error(".hunkyard.json should be deleted from disk after ClearAllComments")
	}
}

func TestSession_HandleExternalDeletion(t *testing.T) {
	s := newTestSession(t)
	s.AddComment("plan.md", 1, 1, "", "test", "", "")
	quiesceSession(t, s)
	s.WriteFiles()

	if s.TotalCommentCount() != 1 {
		t.Fatal("expected 1 comment before deletion")
	}

	os.RemoveAll(s.hunkyardJSONPath())

	deleted := s.handleExternalDeletion(s.hunkyardJSONPath())
	if !deleted {
		t.Fatal("handleExternalDeletion should return true when file was deleted")
	}

	if s.TotalCommentCount() != 0 {
		t.Errorf("expected 0 comments after external deletion, got %d", s.TotalCommentCount())
	}
}

func TestSession_HandleExternalDeletion_NoMtime(t *testing.T) {
	s := newTestSession(t)
	deleted := s.handleExternalDeletion(s.hunkyardJSONPath())
	if deleted {
		t.Error("handleExternalDeletion should return false when mtime is zero")
	}
}

func TestSession_WriteFiles_RoundTrip(t *testing.T) {
	s := newTestSession(t)
	s.AddComment("plan.md", 1, 3, "", "fix formatting", "", "reviewer")
	s.AddComment("main.go", 2, 2, "RIGHT", "handle error", "func main() {}", "agent")
	s.AddReviewComment("overall looks good", "reviewer")

	quiesceSession(t, s)
	s.WriteFiles()

	data1, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatalf("reading first write: %v", err)
	}

	quiesceSession(t, s)
	s.WriteFiles()
	data2, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatalf("reading second write: %v", err)
	}

	var cj1, cj2 HunkyardJSON
	json.Unmarshal(data1, &cj1)
	json.Unmarshal(data2, &cj2)

	if len(cj1.Files) != len(cj2.Files) {
		t.Errorf("file count mismatch: %d vs %d", len(cj1.Files), len(cj2.Files))
	}
	for path, f1 := range cj1.Files {
		f2, ok := cj2.Files[path]
		if !ok {
			t.Errorf("file %q missing in second write", path)
			continue
		}
		if len(f1.Comments) != len(f2.Comments) {
			t.Errorf("%s: comment count %d vs %d", path, len(f1.Comments), len(f2.Comments))
		}
	}
	if len(cj1.ReviewComments) != len(cj2.ReviewComments) {
		t.Errorf("review comment count %d vs %d", len(cj1.ReviewComments), len(cj2.ReviewComments))
	}
}

func TestSession_AddComment_PreservesSideAndQuote(t *testing.T) {
	s := newTestSession(t)
	c, ok := s.AddComment("main.go", 5, 10, "RIGHT", "fix this", "func main() {}", "reviewer")
	if !ok {
		t.Fatal("AddComment failed")
	}
	if c.Side != "RIGHT" {
		t.Errorf("Side = %q, want RIGHT", c.Side)
	}
	if c.Quote != "func main() {}" {
		t.Errorf("Quote = %q, want func main() {}", c.Quote)
	}
	if c.StartLine != 5 || c.EndLine != 10 {
		t.Errorf("lines = %d-%d, want 5-10", c.StartLine, c.EndLine)
	}
	if c.Scope != "line" {
		t.Errorf("Scope = %q, want line", c.Scope)
	}

	quiesceSession(t, s)
	s.WriteFiles()

	data, _ := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	var cj HunkyardJSON
	json.Unmarshal(data, &cj)

	cf := cj.Files["main.go"]
	if len(cf.Comments) != 1 {
		t.Fatalf("expected 1 comment in .hunkyard.json, got %d", len(cf.Comments))
	}
	if cf.Comments[0].Side != "RIGHT" {
		t.Errorf("persisted Side = %q, want RIGHT", cf.Comments[0].Side)
	}
	if cf.Comments[0].Quote != "func main() {}" {
		t.Errorf("persisted Quote = %q", cf.Comments[0].Quote)
	}
}

func TestSession_WriteFiles_ReviewCommentsPersisted(t *testing.T) {
	s := newTestSession(t)
	s.AddReviewComment("general note", "reviewer")

	quiesceSession(t, s)
	s.WriteFiles()

	data, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatal(err)
	}
	var cj HunkyardJSON
	json.Unmarshal(data, &cj)

	if len(cj.ReviewComments) != 1 {
		t.Fatalf("expected 1 review comment in .hunkyard.json, got %d", len(cj.ReviewComments))
	}
	if cj.ReviewComments[0].Body != "general note" {
		t.Errorf("body = %q, want general note", cj.ReviewComments[0].Body)
	}
	if cj.ReviewComments[0].Scope != "review" {
		t.Errorf("scope = %q, want review", cj.ReviewComments[0].Scope)
	}
}

func TestSession_ClearAllComments(t *testing.T) {
	s := newTestSession(t)
	s.AddComment("plan.md", 1, 1, "", "md comment", "", "")
	s.AddComment("main.go", 1, 1, "", "go comment", "", "")
	s.AddReviewComment("review comment", "")

	if s.TotalCommentCount() != 3 {
		t.Fatalf("precondition: expected 3 comments, got %d", s.TotalCommentCount())
	}

	s.ClearAllComments()

	if len(s.GetComments("plan.md")) != 0 {
		t.Error("plan.md comments should be cleared")
	}
	if len(s.GetComments("main.go")) != 0 {
		t.Error("main.go comments should be cleared")
	}
	if len(s.GetReviewComments()) != 0 {
		t.Error("review comments should be cleared")
	}
	if s.TotalCommentCount() != 0 {
		t.Errorf("TotalCommentCount = %d, want 0", s.TotalCommentCount())
	}
}

func TestSession_WriteFiles_IncludesResolvedComments(t *testing.T) {
	s := newTestSession(t)
	c, _ := s.AddComment("plan.md", 1, 1, "", "fix", "", "")
	s.SetCommentResolved("plan.md", c.ID, true)

	quiesceSession(t, s)
	s.WriteFiles()

	data, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		t.Fatal(err)
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatal(err)
	}

	comments := cj.Files["plan.md"].Comments
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment in .hunkyard.json, got %d", len(comments))
	}
	if !comments[0].Resolved {
		t.Error("resolved state should be persisted to .hunkyard.json")
	}
}

func TestLoadHunkyardJSON_OrphanedComments(t *testing.T) {
	dir := initTestRepo(t)
	branch := "main"

	writeFile(t, filepath.Join(dir, "existing.md"), "# Hello")
	s := &Session{
		Mode:     "git",
		Branch:   branch,
		RepoRoot: dir,
		Files: []*FileEntry{
			{Path: "existing.md", AbsPath: filepath.Join(dir, "existing.md"), Status: "modified", FileType: "markdown"},
		},
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	hunkyardPath := s.hunkyardJSONPath()
	cj := HunkyardJSON{
		Branch:      branch,
		ReviewRound: 1,
		Files: map[string]HunkyardJSONFile{
			"existing.md": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c_exist1", Body: "comment on existing", Scope: "line", StartLine: 1, EndLine: 1},
				},
			},
			"removed.go": {
				Status: "added",
				Comments: []Comment{
					{ID: "c_orphan1", Body: "file-level comment", Scope: "file"},
					{ID: "c_orphan2", Body: "line comment on removed file", Scope: "line", StartLine: 5, EndLine: 10},
				},
			},
		},
	}
	data, err := json.Marshal(cj)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(hunkyardPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mustMkdirAll(ReviewPathsFor(hunkyardPath).Review), data, 0o644); err != nil {
		t.Fatal(err)
	}

	s.loadHunkyardJSON()

	if len(s.Files) != 2 {
		t.Fatalf("expected 2 files, got %d", len(s.Files))
	}

	var orphaned *FileEntry
	for _, f := range s.Files {
		if f.Path == "removed.go" {
			orphaned = f
			break
		}
	}
	if orphaned == nil {
		t.Fatal("orphaned file not found in session")
	}
	if !orphaned.Orphaned {
		t.Error("expected Orphaned=true")
	}
	if orphaned.Status != "removed" {
		t.Errorf("expected status 'removed', got %q", orphaned.Status)
	}
	if orphaned.FileType != "code" {
		t.Errorf("expected file type 'code', got %q", orphaned.FileType)
	}
	if len(orphaned.Comments) != 2 {
		t.Errorf("expected 2 comments, got %d", len(orphaned.Comments))
	}

	var existing *FileEntry
	for _, f := range s.Files {
		if f.Path == "existing.md" {
			existing = f
			break
		}
	}
	if len(existing.Comments) != 1 {
		t.Errorf("expected 1 comment on existing file, got %d", len(existing.Comments))
	}
}

func TestLoadHunkyardJSON_OrphanedNoComments(t *testing.T) {
	dir := initTestRepo(t)

	s := &Session{
		Mode:     "git",
		Branch:   "main",
		RepoRoot: dir,
		Files: []*FileEntry{
			{Path: "existing.md", AbsPath: filepath.Join(dir, "existing.md"), Status: "modified", FileType: "markdown"},
		},
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	hunkyardPath := s.hunkyardJSONPath()
	cj := HunkyardJSON{
		Branch:      "main",
		ReviewRound: 1,
		Files: map[string]HunkyardJSONFile{
			"existing.md": {Status: "modified"},
			"removed.go":  {Status: "added", Comments: []Comment{}},
		},
	}
	data, _ := json.Marshal(cj)
	os.MkdirAll(filepath.Dir(hunkyardPath), 0o755)
	os.WriteFile(mustMkdirAll(ReviewPathsFor(hunkyardPath).Review), data, 0o644)

	s.loadHunkyardJSON()

	if len(s.Files) != 1 {
		t.Fatalf("expected 1 file (no phantom for empty comments), got %d", len(s.Files))
	}
}

func TestGetSessionInfo_OrphanedField(t *testing.T) {
	s := &Session{
		Mode:   "git",
		Branch: "main",
		Files: []*FileEntry{
			{Path: "real.go", Status: "modified", FileType: "code"},
			{Path: "gone.go", Status: "removed", FileType: "code", Orphaned: true,
				Comments: []Comment{{ID: "c1", Body: "orphaned", Scope: "file"}}},
		},
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	info := s.GetSessionInfo()
	if len(info.Files) != 2 {
		t.Fatalf("expected 2 files in session info, got %d", len(info.Files))
	}

	var orphanedInfo *SessionFileInfo
	for i := range info.Files {
		if info.Files[i].Path == "gone.go" {
			orphanedInfo = &info.Files[i]
			break
		}
	}
	if orphanedInfo == nil {
		t.Fatal("orphaned file not in session info")
	}
	if !orphanedInfo.Orphaned {
		t.Error("expected Orphaned=true in session info")
	}
	if orphanedInfo.Status != "removed" {
		t.Errorf("expected status 'removed', got %q", orphanedInfo.Status)
	}
	if orphanedInfo.CommentCount != 1 {
		t.Errorf("expected comment count 1, got %d", orphanedInfo.CommentCount)
	}
}

func TestAddComment_PopulatesAnchor(t *testing.T) {
	s := newTestSession(t)
	c, ok := s.AddComment("plan.md", 3, 5, "", "Rethink this", "", "")
	if !ok {
		t.Fatal("AddComment failed")
	}
	want := "## Step 1\n\nDo the thing"
	if c.Anchor != want {
		t.Errorf("Anchor = %q, want %q", c.Anchor, want)
	}
}

func TestAddComment_AnchorSingleLine(t *testing.T) {
	s := newTestSession(t)
	c, ok := s.AddComment("plan.md", 1, 1, "", "Fix title", "", "")
	if !ok {
		t.Fatal("AddComment failed")
	}
	if c.Anchor != "# Plan" {
		t.Errorf("Anchor = %q, want %q", c.Anchor, "# Plan")
	}
}

func TestAddComment_NoAnchorForFileComment(t *testing.T) {
	s := newTestSession(t)
	c, ok := s.AddFileComment("plan.md", "Overall feedback", "reviewer")
	if !ok {
		t.Fatal("AddFileComment failed")
	}
	if c.Anchor != "" {
		t.Errorf("file-level comment should not have anchor, got %q", c.Anchor)
	}
}

func TestAddComment_NoAnchorForReviewComment(t *testing.T) {
	s := newTestSession(t)
	c := s.AddReviewComment("General feedback", "reviewer")
	if c.Anchor != "" {
		t.Errorf("review-level comment should not have anchor, got %q", c.Anchor)
	}
}

func TestAddComment_OldSideAnchorFromBase(t *testing.T) {
	dir := initTestRepo(t)

	goPath := filepath.Join(dir, "main.go")
	writeFile(t, goPath, "package main\n\nfunc deleted() {\n\t// old code\n}\n")
	gitT(t, dir, "add", "main.go")
	gitT(t, dir, "commit", "-m", "add main.go")
	baseRef := gitT(t, dir, "rev-parse", "HEAD")

	gitT(t, dir, "checkout", "-b", "feat")
	writeFile(t, goPath, "package main\n\nfunc newFunc() {\n\t// new code\n}\n")
	gitT(t, dir, "add", "main.go")
	gitT(t, dir, "commit", "-m", "replace function")

	s := &Session{
		Mode:        "git",
		RepoRoot:    dir,
		BaseRef:     baseRef,
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
		Files: []*FileEntry{
			{
				Path:     "main.go",
				AbsPath:  goPath,
				Status:   "modified",
				FileType: "code",
				Content:  "package main\n\nfunc newFunc() {\n\t// new code\n}\n",
				Comments: []Comment{},
			},
		},
		roundComplete: make(chan struct{}, 1),
	}

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)
	c, ok := s.AddComment("main.go", 3, 3, "old", "Why was this removed?", "", "reviewer")
	if !ok {
		t.Fatal("AddComment failed")
	}
	if c.Anchor != "func deleted() {" {
		t.Errorf("old-side Anchor = %q, want %q", c.Anchor, "func deleted() {")
	}
}

func TestExtractAnchor(t *testing.T) {
	content := "line1\nline2\nline3\nline4\nline5"

	tests := []struct {
		name       string
		start, end int
		want       string
	}{
		{"single line", 2, 2, "line2"},
		{"range", 2, 4, "line2\nline3\nline4"},
		{"first line", 1, 1, "line1"},
		{"last line", 5, 5, "line5"},
		{"out of range", 6, 6, ""},
		{"zero start", 0, 1, ""},
		{"end beyond file", 4, 10, "line4\nline5"},
		{"empty content", 1, 1, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := content
			if tt.name == "empty content" {
				c = ""
			}
			got := extractAnchor(c, tt.start, tt.end)
			if got != tt.want {
				t.Errorf("extractAnchor(%d, %d) = %q, want %q", tt.start, tt.end, got, tt.want)
			}
		})
	}
}

func TestAdoptComments(t *testing.T) {
	reply := func(id string) Reply { return Reply{ID: id, Body: id} }
	mem := func() []Comment {
		return []Comment{{ID: "c1", Body: "one", Replies: []Reply{reply("r1")}}, {ID: "c2", Body: "two"}}
	}
	tests := []struct {
		name    string
		disk    []Comment
		changed bool
	}{
		{"same comments", mem(), false},
		{"reply added", []Comment{{ID: "c1", Body: "one", Replies: []Reply{reply("r1"), reply("r2")}}, {ID: "c2", Body: "two"}}, true},
		{"reply deleted", []Comment{{ID: "c1", Body: "one"}, {ID: "c2", Body: "two"}}, true},
		{"resolved", []Comment{{ID: "c1", Body: "one", Replies: []Reply{reply("r1")}, Resolved: true, ResolvedRound: 2}, {ID: "c2", Body: "two"}}, true},
		{"body edited", []Comment{{ID: "c1", Body: "changed", Replies: []Reply{reply("r1")}}, {ID: "c2", Body: "two"}}, true},
		{"comment deleted", []Comment{{ID: "c2", Body: "two"}}, true},
		{"comment added", append(mem(), Comment{ID: "c3", Body: "three"}), true},
		{"all deleted", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			comments := mem()
			if changed := adoptComments(&comments, tt.disk); changed != tt.changed {
				t.Errorf("changed = %v, want %v", changed, tt.changed)
			}
			if !reflect.DeepEqual(deepCopyComments(comments), deepCopyComments(tt.disk)) && len(comments)+len(tt.disk) > 0 {
				t.Errorf("comments = %+v, want %+v", comments, tt.disk)
			}
		})
	}
	t.Run("a duplicate on disk is taken once", func(t *testing.T) {
		var comments []Comment
		if !adoptComments(&comments, []Comment{{ID: "c1"}, {ID: "c1"}}) || len(comments) != 1 {
			t.Errorf("comments = %+v, want c1 once", comments)
		}
	})
	t.Run("order in memory stays", func(t *testing.T) {
		comments := mem()
		if adoptComments(&comments, []Comment{mem()[1], mem()[0]}) || comments[0].ID != "c1" {
			t.Errorf("comments were reordered: %+v", comments)
		}
	})
}

func TestCountHunkStats(t *testing.T) {
	tests := []struct {
		name          string
		hunks         []vcs.DiffHunk
		wantAdditions int
		wantDeletions int
	}{
		{
			name:          "empty hunks",
			hunks:         []vcs.DiffHunk{},
			wantAdditions: 0,
			wantDeletions: 0,
		},
		{
			name: "mixed lines",
			hunks: []vcs.DiffHunk{{
				Lines: []DiffLine{
					{Type: "add", Content: "new line"},
					{Type: "del", Content: "old line"},
					{Type: "context", Content: "unchanged"},
					{Type: "add", Content: "another new"},
				},
			}},
			wantAdditions: 2,
			wantDeletions: 1,
		},
		{
			name: "multiple hunks",
			hunks: []vcs.DiffHunk{
				{Lines: []DiffLine{
					{Type: "add", Content: "a"},
					{Type: "add", Content: "b"},
				}},
				{Lines: []DiffLine{
					{Type: "del", Content: "c"},
					{Type: "del", Content: "d"},
					{Type: "del", Content: "e"},
				}},
			},
			wantAdditions: 2,
			wantDeletions: 3,
		},
		{
			name: "context only",
			hunks: []vcs.DiffHunk{{
				Lines: []DiffLine{
					{Type: "context", Content: "line1"},
					{Type: "context", Content: "line2"},
				},
			}},
			wantAdditions: 0,
			wantDeletions: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			add, del := countHunkStats(tt.hunks)
			if add != tt.wantAdditions {
				t.Errorf("additions = %d, want %d", add, tt.wantAdditions)
			}
			if del != tt.wantDeletions {
				t.Errorf("deletions = %d, want %d", del, tt.wantDeletions)
			}
		})
	}
}

func TestClearReviewData(t *testing.T) {
	s := &Session{
		Files: []*FileEntry{
			{
				Path: "plan.md",
				Comments: []Comment{
					{ID: "c1", Body: "some comment"},
					{ID: "c2", Body: "another comment"},
				},
			},
			{
				Path:     "main.go",
				Comments: []Comment{{ID: "c3", Body: "code comment"}},
			},
		},
		reviewComments:    []Comment{{ID: "r1", Body: "review level"}},
		deletedCommentIDs: map[string]map[string]struct{}{"plan.md": {"old": {}}},
		subscribers:       make(map[chan SSEEvent]struct{}),
		roundComplete:     make(chan struct{}, 1),
	}

	result := s.clearReviewData(s.lastHunkyardJSONMtime)
	if !result {
		t.Error("clearReviewData should report that it cleared the review")
	}

	for _, f := range s.Files {
		if len(f.Comments) != 0 {
			t.Errorf("file %s should have 0 comments, got %d", f.Path, len(f.Comments))
		}
	}
	if len(s.reviewComments) != 0 {
		t.Errorf("reviewComments should be empty, got %d", len(s.reviewComments))
	}
	if s.deletedCommentIDs != nil {
		t.Error("deletedCommentIDs should be nil")
	}
}

func TestClearReviewData_ResetsReviewRound(t *testing.T) {
	s := &Session{
		Files:         []*FileEntry{{Path: "/", Comments: []Comment{{ID: "c1"}}}},
		ReviewRound:   3,
		subscribers:   make(map[chan SSEEvent]struct{}),
		roundComplete: make(chan struct{}, 1),
	}
	if !s.clearReviewData(s.lastHunkyardJSONMtime) {
		t.Fatal("clearReviewData should report that it cleared the review")
	}
	if s.ReviewRound != 1 {
		t.Errorf("ReviewRound = %d after disk wipe, want 1", s.ReviewRound)
	}
}

func TestAvailableScopes_NilVCS(t *testing.T) {
	snap, _ := readWorkingTree(nil, "", "main", wtSnapshotKey{})
	if scopes := snap.scopes; len(scopes) != 1 || scopes[0] != "all" {
		t.Errorf("expected [all] for nil vcs.VCS, got %v", scopes)
	}
}

type initialSnapshotVCS struct {
	vcs.VCS
	branch          string
	defaultBranch   string
	baseRef         string
	snapshotChanges []vcs.FileChange
	snapshotScopes  []string
	snapshotOK      bool
	snapshotErr     error
	branchChanges   []vcs.FileChange
	defaultChanges  []vcs.FileChange
	branchCalls     int
	defaultCalls    int
}

func (f *initialSnapshotVCS) CurrentBranch() string  { return f.branch }
func (f *initialSnapshotVCS) DefaultBranch() string  { return f.defaultBranch }
func (f *initialSnapshotVCS) DefaultBaseRef() string { return f.defaultBranch }
func (f *initialSnapshotVCS) MergeBase(string) (string, error) {
	return f.baseRef, nil
}
func (f *initialSnapshotVCS) InitialChangesAndScopes(string, string) ([]vcs.FileChange, []string, bool, error) {
	return f.snapshotChanges, f.snapshotScopes, f.snapshotOK, f.snapshotErr
}
func (f *initialSnapshotVCS) ChangedFilesFromBaseInDir(string, string) ([]vcs.FileChange, error) {
	f.branchCalls++
	return f.branchChanges, nil
}
func (f *initialSnapshotVCS) WorkingTreeChangesAgainstHEAD(string) ([]vcs.FileChange, error) {
	f.defaultCalls++
	return f.defaultChanges, nil
}

func TestDetectVCSChangesAndScopesUsesSnapshot(t *testing.T) {
	fake := &initialSnapshotVCS{
		branch:          "feature",
		defaultBranch:   "main",
		baseRef:         "base",
		snapshotChanges: []vcs.FileChange{{Path: "snapshot.go", Status: "modified"}},
		snapshotScopes:  []string{"all", "branch"},
		snapshotOK:      true,
	}

	branch, baseRef, resolvedBase, changes, scopes, err := detectVCSChangesAndScopes(fake, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if branch != "feature" || baseRef != "base" || resolvedBase != "main" {
		t.Fatalf("metadata = (%q, %q, %q), want (feature, base, main)", branch, baseRef, resolvedBase)
	}
	if want := []vcs.FileChange{{Path: "snapshot.go", Status: "modified"}}; !reflect.DeepEqual(changes, want) {
		t.Fatalf("changes = %#v, want %#v", changes, want)
	}
	if want := []string{"all", "branch"}; !reflect.DeepEqual(scopes, want) {
		t.Fatalf("scopes = %v, want %v", scopes, want)
	}
	if fake.branchCalls != 0 || fake.defaultCalls != 0 {
		t.Fatalf("fallback calls = (branch: %d, default: %d), want zero", fake.branchCalls, fake.defaultCalls)
	}

	_, _, _, publicChanges, err := DetectVCSChanges(fake, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(publicChanges, changes) {
		t.Fatalf("DetectVCSChanges() changes = %#v, want %#v", publicChanges, changes)
	}
}

func TestDetectVCSChangesAndScopesFallsBackWhenSnapshotUnavailable(t *testing.T) {
	tests := []struct {
		name             string
		branch           string
		defaultBranch    string
		baseRef          string
		branchChanges    []vcs.FileChange
		defaultChanges   []vcs.FileChange
		wantChanges      []vcs.FileChange
		wantBranchCalls  int
		wantDefaultCalls int
	}{
		{
			name:            "feature branch",
			branch:          "feature",
			defaultBranch:   "main",
			baseRef:         "base",
			branchChanges:   []vcs.FileChange{{Path: "branch.go", Status: "modified"}},
			wantChanges:     []vcs.FileChange{{Path: "branch.go", Status: "modified"}},
			wantBranchCalls: 1,
		},
		{
			name:             "default branch",
			branch:           "main",
			defaultBranch:    "main",
			defaultChanges:   []vcs.FileChange{{Path: "working.go", Status: "modified"}},
			wantChanges:      []vcs.FileChange{{Path: "working.go", Status: "modified"}},
			wantDefaultCalls: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &initialSnapshotVCS{
				branch:          tt.branch,
				defaultBranch:   tt.defaultBranch,
				baseRef:         tt.baseRef,
				snapshotChanges: []vcs.FileChange{{Path: "discarded.go", Status: "modified"}},
				snapshotScopes:  []string{"all", "discarded"},
				branchChanges:   tt.branchChanges,
				defaultChanges:  tt.defaultChanges,
			}

			_, _, _, changes, scopes, err := detectVCSChangesAndScopes(fake, t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(changes, tt.wantChanges) {
				t.Fatalf("changes = %#v, want %#v", changes, tt.wantChanges)
			}
			if scopes != nil {
				t.Fatalf("scopes = %v, want nil", scopes)
			}
			if fake.branchCalls != tt.wantBranchCalls || fake.defaultCalls != tt.wantDefaultCalls {
				t.Fatalf("fallback calls = (branch: %d, default: %d), want (%d, %d)", fake.branchCalls, fake.defaultCalls, tt.wantBranchCalls, tt.wantDefaultCalls)
			}
		})
	}
}

func TestDetectVCSChangesAndScopesReturnsSnapshotError(t *testing.T) {
	fake := &initialSnapshotVCS{
		branch:        "feature",
		defaultBranch: "main",
		baseRef:       "base",
		snapshotErr:   fmt.Errorf("snapshot failed"),
	}

	branch, baseRef, resolvedBase, changes, scopes, err := detectVCSChangesAndScopes(fake, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "detecting changes: snapshot failed") {
		t.Fatalf("error = %v, want wrapped snapshot error", err)
	}
	if branch != "" || baseRef != "" || resolvedBase != "" || changes != nil || scopes != nil {
		t.Fatalf("results = (%q, %q, %q, %#v, %v), want zero values", branch, baseRef, resolvedBase, changes, scopes)
	}
	if fake.branchCalls != 0 || fake.defaultCalls != 0 {
		t.Fatalf("fallback calls = (branch: %d, default: %d), want zero", fake.branchCalls, fake.defaultCalls)
	}
}

func TestDetectVCSChangesAndScopesReturnsNoChangedFiles(t *testing.T) {
	fake := &initialSnapshotVCS{
		branch:        "main",
		defaultBranch: "main",
		snapshotOK:    true,
	}

	_, _, _, _, _, err := detectVCSChangesAndScopes(fake, t.TempDir(), nil)
	if !errors.Is(err, ErrNoChangedFiles) {
		t.Fatalf("error = %v, want ErrNoChangedFiles", err)
	}
}

func TestSeedAvailableScopes(t *testing.T) {
	s := &Session{}
	want := []string{"all", "branch", "unstaged"}
	s.seedSnapshotScopes(nil, "", "base", want)
	want[1] = "mutated"

	got := s.snapshotScopes(context.Background(), nil, "", "base", false)
	wantCached := []string{"all", "branch", "unstaged"}
	if !reflect.DeepEqual(got, wantCached) {
		t.Fatalf("cachedAvailableScopes() = %v, want %v", got, wantCached)
	}
}

func TestNewGitSessionReusesInitialScopesThenRefreshes(t *testing.T) {
	dir := initTestRepo(t)
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })

	writeFile(t, filepath.Join(dir, "staged.go"), "package staged\n")
	gitT(t, dir, "add", "staged.go")
	s, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if scopes := s.GetSessionInfo().AvailableScopes; !slices.Contains(scopes, "staged") {
		t.Fatalf("initial scopes = %v, want staged from startup snapshot", scopes)
	}

	// A commit moves HEAD, which is part of the snapshot key.
	previous := keyProbeReuse
	keyProbeReuse = 0
	t.Cleanup(func() { keyProbeReuse = previous })
	gitT(t, dir, "commit", "-m", "commit staged file")
	if scopes := s.GetSessionInfo().AvailableScopes; slices.Contains(scopes, "staged") {
		t.Fatalf("refreshed scopes = %v, staged should reflect current Git state", scopes)
	}
}

func TestAvailableScopes_EmptyBaseRef(t *testing.T) {
	dir := initTestRepo(t)
	writeFile(t, filepath.Join(dir, "staged.go"), "package main")
	gitT(t, dir, "add", "staged.go")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	snap, err := readWorkingTree(&vcs.GitVCS{}, dir, "", wtSnapshotKey{})
	if err != nil {
		t.Fatal(err)
	}
	scopes := snap.scopes
	for _, s := range scopes {
		if s == "branch" {
			t.Error("branch scope should not appear with empty baseRef")
		}
	}
	if scopes[0] != "all" {
		t.Errorf("first scope should be 'all', got %q", scopes[0])
	}
}

func TestGetSessionInfoScoped_EmptyScope(t *testing.T) {
	s := newTestSession(t)
	s.Mode = "files"

	info := s.GetSessionInfoScoped(context.Background(), "", "")
	if info.Mode != "files" {
		t.Errorf("mode = %q, want files", info.Mode)
	}
	if len(info.Files) == 0 {
		t.Error("expected at least one file in session info")
	}
}

func TestGetSessionInfoScoped_AllScope(t *testing.T) {
	s := newTestSession(t)
	s.Mode = "files"

	info := s.GetSessionInfoScoped(context.Background(), "all", "")
	if info.Mode != "files" {
		t.Errorf("mode = %q, want files", info.Mode)
	}
}

func TestGetSessionInfoScoped_PlanMode(t *testing.T) {
	s := &Session{
		Mode:        "plan",
		PlanDir:     "/tmp/test-plan",
		RepoRoot:    t.TempDir(),
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
		Files: []*FileEntry{
			{Path: "plan.md", FileType: "markdown", Content: "# Plan", Comments: []Comment{}},
		},
	}

	info := s.GetSessionInfoScoped(context.Background(), "branch", "")
	if info.Mode != "plan" {
		t.Errorf("mode = %q, want plan", info.Mode)
	}
}

func TestGetSessionInfoScoped_GitScopeNoVCS(t *testing.T) {
	s := &Session{
		Mode:        "git",
		RepoRoot:    t.TempDir(),
		Branch:      "feature",
		BaseRef:     "main",
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
		Files:       []*FileEntry{},
	}

	info := s.GetSessionInfoScoped(context.Background(), "branch", "")
	if len(info.Files) != 0 {
		t.Errorf("expected 0 files without vcs.VCS, got %d", len(info.Files))
	}
	if info.Mode != "git" {
		t.Errorf("mode = %q, want git", info.Mode)
	}
}

func TestShutdown(t *testing.T) {
	s := &Session{
		subscribers: make(map[chan SSEEvent]struct{}),
	}
	ch := s.Subscribe()
	defer s.Unsubscribe(ch)

	s.Shutdown()

	select {
	case event := <-ch:
		if event.Type != "server-shutdown" {
			t.Errorf("event type = %q, want server-shutdown", event.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("no shutdown event received")
	}
}

func TestBrowserConnectDisconnect(t *testing.T) {
	s := &Session{
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	if s.HasBrowserClients() {
		t.Error("initially should have no browser clients")
	}

	s.BrowserConnect()
	if !s.HasBrowserClients() {
		t.Error("after connect, should have browser clients")
	}

	s.BrowserDisconnect()
	if s.HasBrowserClients() {
		t.Error("after disconnect, should have no browser clients")
	}

	s.BrowserDisconnect()
	if s.HasBrowserClients() {
		t.Error("double disconnect should still show no clients")
	}
}

func TestComputeScopedDiffHunks_UntrackedFile(t *testing.T) {
	hunks := computeScopedDiffHunks("test.go", "unstaged", "", "untracked", "", "package main\n", "", "", nil, false)
	if len(hunks) == 0 {
		t.Error("expected hunks for untracked file")
	}
}

func TestComputeScopedDiffHunks_AddedFileAllScope(t *testing.T) {
	hunks := computeScopedDiffHunks("test.go", "all", "", "added", "", "package main\n", "", "", nil, false)
	if len(hunks) == 0 {
		t.Error("expected hunks for added file with all scope")
	}
}

func TestComputeScopedDiffHunks_AddedFileUnstagedScope(t *testing.T) {
	hunks := computeScopedDiffHunks("test.go", "unstaged", "", "added", "", "package main\n", "", "", nil, false)
	if hunks != nil {
		t.Error("expected nil hunks for added file with unstaged scope and no vcs.VCS")
	}
}

func TestComputeScopedDiffHunks_NilVCS(t *testing.T) {
	hunks := computeScopedDiffHunks("test.go", "branch", "", "modified", "", "package main\n", "main", "/tmp", nil, false)
	if hunks != nil {
		t.Error("expected nil hunks with no vcs.VCS")
	}
}

func TestComputeScopedDiffHunks_CommitRangeRename(t *testing.T) {
	dir := initTestRepo(t)
	commitAt(t, dir, "old.go", "package x\n", "add old")
	base := gitT(t, dir, "rev-parse", "HEAD")
	gitT(t, dir, "mv", "old.go", "new.go")
	gitT(t, dir, "commit", "-m", "rename")
	head := gitT(t, dir, "rev-parse", "HEAD")
	commit := base + ".." + head

	hunks := computeScopedDiffHunks("new.go", "branch", commit, "renamed", "old.go", "package x\n", "", dir, &vcs.GitVCS{}, false)
	if len(hunks) != 0 {
		t.Fatalf("rename-only diff with oldPath: got %d hunks, want 0", len(hunks))
	}
	wrong := computeScopedDiffHunks("new.go", "branch", commit, "renamed", "", "package x\n", "", dir, &vcs.GitVCS{}, false)
	if len(wrong) == 0 {
		t.Fatal("without oldPath, expected spurious add hunks for rename")
	}
}

func TestGetFileDiffSnapshotScoped_CommitRangeRename(t *testing.T) {
	dir := initTestRepo(t)
	commitAt(t, dir, "old.go", "package x\n", "add old")
	base := gitT(t, dir, "rev-parse", "HEAD")
	gitT(t, dir, "mv", "old.go", "new.go")
	gitT(t, dir, "commit", "-m", "rename")
	head := gitT(t, dir, "rev-parse", "HEAD")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	s := &Session{
		Mode:        "git",
		RepoRoot:    dir,
		BaseRef:     "main",
		VCS:         &vcs.GitVCS{},
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
		Files:       []*FileEntry{},
	}

	result, ok := s.GetFileDiffSnapshotScoped("new.go", "branch", base+".."+head, false)
	if !ok {
		t.Fatal("expected snapshot")
	}
	hunks, _ := result["hunks"].([]DiffHunk)
	if len(hunks) != 0 {
		t.Fatalf("rename-only diff: got %d hunks, want 0", len(hunks))
	}
}

func TestGetFileDiffSnapshotScoped_RangeFocus_IgnoresBranchScope(t *testing.T) {
	dir := initTestRepo(t)
	base := gitT(t, dir, "rev-parse", "HEAD")
	commitAt(t, dir, "changed.go", "line1\nline2\nline3\n", "add file")
	head := gitT(t, dir, "rev-parse", "HEAD")

	s := &Session{
		Mode:     "git",
		RepoRoot: dir,
		BaseRef:  base,
		VCS:      &vcs.GitVCS{},
		Focus: Focus{
			Kind:    FocusRange,
			BaseSHA: base,
			HeadSHA: head,
		},
		Files: []*FileEntry{{
			Path:      "changed.go",
			Status:    "added",
			Content:   "line1\nline2\nline3\n",
			DiffHunks: vcs.FileDiffUnifiedNewFile("line1\nline2\nline3\n"),
		}},
		subscribers: make(map[chan SSEEvent]struct{}),
	}

	result, ok := s.GetFileDiffSnapshotScoped("changed.go", "branch", "", false)
	if !ok {
		t.Fatal("expected snapshot")
	}
	hunks, _ := result["hunks"].([]DiffHunk)
	if len(hunks) == 0 {
		t.Fatal("range focus with scope=branch must return preloaded range hunks, not empty working-tree diff")
	}
}

func TestGetFileDiffSnapshotScoped_CommitRangeRename_PreloadedFile(t *testing.T) {
	dir := initTestRepo(t)
	commitAt(t, dir, "old.go", "package x\n", "add old")
	base := gitT(t, dir, "rev-parse", "HEAD")
	gitT(t, dir, "mv", "old.go", "new.go")
	gitT(t, dir, "commit", "-m", "rename")
	head := gitT(t, dir, "rev-parse", "HEAD")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	s := &Session{
		Mode:        "git",
		RepoRoot:    dir,
		BaseRef:     "main",
		VCS:         &vcs.GitVCS{},
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
		Files: []*FileEntry{{
			Path:    "new.go",
			Status:  "modified",
			Content: "package x\n",
		}},
	}

	result, ok := s.GetFileDiffSnapshotScoped("new.go", "branch", base+".."+head, false)
	if !ok {
		t.Fatal("expected snapshot")
	}
	hunks, _ := result["hunks"].([]DiffHunk)
	if len(hunks) != 0 {
		t.Fatalf("preloaded file without OldPath: got %d hunks, want 0 for rename-only", len(hunks))
	}
}

func TestScopedHunks_NilVCS(t *testing.T) {
	fc := vcs.FileChange{Path: "test.go", Status: "modified"}
	hunks := scopedHunks(fc, "branch", "", "main", "/tmp", nil, false)
	if hunks != nil {
		t.Error("expected nil hunks with nil vcs.VCS")
	}
}

func TestScopedHunks_AddedFile(t *testing.T) {
	dir := initTestRepo(t)
	writeFile(t, filepath.Join(dir, "new.go"), "package main\n\nfunc main() {}\n")
	gitT(t, dir, "add", "new.go")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	fc := vcs.FileChange{Path: "new.go", Status: "added"}
	hunks := scopedHunks(fc, "branch", "", "main", dir, &vcs.GitVCS{}, false)
	if len(hunks) == 0 {
		t.Error("expected hunks for added file showing full content")
	}
}

func TestScopedHunks_UntrackedFile(t *testing.T) {
	dir := initTestRepo(t)
	writeFile(t, filepath.Join(dir, "untracked.go"), "package main\n")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	fc := vcs.FileChange{Path: "untracked.go", Status: "untracked"}
	hunks := scopedHunks(fc, "all", "", "", dir, &vcs.GitVCS{}, false)
	if len(hunks) == 0 {
		t.Error("expected hunks for untracked file")
	}
}

func TestGetSessionInfoScoped_GitBranchScope(t *testing.T) {
	dir := initTestRepo(t)
	gitT(t, dir, "checkout", "-b", "feature")
	writeFile(t, filepath.Join(dir, "new.go"), "package main\n\nfunc main() {}\n")
	gitT(t, dir, "add", "new.go")
	gitT(t, dir, "commit", "-m", "add new file")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	s := &Session{
		Mode:        "git",
		RepoRoot:    dir,
		Branch:      "feature",
		BaseRef:     "main",
		VCS:         &vcs.GitVCS{},
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
		Files:       []*FileEntry{},
	}

	info := s.GetSessionInfoScoped(context.Background(), "branch", "")
	if info.Mode != "git" {
		t.Errorf("mode = %q, want git", info.Mode)
	}
	if len(info.Files) == 0 {
		t.Error("expected files in branch scope")
	}
	found := false
	for _, f := range info.Files {
		if f.Path == "new.go" {
			found = true
			if f.Status != "added" {
				t.Errorf("new.go status = %q, want added", f.Status)
			}
		}
	}
	if !found {
		t.Error("expected new.go in branch scope files")
	}
}

func TestGetSessionInfoScoped_CommitScope(t *testing.T) {
	dir := initTestRepo(t)
	gitT(t, dir, "checkout", "-b", "feature")
	writeFile(t, filepath.Join(dir, "new.go"), "package main\n\nfunc main() {}\n")
	gitT(t, dir, "add", "new.go")
	gitT(t, dir, "commit", "-m", "add new file")

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	sha := gitT(t, dir, "rev-parse", "HEAD")

	s := &Session{
		Mode:        "git",
		RepoRoot:    dir,
		Branch:      "feature",
		BaseRef:     "main",
		VCS:         &vcs.GitVCS{},
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
		Files:       []*FileEntry{},
	}

	info := s.GetSessionInfoScoped(context.Background(), "", sha)
	if len(info.Files) == 0 {
		t.Error("expected files when scoped to specific commit")
	}
}

func TestSession_GetCommits_RangeMode(t *testing.T) {
	dir := initTestRepo(t)
	baseRef := gitT(t, dir, "rev-parse", "HEAD")

	gitT(t, dir, "checkout", "-b", "feature/get-commits-range")
	writeFile(t, filepath.Join(dir, "a.go"), "package main\n\nfunc A() {}\n")
	gitT(t, dir, "add", "a.go")
	gitT(t, dir, "commit", "-m", "A")

	writeFile(t, filepath.Join(dir, "b.go"), "package main\n\nfunc B() {}\n")
	gitT(t, dir, "add", "b.go")
	gitT(t, dir, "commit", "-m", "B")
	gitT(t, dir, "clean", "-fd")
	shaB := gitT(t, dir, "rev-parse", "HEAD")

	writeFile(t, filepath.Join(dir, "c.go"), "package main\n\nfunc C() {}\n")
	gitT(t, dir, "add", "c.go")
	gitT(t, dir, "commit", "-m", "C")

	s := &Session{
		Mode:        "git",
		RepoRoot:    dir,
		BaseRef:     baseRef,
		VCS:         &vcs.GitVCS{},
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
		Focus: Focus{
			Kind:    FocusRange,
			BaseSHA: baseRef,
			HeadSHA: shaB,
		},
	}

	commits := s.GetCommits()
	if len(commits) != 2 {
		t.Fatalf("GetCommits() = %d commits, want 2 (B, A); got %+v", len(commits), commits)
	}
	for _, c := range commits {
		if c.Message == "C" {
			t.Errorf("GetCommits() unexpectedly included commit C (past focus head)")
		}
	}
	if commits[0].Message != "B" || commits[1].Message != "A" {
		t.Errorf("messages = [%q, %q], want [B, A]", commits[0].Message, commits[1].Message)
	}
	compareCommits := s.GetCompareCommits()
	if len(compareCommits) != 2 || compareCommits[0].Message != "B" || compareCommits[1].Message != "A" {
		t.Errorf("GetCompareCommits() escaped the focused range: %+v", compareCommits)
	}
}

func TestSession_GetCommits_WorkingTreeMode(t *testing.T) {
	dir := initTestRepo(t)
	baseRef := gitT(t, dir, "rev-parse", "HEAD")

	gitT(t, dir, "checkout", "-b", "feature/get-commits-wt")
	writeFile(t, filepath.Join(dir, "a.go"), "package main\n\nfunc A() {}\n")
	gitT(t, dir, "add", "a.go")
	gitT(t, dir, "commit", "-m", "A")

	writeFile(t, filepath.Join(dir, "b.go"), "package main\n\nfunc B() {}\n")
	gitT(t, dir, "add", "b.go")
	gitT(t, dir, "commit", "-m", "B")
	gitT(t, dir, "clean", "-fd")

	s := &Session{
		Mode:           "git",
		RepoRoot:       dir,
		BaseRef:        baseRef,
		compareBaseRef: baseRef,
		VCS:            &vcs.GitVCS{},
		ReviewRound:    1,
		subscribers:    make(map[chan SSEEvent]struct{}),
		Focus:          Focus{Kind: FocusWorkingTree, BaseRef: baseRef},
	}

	commits := s.GetCommits()
	if len(commits) != 2 {
		t.Fatalf("GetCommits() = %d commits, want 2 (B, A); got %+v", len(commits), commits)
	}
	if commits[0].Message != "B" || commits[1].Message != "A" {
		t.Errorf("messages = [%q, %q], want [B, A]", commits[0].Message, commits[1].Message)
	}

	s.BaseRef = commits[1].SHA
	compareCommits := s.GetCompareCommits()
	if len(compareCommits) != 2 || compareCommits[0].Message != "B" || compareCommits[1].Message != "A" {
		t.Errorf("GetCompareCommits() lost branch choices after changing base: %+v", compareCommits)
	}
	commits = s.GetCommits()
	if len(commits) != 1 || commits[0].Message != "B" {
		t.Errorf("GetCommits() no longer follows the active comparison base: %+v", commits)
	}
}

func TestSession_GetCommits_WorkingTreeMode_WithDirtyTreeAddsVirtualTop(t *testing.T) {
	dir := initTestRepo(t)
	baseRef := gitT(t, dir, "rev-parse", "HEAD")

	gitT(t, dir, "checkout", "-b", "feature/get-commits-wt-virtual")
	writeFile(t, filepath.Join(dir, "a.go"), "package main\n\nfunc A() {}\n")
	gitT(t, dir, "add", "a.go")
	gitT(t, dir, "commit", "-m", "A")

	writeFile(t, filepath.Join(dir, "b.go"), "package main\n\nfunc B() {}\n")
	gitT(t, dir, "add", "b.go")
	gitT(t, dir, "commit", "-m", "B")

	writeFile(t, filepath.Join(dir, "b.go"), "package main\n\nfunc B() {}\n\nfunc Dirty() {}\n")

	s := &Session{
		Mode:        "git",
		RepoRoot:    dir,
		BaseRef:     baseRef,
		VCS:         &vcs.GitVCS{},
		ReviewRound: 1,
		subscribers: make(map[chan SSEEvent]struct{}),
		Focus:       Focus{Kind: FocusWorkingTree, BaseRef: baseRef},
	}

	commits := s.GetCommits()
	if len(commits) != 3 {
		t.Fatalf("GetCommits() = %d commits, want 3 (virtual, B, A); got %+v", len(commits), commits)
	}
	if !commits[0].Virtual {
		t.Fatalf("expected first entry to be virtual, got %+v", commits[0])
	}
	if commits[0].Message != "Working changes" {
		t.Errorf("virtual message = %q, want %q", commits[0].Message, "Working changes")
	}
	if commits[1].Message != "B" || commits[2].Message != "A" {
		t.Errorf("messages = [%q, %q], want [B, A] after virtual top", commits[1].Message, commits[2].Message)
	}
	compareCommits := s.GetCompareCommits()
	if len(compareCommits) != 2 || compareCommits[0].Virtual || compareCommits[1].Virtual {
		t.Errorf("GetCompareCommits() should offer only committed branch choices: %+v", compareCommits)
	}
}

func TestSession_GetSessionInfoScoped_VirtualWorkingCommitOnlyShowsUncommitted(t *testing.T) {
	dir := initTestRepo(t)
	baseRef := gitT(t, dir, "rev-parse", "HEAD")

	gitT(t, dir, "checkout", "-b", "feature/virtual-working-scope")
	writeFile(t, filepath.Join(dir, "committed.go"), "package main\n\nfunc Committed() {}\n")
	gitT(t, dir, "add", "committed.go")
	gitT(t, dir, "commit", "-m", "add committed file")

	writeFile(t, filepath.Join(dir, "committed.go"), "package main\n\nfunc Committed() {}\n\nfunc Dirty() {}\n")
	writeFile(t, filepath.Join(dir, "untracked.go"), "package main\n\nfunc Untracked() {}\n")

	s := &Session{
		Mode:           "git",
		RepoRoot:       dir,
		BaseRef:        baseRef,
		BaseBranchName: "main",
		VCS:            &vcs.GitVCS{},
		ReviewRound:    1,
		subscribers:    make(map[chan SSEEvent]struct{}),
		Focus:          Focus{Kind: FocusWorkingTree, BaseRef: baseRef},
	}

	info := s.GetSessionInfoScoped(context.Background(), "", virtualWorkingTreeCommitSHA)
	paths := map[string]bool{}
	for _, f := range info.Files {
		paths[f.Path] = true
	}
	if !paths["committed.go"] {
		t.Fatalf("expected committed.go (dirty working copy) in virtual scope; got %+v", info.Files)
	}
	if !paths["untracked.go"] {
		t.Fatalf("expected untracked.go in virtual scope; got %+v", info.Files)
	}
	if len(info.Files) != 2 {
		t.Fatalf("expected exactly 2 working-tree files in virtual scope, got %d (%+v)", len(info.Files), info.Files)
	}
}

func TestFileIgnored(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		pat  string
		rel  string
		want bool
	}{
		{"*.log", "foo.log", true},
		{"*.log", "foo.go", false},
		{"vendor/", "vendor/pkg.go", true},
		{"foo.go", "foo.go", true},
		{"sub/foo.go", "sub/foo.go", true},
		{"sub/foo.go", "other/foo.go", false},
	}
	for _, c := range cases {
		full := filepath.Join(root, filepath.FromSlash(c.rel))
		got := fileIgnored(full, root, []string{c.pat})
		if got != c.want {
			t.Errorf("fileIgnored(%q, %q): got %v, want %v", c.rel, c.pat, got, c.want)
		}
	}
}

func TestDirIgnored(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		pat  string
		rel  string
		want bool
	}{
		{"vendor/", "vendor", true},
		{"vendor/", "other", false},
		{"node_modules/", "node_modules", true},
		{"node_modules", "node_modules", false},
		{"sub/vendor/", "sub/vendor", true},
	}
	for _, c := range cases {
		full := filepath.Join(root, filepath.FromSlash(c.rel))
		got := dirIgnored(full, root, []string{c.pat})
		if got != c.want {
			t.Errorf("dirIgnored(%q, %q): got %v, want %v", c.rel, c.pat, got, c.want)
		}
	}
}

func TestSession_GeneratedFlowsThrough(t *testing.T) {
	dir := initTestRepo(t)
	origDir, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { os.Chdir(origDir) })

	writeFile(t, filepath.Join(dir, ".gitattributes"), "*.pb.go linguist-generated\n")
	writeFile(t, filepath.Join(dir, "api.pb.go"), "package main\n")
	writeFile(t, filepath.Join(dir, "handwritten.go"), "package main\n")
	gitT(t, dir, "add", ".")
	gitT(t, dir, "commit", "-m", "fixture")

	session, err := NewSessionFromFiles(
		[]string{"api.pb.go", "handwritten.go"},
		nil,
	)
	if err != nil {
		t.Fatalf("NewSessionFromFiles: %v", err)
	}

	info := session.GetSessionInfo()
	infoByPath := map[string]SessionFileInfo{}
	for _, fi := range info.Files {
		infoByPath[filepath.Base(fi.Path)] = fi
	}
	if !infoByPath["api.pb.go"].Generated {
		t.Fatalf("SessionFileInfo for api.pb.go should be Generated")
	}
	if infoByPath["handwritten.go"].Generated {
		t.Fatalf("SessionFileInfo for handwritten.go should not be Generated")
	}
}

func TestDOMAnchor_JSONRoundTrip(t *testing.T) {
	anchor := &DOMAnchor{
		Pathname:       "/dashboard",
		CSSSelector:    "#main > :nth-of-type(2) > h2",
		TagChain:       []string{"MAIN", "SECTION", "H2"},
		AccessibleName: "Overview",
		Role:           "heading",
		Landmark:       "main",
		OuterHTML:      "<h2>Overview</h2>",
		ViewportWidth:  1280,
		ViewportHeight: 800,
	}
	c := Comment{
		ID:        "c_test01",
		StartLine: 0,
		EndLine:   0,
		Body:      "pin body",
		DOMAnchor: anchor,
		CreatedAt: "2026-05-06T00:00:00Z",
		UpdatedAt: "2026-05-06T00:00:00Z",
	}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"dom_anchor"`) {
		t.Fatalf("missing dom_anchor key in JSON: %s", data)
	}
	var got Comment
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.DOMAnchor == nil {
		t.Fatal("DOMAnchor is nil after unmarshal")
	}
	if got.DOMAnchor.Pathname != "/dashboard" {
		t.Errorf("Pathname = %q, want /dashboard", got.DOMAnchor.Pathname)
	}
	if got.DOMAnchor.CSSSelector != "#main > :nth-of-type(2) > h2" {
		t.Errorf("CSSSelector = %q", got.DOMAnchor.CSSSelector)
	}
	if len(got.DOMAnchor.TagChain) != 3 || got.DOMAnchor.TagChain[0] != "MAIN" {
		t.Errorf("TagChain = %v", got.DOMAnchor.TagChain)
	}
	if got.DOMAnchor.ViewportWidth != 1280 {
		t.Errorf("ViewportWidth = %d, want 1280", got.DOMAnchor.ViewportWidth)
	}
}

func TestDOMAnchor_NilOmitted(t *testing.T) {
	c := Comment{
		ID:        "c_code01",
		StartLine: 10,
		EndLine:   10,
		Body:      "code comment",
		CreatedAt: "2026-05-06T00:00:00Z",
		UpdatedAt: "2026-05-06T00:00:00Z",
	}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(data), "dom_anchor") {
		t.Fatalf("dom_anchor key must be absent when nil, got: %s", data)
	}
}

func TestComment_LegacyFileNoLiveFields(t *testing.T) {
	raw := `{"id":"c_old","start_line":5,"end_line":5,"body":"old","created_at":"2025-01-01T00:00:00Z","updated_at":"2025-01-01T00:00:00Z"}`
	var c Comment
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if c.DOMAnchor != nil {
		t.Errorf("DOMAnchor should be nil for legacy comment, got %+v", c.DOMAnchor)
	}
}

func TestHunkyardJSON_LiveFields_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	hunkyardPath := filepath.Join(dir, "test-review")
	cj := HunkyardJSON{
		ReviewType:  "live",
		Origin:      "http://localhost:3000",
		ReviewRound: 1,
		Files:       map[string]HunkyardJSONFile{},
	}
	if err := saveHunkyardJSONToDisk(hunkyardPath, cj); err != nil {
		t.Fatalf("saveHunkyardJSONToDisk: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(hunkyardPath, "review.json"))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(data), `"review_type"`) {
		t.Errorf("review_type missing in persisted file: %s", data)
	}
	if !strings.Contains(string(data), `"origin"`) {
		t.Errorf("origin missing in persisted file: %s", data)
	}
	var loaded HunkyardJSON
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if loaded.ReviewType != "live" {
		t.Errorf("ReviewType = %q, want live", loaded.ReviewType)
	}
	if loaded.Origin != "http://localhost:3000" {
		t.Errorf("Origin = %q, want http://localhost:3000", loaded.Origin)
	}
}

func TestHunkyardJSON_LegacyNoReviewType(t *testing.T) {
	raw := `{"branch":"main","review_round":1,"files":{}}`
	var cj HunkyardJSON
	if err := json.Unmarshal([]byte(raw), &cj); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if cj.ReviewType != "" {
		t.Errorf("ReviewType = %q, want empty for legacy file", cj.ReviewType)
	}
	if cj.Origin != "" {
		t.Errorf("Origin = %q, want empty for legacy file", cj.Origin)
	}
}

func TestComment_DriftedOnRound_RoundTrip(t *testing.T) {
	in := Comment{
		ID:             "c1",
		Body:           "hi",
		Drifted:        true,
		DriftedOnRound: 3,
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !bytes.Contains(b, []byte(`"drifted_on_round":3`)) {
		t.Fatalf("DriftedOnRound not in JSON: %s", b)
	}
	if !bytes.Contains(b, []byte(`"drifted":true`)) {
		t.Fatalf("Drifted dropped when DriftedOnRound set: %s", b)
	}
	var out Comment
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out.DriftedOnRound != 3 {
		t.Fatalf("got %d want 3", out.DriftedOnRound)
	}
}

func TestComment_DriftedOnRound_OmitWhenZero(t *testing.T) {
	in := Comment{ID: "p1", Body: "hi"}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if bytes.Contains(b, []byte("drifted_on_round")) {
		t.Fatalf("zero value should be omitted: %s", b)
	}
}

func TestLegacyStoryReviewRestoresCommentsAndSnapshots(t *testing.T) {
	s := newTestSession(t)
	s.Mode = "files"
	s.ReviewDir = filepath.Join(t.TempDir(), "review")
	paths := ReviewPathsFor(s.ReviewDir)
	if err := os.MkdirAll(s.ReviewDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.Review, `{
		"review_round": 2,
		"review_comments": [{"id": "r_1", "body": "Review note"}],
		"files": {
			"plan.md": {
				"status": "added",
				"file_hash": "sha256:test1",
				"comments": [{"id": "c_1", "body": "Line note", "start_line": 1, "end_line": 1}]
			}
		},
		"story": {"version": 1, "chapters": []}
	}`)
	writeFile(t, paths.Snapshots, `{"round_snapshots":{"plan.md":{"1":{"content":"Original plan"}}}}`)

	s.loadHunkyardJSON()
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}

	rewritten, err := readHunkyardJSONFromDisk(s.ReviewDir)
	if err != nil {
		t.Fatal(err)
	}
	comments := rewritten.Files["plan.md"].Comments
	if len(comments) != 1 || comments[0].Body != "Line note" {
		t.Fatalf("line comments = %+v", comments)
	}
	if len(rewritten.ReviewComments) != 1 || rewritten.ReviewComments[0].Body != "Review note" {
		t.Fatalf("review comments = %+v", rewritten.ReviewComments)
	}
	if rewritten.ReviewRound != 2 || s.RoundSnapshots["plan.md"][1].Content != "Original plan" {
		t.Fatalf("review round = %d, snapshots = %+v", rewritten.ReviewRound, s.RoundSnapshots)
	}
	snapshots, err := loadSnapshotsFromDisk(paths.Snapshots)
	if err != nil || snapshots.RoundSnapshots["plan.md"][1].Content != "Original plan" {
		t.Fatalf("snapshots on disk = %+v, error = %v", snapshots, err)
	}
	encoded, err := os.ReadFile(paths.Review)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte(`"story":`)) {
		t.Fatalf("rewrite retained retired Story data: %s", encoded)
	}
}
