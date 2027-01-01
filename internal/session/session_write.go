package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
	"github.com/BSH2409/hunkyard/internal/feedback"
)

var writeDebounce = 200 * time.Millisecond

// scheduleWrite must be called with s.mu held.
func (s *Session) scheduleWrite() {
	s.pendingWrite = true
	s.changeSeq++
	if s.writeTimer != nil {
		s.writeTimer.Stop()
	}
	gen := s.writeGen
	s.writeTimer = time.AfterFunc(writeDebounce, func() {
		// Serialize debounced writes with ClearAllComments so a stale
		// in-flight write cannot recreate the review file after we've
		// deleted it. ClearAllComments bumps writeGen under writeMu, so
		// once we hold the mutex the gen check reflects the final state.
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		s.mu.RLock()
		if s.writeGen != gen {
			s.mu.RUnlock()
			return
		}
		s.mu.RUnlock()
		s.WriteFiles()
	})
}

func (s *Session) hunkyardJSONPath() string {
	if s.OutputDir != "" {
		return filepath.Join(s.OutputDir, ".hunkyard")
	}
	if s.ReviewDir != "" {
		return s.ReviewDir
	}
	if s.RepoRoot == "" {
		// No review destination configured. Returning "" keeps writes out of
		// the process working directory, which tests mutate with os.Chdir.
		return ""
	}
	// Fallback for tests and backwards compat
	return filepath.Join(s.RepoRoot, ".hunkyard")
}

type writeFilesSnapshot struct {
	changeSeq               int
	hunkyardPath            string
	branch                  string
	baseRef                 string
	reviewRound             int
	reviewComments          []Comment
	cliArgs                 []string
	cwd                     string
	root                    string
	reviewType              string
	origin                  string
	toolMarks               map[string]ToolMarks
	decisions               []feedback.DecisionRequest
	reviewChecklist         []ReviewChecklistItem
	pendingRemoteDeletes    []RemoteRef
	lastLoadedRemoteDeletes map[RemoteRef]struct{}
	deletedCommentIDs       map[string]map[string]struct{}
	files                   []writeFileSnapshot
}

type writeFileSnapshot struct {
	path     string
	status   string
	fileHash string
	comments []Comment
}

func (s *Session) handleExternalDeletion(hunkyardPath string) bool {
	s.mu.RLock()
	lastMtime := s.lastHunkyardJSONMtime
	s.mu.RUnlock()

	if lastMtime.IsZero() {
		return false
	}
	if _, statErr := os.Stat(ReviewPathsFor(hunkyardPath).Review); !os.IsNotExist(statErr) {
		return false
	}

	return s.clearReviewData(lastMtime)
}

// lastMtime is the modification time the caller compared with; when it is no
// longer the current one, someone else handled the deletion and the review
// may hold new data, so nothing is cleared. Caller must NOT hold s.mu.
func (s *Session) clearReviewData(lastMtime time.Time) bool {
	s.mu.Lock()
	if !s.lastHunkyardJSONMtime.Equal(lastMtime) {
		s.mu.Unlock()
		return false
	}
	s.lastHunkyardJSONMtime = time.Time{}
	var cleared []string
	anyComments := len(s.reviewComments) > 0
	for _, f := range s.Files {
		if len(f.Comments) > 0 {
			f.Comments = []Comment{}
			anyComments = true
		}
	}
	if anyComments {
		cleared = append(cleared, "comments-changed")
	}
	if len(s.toolMarks) > 0 {
		cleared = append(cleared, "annotations-changed")
	}
	if len(s.decisions) > 0 {
		cleared = append(cleared, "decisions-changed")
	}
	if len(s.reviewChecklist) > 0 {
		cleared = append(cleared, "review-checklist-changed")
	}
	s.reviewComments = nil
	s.toolMarks = nil
	s.decisions = nil
	s.reviewChecklist = nil
	s.deletedCommentIDs = nil
	s.pendingRemoteDeletes = nil
	s.lastLoadedPendingDeletes = nil
	s.ReviewRound = 1
	s.RoundSnapshots = nil
	s.mu.Unlock()
	s.ForgetDeletedComments()
	for _, event := range cleared {
		s.notify(SSEEvent{Type: event})
	}
	return true
}

