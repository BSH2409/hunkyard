package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/feedback"
)

// approvalServer is an owned review whose stop function counts calls.
func approvalServer(t *testing.T) (*Server, *Session, *feedback.Owner, *atomic.Int32) {
	t.Helper()
	s, sess := newTestServer(t)
	s.reviewPath = t.TempDir()
	owner, err := feedback.OpenOwner(t.TempDir(), "abcd1234ef01", feedback.Identity{Key: "test", Kind: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BindOwner(owner, "abcd1234ef01", "generation"); err != nil {
		t.Fatal(err)
	}
	stops := &atomic.Int32{}
	s.SetStopFunc(func() { stops.Add(1) })
	return s, sess, owner, stops
}

func publishAs(t *testing.T, s *Server, requestID, disposition string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"request_id": requestID, "disposition": disposition})
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/finish", strings.NewReader(string(body))))
	if rec.Code != http.StatusOK {
		t.Fatalf("publish %s: %d %s", disposition, rec.Code, rec.Body)
	}
}

func ownerPost(t *testing.T, s *Server, owner *feedback.Owner, path, body string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set(feedback.OwnerHeader, owner.Credential())
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec.Code
}

// ackAll acknowledges every pending batch the way the agent does.
func ackAll(t *testing.T, s *Server, owner *feedback.Owner) {
	t.Helper()
	store, err := s.feedbackStore()
	if err != nil {
		t.Fatal(err)
	}
	pending, err := store.Pending()
	if err != nil {
		t.Fatal(err)
	}
	for _, batch := range pending {
		if code := ownerPost(t, s, owner, "/api/feedback/ack", `{"batch_id":"`+batch.ID+`"}`); code != http.StatusOK {
			t.Fatalf("ack %s: %d", batch.ID, code)
		}
	}
}

func TestApprovedReviewClosesOnceHandled(t *testing.T) {
	const settle, grace = 5 * time.Second, 2 * time.Minute
	for _, tc := range []struct {
		name        string
		disposition string
		openComment bool
		ack         bool
		newRound    bool
		inFlight    bool
		after       time.Duration
		wantClose   bool
		wantClean   bool
	}{
		{name: "approved and acknowledged, owner quiet", disposition: "approve", ack: true, after: settle, wantClose: true, wantClean: true},
		{name: "approved and acknowledged, owner just acted", disposition: "approve", ack: true, after: settle / 2},
		{name: "approved, not yet handled", disposition: "approve", after: grace / 2},
		{name: "approved, nobody handled it within the grace", disposition: "approve", after: grace, wantClose: true, wantClean: true},
		{name: "approved with an open comment", disposition: "approve", openComment: true, after: grace, wantClose: true, wantClean: false},
		{name: "changes requested", disposition: "request_changes", ack: true, after: grace},
		{name: "new round after approval", disposition: "approve", ack: true, newRound: true, after: grace},
		{name: "request in flight", disposition: "approve", ack: true, inFlight: true, after: grace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, sess, owner, stops := approvalServer(t)
			if tc.openComment {
				if _, ok := sess.AddComment("test.md", 1, 1, "", "Still open", "", "reviewer"); !ok {
					t.Fatal("comment not added")
				}
			}
			publishAs(t, s, "first", tc.disposition)
			if tc.ack {
				ackAll(t, s, owner)
			}
			if tc.newRound {
				if code := ownerPost(t, s, owner, "/api/feedback/round", ""); code != http.StatusOK {
					t.Fatalf("round: %d", code)
				}
			}
			if tc.inFlight {
				s.inFlight.Add(1)
				defer s.inFlight.Add(-1)
			}
			// Measure from the last owner request, the latest moment the monitor counts.
			last := time.Unix(0, max(s.approvalArmedAt.Load(), s.lastOwnerRequest.Load()))
			closed := s.closeIfApprovalHandled(settle, grace, last.Add(tc.after))
			if closed != tc.wantClose || (stops.Load() == 1) != tc.wantClose {
				t.Fatalf("closed = %v (stops %d), want %v", closed, stops.Load(), tc.wantClose)
			}
			gotClosed, clean := s.ClosedAfterApproval()
			if gotClosed != tc.wantClose || (tc.wantClose && clean != tc.wantClean) {
				t.Fatalf("ClosedAfterApproval = %v, %v; want %v, %v", gotClosed, clean, tc.wantClose, tc.wantClean)
			}
			if tc.wantClose && !s.pausing.Load() {
				t.Fatal("a closing daemon still accepts new requests")
			}
		})
	}
}

