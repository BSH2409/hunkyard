package server

import (
	"context"
	"log"
	"path/filepath"
	"time"

	"github.com/BSH2409/hunkyard/internal/session"
)

// The daemon ends itself after an approval, so it does not depend on a
// client being attached to stop it. The approval batch still has to reach
// the agent and be classified and acknowledged through this daemon, so the
// daemon closes once that is done (ApprovalSettle after the last owner
// request, to let the agent's ack response and any immediate follow-up
// arrive), or, when no agent handles it, ApprovalGrace after the approval or
// the last owner request. An unacknowledged approval stays queued on disk;
// `hunkyard --session ID` reopens the review to deliver it.
const (
	ApprovalSettle = 5 * time.Second
	ApprovalGrace  = 2 * time.Minute
)

// armApprovalClose records an approval; a new round or a publication other
// than approve disarms it. An approval cannot be published while a blocking
// comment is open; ordinary open comments do not keep the daemon running,
// but they keep the review's files (clean is false), as cleanup_on_approve
// applies only to an approval with no unresolved comments.
func (s *Server) armApprovalClose(now time.Time, clean bool) {
	s.approvalClean.Store(clean)
	s.approvalArmedAt.Store(now.UnixNano())
}

func (s *Server) disarmApprovalClose() { s.approvalArmedAt.Store(0) }

// ArmApprovalCloseFromStore arms the close for a daemon started on a review
// whose latest publication is an approval still waiting for the agent: the
// reopened daemon delivers it and then closes. An approved review whose
// queue is empty was reopened for a new round and stays open.
func (s *Server) ArmApprovalCloseFromStore(now time.Time) {
	sess := s.session.Load()
	store, err := s.feedbackStore()
	if err != nil || sess == nil {
		return
	}
	disposition, pending, err := store.LatestDisposition()
	if err == nil && disposition == "approve" && pending > 0 {
		s.armApprovalClose(now, sess.UnresolvedCommentCount() == 0)
	}
}

// ClosedAfterApproval reports whether the daemon is stopping because its
// review was approved, and whether that approval left no unresolved
// comments, so the shutdown path applies cleanup_on_approve.
func (s *Server) ClosedAfterApproval() (closed, clean bool) {
	return s.closedAfterApproval.Load(), s.approvalClean.Load()
}

// RunApprovalMonitor checks every interval whether an approved review has
// been handled, and stops the daemon when it has. It returns when the daemon
// stops.
func (s *Server) RunApprovalMonitor(ctx context.Context, settle, grace, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if s.closeIfApprovalHandled(settle, grace, time.Now()) {
				return
			}
		}
	}
}

// approvalCloseDue reports whether an approved review should close now:
// every publication is acknowledged and the owner has been quiet for
// settle, or nobody has handled the approval for grace. It also returns how
// many publications are still unacknowledged.
func (s *Server) approvalCloseDue(settle, grace time.Duration, now time.Time) (due bool, pending int) {
	armed := s.approvalArmedAt.Load()
	if armed == 0 {
		return false, 0
	}
	store, err := s.feedbackStore()
	if err != nil {
		return false, 0
	}
	if _, pending, err = store.LatestDisposition(); err != nil {
		return false, 0
	}
	quiet := now.Sub(time.Unix(0, max(armed, s.lastOwnerRequest.Load())))
	return quiet >= grace || (pending == 0 && quiet >= settle), pending
}

// closeIfApprovalHandled stops the daemon when approvalCloseDue says so, no
// request is being served and no round transition is running.
func (s *Server) closeIfApprovalHandled(settle, grace time.Duration, now time.Time) bool {
	sess := s.session.Load()
	if sess == nil || s.inFlight.Load() > 0 || sess.RoundBusy() {
		return false
	}
	due, pending := s.approvalCloseDue(settle, grace, now)
	if !due {
		return false
	}
	// As for a pause: refuse requests from here on, and back off if one
	// slipped in before the flag was set.
	s.pausing.Store(true)
	if s.inFlight.Load() > 0 || s.approvalArmedAt.Load() == 0 {
		s.pausing.Store(false)
		return false
	}
	s.closedAfterApproval.Store(true)
	// A review with no comments has no review.json; the record lets
	// `hunkyard --session` reopen it to deliver a queued approval or start a
	// new round.
	dir := s.reviewPath
	if dir == "" {
		dir = filepath.Dir(sess.HunkyardJSONPath())
	}
	if err := session.WriteClosedRecord(dir, session.ClosedRecord{ClosedAt: now.UTC(), CWD: sess.CWD, CliArgs: sess.CLIArgs}); err != nil {
		log.Printf("Warning: could not record how to reopen the review: %v", err)
	}
	if pending > 0 {
		log.Printf("Review approved; closing with %d unacknowledged batch(es) kept for hunkyard --session %s", pending, sess.SessionKey)
	} else {
		log.Printf("Review approved and handled; closing")
	}
	s.recordReview(sess, "close", true)
	if s.stopDaemon != nil {
		s.stopDaemon()
	}
	return true
}