func buildHunkyardJSON(snap writeFilesSnapshot) HunkyardJSON {
	cj := HunkyardJSON{Files: make(map[string]HunkyardJSONFile)}
	if data, err := atomicfile.ReadFile(ReviewPathsFor(snap.hunkyardPath).Review); err == nil {
		if unmarshalErr := json.Unmarshal(data, &cj); unmarshalErr != nil {
			fmt.Fprintf(os.Stderr, "Warning: corrupt review file, starting fresh: %v\n", unmarshalErr)
		}
		if cj.Files == nil {
			cj.Files = make(map[string]HunkyardJSONFile)
		}
	}
	cj.Branch = snap.branch
	cj.BaseRef = snap.baseRef
	cj.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	cj.ReviewRound = snap.reviewRound
	cj.ReviewComments = snap.reviewComments
	cj.CliArgs = snap.cliArgs
	// Only daemon-built snapshots carry a cwd; an empty one must leave the
	// recorded directory alone rather than erase a resumable review's only
	// pointer back to its working tree.
	if snap.cwd != "" {
		cj.CWD = snap.cwd
	}
	if snap.root != "" {
		cj.Root = snap.root
	}
	// A live or preview review records what it shows, so `hunkyard comment
	// --selector` and resume know the review's kind from the file alone.
	if snap.reviewType != "" {
		cj.ReviewType = snap.reviewType
		cj.Origin = snap.origin
	}
	cj.takeDaemonState(snap)

	for _, fs := range snap.files {
		mergeFileSnapshotIntoHunkyardJSON(&cj, fs)
	}
	applyDeletedCommentIDs(&cj, snap.deletedCommentIDs)
	return cj
}

// Applies even when a comment's path no longer has a FileEntry (for example,
// after a base change or rename). Tombstones are authoritative over both
// disk-only and in-memory copies.
func applyDeletedCommentIDs(cj *HunkyardJSON, deletedByPath map[string]map[string]struct{}) {
	for path, deletedIDs := range deletedByPath {
		file, ok := cj.Files[path]
		if !ok || len(deletedIDs) == 0 {
			continue
		}
		comments := file.Comments[:0]
		for _, c := range file.Comments {
			if _, deleted := deletedIDs[c.ID]; !deleted {
				comments = append(comments, c)
			}
		}
		if len(comments) == 0 {
			delete(cj.Files, path)
			continue
		}
		file.Comments = comments
		cj.Files[path] = file
	}
}

func (cj *HunkyardJSON) takeDaemonState(snap writeFilesSnapshot) {
	cj.ToolMarks = snap.toolMarks
	cj.Decisions = snap.decisions
	cj.ReviewChecklist = snap.reviewChecklist
	cj.PendingRemoteDeletes = reconcilePendingRemoteDeletes(
		snap.pendingRemoteDeletes, cj.PendingRemoteDeletes, snap.lastLoadedRemoteDeletes,
	)
}

