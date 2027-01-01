package reviewrequests

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/webhook"
)

type State string

const (
	Idle    State = "idle"
	Queued  State = "queued"
	Running State = "running"
)

// Record is everything about one pull request. However often somebody asks, it
// holds at most one run that waits and one that runs.
type Record struct {
	Repository string `json:"repository"`
	Number     int    `json:"number"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	Author     string `json:"author"`
	Head       string `json:"head"`
	State      State  `json:"state"`
	Account    string `json:"account"` // the last one that was asked

	Waiting []Request `json:"waiting,omitempty"` // the next run answers them
	Next    []Request `json:"next,omitempty"`    // arrived during a run
	SeenIDs []string  `json:"seen_ids,omitempty"`

	HandledHead  string `json:"handled_head,omitempty"`  // the commit of the last finished run
	RepeatedHead string `json:"repeated_head,omitempty"` // the commit "nothing changed" was told for

	Tries       int         `json:"tries,omitempty"`
	Pushes      int         `json:"pushes,omitempty"` // how often new commits arrived during a review
	NotBefore   time.Time   `json:"not_before,omitzero"`
	IsLimitTold bool        `json:"is_limit_told,omitempty"`
	ReviewedAt  []time.Time `json:"reviewed_at,omitempty"`

	// Unsent goes first, so that a chat that is down never repeats a review.
	Unsent       []webhook.Message `json:"unsent,omitempty"`
	Findings     []Finding         `json:"findings,omitempty"`
	PostedReview string            `json:"posted_review,omitempty"`
	// Posting is the review that is on its way to GitHub, with Findings. It stays
	// when GitHub gives no answer, because the review can have arrived.
	Posting      *Posting  `json:"posting,omitempty"`
	LastActivity time.Time `json:"last_activity"`
}

type Posting struct {
	Account string `json:"account"`
	Head    string `json:"head"`
	Mark    string `json:"mark"` // tells it from other reviews of the same commit
}

func (r *Record) add(request Request, now time.Time) {
	if slices.Contains(r.SeenIDs, request.ID) {
		return
	}
	r.SeenIDs = append(r.SeenIDs, request.ID)
	r.Title, r.URL, r.Author, r.Head, r.Account = request.Title, request.URL, request.Author, request.Head, request.Account
	r.LastActivity = now
	switch {
	case r.State == Running:
		r.Next = append(r.Next, request)
	case r.Head != r.HandledHead || r.Head != r.RepeatedHead || request.isOwn():
		r.Waiting = append(r.Waiting, request)
		r.State = Queued
	}
}

func (r *Record) start() { r.State = Running }

// finish ends a run that handled head. Requests that arrived meanwhile get another
// run only when they are about newer commits.
func (r *Record) finish(head string, now time.Time) {
	if head == r.HandledHead {
		r.RepeatedHead = head
	}
	r.HandledHead = head
	r.Posting = nil
	r.Waiting = slices.DeleteFunc(r.Next, func(request Request) bool { return request.Head == head })
	r.Next = nil
	r.State = Idle
	if len(r.Waiting) > 0 {
		r.State = Queued
	}
	r.Tries, r.Pushes, r.NotBefore, r.IsLimitTold = 0, 0, time.Time{}, false
	r.LastActivity = now
}

// dismiss ends a run without an answer, so the next request gets a review.
func (r *Record) dismiss(now time.Time) {
	r.Waiting, r.Next, r.State, r.Posting = nil, nil, Idle, nil
	r.Tries, r.Pushes, r.NotBefore, r.IsLimitTold = 0, 0, time.Time{}, false
	r.LastActivity = now
}

func (r *Record) retry(notBefore time.Time) {
	r.Waiting = append(r.Waiting, r.Next...)
	r.Next = nil
	r.State, r.NotBefore = Queued, notBefore
}

type store struct{ home string }

func folderIn(home string) string { return filepath.Join(home, ".hunkyard", "review-requests") }

func clonesFolder(home string) string { return filepath.Join(folderIn(home), "clones") }

func checkoutsFolder(home string) string { return filepath.Join(folderIn(home), "checkouts") }

func pullsFolder(home string) string { return filepath.Join(folderIn(home), "pulls") }

func (s store) file(repository string, number int) string {
	return filepath.Join(pullsFolder(s.home), fmt.Sprintf("%s__%d.json", strings.ReplaceAll(repository, "/", "__"), number))
}

func (s store) lock() (func(), error) {
	return config.LockFile(filepath.Join(s.home, ".hunkyard", "locks", "review-requests-records.lock"))
}

func (s store) update(repository string, number int, change func(*Record)) error {
	if !repositoryName.MatchString(repository) {
		return fmt.Errorf("%q is not a repository on GitHub", repository)
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	path := s.file(repository, number)
	record, err := readRecord(path)
	if err != nil {
		return err
	}
	record.Repository, record.Number = repository, number
	if record.State == "" {
		record.State = Idle
	}
	change(&record)
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return atomicfile.Replace(path, data, 0o600)
}

// readRecord sets a damaged file aside, so that one pull request never stops the
// others.
func readRecord(path string) (Record, error) {
	data, err := atomicfile.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, nil
	}
	if err != nil {
		return Record{}, err
	}
	var record Record
	if json.Unmarshal(data, &record) != nil {
		return Record{}, os.Rename(path, path+".damaged")
	}
	return record, nil
}

func (s store) all() ([]Record, error) {
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	paths, err := filepath.Glob(filepath.Join(pullsFolder(s.home), "*.json"))
	if err != nil {
		return nil, err
	}
	var records []Record
	for _, path := range paths {
		record, err := readRecord(path)
		if err != nil {
			return nil, err
		}
		if record.Repository != "" {
			records = append(records, record)
		}
	}
	return records, nil
}

// due returns the records with something to review or to send, the longest waiting
// first.
func (s store) due(now time.Time) ([]Record, error) {
	records, err := s.all()
	if err != nil {
		return nil, err
	}
	records = slices.DeleteFunc(records, func(record Record) bool {
		return len(record.Unsent) == 0 && (record.State == Idle || now.Before(record.NotBefore))
	})
	slices.SortStableFunc(records, func(a, b Record) int { return a.askedAt().Compare(b.askedAt()) })
	return records, nil
}

func (r *Record) askedAt() time.Time {
	if len(r.Waiting) == 0 {
		return r.LastActivity
	}
	return r.first().At
}

// first is the earliest request, whose account does the review.
func (r *Record) first() Request {
	return slices.MinFunc(r.Waiting, func(a, b Request) int { return a.At.Compare(b.At) })
}
