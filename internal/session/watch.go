package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/diff"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

// RefreshDiffs updates loaded working-tree hunks.
func (s *Session) RefreshDiffs() {
	s.mu.RLock()
	if s.Focus.Kind == FocusRange {
		s.mu.RUnlock()
		return
	}
	changes := make([]vcs.FileChange, 0, len(s.Files))
	newFileContents := make(map[string]string)
	for _, file := range s.Files {
		if file.Lazy || file.Orphaned {
			continue
		}
		switch file.Status {
		case "added", "untracked":
			newFileContents[file.Path] = file.Content
		default:
			changes = append(changes, vcs.FileChange{Path: file.Path, OldPath: file.OldPath, Status: file.Status})
		}
	}
	baseRef, repoRoot, backend := s.BaseRef, s.RepoRoot, s.VCS
	s.mu.RUnlock()

	hunksByPath := loadWorkingTreeHunks(backend, repoRoot, baseRef, changes, newFileContents)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Focus.Kind == FocusRange || s.BaseRef != baseRef || s.RepoRoot != repoRoot {
		return
	}
	for _, file := range s.Files {
		if hunks, ok := hunksByPath[file.Path]; ok && !file.Lazy && !file.Orphaned {
			file.DiffHunks = hunks
		}
	}
}

func loadWorkingTreeHunks(backend vcs.VCS, repoRoot, baseRef string, changes []vcs.FileChange, newFileContents map[string]string) map[string][]vcs.DiffHunk {
	hunksByPath := make(map[string][]vcs.DiffHunk, len(changes)+len(newFileContents))
	for path, content := range newFileContents {
		hunksByPath[path] = vcs.FileDiffUnifiedNewFile(content)
	}
	batched := batchedWorkingTreeHunks(backend, repoRoot, baseRef, changes)
	for _, change := range changes {
		hunks, ok := batched[change.Path]
		if !ok && backend != nil {
			var err error
			if change.Status == "renamed" && change.OldPath != "" {
				hunks, err = vcs.FileDiffUnifiedCtx(context.Background(), change.Path, change.OldPath, baseRef, repoRoot, false)
			} else {
				hunks, err = backend.FileDiffUnified(change.Path, baseRef, repoRoot, false)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "Warning: diff failed for %s: %v\n", change.Path, err)
				hunks = nil
			}
		}
		hunksByPath[change.Path] = hunks
	}
	return hunksByPath
}

// RefreshFileList re-runs ChangedFiles and updates the session's file list.
// New files are added, removed files are dropped.
// No-op under FocusRange: the file list is pinned to base..head, not the working tree.
func (s *Session) RefreshFileList() {
	s.mu.RLock()
	if s.Focus.Kind == FocusRange {
		s.mu.RUnlock()
		return
	}
	vc := s.VCS
	s.mu.RUnlock()

	if vc == nil {
		return
	}

	// Shell out to vcs.VCS for changed files — no lock held.
	s.mu.RLock()
	baseRef := s.BaseRef
	repoRoot := s.RepoRoot
	s.mu.RUnlock()

	var changes []vcs.FileChange
	var err error
	changes, err = changedFilesForSession(vc, baseRef, repoRoot)
	if err != nil {
		return
	}

	// Apply ignore patterns
	changes = config.FilterIgnored(changes, s.IgnorePatterns)

	// Snapshot existing files under read lock
	s.mu.RLock()
	existing := make(map[string]*FileEntry, len(s.Files))
	for _, f := range s.Files {
		existing[f.Path] = f
	}
	s.mu.RUnlock()

	// Fetch numstats if we might need them for lazy files
	var numstats map[string]vcs.NumstatEntry
	if len(changes) > lazyFileThreshold {
		if baseRef != "" {
			numstats, _ = vc.DiffNumstat(baseRef, repoRoot)
		}
	}

	built := buildRefreshedFileList(existing, changes, repoRoot, numstats)

	// Assign under write lock
	s.mu.Lock()
	for _, u := range built.updates {
		u.entry.Status = u.status
		if u.oldPath != "" {
			u.entry.OldPath = u.oldPath
		}
		if u.newPath != "" {
			u.entry.Path = u.newPath
			u.entry.AbsPath = u.absPath
		}
	}
	s.Files = built.files
	hunkyardPath := s.hunkyardJSONPath()
	s.mu.Unlock()

	// Rewrite review-JSON path keys so persisted threads follow the rename
	// and restoreOrphanedComments does not resurrect a phantom under OldPath.
	// Hold writeMu so this read-modify-write cannot race the debounced writer.
	if len(built.renames) > 0 {
		s.writeMu.Lock()
		rewriteReviewJSONRenames(hunkyardPath, built.renames)
		s.writeMu.Unlock()
	}
}

// fileListUpdate defers Path/Status/OldPath mutation until the write lock.
type fileListUpdate struct {
	entry   *FileEntry
	status  string
	oldPath string // set FileEntry.OldPath when non-empty (rename)
	newPath string // when set, retarget Path/AbsPath (rename handoff)
	absPath string
}

type refreshedFileList struct {
	files   []*FileEntry
	updates []fileListUpdate
	renames []pathRename
}

