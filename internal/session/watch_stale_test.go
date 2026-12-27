package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/vcs"
)

// waitForEvent returns true if an event of type kind arrives within d.
func waitForEvent(events chan SSEEvent, kind string, d time.Duration) bool {
	deadline := time.After(d)
	for {
		select {
		case ev := <-events:
			if ev.Type == kind {
				return true
			}
		case <-deadline:
			return false
		}
	}
}

// waitWatchTicks waits until the git watcher has started n ticks, so tick n-1
// (the first one takes the baseline) has finished.
func waitWatchTicks(t *testing.T, s *Session, n int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for s.gitWatchTicks.Load() < n {
		if time.Now().After(deadline) {
			t.Fatalf("watcher reached %d ticks, want %d", s.gitWatchTicks.Load(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func watchedReview(t *testing.T, slowWalk time.Duration) (*Session, string, chan SSEEvent) {
	t.Helper()
	return watchedReviewWithPoll(t, 50*time.Millisecond, slowWalk)
}

func watchedReviewWithPoll(t *testing.T, poll, slowWalk time.Duration) (*Session, string, chan SSEEvent) {
	t.Helper()
	dir := newBudgetRepo(t, 25, 2)
	sess, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sess.ReviewDir = t.TempDir() // the default is inside the watched repository
	sess.pollInterval = poll
	sess.slowWalkInterval = slowWalk
	sess.InitTestChannels()
	events := sess.Subscribe()
	stop := make(chan struct{})
	go sess.Watch(stop)
	t.Cleanup(func() { close(stop); sess.Unsubscribe(events) })
	return sess, dir, events
}

func TestWatcherMarksReviewStaleWhenHeadMoves(t *testing.T) {
	sess, dir, events := watchedReview(t, 0)
	waitWatchTicks(t, sess, 2)
	gitT(t, dir, "commit", "--allow-empty", "-qm", "reviewer commit")
	if !waitForEvent(events, "review-stale", 3*time.Second) {
		t.Fatal("no review-stale event after HEAD moved")
	}
	if !sess.GetSessionInfo().Stale {
		t.Fatal("session info does not report the review as stale")
	}
}

func TestWatcherSlowFallbackSeesNewUntrackedFile(t *testing.T) {
	sess, dir, events := watchedReview(t, 100*time.Millisecond)
	waitWatchTicks(t, sess, 2)
	writeFile(t, filepath.Join(dir, "newpkg", "late.go"), "package p\n")
	if !waitForEvent(events, "review-stale", 3*time.Second) {
		t.Fatal("no review-stale event for a new untracked file")
	}
	sess.snapMu.Lock()
	stale := sess.snapStale
	sess.snapMu.Unlock()
	if !stale {
		t.Fatal("snapshot not marked stale")
	}
}

func TestWatcherDoesNotMarkUnchangedReviewStale(t *testing.T) {
	sess, _, events := watchedReview(t, 50*time.Millisecond)
	if waitForEvent(events, "review-stale", 600*time.Millisecond) {
		t.Fatal("review-stale sent with no change: the first tree walk must only take a baseline")
	}
	if sess.GetSessionInfo().Stale {
		t.Fatal("an untouched review reports stale")
	}
}

func TestBaseChangeDoesNotMarkReviewStale(t *testing.T) {
	sess, dir, events := watchedReview(t, 0)
	waitWatchTicks(t, sess, 2)
	// A real base change: compare against the previous commit.
	t.Cleanup(func() { vcs.SetDefaultBranchOverride("") })
	if err := sess.ChangeBaseBranch(gitT(t, dir, "rev-parse", "HEAD~1")); err != nil {
		t.Fatal(err)
	}
	after := sess.gitWatchTicks.Load()
	waitWatchTicks(t, sess, after+3)
	if waitForEvent(events, "review-stale", 100*time.Millisecond) || sess.GetSessionInfo().Stale {
		t.Fatal("changing the base marked the working tree stale")
	}
	// Positive control: the same watcher does report a real change.
	gitT(t, dir, "commit", "--allow-empty", "-qm", "reviewer commit")
	if !waitForEvent(events, "review-stale", 3*time.Second) {
		t.Fatal("no review-stale after HEAD moved; the negative above proves nothing")
	}
}

func TestIndexRewriteAloneDoesNotMarkReviewStale(t *testing.T) {
	sess, dir, events := watchedReview(t, time.Hour)
	waitWatchTicks(t, sess, 2)
	indexPath := filepath.Join(dir, ".git", "index")
	before, err := os.Stat(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	// What a shell prompt's `git status` does to a touched, unchanged file:
	// the index is rewritten with fresh stat data, the tree is the same.
	path := filepath.Join(dir, "src", "file1.go")
	later := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "update-index", "--really-refresh")
	if now, err := os.Stat(indexPath); err != nil || now.ModTime().Equal(before.ModTime()) {
		t.Fatalf("precondition: the index was not rewritten (%v)", err)
	}
	if waitForEvent(events, "review-stale", 800*time.Millisecond) {
		t.Fatal("an index rewrite with no tree change marked the review stale")
	}
	if sess.GetSessionInfo().Stale {
		t.Fatal("review reports stale after an index-only rewrite")
	}
}

// treeLoads are the ways a review reloads the working tree.
var treeLoads = map[string]func(*Session) error{
	"refresh":      (*Session).RefreshWorkingTree,
	"base change":  func(s *Session) error { return s.ChangeBaseBranch(s.BaseBranchName) },
	"focus switch": func(s *Session) error { return s.SetFocus(Focus{Kind: FocusWorkingTree}) },
	"round": func(s *Session) error {
		next := s.GetReviewRound() + 1
		s.SignalRoundComplete()
		for deadline := time.Now().Add(10 * time.Second); s.GetReviewRound() < next || s.roundBusy.Load(); {
			if time.Now().After(deadline) {
				return errors.New("the round did not end")
			}
			time.Sleep(time.Millisecond)
		}
		return nil
	},
}

func TestLoadingTheWorkingTreeIsNotReportedAsAnUpdate(t *testing.T) {
	for name, load := range treeLoads {
		t.Run(name, func(t *testing.T) {
			// The edit and the load fit between two ticks, so the watcher first
			// looks after the load. The pause lets the walk of tick 2 end.
			sess, dir, events := watchedReviewWithPoll(t, 700*time.Millisecond, 100*time.Millisecond)
			waitWatchTicks(t, sess, 2)
			time.Sleep(200 * time.Millisecond)
			loadedAfter := sess.gitWatchTicks.Load()
			writeFile(t, filepath.Join(dir, "newpkg", "loaded.go"), "package p\n")
			gitT(t, dir, "commit", "--allow-empty", "-qm", "reviewer commit")
			if err := load(sess); err != nil {
				t.Fatal(err)
			}
			for len(events) > 0 {
				<-events
			}
			waitWatchTicks(t, sess, loadedAfter+3)
			if waitForEvent(events, "review-stale", 100*time.Millisecond) || sess.GetSessionInfo().Stale {
				t.Fatal("the change the review just loaded was reported as an update")
			}
			writeFile(t, filepath.Join(dir, "newpkg", "later.go"), "package p\n")
			if !waitForEvent(events, "review-stale", 3*time.Second) {
				t.Fatal("a change made after the load was not reported")
			}
		})
	}
}

// editDuringLoad writes a file at the first step of a load that asks for the
// merge base or the changed files.
type editDuringLoad struct {
	vcs.VCS
	edit func()
}

func (v *editDuringLoad) editOnce() {
	if edit := v.edit; edit != nil {
		v.edit = nil
		edit()
	}
}

func (v *editDuringLoad) MergeBase(base string) (string, error) {
	v.editOnce()
	return v.VCS.MergeBase(base)
}

func (v *editDuringLoad) ChangedFilesFromBaseInDir(base, dir string) ([]vcs.FileChange, error) {
	v.editOnce()
	return v.VCS.ChangedFilesFromBaseInDir(base, dir)
}

func (v *editDuringLoad) WorkingTreeChangesAgainstHEAD(dir string) ([]vcs.FileChange, error) {
	v.editOnce()
	return v.VCS.WorkingTreeChangesAgainstHEAD(dir)
}

func TestAChangeDuringTheLoadIsReported(t *testing.T) {
	for name, load := range treeLoads {
		t.Run(name, func(t *testing.T) {
			sess, dir, events := watchedReview(t, time.Hour)
			waitWatchTicks(t, sess, 2)
			vc := &editDuringLoad{VCS: sess.VCS, edit: func() {
				writeFile(t, filepath.Join(dir, "newpkg", "during.go"), "package p\n")
			}}
			sess.mu.Lock()
			sess.VCS = vc
			sess.mu.Unlock()
			if err := load(sess); err != nil {
				t.Fatal(err)
			}
			if vc.edit != nil {
				t.Fatal("precondition: the load did not ask for the changes")
			}
			if !waitForEvent(events, "review-stale", 3*time.Second) {
				t.Fatal("a change made while the review was loading was not reported")
			}
		})
	}
}

func TestFileReviewsRecordNoLoadedTree(t *testing.T) {
	newBudgetRepo(t, 25, 2)
	sess, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sess.Mode = "files"
	if sess.beginTreeLoad(sess.VCS) != nil {
		t.Fatal("a file review recorded a tree that no watcher takes")
	}
}

func TestSwitchingToTheWorkingTreeReadsItsChangesAgain(t *testing.T) {
	dir := newBudgetRepo(t, 25, 2)
	sess, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sess.ReviewDir = t.TempDir()
	changes := func() []string {
		snap, err := sess.snapshotFor(context.Background(), sess.VCS, sess.RepoRoot, sess.BaseRef, false, true)
		if err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, c := range snap.changes {
			paths = append(paths, c.Path)
		}
		return paths
	}
	const added = "newpkg/added.go"
	before := changes()
	writeFile(t, filepath.Join(dir, filepath.FromSlash(added)), "package p\n")
	if slices.Contains(changes(), added) || len(before) == 0 {
		t.Fatal("precondition: the changes were not cached")
	}
	if err := sess.SetFocus(Focus{Kind: FocusWorkingTree}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(changes(), added) {
		t.Fatal("the cached changes outlived the switch")
	}
}
