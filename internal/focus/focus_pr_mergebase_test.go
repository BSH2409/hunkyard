package focus

import (
	"testing"

	"github.com/BSH2409/hunkyard/internal/vcs"
)

func TestResolveFocusFromPR_UsesMergeBaseNotBaseTip(t *testing.T) {
	vcs.ClearGitEnvForTest(t) // robust under git hooks that export GIT_DIR

	prevFetch := FetchPRHook
	prevStack := IsStackedPRHook
	t.Cleanup(func() {
		FetchPRHook = prevFetch
		IsStackedPRHook = prevStack
	})

	dir := vcs.InitTestRepo(t)
	forkpoint := vcs.CommitAtForTest(t, dir, "base.txt", "base\n", "forkpoint")
	vcs.GitRun(t, dir, "checkout", "-b", "feature")
	prHead := vcs.CommitAtForTest(t, dir, "feature.txt", "feat\n", "pr work")
	vcs.GitRun(t, dir, "checkout", "main")
	baseTip := vcs.CommitAtForTest(t, dir, "drift.txt", "drift\n", "base branch drift")

	FetchPRHook = func(string) (ChangeResolveInfo, error) {
		return ChangeResolveInfo{
			Number:      7,
			Title:       "drifted PR",
			URL:         "https://github.com/o/r/pull/7",
			BaseRefName: "main",
			HeadRefName: "feature",
			BaseRefOid:  baseTip, // GitHub reports the base branch TIP
			HeadRefOid:  prHead,
		}, nil
	}
	IsStackedPRHook = func(ChangeResolveInfo, vcs.VCS) bool { return false }

	f, err := ResolveFocus("7", "", "", true, &vcs.GitVCS{}, dir)
	if err != nil {
		t.Fatalf("ResolveFocus: %v", err)
	}
	if f == nil {
		t.Fatal("ResolveFocus returned nil focus")
		return
	}
	if f.BaseSHA != forkpoint {
		t.Errorf("Focus.BaseSHA = %s, want merge-base %s; base tip %s would reintroduce the bug",
			f.BaseSHA, forkpoint, baseTip)
	}
	if f.HeadSHA != prHead {
		t.Errorf("Focus.HeadSHA = %s, want %s", f.HeadSHA, prHead)
	}
}
