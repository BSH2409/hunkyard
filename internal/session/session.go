package session

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/diff"
	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

var ErrNoChangedFiles = errors.New("no changed files detected (after applying ignore patterns)")

// Kept modest so large doc PRs don't pay full parse/network cost up front.
const lazyFileThreshold = 25

func computeFileHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func fileHash(data []byte) string {
	return "sha256:" + computeFileHash(data)
}

func randomID(prefix string) string {
	var b [3]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

func RandomCommentID() string { return randomID("c_") }

func randomReviewCommentID() string { return randomID("r_") }

func RandomReplyID() string { return randomID("rp_") }

type Reply struct {
	AuthorKind    string `json:"author_kind,omitempty"`
	ID            string `json:"id"`
	Body          string `json:"body"`
	Author        string `json:"author,omitempty"`
	CreatedAt     string `json:"created_at"`
	ReviewRound   int    `json:"review_round,omitempty"`
	ResolvedRound int    `json:"resolved_round,omitempty"`
	GitHubID      int64  `json:"github_id,omitempty"`

	LastPushedBodyHash string `json:"last_pushed_body_hash,omitempty"`
}

type DOMAnchor struct {
	Pathname     string    `json:"pathname"`
	RouteVariant string    `json:"route_variant,omitempty"`
	CSSSelector  string    `json:"css_selector"`
	TagChain     []string  `json:"tag_chain"`
	Area         *LiveArea `json:"area,omitempty"`

	AccessibleName    string `json:"accessible_name,omitempty"`
	Role              string `json:"role,omitempty"`
	Landmark          string `json:"landmark,omitempty"`
	ShadowTargetLabel string `json:"shadow_target_label,omitempty"`
	ComponentKey      string `json:"component_key,omitempty"`

	OuterHTML      string `json:"outer_html"`
	ViewportWidth  int    `json:"viewport_width"`
	ViewportHeight int    `json:"viewport_height"`

	Fingerprint *PinFingerprint `json:"fingerprint,omitempty"`
}

type Comment struct {
	Label               string  `json:"label,omitempty"`
	Blocking            bool    `json:"blocking,omitempty"`
	ClaimUnchangedRound int     `json:"claim_unchanged_round,omitempty"`
	AuthorKind          string  `json:"author_kind,omitempty"`
	Source              string  `json:"source,omitempty"`
	SourceRef           string  `json:"source_ref,omitempty"`
	Verdict             string  `json:"verdict,omitempty"`
	ID                  string  `json:"id"`
	ContentID           string  `json:"content_id,omitempty"`
	ViewID              string  `json:"view_id,omitempty"`
	StartLine           int     `json:"start_line"`
	EndLine             int     `json:"end_line"`
	Side                string  `json:"side,omitempty"`
	Body                string  `json:"body"`
	Quote               string  `json:"quote,omitempty"`
	QuoteOffset         *int    `json:"quote_offset,omitempty"`
	Anchor              string  `json:"anchor,omitempty"`
	Drifted             bool    `json:"drifted,omitempty"`
	DriftedOnRound      int     `json:"drifted_on_round,omitempty"`
	Author              string  `json:"author,omitempty"`
	Scope               string  `json:"scope,omitempty"`
	CreatedAt           string  `json:"created_at"`
	UpdatedAt           string  `json:"updated_at"`
	Resolved            bool    `json:"resolved,omitempty"`
	ResolvedRound       int     `json:"resolved_round,omitempty"`
	Live                bool    `json:"live,omitempty"`
	CarriedForward      bool    `json:"carried_forward,omitempty"`
	ReviewRound         int     `json:"review_round,omitempty"`
	Replies             []Reply `json:"replies,omitempty"`
	GitHubID            int64   `json:"github_id,omitempty"`

	LastPushedBodyHash string `json:"last_pushed_body_hash,omitempty"`

	HeadSHA string `json:"head_sha,omitempty"`

	DiffScope string `json:"diff_scope,omitempty"`

	DOMAnchor         *DOMAnchor                `json:"dom_anchor,omitempty"`
	AdditionalTargets []PinTarget               `json:"additional_targets,omitempty"`
	RelatedThreadIDs  []string                  `json:"related_thread_ids,omitempty"`
	RecordedSteps     []feedback.RecordedStep   `json:"recorded_steps,omitempty"`
	StepRecordings    [][]feedback.RecordedStep `json:"step_recordings,omitempty"`
	PinCaptures       []PinCapture              `json:"pin_captures,omitempty"`
	PinScreenshot     *PinScreenshot            `json:"pin_screenshot,omitempty"`
	PinStatus         string                    `json:"pin_status,omitempty"`
	PinCheckedRound   int                       `json:"pin_checked_round,omitempty"`
	ScreenshotStatus  string                    `json:"screenshot_status,omitempty"`
	ScreenshotReason  string                    `json:"screenshot_reason,omitempty"`

	PinNumber int `json:"pin_number,omitempty"`

	FocusKey string `json:"focus_key,omitempty"`
}

type SSEEvent struct {
	Type     string `json:"type"`
	Filename string `json:"filename"`
	Content  string `json:"content"`
	Round    int    `json:"round,omitempty"`
}

type FileEntry struct {
	Path     string    `json:"path"`
	AbsPath  string    `json:"-"`
	Status   string    `json:"status"`
	OldPath  string    `json:"old_path,omitempty"`
	FileType string    `json:"file_type"`
	Content  string    `json:"-"`
	FileHash string    `json:"-"`
	Comments []Comment `json:"-"`

	DiffHunks []vcs.DiffHunk `json:"-"`

	PreviousContent  string    `json:"-"`
	PreviousComments []Comment `json:"-"`
	roundBaseline    bool
	// The text the last Refresh showed, when it came after PreviousContent.
	refreshedContent string
	// The hash saved with the comments read from the review file.
	savedTextHash string

	// Content, FileHash, DiffHunks and Lazy are published together under
	// Session.mu (see finishLoad), so readers must hold that lock.
	Lazy     bool `json:"-"`
	loadOnce sync.Once
	loadErr  error

	LazyAdditions int `json:"-"`
	LazyDeletions int `json:"-"`

	Orphaned bool `json:"-"`
}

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

func (s *Session) ensureFilesLoaded(files []*FileEntry) error {
	if err := s.loadWithOneDiff(files); err != nil {
		return err
	}
	for _, f := range files {
		if err := s.ensureFileLoaded(f); err != nil {
			return err
		}
	}
	return nil
}

// LoadFilesWithOneDiff loads the lazy files among paths ahead of reading them.
// One it cannot load this way loads by itself when it is read.
func (s *Session) LoadFilesWithOneDiff(paths []string) {
	s.mu.RLock()
	files := make([]*FileEntry, 0, len(paths))
	for _, path := range paths {
		files = append(files, s.fileByPathLocked(path))
	}
	s.mu.RUnlock()
	_ = s.loadWithOneDiff(files)
}

func (s *Session) loadWithOneDiff(files []*FileEntry) error {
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

	if focus.Kind == FocusRange {
		return nil
	}
	hunks := batchedWorkingTreeHunks(vc, repoRoot, baseRef, changes)
	if hunks == nil {
		return nil
	}
	for _, f := range lazy {
		if err := f.loadWorkingTree(s, func() []vcs.DiffHunk { return hunks[f.Path] }); err != nil {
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

// Every FileEntry reader holds s.mu. The loaders do their I/O unlocked and
// call this once, so a concurrent reader — most notably the debounced
// WriteFiles timer — sees either the unloaded entry or the fully loaded one,
// never a torn mix.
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
	s.placeSavedCommentsLocked(fe)
}

// Callers hold s.mu, or own an entry the session does not list yet.
func (fe *FileEntry) setText(data []byte, hash string) {
	fe.Content = string(data)
	fe.FileHash = hash
	fe.FileType = fileTypeOf(fe.Path, fe.Content)
}

func (fe *FileEntry) ensureLoaded(s *Session, repoRoot, baseRef string, v vcs.VCS) error {
	return fe.loadWorkingTree(s, func() []vcs.DiffHunk {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return fe.diffHunks(ctx, repoRoot, baseRef, v)
	})
}

func (fe *FileEntry) loadWorkingTree(s *Session, diff func() []vcs.DiffHunk) error {
	if !s.isLazy(fe) {
		return nil
	}
	fe.loadOnce.Do(func() {
		var content, hash string
		var hunks []vcs.DiffHunk

		if fe.Status != "deleted" {
			// As in populateEagerFile, one that cannot be read has no content.
			if data, err := os.ReadFile(fe.AbsPath); err == nil {
				content = string(data)
				hash = fileHash(data)
			}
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
				// Remote fetch returning nil means the file really isn't present at
				// this SHA; treat it as a load error.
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

func (fe *FileEntry) diffHunks(ctx context.Context, repoRoot, baseRef string, vc vcs.VCS) []vcs.DiffHunk {
	hunks, err := diffHunksForFileCtx(ctx, fe.Path, fe.OldPath, fe.Status, baseRef, repoRoot, false, vc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: diff failed for %s: %v\n", fe.Path, err)
		return nil
	}
	return hunks
}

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

type Session struct {
	VCS                 vcs.VCS
	Files               []*FileEntry
	Mode                string
	CLIArgs             []string
	SessionKey          string
	CWD                 string
	Branch              string
	BaseRef             string
	BaseBranchName      string
	RepoRoot            string
	OutputDir           string
	toolMarks           map[string]ToolMarks
	decisions           []feedback.DecisionRequest
	reviewChecklist     []ReviewChecklistItem
	impactCache         map[string]impactEntry
	impactGrep          func(ctx context.Context, dir string, words []string, exclude string) ([]vcs.GrepHit, error)
	ruleChecker         RuleChecker
	ruleVerdictRecorder func(ruleID, verdict string) error
	ReviewDir           string
	PlanDir             string
	ReviewRound         int
	IgnorePatterns      []string
	compareBaseRef      string

	// Read-only after construction.
	generatedRules []vcs.GeneratedRule

	ReviewType string
	Origin     string
	ProxyPort  int

	// Must be installed before the watcher goroutine starts — read-only after.
	liveRoundStart func(prevRound, newRound int)

	// Must be installed before the watcher starts — read-only after.
	onRoundReady func(round int)

	reviewComments []Comment

	roundBusy     atomic.Bool
	gitWatchTicks atomic.Int64

	activityMu      sync.Mutex
	lastActivity    time.Time
	activityPath    string
	activityWritten time.Time

	// Guarded by mu.
	stale bool
	// Guarded by mu.
	loadedTree *treeReading

	// Working-tree snapshot shared by scope, commit and file requests
	// (wt_snapshot.go); guarded by snapMu, not mu.
	snapMu    sync.Mutex
	snap      *wtSnapshot
	snapStale bool
	// snapGen counts invalidations, so a reading that overlapped one stays stale.
	snapGen             uint64
	snapFlight          flightGroup
	slowWalkInterval    time.Duration
	waitingWalkInterval time.Duration
	// Created on first use under snapMu.
	rangeCache  *bytesLRU
	lastProbe   wtSnapshotKey
	lastProbeAt time.Time

	// Never written into review.json. Read/write under s.mu, EXCEPT during
	// construction (NewSessionFromFiles, before SetSession) where the caller is
	// the only goroutine that could observe it.
	RoundSnapshots map[string]map[int]RoundSnapshot

	sessionStarted atomic.Uint32
	// Comments moved before the session started, not saved yet.
	movedBeforeStart bool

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
	changeSeq             int
	roundComplete         chan struct{}
	pollInterval          time.Duration
	pendingEdits          int
	lastHunkyardJSONMtime time.Time
	lastWritten           *writtenState
	awaitingFirstReview   bool
	waitingForAgent       bool
	planHook              string
	browserClients        int32

	// Read/write under s.mu.
	Focus Focus

	LastRangeFocus *Focus

	// Set from --remote at startup; not mutated afterwards.
	RemoteFiles bool

	remoteFileCache *bytesLRU
}

type HunkyardJSON struct {
	Branch         string                      `json:"branch"`
	BaseRef        string                      `json:"base_ref"`
	UpdatedAt      string                      `json:"updated_at"`
	ReviewRound    int                         `json:"review_round"`
	ReviewComments []Comment                   `json:"review_comments,omitempty"`
	CliArgs        []string                    `json:"cli_args,omitempty"`
	Files          map[string]HunkyardJSONFile `json:"files"`

	// The session key is a hash of CWD, so it cannot be recovered from the key
	// alone.
	CWD string `json:"cwd,omitempty"`

	Root string `json:"root,omitempty"`

	ActiveDiffScope string `json:"active_diff_scope,omitempty"`

	PendingRemoteDeletes []RemoteRef `json:"pending_remote_deletes,omitempty"`

	ReviewType string `json:"review_type,omitempty"`

	Origin string `json:"origin,omitempty"`

	ToolMarks map[string]ToolMarks `json:"tool_marks,omitempty"`

	Decisions       []feedback.DecisionRequest `json:"decisions,omitempty"`
	ReviewChecklist []ReviewChecklistItem      `json:"review_checklist,omitempty"`
}

// Review files written by older builds may hold entries for other providers;
// push ignores and preserves them.
const remoteForgeGitHub = "github"

func GitHubRemoteDeletes(cj HunkyardJSON) []RemoteRef {
	var refs []RemoteRef
	for _, ref := range cj.PendingRemoteDeletes {
		if ref.Forge == remoteForgeGitHub {
			refs = append(refs, ref)
		}
	}
	return refs
}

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

type HunkyardJSONFile struct {
	Status   string    `json:"status"`
	FileHash string    `json:"file_hash"`
	Comments []Comment `json:"comments"`
}

// Range/--pr focus must pass false so dirty trees / --remote don't
// contaminate stats.
func populateLazyFile(fe *FileEntry, fc vcs.FileChange, numstats map[string]vcs.NumstatEntry, diskFallback bool) {
	fe.Lazy = true
	fe.Comments = []Comment{}
	if ns, ok := numstats[fc.Path]; ok {
		fe.FileType = fileTypeFromStat(fc.Path, ns)
		fe.LazyAdditions = ns.Additions
		fe.LazyDeletions = ns.Deletions
	} else if diskFallback && fe.FileType != "binary" && (fc.Status == "untracked" || fc.Status == "added") {
		data, err := os.ReadFile(fe.AbsPath)
		if err != nil {
			return
		}
		fe.FileType = fileTypeOf(fc.Path, string(data))
		if fe.FileType != "binary" {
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

// A changed file that cannot be read, such as a submodule, stays in the list
// without content.
func loadWorkingTreeFiles(v vcs.VCS, root, baseRef string, changes []vcs.FileChange) []*FileEntry {
	eager := changes[:min(len(changes), lazyFileThreshold)]
	numstats := workingTreeNumstats(v, root, baseRef, changes[len(eager):])
	batched := batchedWorkingTreeHunks(v, root, baseRef, eager)
	files := make([]*FileEntry, 0, len(changes))
	for i, fc := range changes {
		fe := &FileEntry{
			Path:     fc.Path,
			OldPath:  fc.OldPath,
			AbsPath:  filepath.Join(root, fc.Path),
			Status:   fc.Status,
			FileType: fileTypeFromPath(fc.Path),
			Comments: []Comment{},
		}
		if i >= len(eager) {
			populateLazyFile(fe, fc, numstats, true)
		} else {
			populateEagerFile(fe, fc, baseRef, root, v, batched)
		}
		files = append(files, fe)
	}
	return files
}

func workingTreeNumstats(v vcs.VCS, root, baseRef string, changes []vcs.FileChange) map[string]vcs.NumstatEntry {
	if len(changes) == 0 {
		return nil
	}
	base := cmp.Or(baseRef, "HEAD")
	var stats map[string]vcs.NumstatEntry
	var err error
	if bd, ok := v.(vcs.BatchDiffer); ok {
		stats, err = bd.NumstatAll(context.Background(), root, vcs.DiffSpec{Base: base, WholeAdded: true}, changes)
	} else {
		stats, err = v.DiffNumstat(base, root)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: numstat failed: %v\n", err)
	}
	return stats
}

func populateEagerFile(fe *FileEntry, fc vcs.FileChange, baseRef, root string, vc vcs.VCS, batched map[string][]vcs.DiffHunk) {
	if fc.Status != "deleted" {
		if data, err := os.ReadFile(fe.AbsPath); err == nil {
			fe.setText(data, fileHash(data))
		}
	}
	switch {
	case fe.FileType == "binary":
		// Its bytes have no lines to count.
	case batched != nil:
		fe.DiffHunks = batched[fc.Path]
	case fc.Status == "added" || fc.Status == "untracked":
		fe.DiffHunks = vcs.FileDiffUnifiedNewFile(fe.Content)
	default:
		hunks, err := diffHunksForFile(fc.Path, fc.OldPath, fc.Status, baseRef, root, false, vc)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: diff failed for %s: %v\n", fc.Path, err)
		}
		fe.DiffHunks = hunks
	}
}

// mergeBase is empty on the base branch itself, and when there is none.
func branchAndMergeBase(v vcs.VCS) (branch, baseBranch, mergeBase string) {
	branch, baseBranch = v.CurrentBranch(), v.DefaultBranch()
	if branch != baseBranch {
		mergeBase, _ = v.MergeBase(v.DefaultBaseRef())
	}
	return branch, baseBranch, mergeBase
}

func DetectVCSChanges(vc vcs.VCS, root string, ignorePatterns []string) (branch, baseRef, resolvedBase string, changes []vcs.FileChange, err error) {
	branch, baseRef, resolvedBase, changes, _, err = detectVCSChangesAndScopes(vc, root, ignorePatterns)
	return branch, baseRef, resolvedBase, changes, err
}

func detectVCSChangesAndScopes(vc vcs.VCS, root string, ignorePatterns []string) (branch, baseRef, resolvedBase string, changes []vcs.FileChange, scopes []string, err error) {
	branch, resolvedBase, baseRef = branchAndMergeBase(vc)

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

// Pins BaseRef to HEAD on the default branch. Without this, committing during
// a multi-round review clears the file list on round-complete because
// WorkingTreeChangesAgainstHEAD only diffs the working tree against the
// current HEAD.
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

func changedFilesForSession(v vcs.VCS, baseRef, repoRoot string) ([]vcs.FileChange, error) {
	if baseRef != "" {
		return v.ChangedFilesFromBaseInDir(baseRef, repoRoot)
	}
	return v.WorkingTreeChangesAgainstHEAD(repoRoot)
}

// On a feature branch this is always the merge-base with the default branch
// (not the session's current BaseRef, which may still hold a range-focus
// SHA).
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

func NewGitSession(v vcs.VCS, ignorePatterns []string) (*Session, error) {
	root, err := v.RepoRoot()
	if err != nil {
		return nil, fmt.Errorf("not a %s repository: %w", v.Name(), err)
	}
	branch, mergeBase, baseBranch, changes, initialScopes, err := detectVCSChangesAndScopes(v, root, ignorePatterns)
	if err != nil {
		return nil, err
	}
	s, err := newGitModeSession(v, root, branch, mergeBase, baseBranch, ignorePatterns)
	if err != nil {
		return nil, err
	}
	s.Files = loadWorkingTreeFiles(v, root, s.BaseRef, changes)
	if len(initialScopes) > 0 {
		s.seedSnapshotScopes(v, root, s.BaseRef, initialScopes)
	}
	return s, nil
}

// NewRangeSession returns a session without files: SetFocus lists the files of
// the range, and scanning the working tree can take minutes in a large repository.
func NewRangeSession(v vcs.VCS, ignorePatterns []string) (*Session, error) {
	root, err := v.RepoRoot()
	if err != nil {
		return nil, fmt.Errorf("not a %s repository: %w", v.Name(), err)
	}
	branch, baseBranch, mergeBase := branchAndMergeBase(v)
	return newGitModeSession(v, root, branch, mergeBase, baseBranch, ignorePatterns)
}

func newGitModeSession(v vcs.VCS, root, branch, mergeBase, baseBranch string, ignorePatterns []string) (*Session, error) {
	baseRef, err := resolveSessionStartBaseRef(v, branch, baseBranch, mergeBase, root)
	if err != nil {
		return nil, err
	}
	generatedRules, _ := vcs.ParseGeneratedRules(root)
	return &Session{
		VCS:                 v,
		Mode:                "git",
		Branch:              branch,
		BaseRef:             baseRef,
		compareBaseRef:      baseRef,
		BaseBranchName:      baseBranch,
		RepoRoot:            root,
		ReviewRound:         1,
		IgnorePatterns:      ignorePatterns,
		generatedRules:      generatedRules,
		subscribers:         make(map[chan SSEEvent]struct{}),
		roundComplete:       make(chan struct{}, 1),
		awaitingFirstReview: true,
		Focus:               Focus{Kind: FocusWorkingTree, BaseRef: baseRef, BaseBranchName: baseBranch},
	}, nil
}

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

func resolveGitContext() (root, branch, baseRef, baseBranchName string, vc vcs.VCS) {
	vc = vcs.DetectVCS("")
	if vc == nil {
		return "", "", "", "", nil
	}
	root, _ = vc.RepoRoot()
	branch, baseBranchName, baseRef = branchAndMergeBase(vc)
	return root, branch, baseRef, baseBranchName, vc
}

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
			FileType: fileTypeOf(absPath, string(data)),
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

// A failed diff leaves the file reviewable without one; a content filter
// refuses it.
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

// Skips the sidecar write when the identity would fall back to RepoRoot —
// this path runs before ApplySessionOverrides has a chance to assign
// ReviewDir / OutputDir. Pre-SetSession only.
func (s *Session) captureBaselineAndPersist() {
	s.captureRoundSnapshot(s.ReviewRound)
	if s.ReviewDir == "" && s.OutputDir == "" {
		return
	}
	if len(s.RoundSnapshots) == 0 {
		return
	}
	identity := s.hunkyardJSONPath()
	sidecar := ReviewPathsFor(identity).Snapshots
	if err := SaveSnapshotsFile(sidecar, SnapshotsFile{
		RoundSnapshots: CloneRoundSnapshots(s.RoundSnapshots),
	}); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: write snapshots sidecar at construction: %v\n", err)
	}
}

// The frontend preserves backend order in files mode, so this is the single
// source of truth for display order.
func walkDirectory(dir string, ignorePatterns []string) []string {
	var files []string
	walkDirSubsFirst(dir, dir, ignorePatterns, &files)
	return files
}

func walkDirSubsFirst(dir, root string, ignorePatterns []string, out *[]string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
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

// Non-slash-suffixed patterns (e.g. bare "node_modules") are intentionally
// skipped — they apply per-file via fileIgnored.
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

func fileTypeFromPath(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if isBinaryExtension(ext) {
		return "binary"
	}
	if ext == ".md" || ext == ".markdown" || ext == ".mdown" {
		return "markdown"
	}
	return "code"
}

func fileTypeOf(path, content string) string {
	if vcs.IsBinary(content) {
		return "binary"
	}
	return fileTypeFromPath(path)
}

func fileTypeFromStat(path string, stat vcs.NumstatEntry) string {
	if stat.Binary {
		return "binary"
	}
	return fileTypeFromPath(path)
}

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

// Live sessions start with an empty Files slice and routes register lazily on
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

// A gap left by a deleted pin is never filled, so "pin #N" keeps its meaning,
// and a pin that can still be restored holds its number.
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

// Review-level comments are local-only (not synced to GitHub PR review
// comments), so a straight removal is safe — there is no upstream record to
// tombstone.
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

// Caller must hold s.mu.
func (s *Session) appendPendingRemoteDelete(ref RemoteRef) RemoteRef {
	if ref.CommentID == 0 || ref.Forge == "" || slices.Contains(s.pendingRemoteDeletes, ref) {
		return RemoteRef{}
	}
	s.pendingRemoteDeletes = append(s.pendingRemoteDeletes, ref)
	return ref
}

// The merge logic must not re-add it from disk. Caller must hold s.mu.
func (s *Session) trackDeletedComment(filePath, id string) {
	if s.deletedCommentIDs == nil {
		s.deletedCommentIDs = make(map[string]map[string]struct{})
	}
	if s.deletedCommentIDs[filePath] == nil {
		s.deletedCommentIDs[filePath] = make(map[string]struct{})
	}
	s.deletedCommentIDs[filePath][id] = struct{}{}
}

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
			from := f.commentedText()
			f.Content = string(data)
			f.FileHash = newHash
			if s.moveCommentsLocked(f, from) {
				s.scheduleWrite()
			}
		}
	}
}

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

func (s *Session) GetComments(filePath string) []Comment {
	s.mu.RLock()
	defer s.mu.RUnlock()
	f := s.fileByPathLocked(filePath)
	if f == nil {
		return []Comment{}
	}
	return visibleCommentsLocked(f.Comments, focusKeyFor(s.Focus), s.Focus)
}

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

func (s *Session) TotalCommentCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	total := len(s.reviewComments)
	for _, f := range s.Files {
		total += len(f.Comments)
	}
	return total
}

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

// Returns false when the path leads outside repoRoot: "..", an absolute path,
// or a symlink pointing out of the repository.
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
		FileType: fileTypeOf(path, string(data)),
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

func (s *Session) GetReviewRound() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ReviewRound
}

func (s *Session) IncrementEdits() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pendingEdits++
}

func (s *Session) GetPendingEdits() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pendingEdits
}

func (s *Session) IsAwaitingFirstReview() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.awaitingFirstReview
}

func (s *Session) SetAwaitingFirstReview(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.awaitingFirstReview = v
}

func (s *Session) SetPlanHook(v string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.planHook = v
}

func (s *Session) PlanHook() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.planHook
}

func (s *Session) setWaitingForAgent(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waitingForAgent = v
}

func (s *Session) isWaitingForAgent() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.waitingForAgent
}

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

