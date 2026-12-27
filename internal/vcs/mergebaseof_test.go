package vcs

import (
	"testing"
)

func buildDriftedGitRepo(t *testing.T) (dir, forkpoint, baseTip, prHead string) {
	t.Helper()
	dir = InitTestRepo(t)
	forkpoint = CommitAtForTest(t, dir, "base.txt", "base\n", "forkpoint")
	GitRun(t, dir, "checkout", "-b", "feature")
	prHead = CommitAtForTest(t, dir, "feature.txt", "feat\n", "pr work")
	GitRun(t, dir, "checkout", "main")
	baseTip = CommitAtForTest(t, dir, "drift.txt", "drift\n", "base branch drift")
	return dir, forkpoint, baseTip, prHead
}

func TestMergeBaseOf_Git(t *testing.T) {
	ClearGitEnvForTest(t)
	dir, forkpoint, baseTip, prHead := buildDriftedGitRepo(t)

	mb, err := MergeBaseOf(baseTip, prHead, dir)
	if err != nil {
		t.Fatalf("MergeBaseOf: %v", err)
	}
	if mb != forkpoint {
		t.Errorf("MergeBaseOf(baseTip, prHead) = %s, want forkpoint %s (got base tip %s?)",
			mb, forkpoint, baseTip)
	}

	mbSwapped, err := MergeBaseOf(prHead, baseTip, dir)
	if err != nil {
		t.Fatalf("MergeBaseOf (swapped): %v", err)
	}
	if mbSwapped != forkpoint {
		t.Errorf("MergeBaseOf(prHead, baseTip) = %s, want forkpoint %s", mbSwapped, forkpoint)
	}
}
