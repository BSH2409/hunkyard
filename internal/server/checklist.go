package server

import (
	"errors"
	"io"
	"net/http"

	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/strictjson"
)

const maxChecklistBodyBytes = 128 << 10

func (s *Server) handleFeedbackChecklist(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.reviewMu.Lock()
	defer s.reviewMu.Unlock()
	r.Body = http.MaxBytesReader(w, r.Body, maxChecklistBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Invalid checklist JSON array", http.StatusBadRequest)
		return
	}
	var items []session.ReviewChecklistItem
	if err := strictjson.Decode(body, &items); err != nil {
		http.Error(w, "Invalid checklist JSON array", http.StatusBadRequest)
		return
	}
	sess := s.session.Load()
	if err := sess.ReplaceReviewChecklist(items); err != nil {
		if errors.Is(err, session.ErrNotLiveReview) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if errors.Is(err, session.ErrChecklistPersistence) {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"updated": true})
}
