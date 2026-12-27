package feedback

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
	"github.com/BSH2409/hunkyard/internal/strictjson"
)

type Store struct {
	root                       string
	beforePreferenceCheckpoint func() error
}
type publication struct {
	RequestID string `json:"request_id"`
	InputHash string `json:"input_hash"`
	Batch     Batch  `json:"batch"`
	Acked     bool   `json:"acked"`
	// Seen maps every comment the reviewer had open at publication, delivered
	// or not, to its delivery state, so the next publication can tell a
	// changed or reopened comment from one the agent already has.
	Seen map[string]string `json:"seen"`
}
type journal struct {
	Version      int                             `json:"version"`
	Publications []publication                   `json:"publications"`
	Preferences  map[string]preferenceCheckpoint `json:"preferences,omitempty"`
}

func Open(reviewDir string) (*Store, error) {
	if reviewDir == "" {
		return nil, fmt.Errorf("missing review directory")
	}
	root := filepath.Join(reviewDir, "feedback")
	if err := privateDirectory(root); err != nil {
		return nil, err
	}
	return &Store{root: root}, nil
}

func (s *Store) withJournal(use func(*journal) error) error {
	return withLock(filepath.Join(s.root, ".lock"), func() error {
		state, err := s.read()
		if err != nil {
			return err
		}
		return use(&state)
	})
}

func (s *Store) transaction(update func(*journal) error) error {
	return s.withJournal(func(state *journal) error {
		before, _ := json.Marshal(state)
		if err := update(state); err != nil {
			return err
		}
		after, err := json.Marshal(state)
		if err != nil {
			return err
		}
		if reflect.DeepEqual(before, after) {
			return nil
		}
		if len(after) > 64<<20 {
			return fmt.Errorf("feedback journal exceeds limit")
		}
		return atomicfile.ReplaceDurably(filepath.Join(s.root, "state.json"), after, 0600)
	})
}

//nolint:gocyclo // Journal validation and publication preserve one atomic state boundary.
func (s *Store) read() (journal, error) {
	state := journal{Version: 1, Publications: []publication{}}
	name := filepath.Join(s.root, "state.json")
	info, err := os.Lstat(name)
	if os.IsNotExist(err) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return state, fmt.Errorf("invalid feedback journal")
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return state, err
	}
	if strictjson.Decode(data, &state) != nil || state.Version != 1 {
		return state, fmt.Errorf("invalid feedback journal")
	}
	requests, ids := map[string]bool{}, map[string]bool{}
	for _, p := range state.Publications {
		batch := p.Batch
		id := batch.ID
		batch.ID = ""
		if validateBatch(batch) != nil || p.RequestID == "" || p.InputHash == "" || requests[p.RequestID] || ids[id] || id != "batch_"+digest(struct {
			RequestID string
			Batch     Batch
		}{p.RequestID, batch}) {
			return state, fmt.Errorf("invalid feedback publication")
		}
		requests[p.RequestID] = true
		ids[id] = true
	}
	expected := map[string]Comment{}
	for _, p := range state.Publications {
		for _, c := range p.Batch.Comments {
			expected[checkpointKey(p.Batch.ID, c)] = c
		}
	}
	for key, checkpoint := range state.Preferences {
		c, exists := expected[key]
		if !exists || checkpoint.Outcome.CommentID != c.ID || checkpoint.Outcome.Revision != c.Revision || !snapshotIDPattern.MatchString("snapshot_"+checkpoint.DecisionHash) || (!completedPreference(checkpoint.Outcome.Status) && checkpoint.Outcome.Status != "failed") {
			return state, fmt.Errorf("invalid preference checkpoint")
		}
	}
	return state, nil
}

//nolint:gocyclo // Journal validation and publication preserve one atomic state boundary.
func (s *Store) Publish(requestID string, batch Batch) (Batch, error) {
	if requestID == "" || len(requestID) > 128 {
		return Batch{}, fmt.Errorf("invalid publication request identity")
	}
	if err := validateBatch(batch); err != nil {
		return Batch{}, err
	}
	if batch.ID != "" || len(batch.PublishedSkills) != 0 {
		return Batch{}, fmt.Errorf("publication identity is assigned locally")
	}
	for _, c := range batch.Comments {
		if c.Revision != 0 {
			return Batch{}, fmt.Errorf("comment revisions are assigned locally")
		}
	}
	catalog, err := s.Skills()
	if err != nil {
		return Batch{}, err
	}
	selected, err := ValidateSelection(catalog, batch.SkillIDs)
	if err != nil {
		return Batch{}, err
	}
	batch.SkillIDs = []string{}
	for _, ref := range selected {
		batch.SkillIDs = append(batch.SkillIDs, ref.ID)
	}
	batch.PublishedSkills = selected
	inputHash := digest(batch)
	var published Batch
	err = s.transaction(func(state *journal) error {
		for _, p := range state.Publications {
			if p.RequestID == requestID {
				if p.InputHash != inputHash {
					return fmt.Errorf("publication request was already used for different feedback")
				}
				published = p.Batch
				return nil
			}
		}
		latest := map[string]Comment{}
		for _, p := range state.Publications {
			for _, c := range p.Batch.Comments {
				latest[c.ID] = c
			}
		}
		var lastSeen map[string]string
		if n := len(state.Publications); n > 0 {
			lastSeen = state.Publications[n-1].Seen
		}
		seen := map[string]string{}
		comments := []Comment{}
		for _, c := range batch.Comments {
			previous, exists := latest[c.ID]
			seen[c.ID] = deliveryHash(c)
			if exists && revisionHash(previous) == revisionHash(c) {
				c.Revision = previous.Revision
			} else {
				c.Revision = previous.Revision + 1
			}
			if exists && c.ID != SummaryCommentID && !stateChanged(previous, c, lastSeen) {
				continue
			}
			comments = append(comments, c)
		}
		batch.Comments = comments
		batch.ID = "batch_" + digest(struct {
			RequestID string
			Batch     Batch
		}{requestID, batch})
		state.Publications = append(state.Publications, publication{RequestID: requestID, InputHash: inputHash, Batch: batch, Seen: seen})
		published = batch
		return nil
	})
	return published, err
}

