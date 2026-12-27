package session

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestValidateReviewChecklist(t *testing.T) {
	valid := []ReviewChecklistItem{{ID: "payment-step", Title: "Check payment", Note: "Use a declined card", Route: "/?state=declined#form"}}
	cases := []struct {
		name  string
		items []ReviewChecklistItem
		want  bool
	}{
		{"valid route", valid, true},
		{"encoded space", []ReviewChecklistItem{{ID: "a", Title: "A", Route: "/spaces/My%20Project#details"}}, true},
		{"empty clears", []ReviewChecklistItem{}, true},
		{"nil is not a clear", nil, false},
		{"duplicate id", []ReviewChecklistItem{{ID: "same", Title: "One", Route: "/one"}, {ID: "same", Title: "Two", Route: "/two"}}, false},
		{"missing route", []ReviewChecklistItem{{ID: "a", Title: "A"}}, false},
		{"absolute route", []ReviewChecklistItem{{ID: "a", Title: "A", Route: "https://example.com/"}}, false},
		{"scheme relative route", []ReviewChecklistItem{{ID: "a", Title: "A", Route: "//example.com/"}}, false},
		{"backslash route", []ReviewChecklistItem{{ID: "a", Title: "A", Route: `/\\example.com/`}}, false},
		{"malformed escape", []ReviewChecklistItem{{ID: "a", Title: "A", Route: "/bad%zz"}}, false},
		{"malformed query escape", []ReviewChecklistItem{{ID: "a", Title: "A", Route: "/?view=%zz"}}, false},
		{"control in title", []ReviewChecklistItem{{ID: "a", Title: "A\nB"}}, false},
		{"blank title", []ReviewChecklistItem{{ID: "a", Title: "  "}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateReviewChecklist(tc.items)
			if (err == nil) != tc.want {
				t.Fatalf("ValidateReviewChecklist() error = %v, want valid=%v", err, tc.want)
			}
		})
	}
}

func TestReplaceReviewChecklistPersistsAndNotifiesOnce(t *testing.T) {
	reviewDir := t.TempDir()
	s := &Session{ReviewType: "live", ReviewRound: 1, ReviewDir: reviewDir, subscribers: make(map[chan SSEEvent]struct{})}
	t.Cleanup(s.QuiesceForTest)
	events := s.Subscribe()
	t.Cleanup(func() { s.Unsubscribe(events) })
	want := []ReviewChecklistItem{{ID: "payment", Title: "Check payment", Route: "/?state=payment"}}
	if err := s.ReplaceReviewChecklist(want); err != nil {
		t.Fatal(err)
	}
	if event := <-events; event.Type != "review-checklist-changed" {
		t.Fatalf("event = %q", event.Type)
	}
	if err := s.ReplaceReviewChecklist(want); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		t.Fatalf("identical replacement emitted event %q", event.Type)
	default:
	}
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	resumed, err := NewLiveSession("http://localhost:3000", reviewDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := resumed.GetSessionInfo().ReviewChecklist; !reflect.DeepEqual(got, want) {
		t.Fatalf("restored checklist = %+v, want %+v", got, want)
	}
	if err := s.ReplaceReviewChecklist([]ReviewChecklistItem{}); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	resumed, err = NewLiveSession("http://localhost:3000", reviewDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := resumed.GetSessionInfo().ReviewChecklist; len(got) != 0 {
		t.Fatalf("checklist after clear = %+v", got)
	}
}

func TestReplaceReviewChecklistRejectsNonLiveSession(t *testing.T) {
	s := &Session{ReviewType: "preview"}
	err := s.ReplaceReviewChecklist([]ReviewChecklistItem{{ID: "a", Title: "A", Route: "/"}})
	if err == nil || !strings.Contains(err.Error(), "live") {
		t.Fatalf("error = %v, want live session error", err)
	}
}

func TestClearAllCommentsPreservesChecklistOnDiskAndRound(t *testing.T) {
	reviewDir := t.TempDir()
	s := &Session{ReviewType: "live", ReviewRound: 3, ReviewDir: reviewDir, subscribers: make(map[chan SSEEvent]struct{})}
	t.Cleanup(s.QuiesceForTest)
	want := []ReviewChecklistItem{{ID: "payment", Title: "Check payment", Route: "/?state=payment"}}
	if err := s.ReplaceReviewChecklist(want); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
	s.ClearAllComments()
	if s.ReviewRound != 3 {
		t.Fatalf("review round after comment clear = %d, want 3", s.ReviewRound)
	}
	resumed, err := NewLiveSession("http://localhost:3000", reviewDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := resumed.GetSessionInfo().ReviewChecklist; !reflect.DeepEqual(got, want) {
		t.Fatalf("checklist after comment clear and restart = %+v, want %+v", got, want)
	}
	if resumed.ReviewRound != 3 {
		t.Fatalf("restored review round = %d, want 3", resumed.ReviewRound)
	}
}

func TestReplaceReviewChecklistRecoversFromExternalReviewDeletion(t *testing.T) {
	reviewDir := t.TempDir()
	s := &Session{ReviewType: "live", ReviewRound: 2, ReviewDir: reviewDir}
	t.Cleanup(s.QuiesceForTest)
	first := []ReviewChecklistItem{{ID: "first", Title: "First", Route: "/first"}}
	if err := s.ReplaceReviewChecklist(first); err != nil {
		t.Fatal(err)
	}
	reviewPath := ReviewPathsFor(s.hunkyardJSONPath()).Review
	if err := os.Remove(reviewPath); err != nil {
		t.Fatal(err)
	}
	want := []ReviewChecklistItem{{ID: "second", Title: "Second", Route: "/second"}}
	if err := s.ReplaceReviewChecklist(want); err != nil {
		t.Fatalf("replace after review deletion: %v", err)
	}
	resumed, err := NewLiveSession("http://localhost:3000", reviewDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := resumed.GetSessionInfo().ReviewChecklist; !reflect.DeepEqual(got, want) {
		t.Fatalf("checklist after replacement/restart = %+v, want %+v", got, want)
	}
}

func TestChecklistLeavesWithAReviewResetElsewhere(t *testing.T) {
	cases := []struct {
		name  string
		reset func(t *testing.T, reviewPath string)
	}{
		{"deleted", func(t *testing.T, reviewPath string) {
			if err := os.Remove(reviewPath); err != nil {
				t.Fatal(err)
			}
		}},
		{"started again", func(t *testing.T, reviewPath string) {
			if err := os.WriteFile(reviewPath, []byte(`{"review_type":"live","files":{}}`), 0o644); err != nil {
				t.Fatal(err)
			}
			later := time.Now().Add(time.Minute)
			if err := os.Chtimes(reviewPath, later, later); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Session{ReviewType: "live", ReviewRound: 1, ReviewDir: t.TempDir(), subscribers: make(map[chan SSEEvent]struct{})}
			t.Cleanup(s.QuiesceForTest)
			if err := s.ReplaceReviewChecklist([]ReviewChecklistItem{{ID: "payment", Title: "Check payment", Route: "/pay"}}); err != nil {
				t.Fatal(err)
			}
			events := s.Subscribe()
			t.Cleanup(func() { s.Unsubscribe(events) })

			tc.reset(t, ReviewPathsFor(s.hunkyardJSONPath()).Review)
			s.mergeExternalHunkyardJSON()

			if got := s.GetSessionInfo().ReviewChecklist; len(got) != 0 {
				t.Errorf("checklist = %+v, want none", got)
			}
			if len(events) != 1 || (<-events).Type != "review-checklist-changed" {
				t.Error("the page was not told that the checklist is gone")
			}
		})
	}
}