// It adds them to that file instead of rewriting it from memory, which would
// drop the other edits.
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

// The ReviewRound counter is NOT incremented here — the watcher's
// handleRoundComplete* handler increments it only after comments have been
// carried forward from the review file. This prevents a TOCTOU race where
// GetSessionInfo could observe the new round number before carry-forward is
// complete, returning empty comments.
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

func (s *Session) ClearAllComments() {
	s.ForgetDeletedComments()
	// Hold writeMu for the duration so any in-flight debounced write must
	// finish (and observe the new writeGen) before we proceed. Without this,
	// a WriteFiles() call that passed the gen check a moment ago could
	// atomicWriteFile the old snapshot back onto disk after os.Remove below.
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	if s.writeTimer != nil {
		s.writeTimer.Stop()
	}
	s.writeGen++
	hadChecklist := len(s.reviewChecklist) > 0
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
		f.refreshedContent = ""
		filtered = append(filtered, f)
	}
	s.Files = filtered
	s.reviewComments = nil
	s.toolMarks = nil
	s.decisions = nil
	if !hadChecklist {
		s.ReviewRound = 1
	}
	s.RoundSnapshots = nil
	s.lastHunkyardJSONMtime = time.Time{}
	s.pendingWrite = false
	s.waitingForAgent = false
	// Cleanup also resets the watcher's round state. A detected fixture edit
	// must not suppress the next markdown PreviousContent snapshot.
	s.pendingEdits = 0
	hunkyardPath := s.hunkyardJSONPath()
	s.mu.Unlock()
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

