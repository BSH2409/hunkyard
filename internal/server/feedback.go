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
	"sort"
	"strings"
	"time"
	"unicode"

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
	batch := feedback.Batch{Version: 1, ReviewID: s.ownerReviewID, SnapshotID: snapshot.ID, Round: snapshot.Round, Disposition: request.Disposition, Summary: request.Summary, SkillIDs: request.SkillIDs, Comments: []feedback.Comment{}, ReviewChecklist: checklistResults}
	sources := componentSourcesForReview(sess)
	if sources != nil {
		defer sources.root.Close()
	}
	appendComment := func(path string, c session.Comment) {
		file, exists := files[path]
		parent := feedback.Comment{ID: c.ID, Body: c.Body, Path: path, OldPath: file.OldPath, Scope: c.Scope, Side: c.Side, StartLine: c.StartLine, EndLine: c.EndLine, Quote: c.Quote, Anchor: c.Anchor, HeadSHA: c.HeadSHA, FocusKey: c.FocusKey, ContentID: c.ContentID, ViewID: c.ViewID, Outdated: path != "" && (!exists || (c.ContentID != "" && c.ContentID != file.ContentID)), Label: c.Label, Blocking: c.Blocking, ClaimUnchanged: c.ClaimUnchangedRound > 0 && !c.Resolved, Source: c.Source, SourceRef: c.SourceRef, Verdict: c.Verdict}
		if c.DOMAnchor != nil {
			parent.Path, parent.OldPath, parent.Outdated = "", "", false
			parent.Pin = s.pinContext(c, sess.ReviewRound, sources)
			parent.RelatedThreadIDs = c.RelatedThreadIDs
			parent.RecordedSteps = c.RecordedSteps
			parent.StepRecordings = c.StepRecordings
			parent.Outdated = parent.Pin.Status == session.PinOutdated
		}
		if c.AuthorKind != "agent" {
			batch.Comments = append(batch.Comments, parent)
		}
		for _, reply := range c.Replies {
			// Unmarked legacy replies have no reliable human provenance.
			if reply.AuthorKind != "human" {
				continue
			}
			child := parent
			if parent.Pin != nil && len(parent.Pin.Captures) > 0 {
				pin := *parent.Pin
				pin.Captures = nil
				child.Pin = &pin
			}
			child.ID = "reply:" + c.ID + ":" + reply.ID
			child.ParentID = c.ID
			child.Body = reply.Body
			child.RelatedThreadIDs = nil
			child.RecordedSteps = nil
			child.StepRecordings = nil
			// The reply is the reviewer's own words, even under a tool or
			// rule finding: keep its location, not the finding's provenance.
			child.Source, child.SourceRef, child.Verdict = "", "", ""
			batch.Comments = append(batch.Comments, child)
		}
	}
	for _, c := range sess.GetReviewComments() {
		appendComment("", c)
	}
	paths := []string{}
	comments := sess.GetVisibleComments()
	for path := range comments {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		for _, c := range comments[path] {
			appendComment(path, c)
		}
	}
	appendReviewerEdits(&batch, sess, files)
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
		// A new round after an approval keeps the review open.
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
	notification := fmt.Sprintf("Preference classification: %d comments processed, %d need retry.", len(report.Outcomes), failed)
	if err != nil {
		notification = "Preference classification needs attention in the launching CLI."
	}
	sess.Notify(SSEEvent{Type: "preferences-updated", Content: notification})
	if err == nil {
		s.recordFeedback("learn", len(request.Decisions), time.Time{})
	}
}

const reviewerEditLineCap = 40

// appendReviewerEdits adds the reviewer's own on-disk edits as "edit" comments
// so the host classifies them like any other review feedback.
func appendReviewerEdits(batch *feedback.Batch, sess *Session, files map[string]session.ReviewSnapshotFile) {
	seen := map[string]bool{}
	for _, edit := range sess.ReviewerEdits() {
		id := fmt.Sprintf("edit:%s:%d", edit.Path, edit.StartLine)
		if len(id) > 256 || seen[id] {
			continue
		}
		seen[id] = true
		file := files[edit.Path]
		batch.Comments = append(batch.Comments, feedback.Comment{ID: id, Body: reviewerEditBody(edit.After), Path: edit.Path, OldPath: file.OldPath, Scope: "edit", StartLine: edit.StartLine, EndLine: edit.EndLine, Quote: cappedLines(edit.Before), ContentID: file.ContentID})
	}
}

func reviewerEditBody(after []string) string {
	if len(after) == 0 {
		return "Reviewer deleted these lines."
	}
	return "Reviewer edited these lines:\n" + cappedLines(after)
}

// cappedLines joins lines without control characters, keeping the first
// reviewerEditLineCap and counting the rest.
func cappedLines(lines []string) string {
	kept := lines
	if len(kept) > reviewerEditLineCap {
		kept = kept[:reviewerEditLineCap]
	}
	clean := make([]string, len(kept))
	for i, line := range kept {
		clean[i] = strings.Map(func(r rune) rune {
			if r != '\t' && unicode.IsControl(r) {
				return -1
			}
			return r
		}, line)
	}
	text := strings.Join(clean, "\n")
	if more := len(lines) - len(kept); more > 0 {
		text += fmt.Sprintf("\n… %d more lines", more)
	}
	return text
}

// openBlockingComments counts unresolved blocking comments in every file, not
// only those in the page's current scope.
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