// buildRefreshedFileList maps VCS changes onto existing FileEntries, carrying
// comments across renames via OldPath. Pure aside from reading new
// file contents from disk for newly discovered paths.
func buildRefreshedFileList(existing map[string]*FileEntry, changes []vcs.FileChange, repoRoot string, numstats map[string]vcs.NumstatEntry) refreshedFileList {
	var out refreshedFileList
	for i, fc := range changes {
		absPath := filepath.Join(repoRoot, fc.Path)
		if f, ok := existing[fc.Path]; ok {
			out.updates = append(out.updates, fileListUpdate{entry: f, status: fc.Status, oldPath: fc.OldPath})
			out.files = append(out.files, f)
			delete(existing, fc.Path)
			if fc.OldPath != "" {
				out.renames = append(out.renames, pathRename{from: fc.OldPath, to: fc.Path})
				delete(existing, fc.OldPath)
			}
			continue
		}
		// Reuse the pre-rename entry so in-memory comments follow.
		if fc.OldPath != "" {
			if old, ok := existing[fc.OldPath]; ok {
				out.updates = append(out.updates, fileListUpdate{
					entry:   old,
					status:  fc.Status,
					oldPath: fc.OldPath,
					newPath: fc.Path,
					absPath: absPath,
				})
				out.files = append(out.files, old)
				delete(existing, fc.OldPath)
				out.renames = append(out.renames, pathRename{from: fc.OldPath, to: fc.Path})
				continue
			}
			out.renames = append(out.renames, pathRename{from: fc.OldPath, to: fc.Path})
		}

		fe := &FileEntry{
			Path:     fc.Path,
			OldPath:  fc.OldPath,
			AbsPath:  absPath,
			Status:   fc.Status,
			FileType: detectFileType(fc.Path),
			Comments: []Comment{},
		}

		if len(changes) > lazyFileThreshold && i >= lazyFileThreshold {
			fe.Lazy = true
			if ns, ok := numstats[fc.Path]; ok {
				fe.LazyAdditions = ns.Additions
				fe.LazyDeletions = ns.Deletions
			}
		} else if fc.Status != "deleted" {
			if data, err := os.ReadFile(absPath); err == nil {
				fe.Content = string(data)
				fe.FileHash = fileHash(data)
			}
		}

		out.files = append(out.files, fe)
	}
	return out
}

// pathRename is old→new path for a VCS-reported rename.
type pathRename struct {
	from, to string
}

// rewriteReviewJSONRenames moves HunkyardJSON.Files keys from the pre-rename path
// to the post-rename path (merging comments if both keys exist). Best-effort:
// failures leave disk unchanged so a later write can still reconcile.
func rewriteReviewJSONRenames(hunkyardPath string, renames []pathRename) {
	if hunkyardPath == "" || len(renames) == 0 {
		return
	}
	_ = WithReviewLock(hunkyardPath, func() error {
		rewriteReviewJSONRenamesLocked(hunkyardPath, renames)
		return nil
	})
}

func rewriteReviewJSONRenamesLocked(hunkyardPath string, renames []pathRename) {
	reviewPath := ReviewPathsFor(hunkyardPath).Review
	data, err := os.ReadFile(reviewPath)
	if err != nil {
		return
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil || cj.Files == nil {
		return
	}
	changed := false
	for _, r := range renames {
		if r.from == "" || r.to == "" || r.from == r.to {
			continue
		}
		oldFile, hasOld := cj.Files[r.from]
		if !hasOld {
			continue
		}
		if newFile, hasNew := cj.Files[r.to]; hasNew {
			cj.Files[r.to] = HunkyardJSONFile{
				Status:   newFile.Status,
				FileHash: newFile.FileHash,
				Comments: mergeCommentSlices(newFile.Comments, oldFile.Comments),
			}
		} else {
			oldFile.Status = "renamed"
			cj.Files[r.to] = oldFile
		}
		delete(cj.Files, r.from)
		changed = true
	}
	if !changed {
		return
	}
	out, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		return
	}
	_ = AtomicWriteFile(reviewPath, out, 0o600)
}

// mergeCommentSlices appends comments from extra whose IDs are not already in base.
func mergeCommentSlices(base, extra []Comment) []Comment {
	if len(extra) == 0 {
		return base
	}
	seen := make(map[string]struct{}, len(base))
	for _, c := range base {
		seen[c.ID] = struct{}{}
	}
	out := append([]Comment(nil), base...)
	for _, c := range extra {
		if _, ok := seen[c.ID]; ok {
			continue
		}
		out = append(out, c)
	}
	return out
}

// Watch dispatches to the appropriate file-watching strategy based on session mode.
func (s *Session) Watch(stop <-chan struct{}) {
	if s.Mode == "git" {
		s.watchGit(stop)
	} else {
		// Both "files" and "plan" modes use file mtime polling.
		s.watchFileMtimes(stop)
	}
}

// watchPollInterval is how often the file/VCS watchers poll.
func (s *Session) watchPollInterval() time.Duration {
	if s.pollInterval > 0 {
		return s.pollInterval
	}
	return time.Second
}

// slowFingerprintInterval is how often the git watcher runs the full
// working-tree fingerprint (a tree walk) when HEAD and the index are still.
// Edits to unstaged or untracked files move neither, so this fallback is
// what notices them.
const slowFingerprintInterval = 30 * time.Second

// waitingFingerprintInterval is the fallback while the agent works: edits
// are counted for the waiting screen, so the walk runs more often.
const waitingFingerprintInterval = time.Second

// fingerprintIntervals returns the tree-walk intervals for reviewing and
// waiting; tests shorten them per session.
func (s *Session) fingerprintIntervals() (reviewing, waiting time.Duration) {
	reviewing, waiting = slowFingerprintInterval, waitingFingerprintInterval
	if s.slowWalkInterval > 0 {
		reviewing = s.slowWalkInterval
	}
	if s.waitingWalkInterval > 0 {
		waiting = s.waitingWalkInterval
	}
	return reviewing, waiting
}

