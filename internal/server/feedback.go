package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/strictjson"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

func (s *Server) feedbackStore() (*feedback.Store, error) {
	dir := s.reviewPath
	if dir == "" {
		dir = filepath.Dir(s.session.Load().HunkyardJSONPath())
	}
	return feedback.Open(dir)
}

type publishRequest struct {
	RequestID      string   `json:"request_id"`
	Disposition    string   `json:"disposition"`
	Summary        string   `json:"summary"`
	SkillIDs       []string `json:"skill_ids"`
	DisplayedFiles []struct {
		Path      string `json:"path"`
		ContentID string `json:"content_id"`
		ViewID    string `json:"view_id"`
	} `json:"displayed_files,omitempty"`
	ReviewChecklist *publishChecklistProgress `json:"review_checklist,omitempty"`
}

type publishChecklistProgress struct {
	Round       int      `json:"round"`
	Revision    string   `json:"revision"`
	ReviewedIDs []string `json:"reviewed_ids"`
}

//nolint:gocyclo // The HTTP boundary validates the complete publication or bounded waiter before acting.
func (s *Server) handlePublish(w http.ResponseWriter, r *http.Request) {
	s.reviewMu.Lock()
	defer s.reviewMu.Unlock()
	var request publishRequest
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<10))
	if err != nil || strictjson.Decode(data, &request) != nil || request.RequestID == "" {
		http.Error(w, "invalid review publication", 400)
		return
	}
	switch request.Disposition {
	case "comment", "approve", "request_changes":
	default:
		http.Error(w, "choose a review disposition", 400)
		return
	}
	store, err := s.feedbackStore()
	if err != nil {
		http.Error(w, "cannot open feedback store", 500)
		return
	}
	catalog, err := store.Skills()
	if err != nil {
		http.Error(w, "cannot read host skill catalog", 500)
		return
	}
	if _, err := feedback.ValidateSelection(catalog, request.SkillIDs); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	sess := s.session.Load()
	if request.Disposition == "approve" && openBlockingComments(sess) > 0 {
		http.Error(w, "resolve blocking comments before approving", http.StatusConflict)
		return
	}
	if request.Disposition == "approve" && sess.OpenBlockingDecisions() > 0 {
		http.Error(w, "answer blocking decisions before approving", http.StatusConflict)
		return
	}
	snapshot, err := sess.CaptureReviewSnapshot()
	if err != nil {
		http.Error(w, fmt.Sprintf("cannot capture review: %v", err), http.StatusConflict)
		return
	}
	var checklistResults []feedback.ReviewChecklistResult
	items, checklistRound, revision, live := sess.ReviewChecklistForPublication()
	var reviewed map[string]bool
	if live && len(items) > 0 && snapshot.Round != checklistRound {
		http.Error(w, "review checklist changed; review the updated list and submit again", http.StatusConflict)
		return
	}
	if request.ReviewChecklist != nil {
		progress := request.ReviewChecklist
		if !live || progress.Round != checklistRound || snapshot.Round != checklistRound || progress.Revision != revision {
			http.Error(w, "review checklist changed; review the updated list and submit again", http.StatusConflict)
			return
		}
		if progress.ReviewedIDs == nil || len(progress.ReviewedIDs) > 100 {
			http.Error(w, "invalid checklist review status", http.StatusBadRequest)
			return
		}
		reviewed = make(map[string]bool, len(items))
		for _, item := range items {
			reviewed[item.ID] = false
		}
		for _, id := range progress.ReviewedIDs {
			if checked, exists := reviewed[id]; !exists || checked {
				http.Error(w, "invalid checklist review status", http.StatusBadRequest)
				return
			}
			reviewed[id] = true
		}
	}
	if live && len(items) > 0 {
		checklistResults = make([]feedback.ReviewChecklistResult, 0, len(items))
		for _, item := range items {
			checklistResults = append(checklistResults, feedback.ReviewChecklistResult{
				ID:       item.ID,
				Title:    item.Title,
				Note:     item.Note,
				Route:    item.Route,
				Reviewed: reviewed[item.ID],
			})
		}
	}
	files := map[string]session.ReviewSnapshotFile{}
	for _, file := range snapshot.Files {
		files[file.Path] = file
	}
	seen := map[string]bool{}
	for _, displayed := range request.DisplayedFiles {
		file, exists := files[displayed.Path]
		if !exists || seen[displayed.Path] || displayed.ContentID != file.ContentID || displayed.ViewID != snapshot.ViewID() {
			http.Error(w, "review changed; reload before publishing", http.StatusConflict)
			return
		}
		seen[displayed.Path] = true
	}
	dir := s.reviewPath
	if dir == "" {
		dir = filepath.Dir(sess.HunkyardJSONPath())
	}
	if err := session.SaveReviewSnapshot(dir, snapshot); err != nil {
		http.Error(w, "cannot persist review snapshot", 500)
		return
	}
	batch := feedback.Batch{Version: 1, ReviewID: s.ownerReviewID, SnapshotID: snapshot.ID, Round: snapshot.Round, Disposition: request.Disposition, Summary: request.Summary, SkillIDs: request.SkillIDs, ReviewChecklist: checklistResults}
	sources := componentSourcesForReview(sess)
	if sources != nil {
		defer sources.root.Close()
	}
	batch.Comments = append(s.publishedComments(sess.GetReviewComments(), sess.GetVisibleComments(), files, sess.ReviewRound, sources),
		reviewerEditComments(sess.ReviewerEdits(), files)...)
	if request.Summary != "" {
		batch.Comments = append(batch.Comments, feedback.Comment{ID: feedback.SummaryCommentID, Body: request.Summary, Scope: "review"})
	}
	if err := sess.SyncWriteFiles(); err != nil {
		http.Error(w, "cannot persist review comments", 500)
		return
	}
	batch.Decisions = sess.DecisionsToPublish()
	retried, err := store.WasPublished(request.RequestID)
	if err != nil {
		http.Error(w, "cannot read publication history", 500)
		return
	}
	s.finishHookRunning.Store(!retried)
	defer s.finishHookRunning.Store(false)
	published, err := store.Publish(request.RequestID, batch)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	sess.MarkDecisionsPublished(published.ID, published.Decisions)
	if request.Disposition == "approve" {
		s.armApprovalClose(time.Now(), sess.UnresolvedCommentCount() == 0)
	} else {
		s.disarmApprovalClose()
	}
	if request.Disposition == "approve" && !s.statsRecorded && !s.sessionStartedAt.IsZero() && !s.cfg.DisableStats {
		session.RecordSessionStats(sess, s.author, s.sessionStartedAt, true)
		s.statsRecorded = true
	}
	sess.SetAwaitingFirstReview(false)
	sess.SetWaitingForAgent(true)
	prompt := fmt.Sprintf("Review published locally as %s. Return to the launching CLI to process it.", published.ID)
	stats := s.buildSessionStats(sess)
	response := map[string]any{"status": "published", "approved": request.Disposition == "approve", "prompt": prompt, "batch": published, "session_id": s.ownerReviewID, "stats": stats}
	writeJSONComplete(w, response)
	// The page has its answer, so a slow hook does not hold it up; the agent is
	// told afterwards, so the hook sees the files as they were reviewed.
	if !retried {
		s.runFinishHooks(sess, request.Disposition == "approve", stats)
		s.finishHookRunning.Store(false)
	}
	encoded, _ := json.Marshal(response)
	sess.Notify(SSEEvent{Type: "finish", Content: string(encoded)})
	s.recordFinish(sess, request.Disposition == "approve")
}

