package server

import (
	"os"
	"time"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// telemetryContext identifies the agent session that launched this daemon. The
// daemon only knows it from the launching environment (the owner holds a
// hash), so reviews started outside an agent carry no session. The review key
// is not a repository key, so no repo is recorded.
func (s *Server) telemetryContext() telemetry.Context {
	var c telemetry.Context
	if s.owner != nil && (s.owner.Kind == "claude" || s.owner.Kind == "codex") {
		c.Host = s.owner.Kind
	}
	for _, name := range []string{"CODEX_THREAD_ID", "CODEX_SESSION_ID", "CLAUDE_CODE_SESSION_ID", "CLAUDE_SESSION_ID"} {
		if id := os.Getenv(name); id != "" {
			c.Session = telemetry.HashSession(id)
			break
		}
	}
	return c
}

// recordReview appends one review event with the review's current counts.
// withDuration adds the time since the daemon started.
func (s *Server) recordReview(sess *Session, action string, withDuration bool) {
	if sess == nil {
		return
	}
	s.recordReviewCounting(sess, action, withDuration, commentsForTelemetry(sess))
}

// commentsForTelemetry counts the session's new comments only while
// telemetry is on, so a review with it off does no extra work.
func commentsForTelemetry(sess *Session) int {
	if !telemetry.Enabled() {
		return 0
	}
	return sess.NewCommentCount()
}

// recordReviewCounting is recordReview with the comment count taken by the
// caller, for events that follow a step that clears the comments.
func (s *Server) recordReviewCounting(sess *Session, action string, withDuration bool, comments int) {
	if !telemetry.Enabled() || sess == nil {
		return
	}
	sess.RLock()
	mode, files := sess.Mode, len(sess.Files)
	if sess.ReviewType != "" {
		mode = sess.ReviewType
	}
	sess.RUnlock()
	fields := map[string]any{
		"action":   action,
		"mode":     mode,
		"round":    sess.GetReviewRound(),
		"files":    files,
		"comments": comments,
	}
	if withDuration && !s.sessionStartedAt.IsZero() {
		fields["duration_ms"] = telemetry.Since(s.sessionStartedAt)
	}
	telemetry.RecordFor(s.telemetryContext(), "review", fields)
}

// recordFeedback appends one feedback event; a zero start leaves out the duration.
func (s *Server) recordFeedback(action string, items int, start time.Time) {
	if !telemetry.Enabled() {
		return
	}
	fields := map[string]any{"action": action, "items": items}
	if !start.IsZero() {
		fields["duration_ms"] = telemetry.Since(start)
	}
	telemetry.RecordFor(s.telemetryContext(), "feedback", fields)
}

// recordSessionStart records a start, or a resume when a pause marker is
// still in the review folder (the daemon clears it after SetSession).
func (s *Server) recordSessionStart(sess *Session) {
	if !telemetry.Enabled() {
		return
	}
	action := "start"
	if s.reviewPath != "" {
		if _, paused := session.ReadPausedMarker(s.reviewPath); paused {
			action = "resume"
		}
	}
	s.recordReview(sess, action, false)
}

// recordFinish records a publication: an approval or a finish with feedback.
func (s *Server) recordFinish(sess *Session, approved bool) {
	action := "finish"
	if approved {
		action = "approve"
	}
	s.recordReview(sess, action, true)
}

func batchComments(batches []feedback.Batch) int {
	total := 0
	for _, batch := range batches {
		total += len(batch.Comments)
	}
	return total
}
