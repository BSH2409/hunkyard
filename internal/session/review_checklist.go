package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxReviewChecklistItems = 100
	maxChecklistIDRunes     = 64
	maxChecklistTitleRunes  = 200
	maxChecklistNoteRunes   = 1000
	maxChecklistRouteBytes  = 2048
)

var (
	ErrNotLiveReview        = errors.New("checklists are only available in live reviews")
	ErrChecklistPersistence = errors.New("could not persist review checklist")
	checklistIDRE           = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)
)

// ReviewChecklistItem is one agent-authored location to inspect in a live review.
type ReviewChecklistItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Note  string `json:"note,omitempty"`
	Route string `json:"route"`
}

// ValidateReviewChecklist validates a complete replacement. A non-nil empty
// slice explicitly clears the checklist; nil is reserved for an omitted body.
func ValidateReviewChecklist(items []ReviewChecklistItem) error {
	if items == nil {
		return errors.New("checklist must be a JSON array")
	}
	if len(items) > maxReviewChecklistItems {
		return fmt.Errorf("checklist cannot contain more than %d items", maxReviewChecklistItems)
	}
	seen := make(map[string]struct{}, len(items))
	for i, item := range items {
		if !validChecklistID(item.ID) {
			return fmt.Errorf("item %d has an invalid id", i+1)
		}
		if _, exists := seen[item.ID]; exists {
			return fmt.Errorf("duplicate checklist id %q", item.ID)
		}
		seen[item.ID] = struct{}{}
		if !plainChecklistText(item.Title, maxChecklistTitleRunes) || strings.TrimSpace(item.Title) == "" {
			return fmt.Errorf("item %q has an invalid title", item.ID)
		}
		if item.Note != "" && !plainChecklistText(item.Note, maxChecklistNoteRunes) {
			return fmt.Errorf("item %q has an invalid note", item.ID)
		}
		if !validChecklistRoute(item.Route) {
			return fmt.Errorf("item %q has an invalid route", item.ID)
		}
	}
	return nil
}

func plainChecklistText(value string, maxRunes int) bool {
	if utf8.RuneCountInString(value) > maxRunes {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validChecklistRoute(route string) bool {
	if len(route) > maxChecklistRouteBytes || !strings.HasPrefix(route, "/") || strings.HasPrefix(route, "//") || strings.Contains(route, "\\") || containsControlOrSpace(route) || strings.ContainsRune(route, '\uFEFF') {
		return false
	}
	decoded, err := url.PathUnescape(route)
	if err != nil || containsControl(decoded) || strings.Contains(decoded, "\\") {
		return false
	}
	parsed, err := url.Parse(route)
	return err == nil && !parsed.IsAbs() && parsed.Host == "" && strings.HasPrefix(parsed.Path, "/") &&
		!containsControl(parsed.Path+parsed.RawQuery+parsed.Fragment) && !strings.Contains(parsed.Path, "\\")
}

func validChecklistID(id string) bool {
	return utf8.RuneCountInString(id) <= maxChecklistIDRunes && checklistIDRE.MatchString(id)
}

func containsControlOrSpace(value string) bool {
	return strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

func containsControl(value string) bool {
	return strings.ContainsFunc(value, unicode.IsControl)
}

// ReplaceReviewChecklist replaces the list atomically and persists it with the
// review state. Sending the same list twice is a no-op, including SSE delivery.
func (s *Session) ReplaceReviewChecklist(items []ReviewChecklistItem) error {
	if err := ValidateReviewChecklist(items); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	// Resolve a deleted review file before applying the new owner-authored
	// state. Otherwise writeFilesErr's deletion check could erase this update.
	if path := s.hunkyardJSONPath(); path != "" {
		s.handleExternalDeletion(path)
	}

	s.mu.Lock()
	if s.ReviewType != "live" {
		s.mu.Unlock()
		return ErrNotLiveReview
	}
	if slices.Equal(s.reviewChecklist, items) {
		s.mu.Unlock()
		return nil
	}
	previous := slices.Clone(s.reviewChecklist)
	s.reviewChecklist = slices.Clone(items)
	s.mu.Unlock()
	if err := s.writeFilesErr(); err != nil {
		s.mu.Lock()
		s.reviewChecklist = previous
		s.mu.Unlock()
		return fmt.Errorf("%w: %v", ErrChecklistPersistence, err)
	}
	s.mu.Lock()
	needsRewrite := !slices.Equal(s.reviewChecklist, items)
	if needsRewrite {
		// The review file may have been removed after the preflight check.
		// handleExternalDeletion can clear session state inside writeFilesErr;
		// restore this explicit owner update and write it into the fresh review.
		s.reviewChecklist = slices.Clone(items)
	}
	s.mu.Unlock()
	if needsRewrite {
		if err := s.writeFilesErr(); err != nil {
			s.mu.Lock()
			s.reviewChecklist = previous
			s.mu.Unlock()
			return fmt.Errorf("%w: %v", ErrChecklistPersistence, err)
		}
		s.mu.RLock()
		persisted := slices.Equal(s.reviewChecklist, items)
		s.mu.RUnlock()
		if !persisted {
			return fmt.Errorf("%w: checklist changed during persistence", ErrChecklistPersistence)
		}
	}
	s.notify(SSEEvent{Type: "review-checklist-changed"})
	return nil
}

// ReviewChecklistForPublication returns one consistent snapshot for a live
// review's publication request. The revision changes with any checklist field
// or ordering change and is opaque to clients.
func (s *Session) ReviewChecklistForPublication() ([]ReviewChecklistItem, int, string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.ReviewType != "live" {
		return nil, s.ReviewRound, "", false
	}
	items := slices.Clone(s.reviewChecklist)
	return items, s.ReviewRound, reviewChecklistRevision(items), true
}

func reviewChecklistRevision(items []ReviewChecklistItem) string {
	if len(items) == 0 {
		return ""
	}
	data, _ := json.Marshal(items)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
