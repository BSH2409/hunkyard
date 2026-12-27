package server

import "net/http"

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
