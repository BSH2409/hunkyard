package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/BSH2409/hunkyard/internal/feedback"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/diff"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

// ErrNoChangedFiles is returned by DetectVCSChanges when the working tree and
// branch contain no changes against the base ref (or all changes are filtered
// out by ignore patterns). Callers can detect this via errors.Is to surface a
// user-friendly message instead of a generic init failure.
var ErrNoChangedFiles = errors.New("no changed files detected (after applying ignore patterns)")

// lazyFileThreshold is the maximum number of files to eagerly load
// content and diffs for. Files beyond this threshold are loaded on demand
// when the user expands them in the UI. Kept modest so large doc PRs don't
// pay full parse/network cost up front; the frontend also defers collapsed
// file bodies in the DOM.
const lazyFileThreshold = 25

// computeFileHash returns the hex-encoded SHA256 hash of data.
func computeFileHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// fileHash returns a stable, prefixed hash string for file content tracking.
// It delegates to computeFileHash and adds a "sha256:" prefix to distinguish
// the hash algorithm used.
func fileHash(data []byte) string {
	return "sha256:" + computeFileHash(data)
}

// randomID generates a random ID with the given prefix using crypto/rand.
// Format: prefix + 6 hex characters (3 random bytes).
func randomID(prefix string) string {
	var b [3]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

// RandomCommentID returns a random file/line comment ID (e.g. "c_a3f8b2").
func RandomCommentID() string { return randomID("c_") }

// randomReviewCommentID returns a random review-level comment ID (e.g. "r_b4c9e1").
func randomReviewCommentID() string { return randomID("r_") }

// RandomReplyID returns a random reply ID (e.g. "rp_d7e2a0").
func RandomReplyID() string { return randomID("rp_") }

// Reply represents a single reply in a comment thread.
type Reply struct {
	AuthorKind string `json:"author_kind,omitempty"`
	ID         string `json:"id"`
	Body       string `json:"body"`
	Author     string `json:"author,omitempty"`
	CreatedAt  string `json:"created_at"`
	// ReviewRound is the review round during which this reply was authored.
	// Used by the per-round timeline to scope reply visibility independently
	// of the parent comment. Legacy replies (no field set) are treated as
	// belonging to the parent's ReviewRound — see commentsAtOrBeforeRound.
	ReviewRound int `json:"review_round,omitempty"`
	// ResolvedRound is the review round during which this reply was resolved
	// (mirrors Comment.ResolvedRound). Currently set only via the parent
	// comment's resolve transitions; reserved for future per-reply resolution.
	ResolvedRound int   `json:"resolved_round,omitempty"`
	GitHubID      int64 `json:"github_id,omitempty"`

	// LastPushedBodyHash is a short stable digest of Body at the time of
	// the most recent successful push (POST or PATCH) to GitHub. Used by
	// `hunkyard push` to detect locally-edited replies that need a PATCH.
	// Empty means "not yet pushed" — divergence detection treats hash("")
	// as the prior value, so a record with GitHubID != 0 and empty hash
	// will PATCH on next push (the local body is canonical).
	LastPushedBodyHash string `json:"last_pushed_body_hash,omitempty"`
}

// DOMAnchor identifies a DOM element for a live-mode pin.
// Nil on all code-review comments. The existing Comment.Anchor field
// (a textual line-anchor string for drift correction) is unrelated and
// is left unchanged.
type DOMAnchor struct {
	Pathname     string    `json:"pathname"`
	RouteVariant string    `json:"route_variant,omitempty"`
	CSSSelector  string    `json:"css_selector"`
	TagChain     []string  `json:"tag_chain"`
	Area         *LiveArea `json:"area,omitempty"`

	// Cheap fallback fields for drifted-recoverable resolution.
	AccessibleName    string `json:"accessible_name,omitempty"`
	Role              string `json:"role,omitempty"`
	Landmark          string `json:"landmark,omitempty"`
	ShadowTargetLabel string `json:"shadow_target_label,omitempty"`
	ComponentKey      string `json:"component_key,omitempty"`

	OuterHTML string `json:"outer_html"`
	// Screenshot was a base64-encoded JPEG previously captured at pin
	// authoring time. Removed: capture has been visually broken for
	// multiple iterations and the data inflated review.json without
	// adding any value the rendered review actually used. Legacy review
	// files containing a "screenshot" key still load: encoding/json
	// silently ignores unknown fields by default.
	ViewportWidth  int `json:"viewport_width"`
	ViewportHeight int `json:"viewport_height"`

	// Fingerprint is what the element looked like when it was pinned; the
	// page compares it with the element it finds later to decide whether
	// the pin is current or outdated.
	Fingerprint *PinFingerprint `json:"fingerprint,omitempty"`
}

// Comment represents a single inline review comment.
type Comment struct {
	// Label classifies a review comment (feedback.ValidLabel); Blocking marks
	// one that must be resolved before approval.
	Label    string `json:"label,omitempty"`
	Blocking bool   `json:"blocking,omitempty"`
	// ClaimUnchangedRound is the round in which the agent replied to this
	// comment but left the commented code byte-for-byte unchanged.
	ClaimUnchangedRound int    `json:"claim_unchanged_round,omitempty"`
	AuthorKind          string `json:"author_kind,omitempty"`
	// Source marks a machine-authored comment ("tool" or "rule") and
	// SourceRef names the tool or rule; Verdict is the reviewer's
	// "confirmed" or "dismissed" on a rule finding.
	Source      string `json:"source,omitempty"`
	SourceRef   string `json:"source_ref,omitempty"`
	Verdict     string `json:"verdict,omitempty"`
	ID          string `json:"id"`
	ContentID   string `json:"content_id,omitempty"`
	ViewID      string `json:"view_id,omitempty"`
	StartLine   int    `json:"start_line"`
	EndLine     int    `json:"end_line"`
	Side        string `json:"side,omitempty"`
	Body        string `json:"body"`
	Quote       string `json:"quote,omitempty"`
	QuoteOffset *int   `json:"quote_offset,omitempty"`
	Anchor      string `json:"anchor,omitempty"`
	Drifted     bool   `json:"drifted,omitempty"`
	// DriftedOnRound is set to the review round that newly classified this pin
	// as Drifted. Used to surface "Drifted on round N" in the live-mode side
	// panel. Zero (omitempty) means "not stamped". Distinct from `Drifted bool`
	// so we can show "drifted earlier" vs "drifted just now" without ambiguity.
	DriftedOnRound int    `json:"drifted_on_round,omitempty"`
	Author         string `json:"author,omitempty"`
	Scope          string `json:"scope,omitempty"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
	Resolved       bool   `json:"resolved,omitempty"`
	// ResolvedRound is the review round during which Resolved transitioned
	// false -> true. Cleared to 0 when Resolved transitions back to false.
	// Legacy comments lacking this field are treated as zero on read; the
	// timeline visibility filter falls back to round 1 for legacy resolved
	// comments (see commentsAtOrBeforeRound docs).
	ResolvedRound  int     `json:"resolved_round,omitempty"`
	Live           bool    `json:"live,omitempty"`
	CarriedForward bool    `json:"carried_forward,omitempty"`
	ReviewRound    int     `json:"review_round,omitempty"`
	Replies        []Reply `json:"replies,omitempty"`
	GitHubID       int64   `json:"github_id,omitempty"`

	// LastPushedBodyHash is a short stable digest of Body at the time of
	// the most recent successful push (POST or PATCH) to GitHub. Used by
	// `hunkyard push` to detect locally-edited comments that need a PATCH.
	// Empty means "not yet pushed" — a record with GitHubID != 0 and empty
	// hash will PATCH on next push (the local body is canonical).
	LastPushedBodyHash string `json:"last_pushed_body_hash,omitempty"`

	// HeadSHA is the head SHA of the focus when this comment was authored.
	// Empty for working-tree comments and for pre-feature comments.
	HeadSHA string `json:"head_sha,omitempty"`

	// DiffScope tags which range scope this comment belongs to:
	// "layer", "full_stack", or "" (working tree / pre-feature).
	// Distinct from Comment.Scope ("line" | "file" | "review").
	DiffScope string `json:"diff_scope,omitempty"`

	// DOMAnchor is non-nil iff this comment is a live-mode pin.
	// For code-review comments DOMAnchor is always nil.
	DOMAnchor         *DOMAnchor                `json:"dom_anchor,omitempty"`
	AdditionalTargets []PinTarget               `json:"additional_targets,omitempty"`
	RelatedThreadIDs  []string                  `json:"related_thread_ids,omitempty"`
	RecordedSteps     []feedback.RecordedStep   `json:"recorded_steps,omitempty"`
	StepRecordings    [][]feedback.RecordedStep `json:"step_recordings,omitempty"`
	PinCaptures       []PinCapture              `json:"pin_captures,omitempty"`
	// PinScreenshot is the captured page for a live/preview pin; when
	// capture failed, ScreenshotStatus is "failed" and ScreenshotReason says why.
	PinScreenshot *PinScreenshot `json:"pin_screenshot,omitempty"`
	// PinStatus is PinCurrent or PinOutdated as last reported by the page,
	// on review round PinCheckedRound. Empty means never checked.
	PinStatus        string `json:"pin_status,omitempty"`
	PinCheckedRound  int    `json:"pin_checked_round,omitempty"`
	ScreenshotStatus string `json:"screenshot_status,omitempty"`
	ScreenshotReason string `json:"screenshot_reason,omitempty"`

	// PinNumber is a monotonic, review-scoped integer assigned at live-pin
	// creation, so reviewers can refer to "pin #7" regardless of route. Set
	// only on comments where DOMAnchor != nil. Zero (omitempty) for code
	// comments and for any legacy live pin lacking a number.
	PinNumber int `json:"pin_number,omitempty"`

	// FocusKey identifies the *view* this comment was authored in.
	// Comments are visible only when the current focus's key matches.
	//   ""                            — working-tree / pre-feature
	//   "pr:<num>"                    — range focus with a known PR number
	//   "range:<base_sha>..<head_sha>"     — range focus without PR number (full 40-char SHAs)
	FocusKey string `json:"focus_key,omitempty"`
}

// SSEEvent is sent to the browser via server-sent events.
type SSEEvent struct {
	Type     string `json:"type"`
	Filename string `json:"filename"`
	Content  string `json:"content"`
	// Round is non-zero for live-mode round-start events; carries the
	// round number that just started.
	Round int `json:"round,omitempty"`
}

// FileEntry holds the state for a single file in a review session.
type FileEntry struct {
	Path     string    `json:"path"`               // relative (e.g., "auth/middleware.go")
	AbsPath  string    `json:"-"`                  // absolute on disk
	Status   string    `json:"status"`             // "added", "modified", "deleted", "renamed", "untracked"
	OldPath  string    `json:"old_path,omitempty"` // previous path when renamed
	FileType string    `json:"file_type"`          // "markdown" or "code"
	Content  string    `json:"-"`                  // current file content
	FileHash string    `json:"-"`                  // sha256 hash of content
	Comments []Comment `json:"-"`                  // this file's comments

	// Diff hunks for code files (from git diff)
	DiffHunks []vcs.DiffHunk `json:"-"`

	// Multi-round (markdown files only)
	PreviousContent  string    `json:"-"`
	PreviousComments []Comment `json:"-"`
	// roundBaseline is set once PreviousContent holds what the reviewer saw
	// this round (files mode), so later edits in the same round keep it.
	roundBaseline bool

	// Lazy loading: when true, Content and DiffHunks are not yet populated.
	// Call ensureLoaded() before accessing them. Only used when >lazyFileThreshold files.
	// Content, FileHash, DiffHunks and Lazy are published together under
	// Session.mu (see finishLoad), so readers must hold that lock.
	Lazy     bool      `json:"-"`
	loadOnce sync.Once // guards one-time loading of content + diffs
	loadErr  error     // error from loading, if any

	// Stats for lazy files (populated from git diff --numstat)
	LazyAdditions int `json:"-"`
	LazyDeletions int `json:"-"`

	// Orphaned: file has comments in the review file but is no longer in the session's
	// file list (e.g., added on branch then deleted). No content or diff available.
	Orphaned bool `json:"-"`
}

// ensureFileLoaded loads a lazy file using the session's current focus.
// Range/--pr focus reads content and diffs at HeadSHA/BaseSHA (including
// --remote via readFileAtSHAForFocus). Working-tree focus reads the disk path.
//
// Callers must not hold s.mu: the loaders take it exclusively to publish.
func (s *Session) ensureFileLoaded(f *FileEntry) error {
	if f == nil {
		return nil
	}
	s.mu.RLock()
	lazy := f.Lazy
	focus := s.Focus
	repoRoot := s.RepoRoot
	baseRef := s.BaseRef
	vc := s.VCS
	s.mu.RUnlock()

	if !lazy {
		return nil
	}
	if focus.Kind == FocusRange {
		return f.ensureLoadedAtRange(s, focus, repoRoot, vc)
	}
	return f.ensureLoaded(s, repoRoot, baseRef, vc)
}

// ensureFilesLoaded loads every lazy file of files, diffing working-tree
// files together when the VCS can.
func (s *Session) ensureFilesLoaded(files []*FileEntry) error {
	s.mu.RLock()
	focus, repoRoot, baseRef, vc := s.Focus, s.RepoRoot, s.BaseRef, s.VCS
	lazy, changes := []*FileEntry{}, []vcs.FileChange{}
	for _, f := range files {
		if f != nil && f.Lazy {
			lazy = append(lazy, f)
			changes = append(changes, vcs.FileChange{Path: f.Path, OldPath: f.OldPath, Status: f.Status})
		}
	}
	s.mu.RUnlock()

	if focus.Kind != FocusRange {
		if hunks := batchedWorkingTreeHunks(vc, repoRoot, baseRef, changes); hunks != nil {
			for _, f := range lazy {
				if err := f.loadWorkingTree(s, func() []vcs.DiffHunk { return hunks[f.Path] }); err != nil {
					return err
				}
			}
			return nil
		}
	}
	for _, f := range lazy {
		if err := s.ensureFileLoaded(f); err != nil {
			return err
		}
	}
	return nil
}

// isLazy reads fe.Lazy under s.mu so the check is ordered against the publish
// in finishLoad.
func (s *Session) isLazy(fe *FileEntry) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return fe.Lazy
}

// finishLoad publishes the result of a lazy load onto fe under s.mu — the same
// lock every FileEntry reader holds (snapshotForWrite, GetFileSnapshot,
// GetFileDiffSnapshot). The loaders do their I/O unlocked and call this once,
// so a concurrent reader — most notably the debounced WriteFiles timer — sees
// either the unloaded entry or the fully loaded one, never a torn mix.
func (s *Session) finishLoad(fe *FileEntry, content, hash string, hunks []vcs.DiffHunk) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fe.Content = content
	fe.FileHash = hash
	fe.DiffHunks = hunks
	if fe.FileType == "binary" {
		fe.DiffHunks = nil
	}
	fe.Lazy = false
}

// ensureLoaded loads content and diff hunks for a lazy file on first access
// from the working tree. For non-lazy files, this is an immediate no-op.
// The vcs parameter is used for computing diffs; pass nil to fall back to
// the git package-level functions (backward compat for tests).
func (fe *FileEntry) ensureLoaded(s *Session, repoRoot, baseRef string, v vcs.VCS) error {
	return fe.loadWorkingTree(s, func() []vcs.DiffHunk {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return fe.diffHunks(ctx, repoRoot, baseRef, v)
	})
}

// loadWorkingTree loads a lazy file, taking the hunks of a file that is not
// new from diff.
func (fe *FileEntry) loadWorkingTree(s *Session, diff func() []vcs.DiffHunk) error {
	if !s.isLazy(fe) {
		return nil
	}
	fe.loadOnce.Do(func() {
		var content, hash string
		var hunks []vcs.DiffHunk

		if fe.Status != "deleted" {
			data, err := os.ReadFile(fe.AbsPath)
			if err != nil {
				fe.loadErr = fmt.Errorf("reading %s: %w", fe.Path, err)
				return
			}
			content = string(data)
			hash = fileHash(data)
		}

		// Deleted files diff too: their hunks are the removed lines.
		if fe.Status == "added" || fe.Status == "untracked" {
			hunks = vcs.FileDiffUnifiedNewFile(content)
		} else {
			hunks = diff()
		}

		s.finishLoad(fe, content, hash, hunks)
	})
	return fe.loadErr
}

// ensureLoadedAtRange loads a lazy file from a fixed (BaseSHA, HeadSHA) range.
func (fe *FileEntry) ensureLoadedAtRange(s *Session, focus Focus, repoRoot string, v vcs.VCS) error {
	if !s.isLazy(fe) {
		return nil
	}
	fe.loadOnce.Do(func() {
		var content, hash string

		if fe.Status != "deleted" {
			data, err := s.readFileAtSHAForFocus(focus, focus.HeadSHA, fe.Path)
			if err != nil {
				fe.loadErr = fmt.Errorf("reading %s at %s: %w", fe.Path, focus.HeadSHA, err)
				return
			}
			if data == nil && s.RemoteFiles {
				// Remote fetch returning nil means the file really isn't present
				// at this SHA; treat it as a load error. (The eager path treats
				// remote nil as empty content too; aligning that is left for a
				// follow-up because this PR is about local submodule gitlinks.)
				fe.loadErr = fmt.Errorf("reading %s at %s: not found", fe.Path, focus.HeadSHA)
				return
			}
			// nil data from local git means the path is not a blob at this SHA
			// (e.g. a submodule gitlink). Treat it as empty content, matching the
			// eager-load path in buildFilesForFocus for local reads.
			content = string(data)
			hash = fileHash(data)
		}

		var hunks []vcs.DiffHunk
		switch {
		case fe.Status == "added" || fe.Status == "untracked":
			hunks = vcs.FileDiffUnifiedNewFile(content)
		case v == nil:
			fe.loadErr = fmt.Errorf("range lazy load requires VCS for %s", fe.Path)
			return
		default:
			h, err := v.FileDiffBetweenSHAs(fe.Path, fe.OldPath, focus.DiffBaseSHA(), focus.HeadSHA, repoRoot, false)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Warning: range diff failed for %s: %v\n", fe.Path, err)
			} else {
				hunks = h
			}
		}

		s.finishLoad(fe, content, hash, hunks)
	})
	return fe.loadErr
}

// diffHunks computes diff hunks via the vcs.VCS interface or git package-level fallback.
func (fe *FileEntry) diffHunks(ctx context.Context, repoRoot, baseRef string, vc vcs.VCS) []vcs.DiffHunk {
	hunks, err := diffHunksForFileCtx(ctx, fe.Path, fe.OldPath, fe.Status, baseRef, repoRoot, false, vc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: diff failed for %s: %v\n", fe.Path, err)
		return nil
	}
	return hunks
}

// diffHunksForFile returns diff hunks for a file, pairing old+new paths for renames.
func diffHunksForFile(path, oldPath, status, baseRef, repoRoot string, ignoreWhitespace bool, vc vcs.VCS) ([]vcs.DiffHunk, error) {
	return diffHunksForFileCtx(context.Background(), path, oldPath, status, baseRef, repoRoot, ignoreWhitespace, vc)
}

func diffHunksForFileCtx(ctx context.Context, path, oldPath, status, baseRef, repoRoot string, ignoreWhitespace bool, v vcs.VCS) ([]vcs.DiffHunk, error) {
	if status == "renamed" && oldPath != "" {
		return vcs.FileDiffUnifiedCtx(ctx, path, oldPath, baseRef, repoRoot, ignoreWhitespace)
	}
	if v != nil {
		return v.FileDiffUnifiedCtx(ctx, path, baseRef, repoRoot, ignoreWhitespace)
	}
	return vcs.FileDiffUnifiedCtx(ctx, path, "", baseRef, repoRoot, ignoreWhitespace)
}

// Session is the top-level state manager for a multi-file review.
type Session struct {
	VCS             vcs.VCS // nil for non-VCS sessions (e.g. files mode without a repo)
	Files           []*FileEntry
	Mode            string   // "files" (explicit markdown files) or "git" (auto-detected from git)
	CLIArgs         []string // original file arguments passed on the command line
	SessionKey      string   // stable ID for reconnect via hunkyard --session (set by daemon)
	CWD             string   // daemon working directory, recorded in review.json for hunkyard resume (set by daemon)
	Branch          string
	BaseRef         string
	BaseBranchName  string // display name of the base branch (e.g. "production", "master")
	RepoRoot        string
	OutputDir       string // custom output directory for the review file (empty = RepoRoot)
	toolMarks       map[string]ToolMarks
	decisions       []feedback.DecisionRequest
	reviewChecklist []ReviewChecklistItem
	// impactCache holds FileImpact results per path; impactGrep replaces
	// vcs.GrepTracked in tests.
	impactCache map[string]impactEntry
	impactGrep  func(ctx context.Context, dir string, words []string, exclude string) ([]vcs.GrepHit, error)
	// ruleChecker and ruleVerdictRecorder connect the review to the learned
	// preference checks (installed by the daemon; nil in tests and on
	// platforms without preferences).
	ruleChecker         RuleChecker
	ruleVerdictRecorder func(ruleID, verdict string) error
	ReviewDir           string // the review folder (~/.hunkyard/reviews/<key>/) holding review.json
	PlanDir             string // managed storage dir for plan mode (empty for git/files)
	ReviewRound         int
	IgnorePatterns      []string
	compareBaseRef      string // branch-history lower bound captured at launch

	// generatedRules is the parsed top-level .gitattributes, loaded once per
	// session. Used to flag files as linguist-generated so the frontend can
	// render them collapsed by default. Read-only after construction.
	generatedRules []vcs.GeneratedRule

	// Live-mode runtime fields. Zero values are safe for code reviews.
	ReviewType string // "", "live", or "preview"
	Origin     string // upstream URL, e.g. "http://localhost:3000"
	ProxyPort  int    // proxy server port; 0 for code reviews

	// liveRoundStart, when non-nil and ReviewType is "live" or
	// "preview", is invoked after ReviewRound is bumped. Production wiring
	// sets this in runServe before SetSession; tests assign it before
	// driving the session. Must be installed before the watcher goroutine
	// starts — read-only after.
	liveRoundStart func(prevRound, newRound int)

	// onRoundReady, when non-nil, is invoked from finishRoundComplete after a
	// review round becomes ready for the human. Production wires desktop
	// notifications here. Must be installed before the watcher starts —
	// read-only after.
	onRoundReady func(round int)

	reviewComments []Comment

	// roundBusy is set while a round transition is applied (pause.go).
	roundBusy atomic.Bool
	// gitWatchTicks counts the git watcher's ticks; a count of 2 means the
	// first tick, which takes the baseline, has finished.
	gitWatchTicks atomic.Int64

	// Activity that keeps the review from pausing (activity.go).
	activityMu      sync.Mutex
	lastActivity    time.Time
	activityPath    string
	activityWritten time.Time

	// stale records that the working tree changed outside an agent round;
	// the page offers Refresh instead of redrawing. Guarded by mu.
	stale bool
	// loadedTree is the tree the review last loaded, until the watcher takes
	// it as its baseline. Guarded by mu.
	loadedTree *treeReading

	// Working-tree snapshot shared by scope, commit and file requests
	// (wt_snapshot.go); guarded by snapMu, not mu.
	snapMu    sync.Mutex
	snap      *wtSnapshot
	snapStale bool
	// snapGen counts invalidations, so a reading that overlapped one stays stale.
	snapGen    uint64
	snapFlight flightGroup
	// slowWalkInterval and waitingWalkInterval override the git watcher's
	// tree-walk intervals (tests); zero uses the defaults in watch.go.
	slowWalkInterval    time.Duration
	waitingWalkInterval time.Duration
	// rangeCache holds change lists, counts and hunks for immutable commits
	// and ranges (range_cache.go); created on first use under snapMu.
	rangeCache *bytesLRU
	// lastProbe caches the snapshot key for keyProbeReuse.
	lastProbe   wtSnapshotKey
	lastProbeAt time.Time

	// RoundSnapshots is in-memory state populated from <folder>/snapshots.json
	// at boot. Persisted via SaveSnapshotsFile; never written into review.json.
	//
	// Lock contract: read/write under s.mu, EXCEPT during construction
	// (NewSessionFromFiles, before SetSession) where the caller is the only
	// goroutine that could observe it.
	RoundSnapshots map[string]map[int]RoundSnapshot

	// sessionStarted is set (atomically) by Server.SetSession to mark the
	// transition from constructor-time (single-goroutine) to runtime
	// (multi-goroutine). loadHunkyardJSON checks this flag to enforce its
	// pre-SetSession-only contract. 0 = pre-SetSession, 1 = post-SetSession.
	sessionStarted atomic.Uint32

	// deletedCommentIDs tracks IDs of file comments deleted in-memory but not
	// yet written to disk. Keyed by file path -> set of comment IDs. buildHunkyardJSON's
	// applyDeletedCommentIDs drops them after merging with disk.
	deletedCommentIDs map[string]map[string]struct{}

	// pendingRemoteDeletes is the GitHub comment delete queue. A concurrent
	// push may drain it on disk, so lastLoadedPendingDeletes prevents daemon
	// writes from resurrecting already-completed operations.
	pendingRemoteDeletes     []RemoteRef
	lastLoadedPendingDeletes map[RemoteRef]struct{}

	deletedRecords            []deletedRecord
	onDeletedCommentForgotten func(Comment)

	mu          sync.RWMutex
	subscribers map[chan SSEEvent]struct{}
	subMu       sync.Mutex
	writeTimer  *time.Timer
	writeGen    int
	// writeMu serializes debounced WriteFiles() calls with ClearAllComments
	// so a stale in-flight write cannot recreate the review file after it has
	// been deleted. time.Timer.Stop() does not wait for callbacks already
	// executing, so the writeGen check alone is not sufficient to prevent a
	// snapshot-taken-before-clear from resurrecting the file.
	writeMu               sync.Mutex
	pendingWrite          bool
	changeSeq             int // counts changes that need a write, so a save can tell whether it is complete
	roundComplete         chan struct{}
	pollInterval          time.Duration // watcher tick; 0 means 1s (tests shorten it)
	pendingEdits          int
	lastHunkyardJSONMtime time.Time     // mtime after our last WriteFiles(); used to detect external changes
	lastWritten           *writtenState // comments of the review.json last written or loaded
	awaitingFirstReview   bool          // true until first review-cycle completes
	waitingForAgent       bool          // true between finish (with unresolved comments) and round-complete
	planHook              string        // plan_mode | codex while a plan hook waits on review-cycle
	browserClients        int32         // number of connected SSE browser clients (atomic)

	// Focus is the discriminator that selects what the session is showing.
	// Defaults to FocusWorkingTree (today's behavior). Range-mode sessions
	// (--pr / --range) populate this with FocusRange and the SHAs.
	// Read/write under s.mu — see GetSessionInfoScoped.
	Focus Focus

	// LastRangeFocus is the most recent FocusRange the session was on, set
	// every time SetFocus transitions OUT of range mode (e.g. user clicks
	// "Working tree"). Surfaced via /api/session so the frontend can render
	// a "Resume PR #N" pill in working-tree mode.
	LastRangeFocus *Focus

	// RemoteFiles, when true, routes pull-request file content reads through
	// the GitHub API instead of `git show <sha>:<path>`. Diffs and
	// changed-file lists still use local git.
	// Set from --remote at startup; not mutated afterwards.
	RemoteFiles bool

	// remoteFileCache memoizes (sha,path) -> []byte to avoid repeat API
	// calls within a single session. Keyed by sha + "\x00" + path.
	// Bounded LRU; see remoteFileCacheCap.
	remoteFileCache *bytesLRU
}

// HunkyardJSON is the on-disk format for review files.
type HunkyardJSON struct {
	Branch         string                      `json:"branch"`
	BaseRef        string                      `json:"base_ref"`
	UpdatedAt      string                      `json:"updated_at"`
	ReviewRound    int                         `json:"review_round"`
	ReviewComments []Comment                   `json:"review_comments,omitempty"`
	CliArgs        []string                    `json:"cli_args,omitempty"`
	Files          map[string]HunkyardJSONFile `json:"files"`

	// CWD is the directory the daemon ran in. The session key is a hash of it,
	// so it cannot be recovered from the key alone — `hunkyard resume` reads it to
	// restart a review from a different directory. Absent in reviews written
	// before this field existed; such reviews resume in the current directory.
	CWD string `json:"cwd,omitempty"`

	// Root is the folder the paths in Files start at: the repository, the
	// folder of the first reviewed file outside git, or the plan's folder.
	Root string `json:"root,omitempty"`

	// ActiveDiffScope is the most recent focus diff_scope from this session.
	// Read by `hunkyard push` to gate full-stack pushes; "" indicates working-tree mode.
	ActiveDiffScope string `json:"active_diff_scope,omitempty"`

	PendingRemoteDeletes []RemoteRef `json:"pending_remote_deletes,omitempty"`

	// ReviewType distinguishes review modes. "" (zero value) = code review.
	// "live" = live mode. Omitted from JSON when empty for back-compat.
	ReviewType string `json:"review_type,omitempty"`

	// Origin is the upstream URL for live reviews (e.g. "http://localhost:3000").
	// Empty for code reviews.
	Origin string `json:"origin,omitempty"`

	// ToolMarks holds line marks imported by `hunkyard annotate`, keyed by
	// tool name (for example uncovered changed lines from a coverage run).
	ToolMarks map[string]ToolMarks `json:"tool_marks,omitempty"`

	// Decisions are `hunkyard ask` requests and the reviewer's answers.
	Decisions       []feedback.DecisionRequest `json:"decisions,omitempty"`
	ReviewChecklist []ReviewChecklistItem      `json:"review_checklist,omitempty"`
}

// remoteForgeGitHub tags pending deletes for GitHub review comments. Review
// files written by older builds may hold entries for other providers; push
// ignores and preserves them.
const remoteForgeGitHub = "github"

// GitHubRemoteDeletes returns the pending GitHub delete operations.
func GitHubRemoteDeletes(cj HunkyardJSON) []RemoteRef {
	var refs []RemoteRef
	for _, ref := range cj.PendingRemoteDeletes {
		if ref.Forge == remoteForgeGitHub {
			refs = append(refs, ref)
		}
	}
	return refs
}

// ReplaceGitHubRemoteDeletes replaces the GitHub queue and preserves any
// other entries.
func ReplaceGitHubRemoteDeletes(cj *HunkyardJSON, replacement []RemoteRef) {
	kept := cj.PendingRemoteDeletes[:0]
	for _, ref := range cj.PendingRemoteDeletes {
		if ref.Forge != remoteForgeGitHub {
			kept = append(kept, ref)
		}
	}
	kept = append(kept, replacement...)
	cj.PendingRemoteDeletes = kept
}

// HunkyardJSONFile is the per-file section in review files.
type HunkyardJSONFile struct {
	Status   string    `json:"status"`
	FileHash string    `json:"file_hash"`
	Comments []Comment `json:"comments"`
}

// populateLazyFile fills stats for a file that will be loaded on demand.
// When diskFallback is true (working-tree focus), missing numstat for
// added/untracked files is estimated from the on-disk file. Range/--pr
// focus must pass false so dirty trees / --remote don't contaminate stats.
func populateLazyFile(fe *FileEntry, fc vcs.FileChange, numstats map[string]vcs.NumstatEntry, diskFallback bool) {
	fe.Lazy = true
	fe.Comments = []Comment{}
	if ns, ok := numstats[fc.Path]; ok {
		fe.LazyAdditions = ns.Additions
		fe.LazyDeletions = ns.Deletions
	} else if diskFallback && fe.FileType != "binary" && (fc.Status == "untracked" || fc.Status == "added") {
		if data, err := os.ReadFile(fe.AbsPath); err == nil {
			fe.LazyAdditions = strings.Count(string(data), "\n")
			if len(data) > 0 && data[len(data)-1] != '\n' {
				fe.LazyAdditions++
			}
		}
	}
}

func batchedWorkingTreeHunks(v vcs.VCS, root, baseRef string, changes []vcs.FileChange) map[string][]vcs.DiffHunk {
	bd, ok := v.(vcs.BatchDiffer)
	if !ok || len(changes) == 0 {
		return nil
	}
	base := baseRef
	if base == "" {
		base = "HEAD" // as the per-file diff does
	}
	hunks, err := bd.DiffAll(context.Background(), root, vcs.DiffSpec{Base: base, WholeAdded: true}, changes)
	if err != nil {
		return nil
	}
	return hunks
}

// populateEagerFile reads content and computes diffs for a file loaded at startup.
// batched holds hunks from batchedWorkingTreeHunks; when it is nil the file is
// diffed on its own through vc (nil falls back to the git package functions).
func populateEagerFile(fe *FileEntry, fc vcs.FileChange, baseRef, root string, vc vcs.VCS, batched map[string][]vcs.DiffHunk) bool {
	if fc.Status != "deleted" {
		data, err := os.ReadFile(fe.AbsPath)
		if err != nil {
			return false
		}
		fe.Content = string(data)
		fe.FileHash = fileHash(data)
	}

	// A deleted file's diff is its removed lines, as the watcher and base
	// changes compute it; without it the review shows only a placeholder.
	if fe.FileType != "binary" {
		switch {
		case batched != nil:
			fe.DiffHunks = batched[fc.Path]
		case fc.Status == "added" || fc.Status == "untracked":
			fe.DiffHunks = vcs.FileDiffUnifiedNewFile(fe.Content)
		default:
			populateEagerFileDiff(fe, fc, baseRef, root, vc)
		}
	}

	fe.Comments = []Comment{}
	return true
}

// populateEagerFileDiff computes diff hunks for an eager-loaded file.
func populateEagerFileDiff(fe *FileEntry, fc vcs.FileChange, baseRef, root string, vc vcs.VCS) {
	hunks, err := diffHunksForFile(fc.Path, fc.OldPath, fc.Status, baseRef, root, false, vc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: diff failed for %s: %v\n", fc.Path, err)
	} else {
		fe.DiffHunks = hunks
	}
}

// DetectVCSChanges resolves the base ref and returns the list of changed files using the vcs.VCS interface.
func DetectVCSChanges(vc vcs.VCS, root string, ignorePatterns []string) (branch, baseRef, resolvedBase string, changes []vcs.FileChange, err error) {
	branch, baseRef, resolvedBase, changes, _, err = detectVCSChangesAndScopes(vc, root, ignorePatterns)
	return branch, baseRef, resolvedBase, changes, err
}

func detectVCSChangesAndScopes(vc vcs.VCS, root string, ignorePatterns []string) (branch, baseRef, resolvedBase string, changes []vcs.FileChange, scopes []string, err error) {
	branch = vc.CurrentBranch()
	resolvedBase = vc.DefaultBranch()
	if branch != resolvedBase {
		baseRef, _ = vc.MergeBase(vc.DefaultBaseRef())
	}

	usedSnapshot := false
	if snapshotter, ok := vc.(vcs.InitialChangeSnapshotter); ok {
		changes, scopes, usedSnapshot, err = snapshotter.InitialChangesAndScopes(baseRef, root)
		if !usedSnapshot {
			changes = nil
			scopes = nil
		}
	}
	if !usedSnapshot && err == nil {
		if baseRef != "" {
			changes, err = vc.ChangedFilesFromBaseInDir(baseRef, root)
		} else {
			changes, err = vc.WorkingTreeChangesAgainstHEAD(root)
		}
	}
	if err != nil {
		return "", "", "", nil, nil, fmt.Errorf("detecting changes: %w", err)
	}
	changes = config.FilterIgnored(changes, ignorePatterns)

	if len(changes) == 0 {
		return "", "", "", nil, nil, ErrNoChangedFiles
	}
	return branch, baseRef, resolvedBase, changes, scopes, nil
}

// resolveSessionStartBaseRef pins BaseRef to HEAD when reviewing on the default
// branch. Without this, committing during a multi-round review clears the file
// list on round-complete because WorkingTreeChangesAgainstHEAD only diffs the
// working tree against the current HEAD.
func resolveSessionStartBaseRef(v vcs.VCS, branch, resolvedBase, baseRef, repoRoot string) (string, error) {
	if baseRef != "" || branch != resolvedBase {
		return baseRef, nil
	}
	if v == nil || v.Name() != "git" {
		return baseRef, nil
	}
	sha, err := vcs.HeadSHAInDir(repoRoot)
	if err != nil {
		return "", fmt.Errorf("resolving session start HEAD: %w", err)
	}
	return sha, nil
}

// changedFilesForSession returns changed files for git-mode refresh. When
// BaseRef is set (feature-branch merge-base or default-branch session start),
// diffs from that ref to the working tree; otherwise falls back to working-tree-only.
func changedFilesForSession(v vcs.VCS, baseRef, repoRoot string) ([]vcs.FileChange, error) {
	if baseRef != "" {
		return v.ChangedFilesFromBaseInDir(baseRef, repoRoot)
	}
	return v.WorkingTreeChangesAgainstHEAD(repoRoot)
}

// baseRefForWorkingTreeDiscovery returns the diff base for rebuilding the
// working-tree file list. On a feature branch this is always the merge-base
// with the default branch (not the session's current BaseRef, which may still
// hold a range-focus SHA). On the default branch it uses the session-pinned
// start HEAD when set.
func (s *Session) baseRefForWorkingTreeDiscovery(v vcs.VCS) (string, error) {
	s.mu.RLock()
	sessionBase := s.BaseRef
	branch := s.Branch
	s.mu.RUnlock()

	if branch != v.DefaultBranch() {
		return v.MergeBase(v.DefaultBaseRef())
	}
	if sessionBase != "" {
		return sessionBase, nil
	}
	return "", nil
}

// NewGitSession creates a session by auto-detecting changed files using the given VCS backend.
func NewGitSession(v vcs.VCS, ignorePatterns []string) (*Session, error) {
	return newGitSession(v, ignorePatterns, true)
}

// NewGitSessionLenient is like NewGitSession but tolerates an empty working tree.
// Used when --pr/--range focus will rebuild the file list via SetFocus.
func NewGitSessionLenient(v vcs.VCS, ignorePatterns []string) (*Session, error) {
	return newGitSession(v, ignorePatterns, false)
}

// newGitSession is the implementation behind NewGitSession. When
// requireChanges is false, an empty working-tree diff produces a session with
// no files instead of returning ErrNoChangedFiles — callers that apply a
// --pr/--range focus rebuild the file list via SetFocus, so the working-tree
// diff is irrelevant.
//
//nolint:gocyclo // Both launch modes share construction; range launches explicitly tolerate unavailable dirty comparisons.
func newGitSession(v vcs.VCS, ignorePatterns []string, requireChanges bool) (*Session, error) {
	root, err := v.RepoRoot()
	if err != nil {
		return nil, fmt.Errorf("not a %s repository: %w", v.Name(), err)
	}

	branch, baseRef, resolvedBase, changes, initialScopes, err := detectVCSChangesAndScopes(v, root, ignorePatterns)
	var filterErr *vcs.UnsupportedFilterError
	if !requireChanges && (errors.Is(err, ErrNoChangedFiles) || errors.As(err, &filterErr)) {
		// DetectVCSChanges zeroes its return values on the empty path; recover
		// the metadata so the session reports the correct branch/base.
		branch = v.CurrentBranch()
		resolvedBase = v.DefaultBranch()
		if branch != resolvedBase {
			baseRef, _ = v.MergeBase(v.DefaultBaseRef())
		}
		err = nil
	}
	if err != nil {
		return nil, err
	}

	baseRef, err = resolveSessionStartBaseRef(v, branch, resolvedBase, baseRef, root)
	if err != nil {
		return nil, err
	}

	genRules, _ := vcs.ParseGeneratedRules(root)

	s := &Session{
		VCS:                 v,
		Mode:                "git",
		Branch:              branch,
		BaseRef:             baseRef,
		compareBaseRef:      baseRef,
		BaseBranchName:      resolvedBase,
		RepoRoot:            root,
		ReviewRound:         1,
		IgnorePatterns:      ignorePatterns,
		generatedRules:      genRules,
		subscribers:         make(map[chan SSEEvent]struct{}),
		roundComplete:       make(chan struct{}, 1),
		awaitingFirstReview: true,
		Focus:               Focus{Kind: FocusWorkingTree, BaseRef: baseRef, BaseBranchName: resolvedBase},
	}

	var numstats map[string]vcs.NumstatEntry
	if len(changes) > lazyFileThreshold && baseRef != "" {
		var nsErr error
		numstats, nsErr = v.DiffNumstat(baseRef, root)
		if nsErr != nil {
			fmt.Fprintf(os.Stderr, "Warning: numstat failed: %v\n", nsErr)
		}
	}

	batched := batchedWorkingTreeHunks(v, root, baseRef, changes[:min(len(changes), lazyFileThreshold)])
	for i, fc := range changes {
		absPath := filepath.Join(root, fc.Path)
		fe := &FileEntry{
			Path:     fc.Path,
			OldPath:  fc.OldPath,
			AbsPath:  absPath,
			Status:   fc.Status,
			FileType: detectFileType(fc.Path),
		}

		if len(changes) > lazyFileThreshold && i >= lazyFileThreshold {
			populateLazyFile(fe, fc, numstats, true)
		} else if !populateEagerFile(fe, fc, baseRef, root, v, batched) {
			continue
		}
		s.Files = append(s.Files, fe)
	}
	if len(initialScopes) > 0 {
		s.seedSnapshotScopes(v, root, baseRef, initialScopes)
	}

	return s, nil
}

// canonicalAbsPath resolves p to an absolute path and evaluates symlinks.
// On macOS, /var/folders/... and /private/var/folders/... refer to the same
// location; normalizing here keeps filepath.Rel against git's repo root stable.
func canonicalAbsPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	// A missing path (a deleted file) resolves through its deepest existing
	// ancestor, so it canonicalizes like the repository root does: through
	// symlinks and, on Windows, 8.3 short names.
	dir, rest := abs, ""
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return abs, nil
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(resolved, rest), nil
		}
	}
}

// canonicalRepoRoot evaluates symlinks on a VCS repo root so it matches
// canonicalAbsPath output from expandAndDedupPaths.
func canonicalRepoRoot(root string) string {
	if root == "" {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return root
	}
	return resolved
}

// expandAndDedupPaths expands directory paths into files and deduplicates the result.
func expandAndDedupPaths(paths []string, ignorePatterns []string) ([]string, error) {
	var expandedPaths []string
	for _, p := range paths {
		absPath, err := canonicalAbsPath(p)
		if err != nil {
			return nil, fmt.Errorf("resolving path %s: %w", p, err)
		}
		info, err := os.Stat(absPath)
		if err != nil {
			return nil, fmt.Errorf("file not found: %s", p)
		}
		if info.IsDir() {
			expandedPaths = append(expandedPaths, walkDirectory(absPath, ignorePatterns)...)
		} else {
			expandedPaths = append(expandedPaths, absPath)
		}
	}

	seen := make(map[string]bool, len(expandedPaths))
	unique := expandedPaths[:0]
	for _, p := range expandedPaths {
		if !seen[p] {
			seen[p] = true
			unique = append(unique, p)
		}
	}
	return unique, nil
}

// resolveGitContext returns vcs.VCS repo state for file-mode sessions.
func resolveGitContext() (root, branch, baseRef, baseBranchName string, vc vcs.VCS) {
	vc = vcs.DetectVCS("")
	if vc == nil {
		return "", "", "", "", nil
	}
	root, _ = vc.RepoRoot()
	branch = vc.CurrentBranch()
	resolvedBase := vc.DefaultBranch()
	baseBranchName = resolvedBase
	if branch != resolvedBase {
		baseRef, _ = vc.MergeBase(vc.DefaultBaseRef())
	}
	return root, branch, baseRef, baseBranchName, vc
}

// NewSessionFromFiles creates a session from explicitly provided file or directory paths.
// When a directory is passed, all files within it are included recursively.
// The base branch is read from DefaultBranch(), which respects defaultBranchOverride
// set from the daemon's base branch.
func NewSessionFromFiles(paths []string, ignorePatterns []string) (*Session, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("no files provided")
	}

	expandedPaths, err := expandAndDedupPaths(paths, ignorePatterns)
	if err != nil {
		return nil, err
	}
	if len(expandedPaths) == 0 {
		return nil, fmt.Errorf("no files found")
	}

	root, branch, baseRef, baseBranchName, vc := resolveGitContext()
	if root == "" {
		root = filepath.Dir(expandedPaths[0])
	}
	root = canonicalRepoRoot(root)

	genRules, _ := vcs.ParseGeneratedRules(root)

	s := &Session{
		VCS:                 vc,
		Mode:                "files",
		Branch:              branch,
		BaseRef:             baseRef,
		BaseBranchName:      baseBranchName,
		RepoRoot:            root,
		ReviewRound:         1,
		IgnorePatterns:      ignorePatterns,
		generatedRules:      genRules,
		subscribers:         make(map[chan SSEEvent]struct{}),
		roundComplete:       make(chan struct{}, 1),
		awaitingFirstReview: true,
		Focus:               Focus{Kind: FocusWorkingTree, BaseRef: baseRef, BaseBranchName: baseBranchName},
	}

	for _, absPath := range expandedPaths {
		relPath := absPath
		if root != "" {
			if rel, err := filepath.Rel(root, absPath); err == nil {
				slash := filepath.ToSlash(rel)
				// On Windows filepath.Rel can succeed across drives /
				// short-name boundaries with a useless ../../../... result;
				// fall back to the absolute path in that case so downstream
				// (git diff, picker labels) at least sees a stable string.
				if strings.HasPrefix(slash, "../") || slash == ".." {
					relPath = filepath.ToSlash(absPath)
				} else {
					// Stored in review JSON (cross-platform artefact) and used as
					// the file key — keep separators POSIX on every host OS.
					relPath = slash
				}
			}
		}

		data, err := os.ReadFile(absPath)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", absPath, err)
		}

		fe := &FileEntry{
			Path:     relPath,
			AbsPath:  absPath,
			Status:   "modified",
			FileType: detectFileType(absPath),
			Content:  string(data),
			FileHash: fileHash(data),
			Comments: []Comment{},
		}

		if vc != nil && isRepositoryPath(relPath) {
			if fe.DiffHunks, err = documentDiffHunks(vc, root, baseRef, relPath); err != nil {
				return nil, err
			}
		}

		s.Files = append(s.Files, fe)
	}

	s.captureBaselineAndPersist()

	return s, nil
}

// documentDiffHunks is the Git diff of a file opened by name. A failed diff
// leaves the file reviewable without one; a content filter refuses it.
func documentDiffHunks(vc vcs.VCS, root, baseRef, path string) ([]vcs.DiffHunk, error) {
	if _, git := vc.(*vcs.GitVCS); git {
		if err := vcs.CheckWorkingTreeFilters(root, path); err != nil {
			return nil, err
		}
	}
	hunks, err := vc.FileDiffUnified(path, baseRef, root, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: diff failed for %s: %v\n", path, err)
		return nil, nil
	}
	return hunks, nil
}

// captureBaselineAndPersist captures the R1 baseline (idempotent so resumed
// sessions are unaffected) and best-effort writes the sidecar to disk.
//
// Skips the sidecar write when the identity would fall back to RepoRoot —
// this path runs before ApplySessionOverrides has a chance to assign
// ReviewDir / OutputDir. The first WriteFiles or round-complete will
// re-emit the sidecar at the canonical centralized path.
//
// Pre-SetSession only — caller is the constructor and no concurrent readers
// exist.
func (s *Session) captureBaselineAndPersist() {
	s.captureRoundSnapshot(s.ReviewRound)
	if s.ReviewDir == "" && s.OutputDir == "" {
		return
	}
	if len(s.RoundSnapshots) == 0 {
		return
	}
	identity := s.hunkyardJSONPath()
	// MIGRATION-REMOVAL: ensure folder layout up front so a stale flat
	// review file doesn't fail the sidecar write below.
	sidecar := ReviewPathsFor(identity).Snapshots
	if err := SaveSnapshotsFile(sidecar, SnapshotsFile{
		RoundSnapshots: CloneRoundSnapshots(s.RoundSnapshots),
	}); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: write snapshots sidecar at construction: %v\n", err)
	}
}

// walkDirectory recursively walks a directory and returns all file paths,
// skipping hidden directories and common non-text directories.
//
// Ordering: at each depth, recurse into subdirectories (alphabetical) before
// listing files (alphabetical). This matches the "directories before files at
// each depth" grouping users expect when passing a directory like `hunkyard .` —
// and the frontend now preserves backend order in files mode, so this is the
// single source of truth for display order.
func walkDirectory(dir string, ignorePatterns []string) []string {
	var files []string
	walkDirSubsFirst(dir, dir, ignorePatterns, &files)
	return files
}

// walkDirSubsFirst is the recursive helper for walkDirectory. It reads dir
// (os.ReadDir returns entries sorted by name), recurses into subdirectories
// first, then appends files. ignorePatterns are matched relative to root
// (the original argument), not the current dir. Best-effort: inaccessible
// directories are silently skipped.
func walkDirSubsFirst(dir, root string, ignorePatterns []string, out *[]string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return // best-effort: skip inaccessible dirs
	}
	var subdirs, fileEntries []os.DirEntry
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if e.IsDir() {
			if vcs.SkipDirs[name] {
				continue
			}
			if dirIgnored(filepath.Join(dir, name), root, ignorePatterns) {
				continue
			}
			subdirs = append(subdirs, e)
			continue
		}
		lowerName := strings.ToLower(name)
		if strings.HasSuffix(lowerName, ".min.js") || strings.HasSuffix(lowerName, ".min.css") {
			continue
		}
		if fileIgnored(filepath.Join(dir, name), root, ignorePatterns) {
			continue
		}
		fileEntries = append(fileEntries, e)
	}
	for _, d := range subdirs {
		walkDirSubsFirst(filepath.Join(dir, d.Name()), root, ignorePatterns, out)
	}
	for _, f := range fileEntries {
		*out = append(*out, filepath.Join(dir, f.Name()))
	}
}

// fileIgnored reports whether the file at full (relative to root) matches any
// ignore pattern. Best-effort: if the relative path can't be computed, the
// file is not skipped.
func fileIgnored(full, root string, ignorePatterns []string) bool {
	relPath, err := filepath.Rel(root, full)
	if err != nil {
		return false
	}
	for _, pat := range ignorePatterns {
		if config.MatchPattern(pat, relPath) {
			return true
		}
	}
	return false
}

// dirIgnored reports whether the directory at full (relative to root) matches
// any "dir/" ignore pattern. Non-slash-suffixed patterns (e.g. bare "node_modules")
// are intentionally skipped — they apply per-file via fileIgnored. Pruning only
// fires for explicit trailing-slash patterns. Best-effort: if the relative path
// can't be computed, the directory is not pruned.
func dirIgnored(full, root string, ignorePatterns []string) bool {
	relPath, err := filepath.Rel(root, full)
	if err != nil {
		return false
	}
	dirPath := filepath.ToSlash(relPath) + "/"
	for _, pat := range ignorePatterns {
		if !strings.HasSuffix(pat, "/") {
			continue
		}
		if config.MatchPattern(pat, dirPath) {
			return true
		}
	}
	return false
}

// isBinaryExtension returns true for file extensions that are typically binary.
func isBinaryExtension(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".ico", ".webp",
		".mp3", ".mp4", ".wav", ".avi", ".mov", ".mkv",
		".zip", ".tar", ".gz", ".bz2", ".xz", ".7z", ".rar",
		".exe", ".dll", ".so", ".dylib", ".bin",
		".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx",
		".woff", ".woff2", ".ttf", ".otf", ".eot",
		".pyc", ".class", ".o", ".a":
		return true
	}
	return false
}

// detectFileType returns "markdown" for .md files, "code" for everything else.
func detectFileType(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if isBinaryExtension(ext) {
		return "binary"
	}
	if ext == ".md" || ext == ".markdown" || ext == ".mdown" {
		return "markdown"
	}
	return "code"
}

// extractAnchor returns the joined text of lines[startLine..endLine] (1-indexed)
// from the given content. Returns empty string if lines are out of range.
func extractAnchor(content string, startLine, endLine int) string {
	if startLine <= 0 || endLine < startLine || content == "" {
		return ""
	}
	lines := diff.SplitLines(content)
	if startLine > len(lines) {
		return ""
	}
	end := endLine
	if end > len(lines) {
		end = len(lines)
	}
	return strings.Join(lines[startLine-1:end], "\n")
}

// AddComment adds a comment to a specific file.
func (s *Session) AddComment(filePath string, startLine, endLine int, side, body, quote, author string, contexts ...CommentContext) (Comment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.fileByPathLocked(filePath)
	if f == nil {
		return Comment{}, false
	}
	if !s.matchesCommentContextLocked(f, contexts) {
		return Comment{}, false
	}

	// For old-side comments, line numbers reference the base version of the file,
	// not the working tree. Extract anchor from the base ref content.
	var anchor string
	if side == "old" && s.BaseRef != "" {
		var baseContent string
		if s.VCS != nil {
			baseContent, _ = s.VCS.FileContentAtRef(filePath, s.BaseRef, s.RepoRoot)
		} else {
			baseContent = vcs.FileContentAtRef(filePath, s.BaseRef, s.RepoRoot)
		}
		anchor = extractAnchor(baseContent, startLine, endLine)
	} else {
		anchor = extractAnchor(f.Content, startLine, endLine)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	c := StampWithFocus(Comment{
		ID:          RandomCommentID(),
		ContentID:   commentContentID(f),
		ViewID:      s.viewIDLocked(),
		StartLine:   startLine,
		EndLine:     endLine,
		Side:        side,
		Body:        body,
		Quote:       quote,
		Anchor:      anchor,
		Author:      author,
		Scope:       "line",
		CreatedAt:   now,
		UpdatedAt:   now,
		ReviewRound: s.ReviewRound,
	}, s.Focus)
	f.Comments = append(f.Comments, c)
	s.scheduleWrite()
	return c, true
}

// AddFileComment adds a file-level comment (not tied to specific lines).
func (s *Session) AddFileComment(filePath, body, author string, contexts ...CommentContext) (Comment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.fileByPathLocked(filePath)
	if f == nil {
		return Comment{}, false
	}
	if !s.matchesCommentContextLocked(f, contexts) {
		return Comment{}, false
	}
	now := time.Now().UTC().Format(time.RFC3339)
	c := StampWithFocus(Comment{
		ID:          RandomCommentID(),
		ContentID:   commentContentID(f),
		ViewID:      s.viewIDLocked(),
		Body:        body,
		Author:      author,
		Scope:       "file",
		CreatedAt:   now,
		UpdatedAt:   now,
		ReviewRound: s.ReviewRound,
	}, s.Focus)
	f.Comments = append(f.Comments, c)
	s.scheduleWrite()
	return c, true
}

// AddLivePin appends a live-mode pin (zero lines, DOMAnchor set) to a
// file. If no FileEntry exists for filePath yet, one is auto-created — live
// sessions start with an empty Files slice and routes register lazily on
// first pin.
func (s *Session) AddLivePin(filePath, body, author string, anchor *DOMAnchor) (Comment, bool) {
	return s.addLivePin(filePath, author, Comment{Body: body, DOMAnchor: anchor})
}

func (s *Session) addLivePin(filePath, author string, c Comment) (Comment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !feedback.ValidThreadReferences("", c.RelatedThreadIDs) {
		return Comment{}, false
	}
	for _, id := range c.RelatedThreadIDs {
		file, index := s.locateFileCommentLocked("", id)
		if file == nil || file.Comments[index].DOMAnchor == nil {
			return Comment{}, false
		}
	}
	fe := s.fileByPathLocked(filePath)
	if fe == nil {
		fe = &FileEntry{
			Path:     filePath,
			FileType: "live-route",
			Status:   "added",
		}
		s.Files = append(s.Files, fe)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	c.ID = RandomCommentID()
	c.Author = author
	c.PinNumber = s.nextPinNumberLocked()
	c.CreatedAt = now
	c.UpdatedAt = now
	c.ReviewRound = s.ReviewRound
	fe.Comments = append(fe.Comments, c)
	s.scheduleWrite()
	return c, true
}

// nextPinNumberLocked returns one more than the highest pin number in the
// review. A gap left by a deleted pin is never filled, so "pin #N" keeps its
// meaning, and a pin that can still be restored holds its number.
func (s *Session) nextPinNumberLocked() int {
	highest := 0
	for _, file := range s.Files {
		for _, c := range file.Comments {
			highest = max(highest, c.PinNumber)
		}
	}
	for _, rec := range s.deletedRecords {
		highest = max(highest, rec.comment.PinNumber)
	}
	return highest + 1
}

// AddReviewComment adds a review-level comment (not tied to any file).
func (s *Session) AddReviewComment(body, author string) Comment {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC().Format(time.RFC3339)
	c := StampWithFocus(Comment{
		ID:          randomReviewCommentID(),
		Body:        body,
		Author:      author,
		Scope:       "review",
		CreatedAt:   now,
		UpdatedAt:   now,
		ReviewRound: s.ReviewRound,
	}, s.Focus)
	s.reviewComments = append(s.reviewComments, c)
	s.scheduleWrite()
	return c
}

// GetReviewComments returns a copy of all review-level comments visible
// in the current focus, with staleness annotated.
func (s *Session) GetReviewComments() []Comment {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Comment, 0, len(s.reviewComments))
	seen := make(map[string]struct{}, len(s.reviewComments))
	focusKey := focusKeyFor(s.Focus)
	for _, c := range s.reviewComments {
		if !visibleInFocusKey(c, focusKey, s.Focus) {
			continue
		}
		if c.ID != "" {
			if _, ok := seen[c.ID]; ok {
				continue
			}
			seen[c.ID] = struct{}{}
		}
		out = append(out, c)
	}
	return cloneCommentsWithReplies(out)
}

// UpdateReviewComment updates a review-level comment by ID.
func (s *Session) UpdateReviewComment(id, body string) (Comment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.reviewComments {
		if c.ID == id {
			s.reviewComments[i].Body = body
			s.reviewComments[i].AuthorKind = "human"
			s.reviewComments[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			s.scheduleWrite()
			return s.reviewComments[i], true
		}
	}
	return Comment{}, false
}

// DeleteReviewComment deletes a review-level comment by ID. Review-level
// comments are local-only (not synced to GitHub PR review comments), so a
// straight removal is safe — there is no upstream record to tombstone.
func (s *Session) DeleteReviewComment(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.reviewComments {
		if c.ID == id {
			s.deletedRecords = append(s.deletedRecords, deletedRecord{commentID: id, comment: c, index: i})
			s.reviewComments = append(s.reviewComments[:i], s.reviewComments[i+1:]...)
			s.scheduleWrite()
			return true
		}
	}
	return false
}

// ResolveReviewComment sets or clears the resolved flag on a review-level comment.
// On a false -> true transition, ResolvedRound is stamped from s.ReviewRound.
// On a true -> false transition, ResolvedRound is cleared to 0.
func (s *Session) ResolveReviewComment(id string, resolved bool) (Comment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.reviewComments {
		if c.ID == id {
			s.reviewComments[i].Resolved = resolved
			if resolved {
				s.reviewComments[i].ResolvedRound = s.ReviewRound
			} else {
				s.reviewComments[i].ResolvedRound = 0
			}
			s.reviewComments[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			s.scheduleWrite()
			return s.reviewComments[i], true
		}
	}
	return Comment{}, false
}

// FindReviewCommentByID looks up a review-level comment by ID. Unlike
// GetReviewComments it does not filter by focus.
func (s *Session) FindReviewCommentByID(id string) (Comment, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, c := range s.reviewComments {
		if c.ID == id {
			c.Replies = append([]Reply(nil), c.Replies...)
			return c, true
		}
	}
	return Comment{}, false
}

// SetReviewCommentLive marks a review-level comment as live (sent to an agent).
func (s *Session) SetReviewCommentLive(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.reviewComments {
		if c.ID == id {
			s.reviewComments[i].Live = true
			s.scheduleWrite()
			return true
		}
	}
	return false
}

// AddReviewCommentReply adds a reply to a review-level comment.
func (s *Session) AddReviewCommentReply(commentID, body, author string) (Reply, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.reviewComments {
		if c.ID == commentID {
			now := time.Now().UTC().Format(time.RFC3339)
			r := Reply{
				AuthorKind:  "human",
				ID:          RandomReplyID(),
				Body:        body,
				Author:      author,
				CreatedAt:   now,
				ReviewRound: s.ReviewRound,
			}
			s.reviewComments[i].Replies = append(s.reviewComments[i].Replies, r)
			s.reviewComments[i].Resolved = false
			s.reviewComments[i].ResolvedRound = 0
			s.reviewComments[i].UpdatedAt = now
			s.scheduleWrite()
			return r, true
		}
	}
	return Reply{}, false
}

// UpdateReviewCommentReply updates a reply's body on a review-level comment.
func (s *Session) UpdateReviewCommentReply(commentID, replyID, body string) (Reply, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.reviewComments {
		if c.ID == commentID {
			for j, r := range c.Replies {
				if r.ID == replyID {
					s.reviewComments[i].Replies[j].Body = body
					s.reviewComments[i].Replies[j].AuthorKind = "human"
					s.reviewComments[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					s.scheduleWrite()
					return s.reviewComments[i].Replies[j], true
				}
			}
			return Reply{}, false
		}
	}
	return Reply{}, false
}

// DeleteReviewCommentReply removes a reply from a review-level comment.
// Review-level threads are local-only, so a straight removal is safe.
func (s *Session) DeleteReviewCommentReply(commentID, replyID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.reviewComments {
		if c.ID == commentID {
			for j, r := range c.Replies {
				if r.ID == replyID {
					s.deletedRecords = append(s.deletedRecords, deletedRecord{commentID: commentID, replyID: replyID, reply: r, index: j})
					s.reviewComments[i].Replies = append(s.reviewComments[i].Replies[:j], s.reviewComments[i].Replies[j+1:]...)
					s.reviewComments[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					s.scheduleWrite()
					return true
				}
			}
			return false
		}
	}
	return false
}

// UpdateCommentWithAnchor updates a comment's body and optionally its DOMAnchor.
// - body == "" leaves the body unchanged.
// - newAnchor == nil leaves the existing anchor unchanged.
// - newAnchor != nil requires the existing comment to be a live pin.
// Returns (comment, true, "") on success.
func (s *Session) UpdateCommentWithAnchor(filePath, id, body string, newAnchor *DOMAnchor) (Comment, bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fe, i := s.locateFileCommentLocked(filePath, id)
	if fe == nil {
		return Comment{}, false, "not_found"
	}
	c := &fe.Comments[i]
	if newAnchor != nil && c.DOMAnchor == nil {
		return Comment{}, false, "anchor_on_code_comment"
	}
	if newAnchor != nil && c.DOMAnchor.Area != nil {
		return Comment{}, false, "anchor_conflicts_with_target"
	}
	if newAnchor != nil && len(c.AdditionalTargets) > 0 {
		if newAnchor.Pathname != c.DOMAnchor.Pathname || newAnchor.RouteVariant != c.DOMAnchor.RouteVariant {
			return Comment{}, false, "anchor_conflicts_with_target"
		}
		for _, target := range c.AdditionalTargets {
			if SamePinTarget(newAnchor, &target.DOMAnchor) {
				return Comment{}, false, "anchor_conflicts_with_target"
			}
		}
	}
	if body != "" {
		c.AuthorKind = "human"
		c.Body = body
	}
	if newAnchor != nil {
		c.DOMAnchor = newAnchor
		c.PinStatus = PinCurrent
		c.PinCheckedRound = s.ReviewRound
	}
	c.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.scheduleWrite()
	return *c, true, ""
}

// SetPinStatus records the status the page found for a live pin on the
// current round. It refuses comments that are not pins and unknown statuses.
func (s *Session) SetPinStatus(filePath, id, status string) (Comment, bool) {
	if status != PinCurrent && status != PinOutdated {
		return Comment{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fe, i := s.locateFileCommentLocked(filePath, id)
	if fe == nil || fe.Comments[i].DOMAnchor == nil {
		return Comment{}, false
	}
	c := &fe.Comments[i]
	c.PinStatus = status
	c.PinCheckedRound = s.ReviewRound
	s.scheduleWrite()
	return *c, true
}

// SetCommentResolved sets or clears the resolved flag on a comment.
// On a false -> true transition, ResolvedRound is stamped from s.ReviewRound.
// On a true -> false transition, ResolvedRound is cleared to 0.
func (s *Session) SetCommentResolved(filePath, id string, resolved bool) (Comment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, i := s.locateFileCommentLocked(filePath, id)
	if f == nil {
		return Comment{}, false
	}
	f.Comments[i].Resolved = resolved
	if resolved {
		f.Comments[i].ResolvedRound = s.ReviewRound
	} else {
		f.Comments[i].ResolvedRound = 0
	}
	f.Comments[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.scheduleWrite()
	return f.Comments[i], true
}

// SetCommentLabel sets a comment's label and blocking flag.
func (s *Session) SetCommentLabel(filePath, id, label string, blocking bool) (Comment, bool) {
	if !feedback.ValidLabel(label) {
		return Comment{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, i := s.locateFileCommentLocked(filePath, id)
	if f == nil {
		return Comment{}, false
	}
	f.Comments[i].Label = label
	f.Comments[i].Blocking = blocking
	f.Comments[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.scheduleWrite()
	return f.Comments[i], true
}

// SetCommentLive marks a comment as live (sent to an agent).
func (s *Session) SetCommentLive(filePath, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, i := s.locateFileCommentLocked(filePath, id)
	if f == nil {
		return false
	}
	f.Comments[i].Live = true
	s.scheduleWrite()
	return true
}

// DeleteComment deletes a comment from a specific file. The record is always
// spliced out locally. Provider-owned comments are queued for remote deletion
// on the next push. trackDeletedComment guards against a concurrent reload
// from disk resurrecting the just-removed entry before the next save.
func (s *Session) DeleteComment(filePath, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, i := s.locateFileCommentLocked(filePath, id)
	if f == nil {
		return false
	}
	c := f.Comments[i]
	s.deletedRecords = append(s.deletedRecords, deletedRecord{
		filePath: f.Path, commentID: id, comment: c, index: i,
		queuedRemoteDelete: s.appendPendingRemoteDelete(RemoteRef{Forge: remoteForgeGitHub, ChangeNumber: s.Focus.ChangeNumber, CommentID: c.GitHubID}),
	})
	f.Comments = append(f.Comments[:i], f.Comments[i+1:]...)
	s.trackDeletedComment(f.Path, id)
	s.scheduleWrite()
	return true
}

// appendPendingRemoteDelete queues a provider comment without duplicates and
// returns what it queued, or a zero ref. Caller must hold s.mu.
func (s *Session) appendPendingRemoteDelete(ref RemoteRef) RemoteRef {
	if ref.CommentID == 0 || ref.Forge == "" || slices.Contains(s.pendingRemoteDeletes, ref) {
		return RemoteRef{}
	}
	s.pendingRemoteDeletes = append(s.pendingRemoteDeletes, ref)
	return ref
}

// trackDeletedComment records a file comment ID as deleted so the merge logic
// does not re-add it from disk. Caller must hold s.mu.
func (s *Session) trackDeletedComment(filePath, id string) {
	if s.deletedCommentIDs == nil {
		s.deletedCommentIDs = make(map[string]map[string]struct{})
	}
	if s.deletedCommentIDs[filePath] == nil {
		s.deletedCommentIDs[filePath] = make(map[string]struct{})
	}
	s.deletedCommentIDs[filePath][id] = struct{}{}
}

// RefreshFileContent re-reads all file content from disk.
// No-op under FocusRange: content is pinned to the head SHA blob, not the working tree.
func (s *Session) RefreshFileContent() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Focus.Kind == FocusRange {
		return
	}
	for _, f := range s.Files {
		if f.AbsPath == "" || f.Lazy {
			continue
		}
		data, err := os.ReadFile(f.AbsPath)
		if err != nil {
			continue
		}
		newHash := fileHash(data)
		if newHash != f.FileHash {
			f.Content = string(data)
			f.FileHash = newHash
		}
	}
}

// AddReply adds a reply to a specific comment on a file.
func (s *Session) AddReply(filePath, commentID, body, author string) (Reply, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, i := s.locateFileCommentLocked(filePath, commentID)
	if f == nil {
		return Reply{}, false
	}
	return s.appendReplyLocked(&f.Comments[i], body, author), true
}

func (s *Session) AddReplyToOpenPin(filePath, commentID, body, author string) (Reply, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, i := s.locateFileCommentLocked(filePath, commentID)
	if f == nil || f.Comments[i].DOMAnchor == nil || f.Comments[i].Resolved {
		return Reply{}, false
	}
	return s.appendReplyLocked(&f.Comments[i], body, author), true
}

func (s *Session) appendReplyLocked(comment *Comment, body, author string) Reply {
	now := time.Now().UTC().Format(time.RFC3339)
	reply := Reply{
		AuthorKind:  "human",
		ID:          RandomReplyID(),
		Body:        body,
		Author:      author,
		CreatedAt:   now,
		ReviewRound: s.ReviewRound,
	}
	comment.Replies = append(comment.Replies, reply)
	comment.Resolved = false
	comment.ResolvedRound = 0
	comment.UpdatedAt = now
	s.scheduleWrite()
	return reply
}

// UpdateReply updates a reply's body on a specific comment.
func (s *Session) UpdateReply(filePath, commentID, replyID, body string) (Reply, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, i := s.locateFileCommentLocked(filePath, commentID)
	if f == nil {
		return Reply{}, false
	}
	for j, r := range f.Comments[i].Replies {
		if r.ID == replyID {
			f.Comments[i].Replies[j].Body = body
			f.Comments[i].Replies[j].AuthorKind = "human"
			f.Comments[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			s.scheduleWrite()
			return f.Comments[i].Replies[j], true
		}
	}
	return Reply{}, false
}

// DeleteReply removes a reply from a specific comment. Provider-owned replies
// are queued for remote deletion on the next push.
func (s *Session) DeleteReply(filePath, commentID, replyID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, i := s.locateFileCommentLocked(filePath, commentID)
	if f == nil {
		return false
	}
	for j, r := range f.Comments[i].Replies {
		if r.ID == replyID {
			s.deletedRecords = append(s.deletedRecords, deletedRecord{
				filePath: f.Path, commentID: commentID, replyID: replyID, reply: r, index: j,
				queuedRemoteDelete: s.appendPendingRemoteDelete(RemoteRef{Forge: remoteForgeGitHub, ChangeNumber: s.Focus.ChangeNumber, CommentID: r.GitHubID}),
			})
			f.Comments[i].Replies = append(f.Comments[i].Replies[:j], f.Comments[i].Replies[j+1:]...)
			f.Comments[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			s.scheduleWrite()
			return true
		}
	}
	return false
}

// GetComments returns comments for a specific file that are visible in the
// current focus, with staleness annotated.
func (s *Session) GetComments(filePath string) []Comment {
	s.mu.RLock()
	defer s.mu.RUnlock()
	f := s.fileByPathLocked(filePath)
	if f == nil {
		return []Comment{}
	}
	return visibleCommentsLocked(f.Comments, focusKeyFor(s.Focus), s.Focus)
}

// GetVisibleComments returns every file's comments that are visible in the
// current focus, keyed by path. Files with no visible comments are left out.
// The page uses it to show comments on files whose diffs have not loaded.
func (s *Session) GetVisibleComments() map[string][]Comment {
	s.mu.RLock()
	defer s.mu.RUnlock()
	focusKey := focusKeyFor(s.Focus)
	result := make(map[string][]Comment)
	for _, f := range s.Files {
		if cs := visibleCommentsLocked(f.Comments, focusKey, s.Focus); len(cs) > 0 {
			result[f.Path] = cs
		}
	}
	return result
}

// visibleCommentsLocked copies the comments visible under focusKey, with
// their replies, so callers can read them after the lock is released.
func visibleCommentsLocked(comments []Comment, focusKey string, focus Focus) []Comment {
	result := make([]Comment, 0, len(comments))
	for _, c := range comments {
		if !visibleInFocusKey(c, focusKey, focus) {
			continue
		}
		if len(c.Replies) > 0 {
			rs := make([]Reply, len(c.Replies))
			copy(rs, c.Replies)
			c.Replies = rs
		}
		result = append(result, c)
	}
	return result
}

// FindCommentByID looks up a comment by ID, optionally scoped to a file path.
// Returns the comment, the file path it belongs to, and whether it was found.
func (s *Session) FindCommentByID(id string, filePath string) (Comment, string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if filePath != "" {
		for _, f := range s.Files {
			if f.Path == filePath {
				for _, c := range f.Comments {
					if c.ID == id {
						return c, f.Path, true
					}
				}
			}
		}
	}
	for _, f := range s.Files {
		for _, c := range f.Comments {
			if c.ID == id {
				return c, f.Path, true
			}
		}
	}
	return Comment{}, "", false
}

// TotalCommentCount returns the total number of comments across all files and review comments.
func (s *Session) TotalCommentCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	total := len(s.reviewComments)
	for _, f := range s.Files {
		total += len(f.Comments)
	}
	return total
}

// NewCommentCount returns the number of new (non-carried-forward) comments across all files.
// Review comments are always counted as new (not carried forward).
func (s *Session) NewCommentCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	total := len(s.reviewComments)
	for _, f := range s.Files {
		for _, c := range f.Comments {
			if !c.CarriedForward {
				total++
			}
		}
	}
	return total
}

// UnresolvedCommentCount returns the number of unresolved comments across all files and review comments.
func (s *Session) UnresolvedCommentCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	total := 0
	for _, c := range s.reviewComments {
		if !c.Resolved {
			total++
		}
	}
	for _, f := range s.Files {
		for _, c := range f.Comments {
			if !c.Resolved {
				total++
			}
		}
	}
	return total
}

// locateFileCommentLocked finds a file comment by ID. hintPath is the route
// pathname the client sent (?path=); when it differs from the on-disk file
// key, the global search still finds the comment.
func (s *Session) locateFileCommentLocked(hintPath, id string) (*FileEntry, int) {
	if hintPath != "" {
		if f := s.fileByPathLocked(hintPath); f != nil {
			for i, c := range f.Comments {
				if c.ID == id {
					return f, i
				}
			}
		}
	}
	for _, f := range s.Files {
		for i, c := range f.Comments {
			if c.ID == id {
				return f, i
			}
		}
	}
	return nil, -1
}

func (s *Session) fileByPathLocked(path string) *FileEntry {
	for _, f := range s.Files {
		if f.Path == path {
			return f
		}
	}
	return nil
}

// EnsureFileEntry registers a file into the session if it doesn't already exist.
// This handles files that appear after startup (e.g. created by the user while
// reviewing). The file is read from disk and added with appropriate status and
// diff hunks so that comments and diff rendering work correctly.
// Returns true if the file was found (either already existed or was added).
// resolveInRepo returns the on-disk path of a request's repo-relative path,
// and false when it does not exist or leads outside repoRoot: "..", an
// absolute path, or a symlink pointing out of the repository.
func resolveInRepo(repoRoot, path string) (string, bool) {
	if repoRoot == "" {
		return "", false
	}
	// Compare like with like: the root may carry forward slashes (git on
	// Windows), a trailing separator or "..", and Join cleans the path.
	repoRoot = filepath.Clean(filepath.FromSlash(repoRoot))
	clean := filepath.Clean(filepath.FromSlash(path))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", false
	}
	absPath := filepath.Join(repoRoot, clean)
	if !strings.HasPrefix(absPath, repoRoot+string(filepath.Separator)) && absPath != repoRoot {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return "", false
	}
	resolvedRoot, err := filepath.EvalSymlinks(repoRoot)
	if err != nil {
		return "", false
	}
	if !strings.HasPrefix(resolved, resolvedRoot+string(filepath.Separator)) && resolved != resolvedRoot {
		return "", false
	}
	return resolved, true
}

func (s *Session) EnsureFileEntry(path string) bool {
	s.mu.RLock()
	if s.fileByPathLocked(path) != nil {
		s.mu.RUnlock()
		return true
	}
	repoRoot := s.RepoRoot
	baseRef := s.BaseRef
	v := s.VCS
	s.mu.RUnlock()

	if repoRoot == "" {
		return false
	}

	absPath, inRepo := resolveInRepo(repoRoot, path)
	if !inRepo {
		return false
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return false
	}

	// Determine the file's VCS status via a single-file diff against baseRef
	// (avoids running full ChangedFiles which diffs ALL files).
	status := "modified"
	if v != nil {
		status = v.FileStatusInRepo(path, baseRef, repoRoot)
	}

	fe := &FileEntry{
		Path:     path,
		AbsPath:  absPath,
		Status:   status,
		FileType: detectFileType(path),
		Content:  string(data),
		FileHash: fileHash(data),
		Comments: []Comment{},
	}

	switch {
	case fe.FileType == "binary":
		// Its bytes have no lines to count.
	case status == "added" || status == "untracked":
		fe.DiffHunks = vcs.FileDiffUnifiedNewFile(fe.Content)
	case status != "deleted" && v != nil:
		if hunks, err := v.FileDiffUnified(path, baseRef, repoRoot, false); err == nil {
			fe.DiffHunks = hunks
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// Double-check under write lock (another goroutine may have added it)
	if s.fileByPathLocked(path) != nil {
		return true
	}
	s.Files = append(s.Files, fe)
	return true
}

// GetReviewRound returns the current review round.
func (s *Session) GetReviewRound() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ReviewRound
}

// IncrementEdits increments the pending edit counter.
func (s *Session) IncrementEdits() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pendingEdits++
}

// GetPendingEdits returns the pending edit count.
func (s *Session) GetPendingEdits() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pendingEdits
}

// IsAwaitingFirstReview returns true if no review cycle has completed yet.
func (s *Session) IsAwaitingFirstReview() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.awaitingFirstReview
}

// SetAwaitingFirstReview sets the awaitingFirstReview flag.
func (s *Session) SetAwaitingFirstReview(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.awaitingFirstReview = v
}

// SetPlanHook records the kind of plan hook waiting on the review ("" when none).
func (s *Session) SetPlanHook(v string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.planHook = v
}

// PlanHook returns the kind of plan hook waiting on the review, or "".
func (s *Session) PlanHook() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.planHook
}

// setWaitingForAgent marks whether the session is in the "waiting for agent edits" phase.
func (s *Session) setWaitingForAgent(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waitingForAgent = v
}

// isWaitingForAgent returns true if the session is waiting for agent edits.
func (s *Session) isWaitingForAgent() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.waitingForAgent
}

// pendingWriteState reports an unwritten change in memory, and whether
// review.json is exactly as this daemon last read or wrote it.
func (s *Session) pendingWriteState() (pending, fileUnchanged bool) {
	s.mu.RLock()
	pending, lastMtime := s.pendingWrite, s.lastHunkyardJSONMtime
	s.mu.RUnlock()
	if !pending {
		return false, false
	}
	info, err := os.Stat(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		return true, lastMtime.IsZero()
	}
	return true, info.ModTime().Equal(lastMtime)
}

// mergePendingIntoChangedFile saves changes still waiting for their debounced
// write into a review.json another writer changed. It adds them to that file
// instead of rewriting it from memory, which would drop the other edits.
func (s *Session) mergePendingIntoChangedFile() error {
	hunkyardPath := s.hunkyardJSONPath()
	if hunkyardPath == "" {
		return nil
	}
	return WithReviewLock(hunkyardPath, func() error {
		cj, err := readHunkyardJSONFromDisk(hunkyardPath)
		if err != nil {
			return err
		}
		if cj.Files == nil {
			cj.Files = map[string]HunkyardJSONFile{}
		}
		snap := s.snapshotForWrite(hunkyardPath)
		s.mu.RLock()
		written := s.lastWritten
		s.mu.RUnlock()
		if written == nil {
			written = newWrittenState(HunkyardJSON{})
		}
		for _, f := range snap.files {
			if len(f.comments) == 0 {
				continue
			}
			file := cj.Files[f.path]
			written.mergeChanges(&file.Comments, f.comments, nil)
			if len(file.Comments) == 0 {
				continue
			}
			if file.Status == "" {
				file.Status = f.status
			}
			cj.Files[f.path] = file
		}
		written.mergeChanges(&cj.ReviewComments, snap.reviewComments, nil)
		// Deleted review-level comments leave no tombstone, unlike a file's.
		inMemory := map[string]struct{}{}
		for _, c := range snap.reviewComments {
			inMemory[c.ID] = struct{}{}
		}
		cj.ReviewComments = slices.DeleteFunc(cj.ReviewComments, func(c Comment) bool {
			_, kept := inMemory[c.ID]
			_, wasWritten := written.comments[c.ID]
			return !kept && wasWritten
		})
		applyDeletedCommentIDs(&cj, snap.deletedCommentIDs)
		cj.takeDaemonState(snap)
		if err := saveHunkyardJSONToDisk(hunkyardPath, cj); err != nil {
			return err
		}
		// A later change in memory is measured from what this save took from
		// it, not from the merged file, whose other edits memory lacks.
		saved := HunkyardJSON{Files: map[string]HunkyardJSONFile{}, ReviewComments: snap.reviewComments}
		for _, f := range snap.files {
			saved.Files[f.path] = HunkyardJSONFile{Comments: f.comments}
		}
		written = newWrittenState(saved)
		s.mu.Lock()
		s.lastWritten = written
		s.mu.Unlock()
		return nil
	})
}

// savePendingChanges writes changes still waiting for their debounced write,
// or checks that the stored review is readable when there are none.
func (s *Session) savePendingChanges() error {
	pending, unchanged := s.pendingWriteState()
	switch {
	case !pending:
		// The next round reads the comments back from this file.
		path := s.hunkyardJSONPath()
		if path == "" {
			return nil
		}
		_, err := readHunkyardJSONFromDisk(path)
		return err
	case unchanged:
		return s.SyncWriteFiles()
	default:
		return s.mergePendingIntoChangedFile()
	}
}

// SignalRoundComplete prepares the session for a new round by clearing current
// comments and sending a signal to the watcher goroutine. The ReviewRound counter
// is NOT incremented here — it is deferred to the watcher's handleRoundComplete*
// handler, which increments it only after comments have been carried forward from
// the review file. This prevents a TOCTOU race where GetSessionInfo could observe the
// new round number before carry-forward is complete, returning empty comments.
//
// When the last change cannot be saved it returns the error and starts no
// round: the comments stay in memory for another attempt.
func (s *Session) SignalRoundComplete() error {
	// The debounced write is cancelled and the comments cleared below, so save
	// first, and again when the reviewer changed something meanwhile.
	for {
		s.mu.RLock()
		saved := s.changeSeq
		s.mu.RUnlock()
		if err := s.savePendingChanges(); err != nil {
			return fmt.Errorf("saving the review before the next round: %w", err)
		}
		s.mu.Lock()
		if s.changeSeq == saved {
			break
		}
		s.mu.Unlock()
	}
	if s.writeTimer != nil {
		s.writeTimer.Stop()
	}
	s.writeGen++
	s.pendingWrite = false
	s.pendingEdits = 0
	s.waitingForAgent = false
	// Clear comments on all files.
	// ReviewRound is incremented later by the watcher after carry-forward.
	for _, f := range s.Files {
		f.Comments = []Comment{}
	}
	s.mu.Unlock()
	s.ForgetDeletedComments()
	select {
	case s.roundComplete <- struct{}{}:
	default:
	}
	return nil
}

// ClearAllComments removes all comments from all files and resets comment IDs and review round.
// Used by the E2E test cleanup endpoint to return the server to a clean initial state.
// It also removes the review file entry from s.Files and deletes the review file from disk
// (centralized storage under ~/.hunkyard/reviews/).
func (s *Session) ClearAllComments() {
	s.ForgetDeletedComments()
	// Hold writeMu for the duration so any in-flight debounced write must
	// finish (and observe the new writeGen) before we proceed. Without this,
	// a WriteFiles() call that passed the gen check a moment ago could
	// atomicWriteFile the old snapshot back onto disk after os.Remove below.
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	// Cancel any pending debounced write so it cannot recreate the review file after we delete it.
	if s.writeTimer != nil {
		s.writeTimer.Stop()
	}
	s.writeGen++
	hadChecklist := len(s.reviewChecklist) > 0
	// Reset all file state, drop the review file entry and orphaned phantom entries.
	filtered := make([]*FileEntry, 0, len(s.Files))
	for _, f := range s.Files {
		// Drop the v4 review folder (`.hunkyard`) and the legacy v3 flat file
		// (`.hunkyard.json`) so they never appear in the file list.
		if base := filepath.Base(f.Path); base == ".hunkyard" || base == ".hunkyard.json" || f.Orphaned {
			continue
		}
		f.Comments = []Comment{}
		f.PreviousComments = nil
		f.PreviousContent = ""
		f.roundBaseline = false
		filtered = append(filtered, f)
	}
	s.Files = filtered
	s.reviewComments = nil
	s.toolMarks = nil
	s.decisions = nil
	if !hadChecklist {
		s.ReviewRound = 1
	}
	s.RoundSnapshots = nil // v4 lock-discipline: reset in-lock alongside ReviewRound
	s.lastHunkyardJSONMtime = time.Time{}
	s.pendingWrite = false
	s.waitingForAgent = false
	// Cleanup also resets the watcher's round state. A detected fixture edit
	// must not suppress the next markdown PreviousContent snapshot.
	s.pendingEdits = 0
	hunkyardPath := s.hunkyardJSONPath()
	s.mu.Unlock()
	// Full-folder cleanup; idempotent on missing folder.
	if err := os.RemoveAll(hunkyardPath); err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "Warning: removing review folder: %v\n", err)
	}
	if hadChecklist {
		// DELETE /api/comments is a comment reset, not authorization to erase
		// the owner-authored checklist. Recreate review.json with the retained
		// checklist while writeMu still serializes against the debounce writer.
		if err := s.writeFilesErr(); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: preserving review checklist: %v\n", err)
		}
		s.notify(SSEEvent{Type: "review-checklist-changed"})
	}
}

// ChangeBaseBranch changes the diff base to the given branch, recomputes merge-base,
// rebuilds the file list with new diffs, and notifies connected browsers via SSE.
// Comments are preserved even when their files no longer appear in the new diff.
func (s *Session) ChangeBaseBranch(branch string) error { //nolint:gocyclo // inherent complexity: rollback, recompute diffs, preserve comments
	s.mu.RLock()
	mode := s.Mode
	v := s.VCS
	s.mu.RUnlock()
	if mode != "git" {
		return fmt.Errorf("base branch can only be changed in git mode")
	}
	if v == nil {
		return fmt.Errorf("no VCS available")
	}
	loaded := s.beginTreeLoad(v)

	// Compute merge-base with the new branch (try both local and remote ref)
	mb, err := v.MergeBase(branch)
	if err != nil {
		mb, err = v.MergeBase("origin/" + branch)
		if err != nil {
			return fmt.Errorf("cannot compute merge-base with %s: %w", branch, err)
		}
	}

	// Save old state for rollback
	oldOverride := v.GetDefaultBranchOverride()

	// Update the override so ChangedFiles() uses the new base
	v.SetDefaultBranchOverride(branch)

	s.mu.Lock()
	oldBaseRef := s.BaseRef
	oldBaseBranchName := s.BaseBranchName
	s.BaseRef = mb
	s.BaseBranchName = branch
	repoRoot := s.RepoRoot
	currentBranch := s.Branch
	ignorePatterns := s.IgnorePatterns

	s.mu.Unlock()

	// Re-detect changed files with new base
	var changes []vcs.FileChange
	if currentBranch != branch {
		changes, err = v.ChangedFilesFromBaseInDir(mb, repoRoot)
	} else {
		changes, err = v.WorkingTreeChangesAgainstHEAD(repoRoot)
	}
	if err != nil {
		// Rollback all state
		v.SetDefaultBranchOverride(oldOverride)
		s.mu.Lock()
		s.BaseRef = oldBaseRef
		s.BaseBranchName = oldBaseBranchName
		s.mu.Unlock()
		return fmt.Errorf("detecting changes: %w", err)
	}
	changes = config.FilterIgnored(changes, ignorePatterns)
	renamedPaths := make([]pathRename, 0)
	for _, fc := range changes {
		if fc.OldPath != "" && fc.OldPath != fc.Path {
			renamedPaths = append(renamedPaths, pathRename{from: fc.OldPath, to: fc.Path})
		}
	}

	// Large change sets load lazily past lazyFileThreshold, as a new session
	// does: counts come from one numstat, eager hunks from one batched diff.
	eagerCount := len(changes)
	spec := vcs.DiffSpec{Base: mb, WholeAdded: true}
	bd, canBatch := v.(vcs.BatchDiffer)
	var numstats map[string]vcs.NumstatEntry
	if len(changes) > lazyFileThreshold {
		eagerCount = lazyFileThreshold
		if canBatch {
			numstats, _ = bd.NumstatAll(context.Background(), repoRoot, spec, changes[eagerCount:])
		} else {
			numstats, _ = v.DiffNumstat(mb, repoRoot)
		}
	}
	var batched map[string][]vcs.DiffHunk
	if canBatch {
		batched, _ = bd.DiffAll(context.Background(), repoRoot, spec, changes[:eagerCount])
	}

	// Build new file entries, preserving comments
	var newFiles []*FileEntry
	for i, fc := range changes {
		absPath := filepath.Join(repoRoot, fc.Path)
		fe := &FileEntry{
			Path:     fc.Path,
			OldPath:  fc.OldPath,
			AbsPath:  absPath,
			Status:   fc.Status,
			FileType: detectFileType(fc.Path),
			Comments: []Comment{},
		}
		if i >= eagerCount {
			populateLazyFile(fe, fc, numstats, true)
			newFiles = append(newFiles, fe)
			continue
		}
		if fc.Status != "deleted" {
			if data, readErr := os.ReadFile(absPath); readErr == nil {
				fe.Content = string(data)
				fe.FileHash = fileHash(data)
			}
		}
		switch {
		case fe.FileType == "binary":
			// Its bytes have no lines to count.
		case batched != nil:
			fe.DiffHunks = batched[fc.Path]
		case fc.Status != "added" && fc.Status != "untracked":
			if hunks, diffErr := v.FileDiffUnified(fc.Path, mb, repoRoot, false); diffErr == nil {
				fe.DiffHunks = hunks
			}
		default:
			fe.DiffHunks = vcs.FileDiffUnifiedNewFile(fe.Content)
		}
		newFiles = append(newFiles, fe)
	}

	s.mu.Lock()
	// Capture comments only when the replacement list is ready, so comment
	// mutations made while the VCS work ran are included in the new entries.
	commentsByPath := make(map[string][]Comment, len(s.Files))
	for _, f := range s.Files {
		if len(f.Comments) > 0 {
			commentsByPath[f.Path] = f.Comments
		}
	}
	// A persisted comment may still be keyed by the old path. Keep pending
	// deletion tombstones valid after the review JSON key moves to the new path.
	for _, rename := range renamedPaths {
		ids := s.deletedCommentIDs[rename.from]
		if len(ids) == 0 {
			continue
		}
		if s.deletedCommentIDs[rename.to] == nil {
			s.deletedCommentIDs[rename.to] = make(map[string]struct{}, len(ids))
		}
		for id := range ids {
			s.deletedCommentIDs[rename.to][id] = struct{}{}
		}
	}
	s.Files = newFiles
	s.setLoadedTreeLocked(loaded)
	commentFiles := make(map[string]HunkyardJSONFile, len(commentsByPath))
	for path, comments := range commentsByPath {
		commentFiles[path] = HunkyardJSONFile{Comments: comments}
	}
	s.appendOrphanedFiles(commentFiles)
	s.mu.Unlock()

	if len(renamedPaths) > 0 {
		s.writeMu.Lock()
		rewriteReviewJSONRenames(s.hunkyardJSONPath(), renamedPaths)
		s.writeMu.Unlock()
	}

	// Pick up comments that only exist on disk (for example, from a base change
	// made before orphaned files were preserved). Existing paths are merged and
	// missing paths become orphaned phantom entries.
	s.restoreOrphanedComments()

	s.notify(SSEEvent{Type: "base-changed"})
	return nil
}

// treeReading identifies the state of the working tree at one moment.
type treeReading struct {
	fingerprint string
	head        string
}

// beginTreeLoad has the cached changes read again and returns the state of the
// tree, or nil outside git mode, where no watcher compares trees. Call it
// before reading any file, so a change made during the load still differs from
// the returned state.
func (s *Session) beginTreeLoad(vc vcs.VCS) *treeReading {
	s.mu.RLock()
	mode, root := s.Mode, s.RepoRoot
	s.mu.RUnlock()
	if vc == nil || mode != "git" {
		return nil
	}
	s.invalidateWorkingTreeSnapshot()
	return &treeReading{fingerprint: vc.WorkingTreeFingerprint(), head: snapshotKey(vc, root, "").head}
}

// beginFocusLoad is beginTreeLoad for a focus switch. A commit range does not
// show the working tree, so it has no reading.
func (s *Session) beginFocusLoad(f Focus, vc vcs.VCS) *treeReading {
	if f.Kind != FocusWorkingTree {
		return nil
	}
	return s.beginTreeLoad(vc)
}

// setLoadedTreeLocked records that the review now shows the tree as read. A
// nil reading changes nothing.
func (s *Session) setLoadedTreeLocked(loaded *treeReading) {
	if loaded == nil {
		return
	}
	s.stale = false
	s.loadedTree = loaded
}

func (s *Session) takeLoadedTree() *treeReading {
	s.mu.Lock()
	defer s.mu.Unlock()
	loaded := s.loadedTree
	s.loadedTree = nil
	return loaded
}

// markStale records a working-tree change outside an agent round and tells
// the page, which offers Refresh rather than redrawing. A load that finished
// since the watcher last looked wins: the next tick compares against it.
func (s *Session) markStale() {
	s.mu.Lock()
	if s.loadedTree != nil {
		s.mu.Unlock()
		return
	}
	s.stale = true
	s.mu.Unlock()
	s.notify(SSEEvent{Type: "review-stale"})
}

// reportLoadHunkyardJSONLockViolation surfaces a post-SetSession loadHunkyardJSON
// call. In production it logs to stderr and returns so the daemon stays up;
// in dev/CI (HUNKYARD_DEBUG set) it panics so the regression fails loudly.
func reportLoadHunkyardJSONLockViolation() {
	const msg = "BUG: Session.loadHunkyardJSON called post-SetSession; ignoring (see plan v4 §Lock discipline)"
	if os.Getenv("HUNKYARD_DEBUG") != "" {
		panic(msg)
	}
	fmt.Fprintln(os.Stderr, msg)
}

// loadHunkyardJSON loads comments and review state from an existing review file.
//
// Lock contract: PRE-SETSESSION ONLY. Safe to call only from the constructor
// path (NewSessionFromFiles, ApplySessionOverrides, etc.) before any goroutine
// reads s.RoundSnapshots / s.reviewComments / etc. Runtime callers that hold
// s.mu.Lock() must use loadHunkyardJSONLocked instead.
//
// Acquires s.mu.Lock() defensively: even pre-SetSession, a prior mutation
// (e.g. AddReviewComment in a test) may have armed scheduleWrite's debounced
// AfterFunc, which reads s.lastHunkyardJSONMtime under RLock from a separate
// goroutine. Stopping the timer first short-circuits the common case; the
// lock covers the in-flight case.
func (s *Session) loadHunkyardJSON() {
	if s.sessionStarted.Load() != 0 {
		reportLoadHunkyardJSONLockViolation()
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writeTimer != nil {
		s.writeTimer.Stop()
	}
	s.loadHunkyardJSONLocked()
}

// restoreFileCommentsLocked copies per-file comments from cj into matching
// FileEntry slots, defaulting empty Scope to "line" for legacy comments.
// Caller must hold s.mu.Lock() (or be the constructor pre-SetSession).
func (s *Session) restoreFileCommentsLocked(cj *HunkyardJSON) {
	for _, f := range s.Files {
		cf, ok := cj.Files[f.Path]
		if !ok && f.OldPath != "" {
			cf, ok = cj.Files[f.OldPath]
		}
		if !ok {
			continue
		}
		f.Comments = cf.Comments
		normalizeLoadedComments(f.Comments)
	}
}

// loadHunkyardJSONLocked is the runtime variant of loadHunkyardJSON. It performs the
// same disk read + in-memory restore but skips the pre-SetSession guard so
// runtime code paths can reload comments after a state change (e.g. SetFocus
// rebuilds s.Files and needs to repopulate per-file Comments from disk).
//
// Lock contract: caller MUST hold s.mu.Lock() (writer lock). The function
// mutates s.Files[*].Comments, s.reviewComments, s.ReviewRound,
// and s.lastHunkyardJSONMtime, all of which
// race with concurrent readers under s.mu.RLock(). The pre-SetSession path
// (loadHunkyardJSON) gets away without the lock because no other goroutine has
// observed the session yet.
func (s *Session) loadHunkyardJSONLocked() {
	identity := s.hunkyardJSONPath()

	// Capture identity-on-entry. If ReviewDir / OutputDir were set
	// BEFORE this call (the canonical resumed-session path in cli_serve),
	// the on-disk sidecar is already authoritative and we don't need to
	// rewrite it from in-memory state. Used downstream to skip a
	// redundant O(N*M) clone+marshal+rename on every cold boot.
	identityOnEntry := s.ReviewDir != "" || s.OutputDir != ""

	// MIGRATION-REMOVAL: trigger v3->v4 folder migration on read.
	if err := openReviewFolder(identity); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: review folder migration: %v\n", err)
	}

	data, err := os.ReadFile(ReviewPathsFor(identity).Review)
	if err != nil {
		// Fall through to the sidecar load — a folder may exist with only
		// snapshots.json (orphan-snapshots) and we still want to surface that.
		sidecarHadData := s.loadSnapshotsFromSidecar(identity)
		// Persist the in-memory R1 baseline that NewSessionFromFiles captured
		// in case ReviewDir / OutputDir was assigned just before this
		// call (the canonical constructor-time path).
		//
		// Resumed-session optimization (review W5): when the sidecar already
		// carried snapshots and identity was set on entry, the on-disk data
		// is authoritative — skip the redundant rewrite.
		if identityOnEntry && sidecarHadData {
			s.captureRoundSnapshot(s.ReviewRound)
			return
		}
		s.captureBaselineAndPersist()
		return
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		return
	}

	// Restore review round so the session continues from where it left off.
	if cj.ReviewRound > s.ReviewRound {
		s.ReviewRound = cj.ReviewRound
	}

	s.restoreFileCommentsLocked(&cj)

	// Detect orphaned paths: files in the review file with comments but not in the session.
	s.appendOrphanedFiles(cj.Files)

	// Restore review-level comments.
	s.reviewComments = cj.ReviewComments
	s.reviewChecklist = slices.Clone(cj.ReviewChecklist)

	s.toolMarks = cloneToolMarks(cj.ToolMarks)
	s.decisions = cloneDecisions(cj.Decisions)

	// Restore pending DELETE intents so they survive across daemon restarts.
	s.pendingRemoteDeletes = append([]RemoteRef(nil), cj.PendingRemoteDeletes...)
	s.lastLoadedPendingDeletes = make(map[RemoteRef]struct{}, len(cj.PendingRemoteDeletes))
	for _, ref := range cj.PendingRemoteDeletes {
		s.lastLoadedPendingDeletes[ref] = struct{}{}
	}

	// Record the mtime so the first ticker tick doesn't re-process our own file.
	if info, err := os.Stat(ReviewPathsFor(s.hunkyardJSONPath()).Review); err == nil {
		s.lastHunkyardJSONMtime = info.ModTime()
	}
	s.lastWritten = newWrittenState(cj)

	// Restore round snapshots from the folder sidecar.
	sidecarHadData := s.loadSnapshotsFromSidecar(s.hunkyardJSONPath())

	// If ReviewDir / OutputDir was assigned just before this call (the
	// canonical constructor-time path in cli_serve), the in-memory R1 baseline
	// captured by NewSessionFromFiles hasn't been persisted yet. Re-run the
	// best-effort persist now that the identity is known.
	//
	// Optimization (review W5): for a resumed session — identity already
	// known on entry AND the sidecar carried a non-empty snapshot map — the
	// on-disk sidecar is authoritative and rewriting it is redundant
	// (O(N*M) clone+marshal+rename on every cold boot). The capture itself
	// remains idempotent so we still call captureRoundSnapshot to keep R1
	// well-defined in memory; we just skip the disk write.
	if identityOnEntry && sidecarHadData {
		s.captureRoundSnapshot(s.ReviewRound)
		return
	}
	s.captureBaselineAndPersist()
}

// loadSnapshotsFromSidecar restores Session.RoundSnapshots from
// <identity>/snapshots.json. Missing file = silent empty map. Malformed = log
// + fall through (next round-complete rewrites it). Returns true when the
// sidecar carried at least one snapshot (i.e. this is a resumed session).
//
// Lock contract: pre-SetSession or under s.mu.Lock(). Mutates s.RoundSnapshots.
func (s *Session) loadSnapshotsFromSidecar(identity string) bool {
	sidecarPath := ReviewPathsFor(identity).Snapshots
	sf, err := loadSnapshotsFromDisk(sidecarPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: snapshots sidecar unreadable, ignoring: %v\n", err)
		return false
	}
	if len(sf.RoundSnapshots) == 0 {
		return false
	}
	s.RoundSnapshots = CloneRoundSnapshots(sf.RoundSnapshots)
	return true
}

// restoreOrphanedComments reads the review file, merges comments onto matching
// FileEntry objects, and creates phantoms for commented paths absent from s.Files.
// Safe to call multiple times — comments are merged by ID and phantoms are not duplicated.
// Must be called with s.mu NOT held (acquires the lock internally).
func (s *Session) restoreOrphanedComments() {
	// Serialize the disk read and in-memory merge with review-file writes. If a
	// delete write wins first, we read the updated file; if restore wins first,
	// deletedCommentIDs remains available to filter the stale disk entry.
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	data, err := os.ReadFile(ReviewPathsFor(s.hunkyardJSONPath()).Review)
	if err != nil {
		return
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	inMemory := map[string]struct{}{}
	for _, f := range s.Files {
		for _, c := range f.Comments {
			inMemory[c.ID] = struct{}{}
		}
	}
	var restored []Comment
	for _, f := range cj.Files {
		for _, c := range f.Comments {
			if _, ok := inMemory[c.ID]; !ok {
				restored = append(restored, c)
			}
		}
	}
	s.appendOrphanedFiles(cj.Files)
	s.lastWritten = s.lastWritten.withLoaded(restored)
}

// appendOrphanedFiles merges comments onto matching FileEntry objects and creates
// phantom entries for paths in hunkyardFiles that have comments but no match in s.Files.
// Must be called with s.mu held or during init (before concurrent access).
func (s *Session) appendOrphanedFiles(hunkyardFiles map[string]HunkyardJSONFile) {
	byPath := make(map[string]*FileEntry, len(s.Files))
	byOldPath := make(map[string]*FileEntry)
	for _, f := range s.Files {
		byPath[f.Path] = f
		if f.OldPath != "" {
			byOldPath[f.OldPath] = f
		}
	}
	for path, cf := range hunkyardFiles {
		s.applyOrphanedHunkyardFile(path, cf, byPath, byOldPath)
	}
}

// applyOrphanedHunkyardFile merges one review-JSON file's comments onto a live or
// renamed FileEntry, or appends an orphaned phantom when no match exists.
func (s *Session) applyOrphanedHunkyardFile(path string, cf HunkyardJSONFile, byPath, byOldPath map[string]*FileEntry) {
	f := byPath[path]
	if f == nil {
		f = byOldPath[path]
	}
	comments := omitTombstonedComments(cf.Comments, s.deletedCommentIDs[path])
	if f != nil && f.Path != path {
		comments = omitTombstonedComments(comments, s.deletedCommentIDs[f.Path])
	}
	if len(comments) == 0 {
		return
	}
	if f != nil {
		f.Comments = mergeCommentSlices(f.Comments, comments)
		normalizeLoadedComments(f.Comments)
		return
	}
	fe := &FileEntry{
		Path:     path,
		Status:   "removed",
		FileType: detectFileType(path),
		Comments: comments,
		Orphaned: true,
	}
	normalizeLoadedComments(fe.Comments)
	s.Files = append(s.Files, fe)
}

func omitTombstonedComments(comments []Comment, deleted map[string]struct{}) []Comment {
	if len(deleted) == 0 {
		return comments
	}
	out := make([]Comment, 0, len(comments))
	for _, c := range comments {
		if _, ok := deleted[c.ID]; ok {
			continue
		}
		out = append(out, c)
	}
	return out
}

// normalizeLoadedComments brings comments read from a review file up to the
// current shape: legacy line comments get scope "line", and a live pin's
// legacy drift flag becomes its pin status. Pins have no scope.
func normalizeLoadedComments(comments []Comment) {
	for i := range comments {
		c := &comments[i]
		if c.DOMAnchor == nil {
			if c.Scope == "" {
				c.Scope = "line"
			}
			continue
		}
		if c.Drifted {
			c.Drifted = false
			c.DriftedOnRound = 0
			if c.PinStatus == "" {
				c.PinStatus = PinOutdated
			}
		}
	}
}

// SSE subscriber management

// Subscribe registers a new SSE subscriber.
func (s *Session) Subscribe() chan SSEEvent {
	ch := make(chan SSEEvent, 16)
	s.subMu.Lock()
	s.subscribers[ch] = struct{}{}
	s.subMu.Unlock()
	return ch
}

// Unsubscribe removes an SSE subscriber.
func (s *Session) Unsubscribe(ch chan SSEEvent) {
	s.subMu.Lock()
	delete(s.subscribers, ch)
	s.subMu.Unlock()
	close(ch)
}

func (s *Session) notify(event SSEEvent) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for ch := range s.subscribers {
		select {
		case ch <- event:
			continue
		default:
		}
		// A slow tab: drop its oldest event so the newest one gets through.
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- event:
		default:
		}
	}
}

// BrowserConnect increments the browser client count.
func (s *Session) BrowserConnect() {
	atomic.AddInt32(&s.browserClients, 1)
}

// BrowserDisconnect decrements the browser client count, clamping at zero.
func (s *Session) BrowserDisconnect() {
	if atomic.AddInt32(&s.browserClients, -1) < 0 {
		atomic.StoreInt32(&s.browserClients, 0)
	}
}

// HasBrowserClients returns true if any browser SSE clients are connected.
func (s *Session) HasBrowserClients() bool {
	return atomic.LoadInt32(&s.browserClients) > 0
}

// Shutdown sends a server-shutdown event to all SSE subscribers.
func (s *Session) Shutdown() {
	s.notify(SSEEvent{Type: "server-shutdown"})
}

// GetFileSnapshot returns a JSON-ready map for the /api/file endpoint.
func (s *Session) GetFileSnapshot(path string) (map[string]any, bool) {
	s.mu.RLock()
	f := s.fileByPathLocked(path)
	if f == nil {
		s.mu.RUnlock()
		return nil, false
	}
	s.mu.RUnlock()

	// Load content on demand for lazy files (SHA-aware in range/--pr focus).
	if err := s.ensureFileLoaded(f); err != nil {
		return nil, false
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	content := f.Content
	if f.FileType == "binary" {
		content = ""
	}
	return map[string]any{
		"path":      f.Path,
		"status":    f.Status,
		"file_type": f.FileType,
		"content":   content,
		"file_hash": commentContentID(f),
		"view_id":   s.viewIDLocked(),
	}, true
}

// GetFileSnapshotFromDisk reads a file directly from the repo root.
// Used as a fallback when a scoped view references a file not in the session's file list
// (e.g. a file changed after hunkyard started).
func (s *Session) GetFileSnapshotFromDisk(path string) (map[string]any, bool) {
	s.mu.RLock()
	repoRoot := s.RepoRoot
	viewID := s.viewIDLocked()
	s.mu.RUnlock()

	resolved, ok := resolveInRepo(repoRoot, path)
	if !ok {
		return nil, false
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return nil, false
	}
	content := string(data)
	if detectFileType(path) == "binary" {
		content = ""
	}
	return map[string]any{
		"path":      path,
		"status":    "modified",
		"view_id":   viewID,
		"file_type": detectFileType(path),
		"content":   content,
		"file_hash": fileHash(data),
	}, true
}

// whitespaceIgnoredHunks recomputes a fresh whitespace-ignored diff for a
// normal modified file when ignoreWhitespace is requested. For added/untracked/
// deleted files (where whitespace-ignore changes nothing) and the markdown
// branch, it returns the cached hunks unchanged. On any recompute error it logs
// a warning and falls back to the cached hunks — the request never fails.
// In range focus (--pr / --range) the recompute runs between the focus SHAs;
// otherwise it diffs the working tree against baseRef.
func whitespaceIgnoredHunks(cached []vcs.DiffHunk, status, oldPath string, ignoreWhitespace bool, path, baseRef, repoRoot string, vc vcs.VCS, focus Focus) []vcs.DiffHunk {
	if !ignoreWhitespace {
		return cached
	}
	if status == "added" || status == "untracked" || status == "deleted" {
		return cached
	}
	if focus.Kind == FocusRange {
		if vc == nil || focus.HeadSHA == "" || focus.DiffBaseSHA() == "" {
			return cached
		}
		hunks, err := vc.FileDiffBetweenSHAs(path, oldPath, focus.DiffBaseSHA(), focus.HeadSHA, repoRoot, true)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: whitespace-ignored range diff failed for %s: %v\n", path, err)
			return cached
		}
		return hunks
	}
	if vc == nil && (status != "renamed" || oldPath == "") {
		return cached
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	hunks, err := diffHunksForFileCtx(ctx, path, oldPath, status, baseRef, repoRoot, true, vc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: whitespace-ignored diff failed for %s: %v\n", path, err)
		return cached
	}
	return hunks
}

// gitBaseContentForMarkdown returns the base-side content for a markdown file
// in git mode so the frontend can render a Previous-vs-Current split with the
// same renderers as files-mode round diffs. Returns "" when there is no base
// side (added/untracked) or when the base read fails (best-effort).
func gitBaseContentForMarkdown(s *Session, focus Focus, path, oldPath, status, baseRef, repoRoot string, vc vcs.VCS) string {
	if status == "added" || status == "untracked" {
		return ""
	}
	lookupPath := path
	if status == "renamed" && oldPath != "" {
		lookupPath = oldPath
	}
	if focus.Kind == FocusRange {
		baseSHA := focus.DiffBaseSHA()
		if baseSHA == "" {
			return ""
		}
		data, err := s.readFileAtSHAForFocus(focus, baseSHA, lookupPath)
		if err != nil {
			return ""
		}
		return string(data)
	}
	if vc == nil || baseRef == "" {
		return ""
	}
	content, err := vc.FileContentAtRef(lookupPath, baseRef, repoRoot)
	if err != nil {
		return ""
	}
	return content
}

// GetFileDiffSnapshot returns diff data for the /api/file/diff endpoint.
func (s *Session) GetFileDiffSnapshot(path string, ignoreWhitespace bool) (map[string]any, bool) {
	s.mu.RLock()
	f := s.fileByPathLocked(path)
	if f == nil {
		s.mu.RUnlock()
		return nil, false
	}
	repoRoot := s.RepoRoot
	baseRef := s.BaseRef
	vc := s.VCS
	s.mu.RUnlock()

	// Load content + diffs on demand for lazy files (SHA-aware in range/--pr focus).
	if err := s.ensureFileLoaded(f); err != nil {
		return nil, false
	}

	s.mu.RLock()
	if f.FileType == "binary" {
		s.mu.RUnlock()
		return map[string]any{"hunks": []vcs.DiffHunk{}}, true
	}
	// Code files, and markdown in git mode, use the VCS hunks. Markdown in
	// git mode also returns the base content so the frontend can render a
	// Previous-vs-Current split (same renderers as files-mode round diffs).
	// I/O happens outside the lock.
	if f.FileType == "code" || s.Mode == "git" {
		hunks := f.DiffHunks
		status := f.Status
		oldPath := f.OldPath
		focus := s.Focus
		withPrevious := f.FileType != "code"
		s.mu.RUnlock()
		hunks = whitespaceIgnoredHunks(hunks, status, oldPath, ignoreWhitespace, path, baseRef, repoRoot, vc, focus)
		if hunks == nil {
			hunks = []vcs.DiffHunk{}
		}
		if !withPrevious {
			return map[string]any{"hunks": hunks}, true
		}
		prev := gitBaseContentForMarkdown(s, focus, path, oldPath, status, baseRef, repoRoot, vc)
		return map[string]any{"hunks": hunks, "previous_content": prev}, true
	}

	// Markdown in files mode: snapshot content, then compute LCS diff outside the lock
	prevContent := f.PreviousContent
	currContent := f.Content
	s.mu.RUnlock()

	var hunks []vcs.DiffHunk
	if prevContent != "" {
		entries := diff.ComputeLineDiff(prevContent, currContent)
		hunks = diff.DiffEntriesToHunks(entries)
	}
	if hunks == nil {
		hunks = []vcs.DiffHunk{}
	}
	return map[string]any{"hunks": hunks, "previous_content": prevContent}, true
}

// SessionInfo returns metadata about the session for the API.
type SessionInfo struct {
	Mode                    string                `json:"mode"` // "files" or "git"
	VCSName                 string                `json:"vcs_name,omitempty"`
	Branch                  string                `json:"branch"`
	BaseRef                 string                `json:"base_ref"`
	BaseBranchName          string                `json:"base_branch_name,omitempty"`
	ReviewRound             int                   `json:"review_round"`
	Stale                   bool                  `json:"stale,omitempty"` // files changed outside a round; the page offers Refresh
	AvailableScopes         []string              `json:"available_scopes"`
	Files                   []SessionFileInfo     `json:"files"`
	ReviewComments          []Comment             `json:"review_comments"`
	Cwd                     string                `json:"cwd,omitempty"`
	SessionKey              string                `json:"session_key,omitempty"`
	Focus                   Focus                 `json:"focus"`
	LastRangeFocus          *Focus                `json:"last_range_focus,omitempty"`
	HiddenUnresolved        int                   `json:"hidden_unresolved"`
	ReviewChecklist         []ReviewChecklistItem `json:"review_checklist,omitempty"`
	ReviewChecklistRevision string                `json:"review_checklist_revision,omitempty"`
}

// SessionFileInfo is a summary of a file for the session API response.
type SessionFileInfo struct {
	Path         string `json:"path"`
	OldPath      string `json:"old_path,omitempty"`
	Status       string `json:"status"`
	FileType     string `json:"file_type"`
	CommentCount int    `json:"comment_count"`
	Additions    int    `json:"additions"`
	Deletions    int    `json:"deletions"`
	Lazy         bool   `json:"lazy,omitempty"`
	Orphaned     bool   `json:"orphaned,omitempty"`
	Generated    bool   `json:"generated,omitempty"`
}

// GetSessionInfo returns a snapshot of session metadata.
func (s *Session) GetSessionInfo() SessionInfo {
	// Read the scopes before taking the lock for the rest: the working-tree
	// reading can take seconds, and a held RLock would queue every writer
	// (adding a comment) and then every later reader behind it.
	s.mu.RLock()
	scopeVC, scopeRoot, scopeBase := s.VCS, s.RepoRoot, s.BaseRef
	s.mu.RUnlock()
	scopes := s.snapshotScopes(context.Background(), scopeVC, scopeRoot, scopeBase, false)

	s.mu.RLock()
	defer s.mu.RUnlock()

	reviewComments := make([]Comment, 0, len(s.reviewComments))
	focusKey := focusKeyFor(s.Focus)
	for _, c := range s.reviewComments {
		if !visibleInFocusKey(c, focusKey, s.Focus) {
			continue
		}
		reviewComments = append(reviewComments, c)
	}

	var vcsName string
	if s.VCS != nil {
		vcsName = s.VCS.Name()
	}

	info := SessionInfo{
		Mode:           s.Mode,
		VCSName:        vcsName,
		Branch:         s.Branch,
		BaseRef:        s.BaseRef,
		BaseBranchName: s.BaseBranchName,
		ReviewRound:    s.ReviewRound,
		ReviewComments: reviewComments,
		Cwd:            s.RepoRoot,
		SessionKey:     s.SessionKey,
		Focus:          s.Focus,
		LastRangeFocus: s.LastRangeFocus,
		Stale:          s.stale,
	}
	if s.ReviewType == "live" {
		info.ReviewChecklist = slices.Clone(s.reviewChecklist)
		info.ReviewChecklistRevision = reviewChecklistRevision(info.ReviewChecklist)
	}

	info.AvailableScopes = scopes

	for _, f := range s.Files {
		visibleCount := countVisibleComments(f.Comments, s.Focus)
		// Orphaned files are surfaced solely to preserve user comments
		// across focus changes. When *no* comment on the orphan is
		// visible in the current focus, the entry is just noise — drop
		// it so navigating between layers/scopes doesn't litter the
		// file list with phantom rows from unrelated focuses.
		if f.Orphaned && visibleCount == 0 {
			continue
		}
		fi := SessionFileInfo{
			Path:         f.Path,
			OldPath:      f.OldPath,
			Status:       f.Status,
			FileType:     f.FileType,
			CommentCount: visibleCount,
			Lazy:         f.Lazy,
			Orphaned:     f.Orphaned,
			Generated:    vcs.IsGenerated(f.Path, s.generatedRules),
		}
		if f.Lazy {
			// Use pre-computed stats from git diff --numstat
			fi.Additions = f.LazyAdditions
			fi.Deletions = f.LazyDeletions
		} else {
			// Count additions/deletions from diff hunks
			for _, h := range f.DiffHunks {
				for _, l := range h.Lines {
					switch l.Type {
					case "add":
						fi.Additions++
					case "del":
						fi.Deletions++
					}
				}
			}
		}
		info.Files = append(info.Files, fi)
	}
	return info
}