func (s *Session) ChangeBaseBranch(branch string) error {
	return s.loadAgainstBase(branch, "")
}

// An empty baseRef means the merge base of branch and HEAD.
func (s *Session) loadAgainstBase(branch, baseRef string) error { //nolint:gocyclo // inherent complexity: rollback, recompute diffs, preserve comments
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

	pinned := baseRef != ""
	newBaseRef := baseRef
	var err error
	if !pinned {
		if newBaseRef, err = mergeBaseWith(v, branch); err != nil {
			return err
		}
	}

	oldOverride := v.GetDefaultBranchOverride()

	v.SetDefaultBranchOverride(branch)

	s.mu.Lock()
	oldBaseRef := s.BaseRef
	oldBaseBranchName := s.BaseBranchName
	s.BaseRef = newBaseRef
	s.BaseBranchName = branch
	repoRoot := s.RepoRoot
	currentBranch := s.Branch
	ignorePatterns := s.IgnorePatterns

	s.mu.Unlock()

	var changes []vcs.FileChange
	if pinned || currentBranch != branch {
		changes, err = v.ChangedFilesFromBaseInDir(newBaseRef, repoRoot)
	} else {
		changes, err = v.WorkingTreeChangesAgainstHEAD(repoRoot)
	}
	if err != nil {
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

	newFiles := loadWorkingTreeFiles(v, repoRoot, newBaseRef, changes)
	// Comments follow their code into the new text, which has to be there.
	_ = s.ensureFilesLoaded(s.workingTreeFilesWithComments(newFiles))

	s.mu.Lock()
	// Capture comments only when the replacement list is ready, so comment
	// mutations made while the VCS work ran are included in the new entries.
	commentsByPath := make(map[string][]Comment, len(s.Files))
	textByPath := make(map[string]string, len(s.Files))
	for _, f := range s.Files {
		textByPath[f.Path] = f.Content
		if len(f.Comments) > 0 {
			commentsByPath[f.Path] = f.Comments
		}
	}
	s.copyTombstonesLocked(renamedPaths)
	s.Files = newFiles
	s.setLoadedTreeLocked(loaded)
	commentFiles := make(map[string]HunkyardJSONFile, len(commentsByPath))
	for path, comments := range commentsByPath {
		commentFiles[path] = HunkyardJSONFile{Comments: comments}
	}
	s.appendOrphanedFiles(commentFiles)
	moved := false
	for _, f := range newFiles {
		moved = s.moveCommentsLocked(f, cmp.Or(textByPath[f.Path], textByPath[f.OldPath])) || moved
	}
	if moved {
		s.scheduleWrite()
	}
	s.mu.Unlock()

	if len(renamedPaths) > 0 {
		s.writeMu.Lock()
		rewriteReviewJSONRenames(s.hunkyardJSONPath(), renamedPaths)
		s.writeMu.Unlock()
	}

	s.restoreOrphanedComments()

	s.notify(SSEEvent{Type: "base-changed"})
	return nil
}

func mergeBaseWith(v vcs.VCS, branch string) (string, error) {
	mergeBase, err := v.MergeBase(branch)
	if err != nil {
		mergeBase, err = v.MergeBase("origin/" + branch)
	}
	if err != nil {
		return "", fmt.Errorf("cannot compute merge-base with %s: %w", branch, err)
	}
	return mergeBase, nil
}

// A persisted comment may still be keyed by the old path. Keep pending
// deletion tombstones valid after the review JSON key moves to the new path.
func (s *Session) copyTombstonesLocked(renames []pathRename) {
	for _, rename := range renames {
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
}

type treeReading struct {
	fingerprint string
	head        string
}

// Call it before reading any file, so a change made during the load still
// differs from the returned state.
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

func (s *Session) beginFocusLoad(f Focus, vc vcs.VCS) *treeReading {
	if f.Kind != FocusWorkingTree {
		return nil
	}
	return s.beginTreeLoad(vc)
}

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

// A load that finished since the watcher last looked wins: the next tick
// compares against it.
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

// In production it logs to stderr and returns so the daemon stays up; in
// dev/CI (HUNKYARD_DEBUG set) it panics so the regression fails loudly.
func reportLoadHunkyardJSONLockViolation() {
	const msg = "BUG: Session.loadHunkyardJSON called post-SetSession; ignoring (see plan v4 §Lock discipline)"
	if os.Getenv("HUNKYARD_DEBUG") != "" {
		panic(msg)
	}
	fmt.Fprintln(os.Stderr, msg)
}

// Lock contract: PRE-SETSESSION ONLY. Runtime callers that hold s.mu.Lock()
// must use loadHunkyardJSONLocked instead. Acquires s.mu.Lock() defensively:
// even pre-SetSession, a prior mutation may have armed scheduleWrite's
// debounced AfterFunc, which reads s.lastHunkyardJSONMtime under RLock from a
// separate goroutine.
func (s *Session) loadHunkyardJSON() {
	if s.sessionStarted.Load() != 0 {
		reportLoadHunkyardJSONLockViolation()
		return
	}
	s.mu.Lock()
	if s.writeTimer != nil {
		s.writeTimer.Stop()
	}
	s.loadHunkyardJSONLocked()
	listed := slices.Clone(s.Files)
	s.mu.Unlock()
	_ = s.ensureFilesLoaded(s.workingTreeFilesWithComments(listed))
}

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
		f.savedTextHash = cf.FileHash
		normalizeLoadedComments(f.Comments)
	}
}

