package feedback

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

type Comment struct {
	ParentID  string `json:"parent_id,omitempty"`
	ID        string `json:"id"`
	Revision  int    `json:"revision"`
	Body      string `json:"body"`
	Path      string `json:"path,omitempty"`
	OldPath   string `json:"old_path,omitempty"`
	Scope     string `json:"scope,omitempty"`
	Side      string `json:"side,omitempty"`
	StartLine int    `json:"start_line,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
	Quote     string `json:"quote,omitempty"`
	Anchor    string `json:"anchor,omitempty"`
	HeadSHA   string `json:"head_sha,omitempty"`
	FocusKey  string `json:"focus_key,omitempty"`
	ContentID string `json:"content_id,omitempty"`
	ViewID    string `json:"view_id,omitempty"`
	Outdated  bool   `json:"outdated,omitempty"`
	Label     string `json:"label,omitempty"`
	Blocking  bool   `json:"blocking,omitempty"`
	// ClaimUnchanged marks a comment the agent replied to without changing
	// the commented code; Hunkyard reopened it.
	ClaimUnchanged bool `json:"claim_unchanged,omitempty"`
	// Pin describes a comment pinned to an element of a live page or HTML
	// preview; its Path is empty because the route is not a file.
	Pin              *PinContext      `json:"pin,omitempty"`
	RelatedThreadIDs []string         `json:"related_thread_ids,omitempty"`
	RecordedSteps    []RecordedStep   `json:"recorded_steps,omitempty"`
	StepRecordings   [][]RecordedStep `json:"step_recordings,omitempty"`
	// Source marks a machine-authored comment: "tool" for imported tool
	// output, "rule" for a preference check. SourceRef names the tool or
	// rule. Machine comments are never preference evidence.
	Source    string `json:"source,omitempty"`
	SourceRef string `json:"source_ref,omitempty"`
	// Verdict is the reviewer's "confirmed" or "dismissed" on a rule finding.
	Verdict string `json:"verdict,omitempty"`
}

// MachineAuthored reports whether a tool or a preference check wrote c.
func (c Comment) MachineAuthored() bool { return c.Source != "" }

type RecordedStep struct {
	Action string `json:"action"`
	Target string `json:"target"`
	Label  string `json:"label,omitempty"`
}

var recordedStepLabelPattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N}][\p{L}\p{M}\p{N} &'’(),+_–—-]*$`)

func validRecordedStepLabel(target, label string) bool {
	switch target {
	case "link", "button", "dialog opener", "dialog button":
		return len(label) <= 240 && utf8.RuneCountInString(label) <= 60 &&
			strings.TrimSpace(label) == label && recordedStepLabelPattern.MatchString(label)
	default:
		return false
	}
}

func ValidRecordedSteps(steps []RecordedStep) bool {
	if len(steps) > 50 {
		return false
	}
	for _, step := range steps {
		if step.Label != "" && !validRecordedStepLabel(step.Target, step.Label) {
			return false
		}
		switch step.Action {
		case "Navigate":
			if step.Target != "page" {
				return false
			}
		case "Click", "Focus", "Tab", "Enter", "Escape":
			switch step.Target {
			case "dialog opener", "dialog button", "dialog", "button", "link",
				"password field", "text field", "form control", "page":
			default:
				return false
			}
		default:
			return false
		}
	}
	return true
}

func ValidStepRecordings(recordings [][]RecordedStep) bool {
	if len(recordings) > 4 {
		return false
	}
	for _, steps := range recordings {
		if len(steps) == 0 || !ValidRecordedSteps(steps) {
			return false
		}
	}
	return true
}

// PinContext is what the agent needs to find a pinned element and see it.
type PinContext struct {
	Route             string `json:"route"`
	RouteVariant      string `json:"route_variant,omitempty"`
	Selector          string `json:"selector"`
	Breadcrumb        string `json:"breadcrumb,omitempty"`
	AccessibleName    string `json:"accessible_name,omitempty"`
	Role              string `json:"role,omitempty"`
	Landmark          string `json:"landmark,omitempty"`
	ShadowTargetLabel string `json:"shadow_target_label,omitempty"`
	// Status is "current" (the element looks as it did when pinned),
	// "outdated" (it changed or is gone) or "unchecked" (its route has not
	// been loaded since the last round).
	Status string `json:"status"`
	// Screenshot is the page with the element boxed; when capture failed it
	// is nil and ScreenshotStatus/ScreenshotReason say why.
	Screenshot        *PinShot            `json:"screenshot,omitempty"`
	ScreenshotStatus  string              `json:"screenshot_status,omitempty"`
	ScreenshotReason  string              `json:"screenshot_reason,omitempty"`
	MarkerRect        Rect                `json:"marker_rect"`
	Marker            MarkerStyle         `json:"marker"`
	Viewport          Viewport            `json:"viewport"`
	SelectionViewport *ViewportSize       `json:"selection_viewport,omitempty"`
	AdditionalTargets []PinTargetContext  `json:"additional_targets,omitempty"`
	Area              *PinArea            `json:"area,omitempty"`
	Captures          []PinCaptureContext `json:"captures,omitempty"`
	ComponentSource   ComponentSource     `json:"component_source,omitzero"`
}