//nolint:gocyclo // The HTTP boundary validates the complete publication or bounded waiter before acting.
func (s *Server) handleFeedbackAwait(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	timeout := 45 * time.Second
	if raw := r.URL.Query().Get("timeout"); raw != "" {
		value, err := time.ParseDuration(raw)
		if err != nil || value <= 0 || value > 45*time.Second {
			http.Error(w, "timeout must be greater than zero and at most 45s", 400)
			return
		}
		timeout = value
	}
	store, err := s.feedbackStore()
	if err != nil {
		http.Error(w, "cannot open feedback store", 500)
		return
	}
	started := time.Now()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	sess := s.session.Load()
	events := sess.Subscribe()
	defer sess.Unsubscribe(events)
	excluded := strings.Split(r.URL.Query().Get("exclude"), ",")
	for {
		batches, err := store.Pending()
		if err != nil {
			http.Error(w, "cannot read feedback queue", 500)
			return
		}
		if len(batches) == 0 && s.approvalArmedAt.Load() != 0 {
			writeJSON(w, map[string]any{"status": "approved", "session_id": s.ownerReviewID, "batches": []feedback.Batch{}})
			return
		}
		hookRunning := s.finishHookRunning.Load()
		visible := batches[:0]
		for _, batch := range batches {
			if !hookRunning && !slices.Contains(excluded, batch.ID) {
				visible = append(visible, batch)
			}
		}
		batches = visible
		if len(batches) > 0 {
			catalog, err := store.Skills()
			if err != nil {
				http.Error(w, "cannot read host skill catalog", 500)
				return
			}
			selected := map[string][]feedback.SkillRef{}
			blocked := map[string]string{}
			for _, batch := range batches {
				refs, err := feedback.ValidateSelection(catalog, batch.SkillIDs)
				if err != nil {
					blocked[batch.ID] = err.Error()
					selected[batch.ID] = []feedback.SkillRef{}
					continue
				}
				selected[batch.ID] = refs
			}
			writeJSONComplete(w, map[string]any{"status": "published", "session_id": s.ownerReviewID, "batches": batches, "selected_skills": selected, "blocked_skills": blocked})
			s.recordFeedback("await", batchComments(batches), started)
			if r.Context().Err() == nil {
				acknowledgeDelivered(store, batches)
			}
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-timer.C:
			writeJSON(w, map[string]any{"status": "pending", "session_id": s.ownerReviewID, "batches": []feedback.Batch{}})
			return
		case <-events:
		}
	}
}