func (s *Store) Pending() ([]Batch, error) {
	batches := []Batch{}
	err := s.withJournal(func(state *journal) error {
		for _, p := range state.Publications {
			if !p.Acked {
				batches = append(batches, p.Batch)
			}
		}
		return nil
	})
	return batches, err
}

func (s *Store) Ack(batchID string) error {
	if !batchIDPattern.MatchString(batchID) {
		return fmt.Errorf("invalid batch identity")
	}
	return s.transaction(func(state *journal) error {
		for i := range state.Publications {
			if state.Publications[i].Batch.ID == batchID {
				for _, c := range humanComments(state.Publications[i].Batch.Comments) {
					if !revisionClassified(state, c) {
						return fmt.Errorf("classify every human revision with feedback learn before acknowledging")
					}
				}
				state.Publications[i].Acked = true
				return nil
			}
		}
		return fmt.Errorf("feedback batch not found")
	})
}

// revisionClassified reports whether c's revision was classified in any
// batch: a comment delivered again for a state change keeps its revision, and
// its earlier classification stands.
func revisionClassified(state *journal, c Comment) bool {
	for _, p := range state.Publications {
		if completedPreference(state.Preferences[checkpointKey(p.Batch.ID, c)].Outcome.Status) {
			return true
		}
	}
	return false
}

// ReferencesAttachment reports whether a published batch points the agent
// at the attachment file: published batches are immutable, so the file
// must outlive edits to the pin until the review is cleaned up.
func (s *Store) ReferencesAttachment(file string) (bool, error) {
	suffix := "/api/attachments/" + file
	found := false
	err := s.withJournal(func(state *journal) error {
		for _, p := range state.Publications {
			for _, c := range p.Batch.Comments {
				if c.Pin != nil && c.Pin.referencesAttachment(suffix) {
					found = true
					return nil
				}
			}
		}
		return nil
	})
	return found, err
}

func (p PinContext) referencesAttachment(suffix string) bool {
	if p.Screenshot != nil && strings.HasSuffix(p.Screenshot.URL, suffix) {
		return true
	}
	for _, capture := range p.Captures {
		if strings.HasSuffix(capture.OriginalURL, suffix) || strings.HasSuffix(capture.CurrentURL, suffix) {
			return true
		}
	}
	for _, target := range p.AdditionalTargets {
		if target.referencesAttachment(suffix) {
			return true
		}
	}
	return false
}

// WasPublished reports whether requestID already has a publication, so the
// next Publish with it is a retry.
func (s *Store) WasPublished(requestID string) (bool, error) {
	published := false
	err := s.withJournal(func(state *journal) error {
		published = slices.ContainsFunc(state.Publications, func(p publication) bool { return p.RequestID == requestID })
		return nil
	})
	return published, err
}

func (s *Store) HasPublications() (bool, error) {
	published := false
	err := s.withJournal(func(state *journal) error { published = len(state.Publications) > 0; return nil })
	return published, err
}

// LatestDisposition returns the disposition of the most recent publication
// ("approve", "comment" or "request_changes"), or "" before the first one,
// and how many publications are still unacknowledged.
func (s *Store) LatestDisposition() (disposition string, pending int, err error) {
	err = s.withJournal(func(state *journal) error {
		if n := len(state.Publications); n > 0 {
			disposition = state.Publications[n-1].Batch.Disposition
		}
		for _, p := range state.Publications {
			if !p.Acked {
				pending++
			}
		}
		return nil
	})
	return disposition, pending, err
}

// LatestSnapshotID returns the snapshot of the most recent publication, or ""
// before the first one.
func (s *Store) LatestSnapshotID() (string, error) {
	id := ""
	err := s.withJournal(func(state *journal) error {
		if n := len(state.Publications); n > 0 {
			id = state.Publications[n-1].Batch.SnapshotID
		}
		return nil
	})
	return id, err
}
