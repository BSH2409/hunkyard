package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/BSH2409/hunkyard/internal/session"
)

type pinTargetEdit struct {
	ExpectedIDs     []string            `json:"expected_ids"`
	ExpectedAnchors []session.DOMAnchor `json:"expected_anchors"`
	Targets         []session.PinTarget `json:"targets"`
}

func (s *Server) handleEditPinTargets(w http.ResponseWriter, r *http.Request, path, id string) {
	if r.Method != http.MethodPut {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	var edit pinTargetEdit
	if err := json.NewDecoder(r.Body).Decode(&edit); err != nil || edit.ExpectedIDs == nil || edit.Targets == nil {
		http.Error(w, "Expected target IDs and a target list", http.StatusBadRequest)
		return
	}

	sess := s.session.Load()
	old, _, found := sess.FindCommentByID(id, path)
	if !found || old.DOMAnchor == nil {
		http.Error(w, "Pin not found", http.StatusNotFound)
		return
	}
	const conflict = "Another edit changed this thread’s targets. Reopen Edit targets to refresh them."
	if !session.MatchPinTargetIDs(old.AdditionalTargets, edit.ExpectedIDs) ||
		(edit.ExpectedAnchors != nil && !session.PinTargetAnchorsMatch(old.AdditionalTargets, edit.ExpectedAnchors)) {
		http.Error(w, conflict, http.StatusConflict)
		return
	}
	targets, err := s.preparePinTargets(path, old, edit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	pin, ok := sess.UpdatePinTargets(path, id, old.DOMAnchor, edit.ExpectedIDs, edit.ExpectedAnchors, targets)
	if !ok {
		http.Error(w, conflict, http.StatusConflict)
		return
	}

	s.removeUnusedTargetScreenshots(old.AdditionalTargets, pin.AdditionalTargets)
	sess.Notify(SSEEvent{Type: "comments-changed"})
	writeJSON(w, pin)
}

func (s *Server) removeUnusedTargetScreenshots(before, after []session.PinTarget) {
	keptFiles := make(map[string]bool, len(after))
	for _, target := range after {
		if target.Screenshot != nil {
			keptFiles[target.Screenshot.File] = true
		}
	}
	for _, target := range before {
		if target.Screenshot != nil && !keptFiles[target.Screenshot.File] {
			s.removeAttachment(target.Screenshot.File)
		}
	}
}

func (s *Server) preparePinTargets(path string, pin session.Comment, edit pinTargetEdit) ([]session.PinTarget, error) {
	targets := edit.Targets
	if len(targets) > 7 {
		return nil, errors.New("a pin can have at most eight targets")
	}
	retained := make(map[string]session.PinTarget, len(pin.AdditionalTargets))
	for _, target := range pin.AdditionalTargets {
		retained[target.ID] = target
	}
	for i, target := range targets {
		if target.ID == "" {
			continue
		}
		saved, ok := retained[target.ID]
		if !ok {
			return nil, errors.New("unknown or repeated saved target")
		}
		delete(retained, target.ID)
		switch {
		case target.DOMAnchor.CSSSelector == "":
			targets[i] = saved
		case edit.ExpectedAnchors == nil:
			return nil, errors.New("expected anchors are required to replace a target")
		case session.SamePinTarget(&target.DOMAnchor, &saved.DOMAnchor):
			return nil, errors.New("choose a different element to re-anchor the target")
		}
	}
	if err := s.validateAdditionalPinTargets(path, pin.DOMAnchor, targets); err != nil {
		return nil, err
	}
	return targets, nil
}