// An approval nobody acknowledged stays queued when the daemon closes, and a
// daemon reopened on that review delivers it and closes again; a daemon
// reopened on an approval already handled is a new round and stays open.
func TestReopenedApprovedReviewArmsOnlyForAQueuedApproval(t *testing.T) {
	for _, tc := range []struct {
		name string
		ack  bool
		want bool
	}{
		{"approval still queued", false, true},
		{"approval handled", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, owner, _ := approvalServer(t)
			publishAs(t, s, "first", "approve")
			if tc.ack {
				ackAll(t, s, owner)
			}
			s.disarmApprovalClose()
			s.ArmApprovalCloseFromStore(time.Now())
			if armed := s.approvalArmedAt.Load() != 0; armed != tc.want {
				t.Fatalf("armed = %v, want %v", armed, tc.want)
			}
		})
	}
}

func TestOwnerRequestsPostponeTheClose(t *testing.T) {
	s, _, owner, stops := approvalServer(t)
	publishAs(t, s, "first", "approve")
	approvedAt := time.Unix(0, s.approvalArmedAt.Load())
	// The agent starts handling the approval a minute in.
	s.lastOwnerRequest.Store(approvedAt.Add(time.Minute).UnixNano())
	if s.closeIfApprovalHandled(5*time.Second, 2*time.Minute, approvedAt.Add(2*time.Minute)) || stops.Load() != 0 {
		t.Fatal("closed while the agent was still handling the approval")
	}
	ackAll(t, s, owner)
	if !s.closeIfApprovalHandled(5*time.Second, 2*time.Minute, time.Now().Add(6*time.Second)) || stops.Load() != 1 {
		t.Fatal("did not close once the approval was acknowledged")
	}
}

// An approval that carries nothing is acknowledged when await delivers it,
// so the agent is not asked to acknowledge it and the review closes; a later
// await reports the approval instead of waiting for the close.
func TestAwaitAcknowledgesAnApprovalThatCarriesNothing(t *testing.T) {
	for _, tc := range []struct {
		name        string
		summary     string
		wantPending int
	}{
		{name: "approval alone", wantPending: 0},
		{name: "approval with a summary", summary: "Ship it after the migration lands.", wantPending: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, owner, _ := approvalServer(t)
			body, _ := json.Marshal(map[string]any{"request_id": "first", "disposition": "approve", "summary": tc.summary})
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/finish", strings.NewReader(string(body))))
			if rec.Code != http.StatusOK {
				t.Fatalf("publish: %d %s", rec.Code, rec.Body)
			}
			await := func() map[string]any {
				req := httptest.NewRequest(http.MethodGet, "/api/feedback/await?timeout=50ms", nil)
				req.Header.Set(feedback.OwnerHeader, owner.Credential())
				rec := httptest.NewRecorder()
				s.ServeHTTP(rec, req)
				var result map[string]any
				if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &result) != nil {
					t.Fatalf("await: %d %s", rec.Code, rec.Body)
				}
				return result
			}
			if first := await(); first["status"] != "published" {
				t.Fatalf("first await = %v, want the approval delivered", first)
			}
			store, err := s.feedbackStore()
			if err != nil {
				t.Fatal(err)
			}
			if _, pending, _ := store.LatestDisposition(); pending != tc.wantPending {
				t.Fatalf("pending after delivery = %d, want %d", pending, tc.wantPending)
			}
			if tc.wantPending == 0 {
				if second := await(); second["status"] != "approved" {
					t.Fatalf("second await = %v, want approved", second)
				}
			}
		})
	}
}