// watchGit notices working-tree changes in git mode. Each tick it probes
// HEAD and the index (one cheap git call); the full fingerprint runs only when
// they move or the fallback interval passes. While the agent works, changes
// count as edits for the waiting screen. Otherwise they mark the review's
// snapshot stale and send "review-stale", so the page can offer Refresh
// instead of redrawing. mergeExternalHunkyardJSON runs on every tick since
// it only uses os.Stat.
func (s *Session) watchGit(stop <-chan struct{}) { //nolint:gocyclo // one loop owns the waiting and reviewing phases
	ticker := time.NewTicker(s.watchPollInterval())
	defer ticker.Stop()

	// Read vcs.VCS once under lock — it doesn't change after session init.
	s.mu.RLock()
	vc := s.VCS
	s.mu.RUnlock()

	fingerprint := func() string {
		if vc != nil {
			return vc.WorkingTreeFingerprint()
		}
		return vcs.WorkingTreeFingerprint()
	}

	var lastFP, lastKey, lastHead string
	var lastWalk time.Time
	wasWaiting, haveBaseline := false, false
	reviewingInterval, waitingInterval := s.fingerprintIntervals()

	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			s.gitWatchTicks.Add(1)
			// Check for external review file changes (e.g. hunkyard comment).
			s.mergeExternalHunkyardJSON()

			s.mu.RLock()
			root := s.RepoRoot
			s.mu.RUnlock()
			// Taken before the probe, so a commit seen by a load that ends in
			// between is not older than the probe it is compared with.
			loaded := s.takeLoadedTree()
			// HEAD and the index only: a base change is not a working-tree change.
			probe := snapshotKey(vc, root, "")
			key := probe.String()
			keyMoved := lastKey != "" && key != lastKey
			// A new commit or checkout is a change by itself. The index alone
			// is not: tools rewrite it to refresh stat data (a prompt's `git
			// status`), so it only prompts a walk, and staging shows up in
			// the fingerprint.
			headMoved := lastHead != "" && probe.head != lastHead
			lastKey, lastHead = key, probe.head
			if loaded != nil {
				lastFP, haveBaseline = loaded.fingerprint, true
				headMoved = loaded.head != probe.head
				lastWalk = time.Time{}
			}
			waiting := s.isWaitingForAgent()
			interval := reviewingInterval
			if waiting {
				interval = waitingInterval
			}
			if waiting != wasWaiting || !haveBaseline {
				// First tick, or entering/leaving the waiting phase: the walk
				// is a baseline, not a change.
				lastFP, lastWalk = fingerprint(), time.Now()
				wasWaiting, haveBaseline = waiting, true
				continue
			}
			if !keyMoved && time.Since(lastWalk) < interval {
				continue
			}
			fp := fingerprint()
			lastWalk = time.Now()
			if fp == lastFP && !headMoved {
				continue
			}
			lastFP = fp

			s.invalidateWorkingTreeSnapshot()
			if !waiting {
				s.mu.RLock()
				workingTree := s.Focus.Kind == FocusWorkingTree
				s.mu.RUnlock()
				if workingTree {
					s.markStale()
				}
				continue
			}
			s.IncrementEdits()
			s.notify(SSEEvent{
				Type:    "edit-detected",
				Content: strconv.Itoa(s.GetPendingEdits()),
			})
		case <-s.roundComplete:
			s.handleRoundCompleteGit()
			s.invalidateWorkingTreeSnapshot()
			lastKey, wasWaiting, haveBaseline = "", false, false
		}
	}
}

// watchFileMtimes polls individual file mtimes for changes.
// Used in files mode (explicit file args).
func (s *Session) watchFileMtimes(stop <-chan struct{}) {
	ticker := time.NewTicker(s.watchPollInterval())
	defer ticker.Stop()

	// Track last mod times per file
	lastMod := make(map[string]time.Time)

	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			// Check for external review file changes (e.g. hunkyard comment).
			s.mergeExternalHunkyardJSON()

			s.mu.RLock()
			files := make([]*FileEntry, len(s.Files))
			copy(files, s.Files)
			s.mu.RUnlock()

			changed := false
			for _, f := range files {
				info, err := os.Stat(f.AbsPath)
				if err != nil {
					continue
				}
				modTime := info.ModTime()
				if modTime.Equal(lastMod[f.Path]) {
					continue
				}
				lastMod[f.Path] = modTime

				data, err := os.ReadFile(f.AbsPath)
				if err != nil {
					continue
				}
				hash := fileHash(data)

				s.mu.Lock()
				// Re-check hash under write lock to avoid racing with AddComment.
				// Without this, a comment added between a read-lock check and this
				// write lock would be silently discarded.
				if hash == f.FileHash {
					s.mu.Unlock()
					continue
				}
				// Snapshot what the reviewer saw on this file's first edit of
				// the round, for every file type: carry-forward remaps
				// comments from it, and markdown diffs show it.
				if !f.roundBaseline {
					f.PreviousContent = f.Content
					f.PreviousComments = make([]Comment, len(f.Comments))
					copy(f.PreviousComments, f.Comments)
					f.roundBaseline = true
				}
				f.Content = string(data)
				f.FileHash = hash
				s.mu.Unlock()
				changed = true
			}

			if changed {
				s.IncrementEdits()
				s.notify(SSEEvent{
					Type:    "edit-detected",
					Content: strconv.Itoa(s.GetPendingEdits()),
				})
				if !s.isWaitingForAgent() {
					s.markStale()
				}
			}
		case <-s.roundComplete:
			s.handleRoundCompleteFiles()
		}
	}
}