// Approvals that carry nothing are acknowledged on delivery, so the review
// can close without the agent acting.
func acknowledgeDelivered(store *feedback.Store, batches []feedback.Batch) {
	for _, batch := range batches {
		if batch.CarriesNothing() {
			if err := store.Ack(batch.ID); err != nil {
				log.Printf("Warning: could not acknowledge approval %s: %v", batch.ID, err)
			}
		}
	}
}

func (s *Server) handleFeedbackAck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		BatchID string `json:"batch_id"`
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil || strictjson.Decode(data, &request) != nil {
		http.Error(w, "invalid acknowledgment", 400)
		return
	}
	store, err := s.feedbackStore()
	if err != nil {
		http.Error(w, "cannot open feedback store", 500)
		return
	}
	items := 0
	if telemetry.Enabled() {
		if pending, err := store.Pending(); err == nil {
			for _, batch := range pending {
				if batch.ID == request.BatchID {
					items = len(batch.Comments)
				}
			}
		}
	}
	if err := store.Ack(request.BatchID); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	disposition, waiting, err := store.LatestDisposition()
	if err != nil {
		http.Error(w, "cannot read feedback queue", 500)
		return
	}
	writeJSON(w, map[string]any{"status": "acknowledged", "disposition": disposition, "pending": waiting})
	s.recordFeedback("ack", items, time.Time{})
}