func reconcilePendingRemoteDeletes(snap, disk []RemoteRef, lastLoaded map[RemoteRef]struct{}) []RemoteRef {
	if len(snap) == 0 {
		return nil
	}
	diskSet := make(map[RemoteRef]struct{}, len(disk))
	for _, ref := range disk {
		diskSet[ref] = struct{}{}
	}
	out := make([]RemoteRef, 0, len(snap))
	seen := make(map[RemoteRef]struct{}, len(snap))
	for _, ref := range snap {
		if _, duplicate := seen[ref]; duplicate {
			continue
		}
		_, onDisk := diskSet[ref]
		_, wasLoaded := lastLoaded[ref]
		if !onDisk && wasLoaded {
			continue
		}
		out = append(out, ref)
		seen[ref] = struct{}{}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeFileSnapshotIntoHunkyardJSON(cj *HunkyardJSON, fs writeFileSnapshot) {
	diskFile, hasDisk := cj.Files[fs.path]

	memIDs := make(map[string]struct{}, len(fs.comments))
	for _, c := range fs.comments {
		memIDs[c.ID] = struct{}{}
	}

	merged := fs.comments
	if hasDisk {
		for _, dc := range diskFile.Comments {
			// Deleted IDs are dropped afterwards by applyDeletedCommentIDs.
			if _, exists := memIDs[dc.ID]; exists {
				continue
			}
			merged = append(merged, dc)
		}
	}

	if len(merged) == 0 {
		delete(cj.Files, fs.path)
		return
	}

	cj.Files[fs.path] = HunkyardJSONFile{
		Status:   fs.status,
		FileHash: fs.fileHash,
		Comments: merged,
	}
}

func hunkyardJSONIsEmpty(cj HunkyardJSON) bool {
	return cj.ReviewType == "" && len(cj.Files) == 0 && len(cj.ReviewComments) == 0 && len(cj.ReviewChecklist) == 0 &&
		len(cj.PendingRemoteDeletes) == 0 && len(cj.ToolMarks) == 0 && len(cj.Decisions) == 0
}

// Releases the lock before doing any disk I/O. This prevents a slow
// filesystem from blocking comment operations. Callers that need to guarantee
// the write is observable before returning a path to a client (e.g. POST
// /api/finish) MUST use SyncWriteFiles, which serializes against the debounce
// timer via writeMu and surfaces write errors.
func (s *Session) WriteFiles() {
	_ = s.writeFilesErr()
}

func (s *Session) SyncWriteFiles() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.Lock()
	if s.writeTimer != nil {
		s.writeTimer.Stop()
	}
	// Bump writeGen so any timer callback that already passed Stop() but
	// has not yet acquired writeMu observes the gen change and bails.
	s.writeGen++
	s.mu.Unlock()

	return s.writeFilesErr()
}

func (s *Session) writeFilesErr() error {
	hunkyardPath := s.hunkyardJSONPath()
	if hunkyardPath == "" {
		return nil
	}

	if s.handleExternalDeletion(hunkyardPath) {
		return nil
	}
	// The lock keeps a concurrent `hunkyard comment` from interleaving with
	// this read-merge-write; anything it already wrote is merged in first.
	return WithReviewLock(hunkyardPath, func() error {
		s.absorbExternalReviewChanges(hunkyardPath)
		return s.writeReviewFile(hunkyardPath)
	})
}

// Callers hold the review lock.
func (s *Session) writeReviewFile(hunkyardPath string) error {
	snap := s.snapshotForWrite(hunkyardPath)
	cj := buildHunkyardJSON(snap)

	paths := ReviewPathsFor(snap.hunkyardPath)
	if hunkyardJSONIsEmpty(cj) {
		// Remove ONLY review.json. Snapshots are server-only state and may still
		// be valid for the timeline; full-folder cleanup belongs to explicit
		// cleanup paths.
		//
		// Forget the file before removing it, or the watcher takes the removal
		// for someone else's and clears the review with its restorable deletions.
		s.mu.Lock()
		lastMtime := s.lastHunkyardJSONMtime
		s.lastHunkyardJSONMtime = time.Time{}
		s.mu.Unlock()
		if err := os.Remove(paths.Review); err != nil && !os.IsNotExist(err) {
			s.mu.Lock()
			s.lastHunkyardJSONMtime = lastMtime
			s.mu.Unlock()
			return fmt.Errorf("removing empty review file: %w", err)
		}
		s.mu.Lock()
		s.lastWritten = newWrittenState(cj)
		s.pendingWrite = s.changeSeq != snap.changeSeq
		s.clearWrittenDeletedCommentIDs(snap.deletedCommentIDs)
		s.pendingRemoteDeletes = nil
		s.lastLoadedPendingDeletes = nil
		s.mu.Unlock()
		return nil
	}

	data, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error marshaling review file: %v\n", err)
		return fmt.Errorf("marshaling review file: %w", err)
	}
	if err := AtomicWriteFile(paths.Review, data, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "Error writing review file: %v\n", err)
		return fmt.Errorf("writing review file: %w", err)
	}
	if info, err := os.Stat(paths.Review); err == nil {
		written := newWrittenState(cj)
		s.mu.Lock()
		s.lastHunkyardJSONMtime = info.ModTime()
		s.lastWritten = written
		s.pendingWrite = s.changeSeq != snap.changeSeq
		s.clearWrittenDeletedCommentIDs(snap.deletedCommentIDs)
		// Sync in-memory pending-delete state to what we just wrote, so the next
		// snapshot does not re-include IDs that a concurrent `hunkyard push`
		// already drained.
		s.pendingRemoteDeletes = append(s.pendingRemoteDeletes[:0:0], cj.PendingRemoteDeletes...)
		s.lastLoadedPendingDeletes = make(map[RemoteRef]struct{}, len(cj.PendingRemoteDeletes))
		for _, ref := range cj.PendingRemoteDeletes {
			s.lastLoadedPendingDeletes[ref] = struct{}{}
		}
		s.mu.Unlock()
	}
	return nil
}