// carryForwardComment builds a Comment for the next review round from
// an existing one. It explicitly enumerates every field rather than copying
// the whole struct so that the set of fields that survive carry-forward is
// reviewable in one place. ID is preserved because it identifies the comment
// thread for the comment's entire lifetime, including across review rounds.
//
// Fields that are intentionally NOT copied (and why):
//   - UpdatedAt:      stamped with `now`; carry-forward is itself a new touch.
//   - CarriedForward: forced to true regardless of the source value.
//
// Every other field on Comment should be enumerated below. If a new field is
// added to Comment and is round-scoped state (resolved metadata, GitHub-sync
// metadata, focus tags, live-pin identity), it MUST be added here too —
// otherwise it is silently dropped on round bump.
func carryForwardComment(old Comment, now string) Comment {
	c := Comment{
		Label:               old.Label,
		Blocking:            old.Blocking,
		ClaimUnchangedRound: old.ClaimUnchangedRound,
		AuthorKind:          old.AuthorKind,
		// Tool and rule provenance: without it a carried finding becomes a
		// human comment that annotate and rule checks can no longer replace.
		Source:      old.Source,
		SourceRef:   old.SourceRef,
		Verdict:     old.Verdict,
		ContentID:   old.ContentID,
		ViewID:      old.ViewID,
		ID:          old.ID,
		StartLine:   old.StartLine,
		EndLine:     old.EndLine,
		Side:        old.Side,
		Body:        old.Body,
		Quote:       old.Quote,
		QuoteOffset: old.QuoteOffset,
		Anchor:      old.Anchor,
		Author:      old.Author,
		Scope:       old.Scope,
		CreatedAt:   old.CreatedAt,
		UpdatedAt:   now,
		Resolved:    old.Resolved,
		// ResolvedRound records *which* round flipped Resolved false->true.
		// It is round-scoped state that must survive carry-forward (paired
		// with Resolved); without it, the timeline visibility filter for
		// resolved-on-round-N falls back to the legacy round-1 default and
		// resolved comments appear at the wrong point in the timeline.
		ResolvedRound:  old.ResolvedRound,
		CarriedForward: true,
		Live:           old.Live,
		ReviewRound:    old.ReviewRound,
		Replies:        old.Replies,
		GitHubID:       old.GitHubID,
		// LastPushedBodyHash is the digest of Body at the most recent
		// successful GitHub push; `hunkyard push` uses it to decide POST vs
		// PATCH vs skip. Must round-trip with GitHubID, otherwise every
		// already-pushed comment looks "never pushed" after a round bump
		// and gets re-PATCHed (or worse, double-posted).
		LastPushedBodyHash: old.LastPushedBodyHash,
		// Preserve focus-scope tags from the original. Carrying forward must
		// preserve the comment's authored scope; restamping with the current
		// focus would silently strip scope tags across rounds.
		HeadSHA:   old.HeadSHA,
		DiffScope: old.DiffScope,
		FocusKey:  old.FocusKey,

		// Live-mode pin identity. DOMAnchor is the durable anchor for
		// live pins (no line remapping applies); PinNumber is a stable,
		// review-scoped reference. Both must round-trip across
		// handleRoundComplete*, otherwise live pins silently disappear
		// on round bump.
		DOMAnchor:         old.DOMAnchor,
		AdditionalTargets: old.AdditionalTargets,
		RelatedThreadIDs:  old.RelatedThreadIDs,
		RecordedSteps:     old.RecordedSteps,
		StepRecordings:    old.StepRecordings,
		PinCaptures:       old.PinCaptures,
		PinNumber:         old.PinNumber,

		PinScreenshot:    old.PinScreenshot,
		ScreenshotStatus: old.ScreenshotStatus,
		ScreenshotReason: old.ScreenshotReason,
		PinStatus:        old.PinStatus,
		PinCheckedRound:  old.PinCheckedRound,
	}
	// Drift fields are carried forward only for code-review comments. Live
	// pins (DOMAnchor != nil) are never drifted: the live DOM can change
	// without any code change (Phoenix LiveView re-renders, framework
	// hydration, etc.), so any drift bit on a live pin is a false positive
	// and is dropped here. carryForwardFileComments already skips drift
	// detection for live pins; this guards the no-PreviousContent path
	// (carryForwardAllComments) which would otherwise propagate stale bits
	// from earlier rounds.
	if old.DOMAnchor == nil {
		c.Drifted = old.Drifted
		c.DriftedOnRound = old.DriftedOnRound
	}
	return c
}

// carryForwardAllComments carries forward all PreviousComments at their original positions.
// Must be called with s.mu held for writing.
func (s *Session) carryForwardAllComments() {
	now := time.Now().UTC().Format(time.RFC3339)
	for _, f := range s.Files {
		if len(f.PreviousComments) == 0 {
			continue
		}
		// Skip if PreviousComments are already carried forward (e.g. by the
		// LCS path in carryForwardComments). Detect via CarriedForward marker
		// rather than `len(f.Comments) > 0`, because the latter spuriously
		// skips files that only contain comments added between
		// SignalRoundComplete and this handler — those are brand-new for the
		// new round and don't satisfy carry-forward, so PreviousComments
		// would be silently dropped.
		alreadyCarried := false
		for _, mc := range f.Comments {
			if mc.CarriedForward {
				alreadyCarried = true
				break
			}
		}
		if alreadyCarried {
			continue
		}
		for _, c := range f.PreviousComments {
			carried := carryForwardComment(c, now)
			f.Comments = append(f.Comments, carried)
		}
	}
}

// rereadFileContents updates the content and hash of loaded files.
// If snapshotMarkdown is true, PreviousContent is set before overwriting (for files mode).
// Must be called with s.mu held for writing.
// No-op under FocusRange: content is pinned to the head SHA blob, not the working tree.
func (s *Session) rereadFileContents(snapshotMarkdown bool) {
	if s.Focus.Kind == FocusRange {
		return
	}
	for _, f := range s.Files {
		if f.Status == "deleted" {
			f.Content = ""
			f.FileHash = fileHash(nil)
			continue
		}
		if f.Lazy {
			continue
		}
		data, err := os.ReadFile(f.AbsPath)
		if err != nil {
			continue
		}
		hash := fileHash(data)
		if snapshotMarkdown && !f.roundBaseline && hash != f.FileHash {
			f.PreviousContent = f.Content
			f.roundBaseline = true
		}
		f.Content = string(data)
		f.FileHash = hash
	}
}