func (s *Server) handleFeedbackRound(w http.ResponseWriter, r *http.Request) {
	s.reviewMu.Lock()
	defer s.reviewMu.Unlock()
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	store, err := s.feedbackStore()
	if err != nil {
		http.Error(w, "cannot open feedback store", 500)
		return
	}
	pending, err := store.Pending()
	if err != nil {
		http.Error(w, "cannot read feedback queue", 500)
		return
	}
	if len(pending) > 0 {
		http.Error(w, "acknowledge published feedback before starting the next round", http.StatusConflict)
		return
	}
	sess := s.session.Load()
	published, err := store.HasPublications()
	if err != nil {
		http.Error(w, "cannot read publication history", 500)
		return
	}
	if published {
		s.disarmApprovalClose()
		sess.SetAwaitingFirstReview(false)
		comments := commentsForTelemetry(sess) // the round just reviewed; signalling clears it
		if err := sess.SignalRoundComplete(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		sess.SetWaitingForAgent(false)
		s.recordReviewCounting(sess, "round_ready", false, comments)
	}
	writeJSON(w, map[string]string{"status": "reviewing"})
}

func (s *Server) handleSkillCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	store, err := s.feedbackStore()
	if err != nil {
		http.Error(w, "cannot open feedback store", 500)
		return
	}
	refs, err := store.Skills()
	if err != nil {
		http.Error(w, "cannot read host skill catalog", 500)
		return
	}
	type publicSkill struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
	}
	public := []publicSkill{}
	for _, ref := range refs {
		public = append(public, publicSkill{ref.ID, ref.Name, ref.Description})
	}
	writeJSON(w, map[string]any{"skills": public})
}

func (s *Server) handleSkillRegistration(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		Version int                 `json:"version"`
		Skills  []feedback.SkillRef `json:"skills"`
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || strictjson.Decode(data, &request) != nil || request.Version != 1 {
		http.Error(w, "invalid host skill manifest", 400)
		return
	}
	store, err := s.feedbackStore()
	if err != nil {
		http.Error(w, "cannot open feedback store", 500)
		return
	}
	if err := store.RegisterSkills(request.Skills); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, map[string]string{"status": "registered"})
}

func (s *Server) handleFeedbackLearn(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		BatchID   string                              `json:"batch_id"`
		Decisions []feedback.PreferenceClassification `json:"decisions"`
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil || strictjson.Decode(data, &request) != nil {
		http.Error(w, "invalid preference decisions", 400)
		return
	}
	store, err := s.feedbackStore()
	if err != nil {
		http.Error(w, "cannot open feedback store", 500)
		return
	}
	prefs, err := preferences.Open(preferences.Config{})
	if err != nil && !errors.Is(err, preferences.ErrUnsupportedPlatform) {
		http.Error(w, "cannot open preference store", 500)
		return
	}
	sess := s.session.Load()
	sess.RLock()
	root := sess.RepoRoot
	sess.RUnlock()
	report, err := store.Learn(prefs, request.BatchID, request.Decisions, s.owner.Key, root)
	status := http.StatusOK
	message := "classified"
	if err != nil {
		status = http.StatusUnprocessableEntity
		message = err.Error()
	}
	writeJSONStatus(w, status, map[string]any{"status": message, "report": report})
	failed := 0
	for _, outcome := range report.Outcomes {
		if outcome.Status == "failed" {
			failed++
		}
	}
	notification := fmt.Sprintf("Preferences: %d comments checked, %d to retry.", len(report.Outcomes), failed)
	if err != nil {
		notification = "Preferences from this feedback need attention in your agent session."
	}
	sess.Notify(SSEEvent{Type: "preferences-updated", Content: notification})
	if err == nil {
		s.recordFeedback("learn", len(request.Decisions), time.Time{})
	}
}

func openBlockingComments(sess *Session) int {
	open := 0
	for _, comments := range sess.GetVisibleComments() {
		for _, c := range comments {
			if c.Blocking && !c.Resolved {
				open++
			}
		}
	}
	return open
}
