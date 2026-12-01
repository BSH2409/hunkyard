package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/BSH2409/hunkyard/internal/session"
)

type pinTargetEdit struct {
	ExpectedIDs []string            `json:"expected_ids"`
	Targets     []session.PinTarget `json:"targets"`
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
	if !session.MatchPinTargetIDs(old.AdditionalTargets, edit.ExpectedIDs) {
		http.Error(w, conflict, http.StatusConflict)
		return
	}
	targets, err := s.preparePinTargets(path, old, edit.Targets)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	pin, ok := sess.UpdatePinTargets(path, id, old.DOMAnchor, edit.ExpectedIDs, targets)
	if !ok {
		http.Error(w, conflict, http.StatusConflict)
		return
	}

	kept := make(map[string]bool, len(pin.AdditionalTargets))
	for _, target := range pin.AdditionalTargets {
		kept[target.ID] = true
	}
	for _, target := range old.AdditionalTargets {
		if !kept[target.ID] && target.Screenshot != nil {
			s.removeAttachment(target.Screenshot.File)
		}
	}
	sess.Notify(SSEEvent{Type: "comments-changed"})
	writeJSON(w, pin)
}

func (s *Server) preparePinTargets(path string, pin session.Comment, targets []session.PinTarget) ([]session.PinTarget, error) {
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
		targets[i] = saved
	}
	if err := s.validateAdditionalPinTargets(path, pin.DOMAnchor, targets); err != nil {
		return nil, err
	}
	return targets, nil
}