type ComponentSource struct {
	Component string `json:"component"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
}

type PinArea struct {
	Bounds    Rect             `json:"bounds"`
	ScrollX   int              `json:"scroll_x"`
	ScrollY   int              `json:"scroll_y"`
	Container *PinAreaScroller `json:"scroll_container,omitempty"`
}

type PinAreaScroller struct {
	Selector string `json:"selector"`
	ScrollX  int    `json:"scroll_x"`
	ScrollY  int    `json:"scroll_y"`
}

type PinCaptureContext struct {
	ID           string `json:"id"`
	TargetID     string `json:"target_id,omitempty"`
	Round        int    `json:"round"`
	Route        string `json:"route"`
	RouteVariant string `json:"route_variant,omitempty"`
	Selector     string `json:"selector"`
	URL          string `json:"url"`
	OriginalURL  string `json:"original_url"`
	CurrentURL   string `json:"current_url"`
}

type PinTargetContext struct {
	ID string `json:"id"`
	PinContext
}

type ViewportSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// PinShot locates a pin screenshot; URL serves its raw PNG bytes.
type PinShot struct {
	URL         string  `json:"url"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	Scale       float64 `json:"scale"`
	BandOffsetY int     `json:"band_offset_y"`
}

// Rect is the pinned element's box in screenshot pixels.
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Viewport records the frame size and screenshot scroll offsets.
type Viewport struct {
	Width   int `json:"width"`
	Height  int `json:"height"`
	ScrollX int `json:"scroll_x"`
	ScrollY int `json:"scroll_y"`
}

// MarkerStyle is how the box around a pinned element is drawn.
type MarkerStyle struct {
	Color     string `json:"color"`
	Stroke    int    `json:"stroke"`
	Halo      string `json:"halo"`
	HaloWidth int    `json:"halo_width"`
	Padding   int    `json:"padding"`
	Label     string `json:"label"`
}

// PinMarker mirrors MARKER_STYLE in web/agent-pin-marker.js.
var PinMarker = MarkerStyle{Color: "#FF0000", Stroke: 4, Halo: "#FFFFFF", HaloWidth: 2, Padding: 6, Label: "1"}

type Batch struct {
	Version         int        `json:"version"`
	ID              string     `json:"id"`
	ReviewID        string     `json:"review_id"`
	SnapshotID      string     `json:"snapshot_id"`
	Round           int        `json:"round"`
	Disposition     string     `json:"disposition"`
	Summary         string     `json:"summary"`
	Comments        []Comment  `json:"comments"`
	SkillIDs        []string   `json:"skill_ids"`
	PublishedSkills []SkillRef `json:"published_skills,omitempty"`
	// Decisions are the reviewer's answers to `hunkyard ask` requests, plus
	// requests still open. Omitted when empty so earlier batch identities
	// (a digest of the whole batch) stay valid.
	Decisions       []DecisionRequest       `json:"decisions,omitempty"`
	ReviewChecklist []ReviewChecklistResult `json:"review_checklist,omitempty"`
}

type ReviewChecklistResult struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Note     string `json:"note,omitempty"`
	Route    string `json:"route"`
	Reviewed bool   `json:"reviewed"`
}

// CarriesNothing reports an approval the agent has nothing to act on. A
// checklist item left unreviewed is something to tell the user.
func (b Batch) CarriesNothing() bool {
	unreviewed := slices.ContainsFunc(b.ReviewChecklist, func(item ReviewChecklistResult) bool { return !item.Reviewed })
	return b.Disposition == "approve" && len(b.Comments) == 0 && strings.TrimSpace(b.Summary) == "" && len(b.Decisions) == 0 && len(b.SkillIDs) == 0 && !unreviewed
}

func digest(value any) string {
	encoded, _ := json.Marshal(value)
	hash := sha256.Sum256(encoded)
	return hex.EncodeToString(hash[:])
}

var snapshotIDPattern = regexp.MustCompile(`^snapshot_[0-9a-f]{64}$`)
var batchIDPattern = regexp.MustCompile(`^batch_[0-9a-f]{64}$`)
var threadIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)

func ValidThreadReferences(threadID string, relatedIDs []string) bool {
	if len(relatedIDs) > 8 {
		return false
	}
	seen := make(map[string]bool, len(relatedIDs))
	for _, id := range relatedIDs {
		if id == threadID || seen[id] || !threadIDPattern.MatchString(id) {
			return false
		}
		seen[id] = true
	}
	return true
}