// finishRoundComplete emits terminal status and notifies SSE subscribers.
func (s *Session) finishRoundComplete(edits int) {
	s.emitRoundStatus(edits)
	s.notify(SSEEvent{
		Type:    "file-changed",
		Content: "session",
	})
	if s.onRoundReady != nil {
		s.mu.RLock()
		round := s.ReviewRound
		s.mu.RUnlock()
		s.onRoundReady(round)
	}
}

// handleRoundCompleteGit handles round completion in git mode.
// Re-runs ChangedFiles, re-computes diffs, refreshes file list.
// Under FocusRange those helpers no-op (pinned to base..head); carry-forward
// and round advance still run.
// Must only be called from the single watcher goroutine (watchGit).
func (s *Session) handleRoundCompleteGit() {
	s.roundBusy.Store(true)
	defer s.roundBusy.Store(false)
	s.mu.RLock()
	vc := s.VCS
	s.mu.RUnlock()
	loaded := s.beginTreeLoad(vc)
	s.mu.Lock()
	s.stale = false
	// Recorded before the round reads the files, so a refresh that ends while
	// the round runs replaces it.
	s.setLoadedTreeLocked(loaded)
	s.mu.Unlock()
	s.mu.RLock()
	edits := s.lastRoundEdits
	s.mu.RUnlock()

	s.loadResolvedComments()

	// Refresh file list (agent may have created/deleted files)
	s.RefreshFileList()

	// Snapshot PreviousContent before re-reading for all files with comments.
	// LCS + anchor verification is used for all file types.
	// Taken every round, not only when unset: the comments loaded above hold
	// line numbers from the round that just ended, so a frozen baseline would
	// re-apply every earlier round's delta.
	s.mu.Lock()
	for _, f := range s.Files {
		if len(f.PreviousComments) > 0 {
			f.PreviousContent = f.Content
		}
	}
	s.rereadFileContents(false)
	s.mu.Unlock()

	// Run LCS-based carry-forward with anchor verification for all file types.
	s.carryForwardComments()

	// Carry forward remaining files (code files, or markdown files without PreviousContent).
	s.mu.Lock()
	s.carryForwardAllComments()
	s.mu.Unlock()

	// Restore phantom entries for files that disappeared but have comments in the review file.
	// Must be called outside s.mu.Lock since it acquires the lock internally.
	s.restoreOrphanedComments()

	s.mu.Lock()
	prev := s.ReviewRound
	s.ReviewRound++
	rt := s.ReviewType
	next := s.ReviewRound
	s.mu.Unlock()
	if (rt == "live" || rt == "preview") && s.liveRoundStart != nil {
		s.liveRoundStart(prev, next)
	}

	// Persist carried-forward comments + the new review_round before SSE
	// clients refetch. Without this, disk stays on the prior round and
	// mergeExternalHunkyardJSON can clobber in-memory remaps with stale
	// review.json (e.g. after an interrupted agent reconnect).
	s.persistAfterRoundComplete()

	// Refresh diffs for all files
	s.RefreshDiffs()

	s.finishRoundComplete(edits)
}

// relPathFromRoot returns a slash-separated path relative to repoRoot, falling
// back to the absolute path when the result would escape the root.
func relPathFromRoot(absPath, repoRoot string) string {
	if repoRoot == "" {
		return absPath
	}
	rel, err := filepath.Rel(repoRoot, absPath)
	if err != nil {
		return filepath.ToSlash(absPath)
	}
	slash := filepath.ToSlash(rel)
	if strings.HasPrefix(slash, "../") || slash == ".." {
		return filepath.ToSlash(absPath)
	}
	return slash
}

// buildFileEntry reads absPath from disk and constructs a FileEntry suitable
// for appending to s.Files. Returns nil if the file cannot be read.
func (s *Session) buildFileEntry(absPath, repoRoot, baseRef string, vc vcs.VCS) *FileEntry {
	relPath := relPathFromRoot(absPath, repoRoot)

	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil
	}

	fe := &FileEntry{
		Path:      relPath,
		AbsPath:   absPath,
		Status:    "modified",
		FileType:  detectFileType(absPath),
		Content:   string(data),
		FileHash:  fileHash(data),
		Comments:  []Comment{},
		Generated: vcs.IsGenerated(relPath, s.generatedRules),
	}

	if vc != nil {
		hunks, diffErr := vc.FileDiffUnified(relPath, baseRef, repoRoot, false)
		if diffErr == nil {
			fe.DiffHunks = hunks
		}
	}

	return fe
}

// refreshFilesFromCLIDirs re-walks the original CLI arguments and appends any
// newly-discovered files to s.Files. Mirrors the construction loop in
// NewSessionFromFiles so file-mode picks up files created by the agent between
// rounds without requiring a daemon restart.
//
// Discovery only — does not remove entries for files that disappeared. See the
// "Out of scope" note in the originating bug brief for the deletion-handling
// rationale.
//
// Must only be called from the single watcher goroutine (watchFileMtimes), so
// the read-snapshot / write-append sequence cannot interleave with another
// round-complete handler.
func (s *Session) refreshFilesFromCLIDirs() {
	s.mu.RLock()
	mode := s.Mode
	cliArgs := append([]string(nil), s.CLIArgs...)
	ignorePatterns := append([]string(nil), s.IgnorePatterns...)
	repoRoot := s.RepoRoot
	baseRef := s.BaseRef
	vc := s.VCS
	existing := make(map[string]struct{}, len(s.Files))
	for _, f := range s.Files {
		existing[f.AbsPath] = struct{}{}
	}
	s.mu.RUnlock()

	if mode != "files" || len(cliArgs) == 0 {
		return
	}

	expandedPaths, err := expandAndDedupPaths(cliArgs, ignorePatterns)
	if err != nil {
		return
	}

	var newFiles []*FileEntry
	for _, absPath := range expandedPaths {
		if _, ok := existing[absPath]; ok {
			continue
		}
		if fe := s.buildFileEntry(absPath, repoRoot, baseRef, vc); fe != nil {
			newFiles = append(newFiles, fe)
		}
	}

	if len(newFiles) == 0 {
		return
	}

	s.mu.Lock()
	have := make(map[string]struct{}, len(s.Files))
	for _, f := range s.Files {
		have[f.AbsPath] = struct{}{}
	}
	for _, fe := range newFiles {
		if _, ok := have[fe.AbsPath]; ok {
			continue
		}
		s.Files = append(s.Files, fe)
		have[fe.AbsPath] = struct{}{}
	}
	s.mu.Unlock()
}

