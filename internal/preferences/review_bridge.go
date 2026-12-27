package preferences

import (
	"fmt"
	"io"
	"os"
	"slices"
	"time"
)

type ReviewNotice struct {
	ReviewID    string
	Pending     int
	BatchID     string
	Disposition string
}

// The review packages import this one, so cmd/hunkyard wires these in; nil
// means no review integration.
var (
	reviewNotices  func(hostKind, hostSessionID string) []ReviewNotice
	agentIsWorking func(reviewID string) bool
	reviewWaiter   func(reviewID, ownerID string, timeout time.Duration, accept func(batchID string) bool, active func() bool) (batchID, disposition string, ok bool)
)

var reviewActivity func(hostKind, hostSessionID, state string)

func SetReviewActivity(report func(hostKind, hostSessionID, state string)) {
	reviewActivity = report
}

func (s *Store) reportTurn(sessionID, state string) {
	if reviewActivity == nil || s.hostKind == "" || sessionID == "" {
		return
	}
	reviewActivity(s.hostKind, sessionID, state)
}

func SetReviewIntegration(notices func(hostKind, hostSessionID string) []ReviewNotice, working func(reviewID string) bool, waiter func(reviewID, ownerID string, timeout time.Duration, accept func(string) bool, active func() bool) (string, string, bool)) {
	reviewNotices, agentIsWorking, reviewWaiter = notices, working, waiter
}

func (s *Store) ownedReviewNotices(sessionID string) []ReviewNotice {
	if reviewNotices == nil || s.hostKind == "" || sessionID == "" {
		return nil
	}
	return reviewNotices(s.hostKind, sessionID)
}

func (n ReviewNotice) sessionStartLine() string {
	switch {
	case n.Pending > 0:
		return fmt.Sprintf("Hunkyard review %s has %d published review batch(es) waiting. Run: hunkyard feedback await --session %s --json", n.ReviewID, n.Pending, n.ReviewID)
	case agentIsWorking != nil && agentIsWorking(n.ReviewID):
		return fmt.Sprintf("Hunkyard review %s is open and its published feedback is acknowledged. When the requested changes are done, start the next round in the background with: hunkyard --session %s", n.ReviewID, n.ReviewID)
	}
	return fmt.Sprintf("Hunkyard review %s is open and waiting for the user's comments. If no background wait is running, start one with: hunkyard feedback await --session %s --json", n.ReviewID, n.ReviewID)
}

const reviewWakeTimeout = 3600

// Reports whether this caller was first, so the Stop block and any number of
// wake waiters deliver each publication once.
func (s *Store) claimBatch(session, batchID, wakeToken string) bool {
	claimed := false
	err := s.updateSession(session, func(state *sessionState) {
		if (wakeToken == "" || state.WakeToken == wakeToken) && !slices.Contains(state.NotifiedBatchIDs, batchID) {
			state.NotifiedBatchIDs = append(state.NotifiedBatchIDs, batchID)
			claimed = true
		}
	})
	return err == nil && claimed
}

func (s *Store) claimUnseenPublication(session string) string {
	notices := s.ownedReviewNotices(session)
	if len(notices) == 0 {
		return ""
	}
	for _, notice := range notices {
		if notice.Pending == 0 || !s.claimBatch(session, notice.BatchID, "") {
			continue
		}
		return fmt.Sprintf("The reviewer published Hunkyard review %s (%s). Run: hunkyard feedback await --session %s --json and process it before finishing.", notice.ReviewID, notice.Disposition, notice.ReviewID)
	}
	return ""
}

// Exits 2 so Claude wakes even when idle.
func (s *Store) reviewWakeHook(input io.Reader, errorOutput io.Writer) int {
	payload := readHookPayload(input)
	if payload == nil || reviewWaiter == nil || payload["stop_hook_active"] == true || os.Getenv("LEARN_PREFERENCES_MAINTENANCE") == "1" {
		s.trace.skip()
		return 0
	}
	session := textField(payload["session_id"])
	s.traceIdentity(session, "")
	notices := s.ownedReviewNotices(session)
	if len(notices) == 0 {
		s.trace.skip()
		return 0
	}
	token := randomID()
	if err := s.updateSession(session, func(state *sessionState) { state.WakeToken = token }); err != nil {
		return 0
	}
	accept := func(batchID string) bool { return !slices.Contains(s.loadSession(session).NotifiedBatchIDs, batchID) }
	active := func() bool { return s.loadSession(session).WakeToken == token }
	review := notices[0].ReviewID
	batchID, disposition, ok := reviewWaiter(review, s.hostKind+":"+session, (reviewWakeTimeout-30)*time.Second, accept, active)
	if !ok || !s.claimBatch(session, batchID, token) {
		return 0
	}
	fmt.Fprintf(errorOutput, "The reviewer published Hunkyard review %s (%s). Run: hunkyard feedback await --session %s --json\n", review, disposition, review)
	return 2
}