// Acknowledges only tombstones included in a completed write snapshot.
// Deletions recorded while that write was doing disk I/O belong to a later
// write and must remain pending. Caller must hold s.mu.
func (s *Session) clearWrittenDeletedCommentIDs(written map[string]map[string]struct{}) {
	for path, ids := range written {
		current := s.deletedCommentIDs[path]
		for id := range ids {
			delete(current, id)
		}
		if len(current) == 0 {
			delete(s.deletedCommentIDs, path)
		}
	}
	if len(s.deletedCommentIDs) == 0 {
		s.deletedCommentIDs = nil
	}
}

// Reply edits change the reply slices in place under s.mu while a write
// marshals the copy.
func cloneCommentsWithReplies(comments []Comment) []Comment {
	out := make([]Comment, len(comments))
	copy(out, comments)
	for i := range out {
		out[i].Replies = append([]Reply(nil), out[i].Replies...)
	}
	return out
}

func (s *Session) snapshotForWrite(hunkyardPath string) writeFilesSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rc := cloneCommentsWithReplies(s.reviewComments)
	pendDeletes := append([]RemoteRef(nil), s.pendingRemoteDeletes...)
	lastLoaded := make(map[RemoteRef]struct{}, len(s.lastLoadedPendingDeletes))
	for ref := range s.lastLoadedPendingDeletes {
		lastLoaded[ref] = struct{}{}
	}
	deletedByPath := make(map[string]map[string]struct{}, len(s.deletedCommentIDs))
	for path, ids := range s.deletedCommentIDs {
		deletedByPath[path] = make(map[string]struct{}, len(ids))
		for id := range ids {
			deletedByPath[path][id] = struct{}{}
		}
	}
	snap := writeFilesSnapshot{
		changeSeq:               s.changeSeq,
		hunkyardPath:            hunkyardPath,
		branch:                  s.Branch,
		baseRef:                 s.BaseRef,
		reviewRound:             s.ReviewRound,
		reviewComments:          rc,
		cliArgs:                 s.CLIArgs,
		cwd:                     s.CWD,
		root:                    s.RepoRoot,
		reviewType:              s.ReviewType,
		origin:                  s.Origin,
		toolMarks:               cloneToolMarks(s.toolMarks),
		decisions:               cloneDecisions(s.decisions),
		reviewChecklist:         slices.Clone(s.reviewChecklist),
		pendingRemoteDeletes:    pendDeletes,
		lastLoadedRemoteDeletes: lastLoaded,
		deletedCommentIDs:       deletedByPath,
		files:                   make([]writeFileSnapshot, len(s.Files)),
	}
	for i, f := range s.Files {
		comments := cloneCommentsWithReplies(f.Comments)
		snap.files[i] = writeFileSnapshot{
			path:     f.Path,
			status:   f.Status,
			fileHash: f.commentedTextHash(),
			comments: comments,
		}
	}
	return snap
}

// Only for a time without pending changes, when whatever differs was changed
// on disk.
func adoptComments(mem *[]Comment, disk []Comment) bool {
	onDisk := make(map[string]Comment, len(disk))
	for _, c := range disk {
		onDisk[c.ID] = c
	}
	adopted := make([]Comment, 0, len(disk))
	for _, c := range *mem {
		if stored, ok := onDisk[c.ID]; ok {
			adopted = append(adopted, stored)
			delete(onDisk, c.ID)
		}
	}
	for _, c := range disk {
		if _, isNew := onDisk[c.ID]; isNew {
			adopted = append(adopted, c)
			delete(onDisk, c.ID)
		}
	}
	changed := len(*mem)+len(adopted) > 0 && !reflect.DeepEqual(deepCopyComments(*mem), deepCopyComments(adopted))
	*mem = adopted
	return changed
}