// handleRoundCompleteFiles handles round completion in files mode.
// Re-reads files, carries forward unresolved comments.
// Must only be called from the single watcher goroutine (watchFileMtimes).
func (s *Session) handleRoundCompleteFiles() {
	s.roundBusy.Store(true)
	defer s.roundBusy.Store(false)
	s.mu.Lock()
	s.stale = false
	s.mu.Unlock()
	s.mu.RLock()
	edits := s.lastRoundEdits
	s.mu.RUnlock()

	// Pick up files the agent created inside watched CLI dir args before
	// re-reading existing contents, so the new files participate in the
	// rest of the round-complete pipeline (snapshot capture, SSE notify).
	s.refreshFilesFromCLIDirs()

	s.loadResolvedComments()

	// Re-read every file before remapping: the agent may have signalled the
	// round before the watcher's next poll saw its edits. A file whose bytes
	// changed since the watcher last read it takes its baseline here.
	s.mu.Lock()
	s.rereadFileContents(true)
	s.mu.Unlock()

	s.carryForwardEditedFileComments()

	s.mu.Lock()
	s.carryForwardAllComments()
	s.mu.Unlock()

	// Restore phantom entries for files that disappeared but have comments in the review file.
	s.restoreOrphanedComments()

	// Capture the round we are about to start, from the content just read,
	// before incrementing ReviewRound. On the first round-complete after boot,
	// ReviewRound == 1 (R1 baseline already captured at construction), so this
	// captures R2.
	s.mu.Lock()
	nextRound := s.ReviewRound + 1
	s.captureRoundSnapshot(nextRound)
	sidecarPath := ReviewPathsFor(s.hunkyardJSONPath()).Snapshots
	sf := SnapshotsFile{RoundSnapshots: CloneRoundSnapshots(s.RoundSnapshots)}
	for _, f := range s.Files {
		f.roundBaseline = false
	}
	prev := s.ReviewRound
	s.ReviewRound++
	rt := s.ReviewType
	nextR := s.ReviewRound
	s.mu.Unlock()
	if (rt == "live" || rt == "preview") && s.liveRoundStart != nil {
		s.liveRoundStart(prev, nextR)
	}

	// File I/O off the hot path. Drift between review.json and snapshots.json
	// is benign (degrades to "no timeline available").
	//
	// ORDERING ASSUMPTION: sidecar writes from concurrent round-completes are
	// serialized by the debounced round-complete handler upstream — only one
	// round-complete is in-flight at a time, so the (clone-under-lock,
	// release-lock, write-off-lock) sequence cannot interleave with a second
	// captureRoundSnapshot/CloneRoundSnapshots cycle. If that upstream
	// debounce ever changes (e.g. round-completes become parallel), move the
	// SaveSnapshotsFile call inside the s.mu.Lock() block above.
	if err := SaveSnapshotsFile(sidecarPath, sf); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: write snapshots sidecar: %v\n", err)
	}

	// Same persist requirement as handleRoundCompleteGit: carried comments
	// and the bumped review_round must hit review.json before SSE refresh
	// or mergeExternalHunkyardJSON can see a stale on-disk round.
	s.persistAfterRoundComplete()

	s.finishRoundComplete(edits)
}

// persistAfterRoundComplete flushes review.json after a round bump. Failures
// are logged and do not roll back the in-memory round — mergeExternalHunkyardJSON
// refuses to apply a disk file whose review_round lags memory, so a transient
// write error still protects carried-forward comments until the next flush.
func (s *Session) persistAfterRoundComplete() {
	if err := s.SyncWriteFiles(); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: persist review after round-complete: %v\n", err)
	}
}

// emitRoundStatus prints terminal status for a completed round.
func (s *Session) emitRoundStatus(edits int) {
	if s.status == nil {
		return
	}
	s.mu.RLock()
	round := s.ReviewRound
	resolved, open := 0, 0
	for _, f := range s.Files {
		for _, c := range f.PreviousComments {
			if c.Resolved {
				resolved++
			} else {
				open++
			}
		}
	}
	s.mu.RUnlock()
	s.status.FileUpdated(edits)
	s.status.RoundReady(round, resolved, open)
}

