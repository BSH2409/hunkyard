package server

import (
	"net/http"

	"github.com/BSH2409/hunkyard/internal/session"
)

func (s *Server) handleSearchData(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	const maxFiles = 16
	paths := r.URL.Query()["path"]
	comparison := fileComparisonFromRequest(r)
	if len(paths) == 0 || len(paths) > maxFiles || !session.ValidCommitSelection(comparison.commit) {
		http.Error(w, "invalid search batch", http.StatusBadRequest)
		return
	}
	type searchFile struct {
		Content string `json:"content"`
		Hunks   any    `json:"hunks"`
	}
	sess := s.session.Load()
	sess.LoadFilesWithOneDiff(paths)
	byPath := make(map[string]searchFile, len(paths))
	for _, path := range paths {
		if r.Context().Err() != nil {
			return
		}
		if path == "" {
			continue
		}
		fileDiff, ok := s.fileDiffForComparison(sess, path, comparison)
		if !ok {
			continue
		}
		content, scoped := fileDiff["content"].(string)
		if !scoped {
			snapshot, found := currentFileSnapshot(sess, path)
			if !found && comparison.commit == "" {
				continue
			}
			content, _ = snapshot["content"].(string)
		}
		byPath[path] = searchFile{Content: content, Hunks: fileDiff["hunks"]}
	}
	writeJSON(w, byPath)
}