// Skips the pre-SetSession guard so runtime code paths can reload comments
// after a state change (e.g. SetFocus rebuilds s.Files and needs to
// repopulate per-file Comments from disk).
func (s *Session) loadHunkyardJSONLocked() {
	identity := s.hunkyardJSONPath()

	// If ReviewDir / OutputDir were set BEFORE this call, the on-disk sidecar
	// is already authoritative. Used downstream to skip a redundant O(N*M)
	// clone+marshal+rename on every cold boot.
	identityOnEntry := s.ReviewDir != "" || s.OutputDir != ""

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

	if cj.ReviewRound > s.ReviewRound {
		s.ReviewRound = cj.ReviewRound
	}

	s.restoreFileCommentsLocked(&cj)

	s.appendOrphanedFiles(cj.Files)
	for _, f := range s.Files {
		s.placeSavedCommentsLocked(f)
	}

	s.reviewComments = cj.ReviewComments
	s.reviewChecklist = slices.Clone(cj.ReviewChecklist)

	s.toolMarks = cloneToolMarks(cj.ToolMarks)
	s.decisions = cloneDecisions(cj.Decisions)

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

	sidecarHadData := s.loadSnapshotsFromSidecar(s.hunkyardJSONPath())

	// If ReviewDir / OutputDir was assigned just before this call (the
	// canonical constructor-time path in cli_serve), the in-memory R1 baseline
	// captured by NewSessionFromFiles hasn't been persisted yet. Re-run the
	// best-effort persist now that the identity is known.
	if identityOnEntry && sidecarHadData {
		s.captureRoundSnapshot(s.ReviewRound)
		return
	}
	s.captureBaselineAndPersist()
}