func (s *Session) mergeExternalHunkyardJSON() bool {
	hunkyardPath := s.hunkyardJSONPath()

	// Read before looking at the file, so a deletion someone else handles
	// meanwhile is recognized as handled.
	s.mu.RLock()
	lastMtime := s.lastHunkyardJSONMtime
	s.mu.RUnlock()

	info, err := os.Stat(ReviewPathsFor(hunkyardPath).Review)
	if err != nil {
		// A file that cannot be reached is not a deleted one.
		if os.IsNotExist(err) && !lastMtime.IsZero() {
			return s.clearReviewData(lastMtime)
		}
		return false
	}

	if !lastMtime.IsZero() && info.ModTime().Equal(lastMtime) {
		return false
	}

	s.mu.RLock()
	pending := s.pendingWrite
	s.mu.RUnlock()
	if pending {
		return false
	}

	data, err := atomicfile.ReadFile(ReviewPathsFor(hunkyardPath).Review)
	if err != nil {
		return false
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		return false
	}

	s.mu.RLock()
	memRound := s.ReviewRound
	s.mu.RUnlock()
	// Memory is ahead of an explicit on-disk round (round-complete remapped
	// comments, write pending/failed, or a stale review.json raced in).
	// Applying that disk file would replace carried-forward IDs with the
	// prior round's comments and wipe drift bits — refuse until disk catches
	// up. Disk review_round 0 means unset/legacy (tests and older files);
	// never treat that as "stale prior round" or external merges stop applying.
	if cj.ReviewRound > 0 && memRound > cj.ReviewRound {
		s.mu.Lock()
		s.lastHunkyardJSONMtime = info.ModTime()
		s.mu.Unlock()
		return false
	}

	s.mu.Lock()
	// A save or load since the file was read makes cj outdated.
	if s.pendingWrite || !s.lastHunkyardJSONMtime.Equal(lastMtime) {
		s.mu.Unlock()
		return false
	}
	s.lastHunkyardJSONMtime = info.ModTime()
	s.lastWritten = newWrittenState(cj)
	s.deletedCommentIDs = nil

	changed := false

	for _, f := range s.Files {
		diskFile, hasDisk := cj.Files[f.Path]
		if !hasDisk {
			if len(f.Comments) > 0 {
				f.Comments = []Comment{}
				changed = true
			}
			continue
		}
		changed = adoptComments(&f.Comments, diskFile.Comments) || changed
	}
	changed = s.adoptExternalPinRoutes(&cj) || changed

	changed = adoptComments(&s.reviewComments, cj.ReviewComments) || changed
	replaced := s.adoptAgentState(&cj)
	s.mu.Unlock()
	for _, event := range replaced {
		s.notify(SSEEvent{Type: event})
	}

	if changed {
		s.MarkActivity("review-file")
		s.notify(SSEEvent{Type: "comments-changed"})
	}

	return changed
}

// Only the daemon adds any, so they differ once the review was deleted and
// started again between two looks at the file. Must be called with s.mu held
// and no write pending.
func (s *Session) adoptAgentState(cj *HunkyardJSON) []string {
	var changed []string
	if len(s.toolMarks) > 0 && len(cj.ToolMarks) == 0 {
		s.toolMarks = nil
		changed = append(changed, "annotations-changed")
	}
	if len(s.decisions) > 0 && len(cj.Decisions) == 0 {
		s.decisions = nil
		changed = append(changed, "decisions-changed")
	}
	if len(s.reviewChecklist) > 0 && len(cj.ReviewChecklist) == 0 {
		s.reviewChecklist = nil
		changed = append(changed, "review-checklist-changed")
	}
	return changed
}

// The merge above only updates paths the session already has, and the first
// pin on a page is what creates that path. Must be called with s.mu held.
func (s *Session) adoptExternalPinRoutes(cj *HunkyardJSON) bool {
	if s.ReviewType != "live" && s.ReviewType != "preview" {
		return false
	}
	known := make(map[string]struct{}, len(s.Files))
	for _, f := range s.Files {
		known[f.Path] = struct{}{}
	}
	changed := false
	for path, diskFile := range cj.Files {
		if _, ok := known[path]; ok {
			continue
		}
		if !diskFileHasDOMPin(diskFile) {
			continue
		}
		comments := make([]Comment, len(diskFile.Comments))
		copy(comments, diskFile.Comments)
		status := diskFile.Status
		if status == "" {
			status = "added"
		}
		s.Files = append(s.Files, &FileEntry{
			Path:     path,
			Status:   status,
			FileType: "live-route",
			Comments: comments,
		})
		changed = true
	}
	return changed
}

func diskFileHasDOMPin(f HunkyardJSONFile) bool {
	for _, c := range f.Comments {
		if c.DOMAnchor != nil {
			return true
		}
	}
	return false
}
