package server

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/BSH2409/hunkyard/internal/diff"
	"github.com/BSH2409/hunkyard/internal/session"
)

// Published snapshots contain whole file contents, which only match the unpinned All comparison.
func sincePublishedComparisonSupported(sess *Session, scope, commit string) bool {
	sess.RLock()
	defer sess.RUnlock()
	return (scope == "" || scope == "all") && commit == "" && sess.Focus.Kind != FocusRange
}

type publishedBaseline struct {
	id       string
	contents map[string]string
}

func (s *Server) serveSinceDiff(w http.ResponseWriter, sess *Session, path string) bool {
	baseline := s.latestPublishedBaseline()
	if baseline == nil {
		return false
	}
	current, found := sess.GetFileSnapshot(path)
	if !found {
		return false
	}
	content, _ := current["content"].(string)
	previous := baseline[path]
	writeJSON(w, map[string]any{"hunks": sincePublishedHunks(previous, content), "previous_content": previous, "since": "published"})
	return true
}

func (s *Server) latestPublishedBaseline() map[string]string {
	s.publishedBaselineMu.Lock()
	defer s.publishedBaselineMu.Unlock()

	store, err := s.feedbackStore()
	if err != nil {
		return nil
	}
	id, err := store.LatestSnapshotID()
	if err != nil || id == "" {
		return nil
	}
	if id == s.publishedBaseline.id {
		return s.publishedBaseline.contents
	}
	s.publishedBaseline = publishedBaseline{}
	dir := s.reviewPath
	if dir == "" {
		dir = filepath.Dir(s.session.Load().HunkyardJSONPath())
	}
	snapshot, err := session.LoadReviewSnapshot(dir, id)
	if err != nil {
		return nil
	}
	contents := make(map[string]string, len(snapshot.Files))
	for _, file := range snapshot.Files {
		contents[file.Path] = string(file.Content)
	}
	s.publishedBaseline = publishedBaseline{id: id, contents: contents}
	return contents
}

func sincePublishedHunks(previous, current string) []diff.DiffHunk {
	// Ignore the empty final element SplitLines creates after a trailing newline.
	hunks := diff.DiffEntriesToHunks(diff.ComputeLineDiff(strings.TrimSuffix(previous, "\n"), strings.TrimSuffix(current, "\n")))
	if hunks == nil {
		hunks = []diff.DiffHunk{}
	}
	return hunks
}