//nolint:gocyclo // The full publication schema is checked before a batch is trusted.
func validateBatch(batch Batch) error {
	if batch.Version != 1 || !reviewIDPattern.MatchString(batch.ReviewID) || !snapshotIDPattern.MatchString(batch.SnapshotID) || batch.Round < 1 {
		return fmt.Errorf("invalid review batch identity")
	}
	switch batch.Disposition {
	case "comment", "approve", "request_changes":
	default:
		return fmt.Errorf("invalid review disposition")
	}
	if len(batch.Comments) > 5000 || len(batch.SkillIDs) > 100 || len(batch.Summary) > 64*1024 || len(batch.Decisions) > 200 || len(batch.ReviewChecklist) > 100 {
		return fmt.Errorf("review batch exceeds limits")
	}
	checklistIDs := map[string]bool{}
	for _, item := range batch.ReviewChecklist {
		if item.ID == "" || len(item.ID) > 256 || item.Title == "" || len(item.Title) > 800 || item.Note != "" && len(item.Note) > 4000 || item.Route == "" || len(item.Route) > 8192 || checklistIDs[item.ID] {
			return fmt.Errorf("invalid review checklist")
		}
		checklistIDs[item.ID] = true
	}
	seen := map[string]bool{}
	for _, c := range batch.Comments {
		if c.ID == "" || len(c.ID) > 256 || seen[c.ID] || c.Body == "" || len(c.Body) > 64*1024 || c.Revision < 0 {
			return fmt.Errorf("invalid human comment")
		}
		seen[c.ID] = true
		if !ValidLabel(c.Label) {
			return fmt.Errorf("invalid comment label")
		}
		if len(c.RelatedThreadIDs) > 0 && (c.Pin == nil || !ValidThreadReferences(c.ID, c.RelatedThreadIDs)) {
			return fmt.Errorf("invalid related threads")
		}
		if len(c.RecordedSteps) > 0 && (c.Pin == nil || !ValidRecordedSteps(c.RecordedSteps)) {
			return fmt.Errorf("invalid recorded steps")
		}
		if len(c.StepRecordings) > 0 && (c.Pin == nil || len(c.RecordedSteps) > 0 || !ValidStepRecordings(c.StepRecordings)) {
			return fmt.Errorf("invalid step recordings")
		}
		for _, name := range []string{c.Path, c.OldPath} {
			// A file outside the repository is keyed by its clean absolute
			// path; anything else must stay inside the review's root.
			if name != "" && (path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || strings.ContainsAny(name, "\\\x00")) {
				return fmt.Errorf("invalid comment path")
			}
		}
	}
	return nil
}

// Only a human edit creates new learning evidence; automatic reanchoring does not.
func revisionHash(comment Comment) string { return digest(comment.Body) }

// SummaryCommentID is the review-level comment carrying the reviewer's
// summary; every publication delivers it, since each summary is new.
const SummaryCommentID = "review-summary"

// deliveryHash covers what the agent must act on: a change to any of it is
// delivered again, while only a body change is a new learning revision.
func deliveryHash(c Comment) string {
	return digest(struct {
		Body                               string
		Label, Verdict                     string
		Blocking, ClaimUnchanged, Outdated bool
		RelatedThreadIDs                   []string         `json:",omitempty"`
		RecordedSteps                      []RecordedStep   `json:",omitempty"`
		StepRecordings                     [][]RecordedStep `json:",omitempty"`
	}{c.Body, c.Label, c.Verdict, c.Blocking, c.ClaimUnchanged, c.Outdated, c.RelatedThreadIDs, c.RecordedSteps, c.StepRecordings})
}

// stateChanged reports whether c differs from what the agent last received:
// changed review state, or reopened after the previous publication left it out.
// Journals written before Seen existed compare with the last delivered copy.
func stateChanged(previous, c Comment, lastSeen map[string]string) bool {
	if (previous.Pin == nil) != (c.Pin == nil) {
		return true
	}
	if c.Pin != nil && pinEvidenceChanged(previous.Pin, c.Pin) {
		return true
	}
	if lastSeen == nil {
		return revisionHash(previous) != revisionHash(c) || !slices.Equal(previous.RelatedThreadIDs, c.RelatedThreadIDs) ||
			!slices.Equal(previous.RecordedSteps, c.RecordedSteps) ||
			!slices.EqualFunc(previous.StepRecordings, c.StepRecordings, slices.Equal[[]RecordedStep])
	}
	hash, open := lastSeen[c.ID]
	return !open || hash != deliveryHash(c)
}

func pinEvidenceChanged(previous, current *PinContext) bool {
	if previous.Route != current.Route || previous.RouteVariant != current.RouteVariant ||
		previous.Selector != current.Selector || previous.ComponentSource != current.ComponentSource ||
		len(previous.AdditionalTargets) != len(current.AdditionalTargets) ||
		len(previous.Captures) != len(current.Captures) {
		return true
	}
	for i, capture := range current.Captures {
		if previous.Captures[i].ID != capture.ID {
			return true
		}
	}
	for i, target := range current.AdditionalTargets {
		old := previous.AdditionalTargets[i]
		if old.ID != target.ID || pinEvidenceChanged(&old.PinContext, &target.PinContext) {
			return true
		}
	}
	return false
}

// ValidLabel reports whether label is a review comment label: none, or one
// of the conventional-comment kinds Hunkyard offers.
func ValidLabel(label string) bool {
	switch label {
	case "", "nit", "issue", "suggestion", "praise", "question":
		return true
	}
	return false
}