// loadResolvedComments reads the review file to pick up resolved fields the agent wrote.
func (s *Session) loadResolvedComments() {
	hunkyardPath := s.hunkyardJSONPath()
	info, statErr := os.Stat(ReviewPathsFor(hunkyardPath).Review)
	data, err := ReadFileShared(ReviewPathsFor(hunkyardPath).Review)
	if err != nil {
		// No review file — clear all PreviousComments
		s.mu.Lock()
		for _, f := range s.Files {
			f.PreviousComments = nil
		}
		s.mu.Unlock()
		return
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.Files {
		if cf, ok := cj.Files[f.Path]; ok {
			f.PreviousComments = cf.Comments
		} else if f.OldPath != "" {
			if cf, ok := cj.Files[f.OldPath]; ok {
				f.PreviousComments = cf.Comments
			} else {
				f.PreviousComments = nil
			}
		} else {
			f.PreviousComments = nil
		}
	}
	// Restore review-level comments so they survive round-complete.
	// Always overwrite (even when disk has 0) to clear stale in-memory state.
	s.reviewComments = cj.ReviewComments
	// Record the current mtime so mergeExternalHunkyardJSON does not re-process
	// this same file. Without this, the file watcher could detect the
	// externally-written review file (e.g. from a test or hunkyard comment) as a
	// new change and wipe comments that were added via the API after the
	// round completed.
	if statErr == nil {
		s.lastHunkyardJSONMtime = info.ModTime()
	}
}

// findAnchorInLines searches for the anchor text in the given lines (joined with newline).
// Returns the 1-indexed start line of the best match, or 0 if not found.
// If multiple matches exist, returns the one closest to preferredStart.
func findAnchorInLines(lines []string, anchor string, preferredStart int) int {
	anchorLines := strings.Split(anchor, "\n")
	anchorLen := len(anchorLines)
	if anchorLen == 0 || len(lines) < anchorLen {
		return 0
	}

	var matches []int
	for i := 0; i <= len(lines)-anchorLen; i++ {
		candidate := strings.Join(lines[i:i+anchorLen], "\n")
		if candidate == anchor {
			matches = append(matches, i+1) // 1-indexed
		}
	}

	if len(matches) == 0 {
		return 0
	}
	if len(matches) == 1 {
		return matches[0]
	}

	// Multiple matches: pick closest to the LCS-suggested position.
	best := matches[0]
	bestDist := abs(best - preferredStart)
	for _, m := range matches[1:] {
		d := abs(m - preferredStart)
		if d < bestDist {
			best = m
			bestDist = d
		}
	}
	return best
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// verifyAndCorrectPosition checks whether the LCS-remapped position still
// points at the anchor text. If not, it searches the new content for the anchor.
// Returns the corrected (start, end) and whether the comment has drifted.
func verifyAndCorrectPosition(newLines []string, anchor string, lcsStart, lcsEnd int) (start, end, drifted int) {
	anchorLines := strings.Split(anchor, "\n")
	anchorLen := len(anchorLines)

	// Check if the LCS position still matches.
	if lcsStart >= 1 && lcsStart+anchorLen-1 <= len(newLines) {
		candidate := strings.Join(newLines[lcsStart-1:lcsStart+anchorLen-1], "\n")
		if candidate == anchor {
			return lcsStart, lcsStart + anchorLen - 1, 0
		}
		// Edited-but-recognizable: if LCS predicts the same row and the line
		// is still close enough to the original, treat as anchored. Avoids
		// false drift when text was appended/trimmed/tweaked in place.
		if anchorSimilar(candidate, anchor) {
			return lcsStart, lcsStart + anchorLen - 1, 0
		}
	}

	// LCS position doesn't match — search the entire file.
	found := findAnchorInLines(newLines, anchor, lcsStart)
	if found > 0 {
		return found, found + anchorLen - 1, 0
	}

	// Anchor not found anywhere — mark drifted, keep LCS position.
	return lcsStart, lcsEnd, 1
}

// anchorSimilar reports whether candidate and anchor are close enough to
// treat the comment as still anchored. Catches in-place edits (appended,
// trimmed, or lightly reworded text) that exact match would flag as drifted.
func anchorSimilar(candidate, anchor string) bool {
	a := strings.TrimSpace(candidate)
	b := strings.TrimSpace(anchor)
	if a == b {
		return true
	}
	if a == "" || b == "" {
		return false
	}
	// Common case: text was appended to or trimmed from the anchor line, or a
	// single clause was cut out of its middle — the shapes an agent leaves
	// when it edits a line in place. Both require the deleted text to be
	// contiguous, which is what keeps unrelated lines that merely share
	// scattered characters from matching.
	// Gate on a minimum length so trivial anchors (`}`, `return nil`) don't
	// match any longer line that happens to contain them.
	shorter, longer := a, b
	if len(longer) < len(shorter) {
		shorter, longer = longer, shorter
	}
	if len(shorter) >= 8 && (strings.Contains(longer, shorter) || oneMiddleCut(shorter, longer)) {
		return true
	}
	return levenshteinRatio(a, b) >= 0.7
}

// oneMiddleCut reports whether short can be produced from long by deleting a
// single contiguous run from the middle, leaving long's opening and closing
// text intact. Splits are tried on short's rune boundaries, so a multi-byte
// rune is either kept whole or removed with the rest of the cut.
func oneMiddleCut(short, long string) bool {
	if len(short) >= len(long) {
		return false
	}
	for k := range short {
		if strings.HasPrefix(long, short[:k]) && strings.HasSuffix(long, short[k:]) {
			return true
		}
	}
	return strings.HasPrefix(long, short)
}

// levenshteinRatio returns 1 - (distance / maxLen), clamped to [0, 1].
func levenshteinRatio(a, b string) float64 {
	ar, br := []rune(a), []rune(b)
	la, lb := len(ar), len(br)
	if la == 0 && lb == 0 {
		return 1
	}
	maxLen := la
	if lb > maxLen {
		maxLen = lb
	}
	d := levenshtein(ar, br)
	return 1 - float64(d)/float64(maxLen)
}

// levenshtein computes edit distance between two rune slices using a
// rolling two-row buffer. O(la*lb) time, O(min(la,lb)) space.
func levenshtein(a, b []rune) int {
	if len(a) < len(b) {
		a, b = b, a
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}

// remapLines translates old start/end line numbers through the LCS line map,
// falling back to the original positions and clamping to [1, maxLine].
func remapLines(lineMap map[int]int, oldStart, oldEnd, maxLine int) (int, int) {
	s := lineMap[oldStart]
	e := lineMap[oldEnd]
	if s == 0 {
		s = oldStart
	}
	if e == 0 {
		e = oldEnd
	}
	if s > maxLine {
		s = maxLine
	}
	if e > maxLine {
		e = maxLine
	}
	if s < 1 {
		s = 1
	}
	if e < s {
		e = s
	}
	return s, e
}

// carryForwardComments maps comments from the previous round to new document
// positions using LCS line mapping + anchor verification. Works for all file
// types (markdown and code) that have PreviousContent and PreviousComments.
// Files without PreviousContent are left for carryForwardAllComments.
func (s *Session) carryForwardComments() { s.carryForwardCommentsOf(false) }

// carryForwardEditedFileComments is carryForwardComments for files mode: only
// files that changed this round are remapped.
func (s *Session) carryForwardEditedFileComments() { s.carryForwardCommentsOf(true) }

func (s *Session) carryForwardCommentsOf(onlyEditedFiles bool) {
	s.mu.RLock()
	var toProcess []*FileEntry
	for _, f := range s.Files {
		// In files mode PreviousContent outlives its round: a file that did
		// not change this round keeps its comments where they are, instead
		// of running an earlier round's line mapping over them again.
		if onlyEditedFiles && !f.roundBaseline {
			continue
		}
		if f.PreviousContent != "" && len(f.PreviousComments) > 0 {
			toProcess = append(toProcess, f)
		}
	}
	s.mu.RUnlock()

	for _, f := range toProcess {
		s.carryForwardFileComments(f)
	}
}

// carryForwardFileComments remaps comments for a single file using LCS line
// mapping with anchor-based verification and correction.
//
// Old-side comments (c.Side == "old") reference the base ref, not the working
// tree. Their line numbers and anchor text are stable across rounds (the base
// ref doesn't change), so they are carried forward at their original positions
// without LCS remapping or anchor search.
func (s *Session) carryForwardFileComments(f *FileEntry) {
	s.mu.RLock()
	round := s.ReviewRound
	prevContent := f.PreviousContent
	currContent := f.Content
	prevComments := make([]Comment, len(f.PreviousComments))
	copy(prevComments, f.PreviousComments)
	s.mu.RUnlock()

	if len(prevComments) == 0 {
		return
	}

	entries := diff.ComputeLineDiff(prevContent, currContent)
	lineMap := diff.MapOldLineToNew(entries)

	newLines := diff.SplitLines(currContent)
	newLineCount := len(newLines)
	if newLineCount == 0 {
		newLineCount = 1
	}

	s.mu.Lock()
	// Preserve any comments added between SignalRoundComplete (which clears
	// f.Comments) and the watcher actually processing the signal. Such
	// comments have IDs not present in PreviousComments (they're brand-new
	// for this round). On Windows, slow file I/O widens that race window;
	// without preservation, AddComment's append into the empty slice would
	// be wiped out by the f.Comments = nil assignment below.
	prevIDs := make(map[string]struct{}, len(prevComments))
	for _, c := range prevComments {
		prevIDs[c.ID] = struct{}{}
	}
	preserved := make([]Comment, 0, len(f.Comments))
	// The snapshot is taken at the round's first edit; replies and
	// resolutions posted after it live on the current copy of the comment.
	latest := map[string]Comment{}
	for _, c := range f.Comments {
		if _, isPrev := prevIDs[c.ID]; isPrev {
			latest[c.ID] = c
			continue
		}
		preserved = append(preserved, c)
	}
	f.Comments = preserved
	now := time.Now().UTC().Format(time.RFC3339)
	for _, c := range prevComments {
		if current, ok := latest[c.ID]; ok {
			c.Replies, c.Resolved, c.ResolvedRound = current.Replies, current.Resolved, current.ResolvedRound
		}
		// Live pins use DOMAnchor for positioning; skip line remapping.
		if c.DOMAnchor != nil {
			carried := carryForwardComment(c, now)
			carried.DOMAnchor = c.DOMAnchor
			f.Comments = append(f.Comments, carried)
			continue
		}

		// File-level and old-side comments keep their original positions.
		// File-level comments have no line references. Old-side comments
		// reference the base ref which doesn't change between rounds.
		if c.Scope == "file" || c.Side == "old" {
			f.Comments = append(f.Comments, carryForwardComment(c, now))
			continue
		}
		newStart, newEnd := remapLines(lineMap, c.StartLine, c.EndLine, newLineCount)
		carried := carryForwardComment(c, now)
		carried.StartLine = newStart
		carried.EndLine = newEnd

		if c.Anchor != "" {
			corrStart, corrEnd, drift := verifyAndCorrectPosition(newLines, c.Anchor, newStart, newEnd)
			carried.StartLine = corrStart
			carried.EndLine = corrEnd
			carried.Drifted = drift != 0
			if agentClaimedFixInRound(c, round) {
				carried.ClaimUnchangedRound = 0
				if linesEqualAnchor(newLines, corrStart, corrEnd, c.Anchor) {
					carried.ClaimUnchangedRound = round
					carried.Resolved = false
					carried.ResolvedRound = 0
				}
			}
		}

		f.Comments = append(f.Comments, carried)
	}
	s.mu.Unlock()
}

// fixClaimPattern recognizes an agent reply that says the comment was handled,
// as opposed to an explanation of why the code stays.
var fixClaimPattern = regexp.MustCompile(`(?i)\b(fixed|done|addressed|updated|changed|renamed|removed|added|moved|implemented|refactored|applied|split|replaced|switched)\b`)

// agentClaimedFixInRound reports whether the agent answered c during round
// with a fix claim. Questions and praise ask for no change.
func agentClaimedFixInRound(c Comment, round int) bool {
	if c.Label == "question" || c.Label == "praise" {
		return false
	}
	for _, reply := range c.Replies {
		if reply.AuthorKind == "agent" && reply.ReviewRound == round && fixClaimPattern.MatchString(reply.Body) {
			return true
		}
	}
	return false
}

// linesEqualAnchor reports whether the commented lines still read exactly as
// they did when the comment was made.
func linesEqualAnchor(lines []string, start, end int, anchor string) bool {
	if start < 1 || end > len(lines) || start > end {
		return false
	}
	return strings.TrimRight(strings.Join(lines[start-1:end], "\n"), "\n ") == strings.TrimRight(anchor, "\n ")
}
