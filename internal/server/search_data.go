package server

import (
	"net/http"

	"github.com/BSH2409/hunkyard/internal/session"
)

type fileComparison struct {
	scope, commit                    string
	ignoreWhitespace, sincePublished bool
}

func fileComparisonFromRequest(r *http.Request) fileComparison {
	query := r.URL.Query()
	return fileComparison{
		scope: query.Get("scope"), commit: query.Get("commit"),
		ignoreWhitespace: query.Get("w") == "1", sincePublished: query.Get("since") == "published",
	}
}

func currentFileSnapshot(sess *Session, path string) (map[string]any, bool) {
	if snapshot, ok := sess.GetFileSnapshot(path); ok {
		return snapshot, true
	}
	// Scoped comparisons can include files outside the current session list.
	return sess.GetFileSnapshotFromDisk(path)
}

func (s *Server) fileDiffForComparison(sess *Session, path string, comparison fileComparison) (map[string]any, bool) {
	sinceSupported := comparison.sincePublished && sincePublishedComparisonSupported(sess, comparison.scope, comparison.commit)
	if sinceSupported {
		if published := s.diffSincePublication(sess, path); published != nil {
			return published, true
		}
	}
	fullDiff, ok := sess.GetFileDiffSnapshotScoped(path, comparison.scope, comparison.commit, comparison.ignoreWhitespace)
	if ok && comparison.sincePublished {
		fullDiff["since_unavailable"] = true
		if !sinceSupported {
			fullDiff["since_unavailable_reason"] = "unsupported_comparison"
		}
	}
	return fullDiff, ok
}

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