// Lock contract: pre-SetSession or under s.mu.Lock().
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
		FileType: fileTypeFromPath(path),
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

func (s *Session) Subscribe() chan SSEEvent {
	ch := make(chan SSEEvent, 16)
	s.subMu.Lock()
	s.subscribers[ch] = struct{}{}
	s.subMu.Unlock()
	return ch
}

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

func (s *Session) BrowserConnect() {
	atomic.AddInt32(&s.browserClients, 1)
}

func (s *Session) BrowserDisconnect() {
	if atomic.AddInt32(&s.browserClients, -1) < 0 {
		atomic.StoreInt32(&s.browserClients, 0)
	}
}

func (s *Session) HasBrowserClients() bool {
	return atomic.LoadInt32(&s.browserClients) > 0
}

func (s *Session) Shutdown() {
	s.notify(SSEEvent{Type: "server-shutdown"})
}

func (s *Session) GetFileSnapshot(path string) (map[string]any, bool) {
	s.mu.RLock()
	f := s.fileByPathLocked(path)
	if f == nil {
		s.mu.RUnlock()
		return nil, false
	}
	s.mu.RUnlock()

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
	fileType := fileTypeOf(path, content)
	if fileType == "binary" {
		content = ""
	}
	return map[string]any{
		"path":      path,
		"status":    "modified",
		"view_id":   viewID,
		"file_type": fileType,
		"content":   content,
		"file_hash": fileHash(data),
	}, true
}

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

	if err := s.ensureFileLoaded(f); err != nil {
		return nil, false
	}

	s.mu.RLock()
	if f.FileType == "binary" {
		s.mu.RUnlock()
		return map[string]any{"hunks": []vcs.DiffHunk{}}, true
	}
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

type SessionInfo struct {
	Mode                    string                `json:"mode"`
	VCSName                 string                `json:"vcs_name,omitempty"`
	Branch                  string                `json:"branch"`
	BaseRef                 string                `json:"base_ref"`
	BaseBranchName          string                `json:"base_branch_name,omitempty"`
	ReviewRound             int                   `json:"review_round"`
	Stale                   bool                  `json:"stale,omitempty"`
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
		// Orphaned files are surfaced solely to preserve user comments across
		// focus changes. When *no* comment on the orphan is visible in the
		// current focus, drop it so navigating between layers/scopes doesn't
		// litter the file list with phantom rows from unrelated focuses.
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
			fi.Additions = f.LazyAdditions
			fi.Deletions = f.LazyDeletions
		} else {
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
