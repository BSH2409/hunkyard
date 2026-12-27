package server

import (
	"os"
	"time"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// The daemon only knows the agent session from the launching environment (the
// owner holds a hash), so reviews started outside an agent carry no session. The
// review key is not a repository key, so no repo is recorded.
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

func (s *Server) recordReview(sess *Session, action string, withDuration bool) {
	if sess == nil {
		return
	}
	s.recordReviewCounting(sess, action, withDuration, commentsForTelemetry(sess))
}

func commentsForTelemetry(sess *Session) int {
	if !telemetry.Enabled() {
		return 0
	}
	return sess.NewCommentCount()
}

// The caller takes the comment count, for events that follow a step that clears
// the comments.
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
