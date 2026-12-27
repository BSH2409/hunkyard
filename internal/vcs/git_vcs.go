package vcs

import (
	"context"
)

type GitVCS struct {
	paths []string
}

func (g *GitVCS) Name() string { return "git" }

func (g *GitVCS) RepoRoot() (string, error) { return RepoRoot() }

func (g *GitVCS) CurrentBranch() string { return CurrentBranch() }

func (g *GitVCS) DefaultBranch() string { return DefaultBranch() }

func (g *GitVCS) SetDefaultBranchOverride(branch string) { SetDefaultBranchOverride(branch) }

func (g *GitVCS) GetDefaultBranchOverride() string { return getDefaultBranchOverride() }

func (g *GitVCS) MergeBase(ref string) (string, error) { return MergeBase(ref) }

func (g *GitVCS) MergeBaseOf(a, b, dir string) (string, error) { return MergeBaseOf(a, b, dir) }

func (g *GitVCS) DefaultBaseRef() string { return DefaultBaseRef() }

func (g *GitVCS) WorkingTreeChangesAgainstHEAD(dir string) ([]FileChange, error) {
	if len(g.paths) > 0 {
		return g.selectedChanges(dir, "", "all")
	}
	return workingTreeChangesAgainstHEAD(dir)
}

func (g *GitVCS) ChangedFilesFromBaseInDir(baseRef, dir string) ([]FileChange, error) {
	if len(g.paths) > 0 {
		return g.selectedChanges(dir, baseRef, "all")
	}
	return changedFilesFromBaseInDir(baseRef, dir)
}

func (g *GitVCS) InitialChangesAndScopes(baseRef, dir string) ([]FileChange, []string, bool, error) {
	if len(g.paths) > 0 {
		return nil, nil, false, nil
	}
	return initialGitChangesAndScopes(baseRef, dir)
}

func (g *GitVCS) ChangedFilesScoped(scope, baseRef string) ([]FileChange, error) {
	if len(g.paths) > 0 {
		return g.selectedChanges("", baseRef, scope)
	}
	return ChangedFilesScoped(scope, baseRef)
}

func (g *GitVCS) ChangedFilesForCommit(sha, dir string) ([]FileChange, error) {
	if len(g.paths) > 0 {
		out, err := g.runSelectedGit(dir, false, append([]string{"diff-tree"}, commitFileListArgs(sha)...)...)
		return parseNameStatusZ(out), err
	}
	return ChangedFilesForCommit(sha, dir)
}

func (g *GitVCS) FileDiffUnified(path, baseRef, dir string, ignoreWhitespace bool) ([]DiffHunk, error) {
	return fileDiffUnified(path, baseRef, dir, ignoreWhitespace)
}

func (g *GitVCS) FileDiffUnifiedCtx(ctx context.Context, path, baseRef, dir string, ignoreWhitespace bool) ([]DiffHunk, error) {
	return FileDiffUnifiedCtx(ctx, path, "", baseRef, dir, ignoreWhitespace)
}

func (g *GitVCS) FileDiffScoped(path, scope, baseRef, dir string, ignoreWhitespace bool) ([]DiffHunk, error) {
	return FileDiffScoped(path, scope, baseRef, dir, ignoreWhitespace)
}

func (g *GitVCS) FileDiffForCommit(path, sha, dir string, ignoreWhitespace bool) ([]DiffHunk, error) {
	return FileDiffForCommit(path, sha, dir, ignoreWhitespace)
}

func (g *GitVCS) CommitLog(baseRef, headRef, dir string) ([]CommitInfo, error) {
	return CommitLog(baseRef, headRef, dir)
}

func (g *GitVCS) WorkingTreeFingerprint() string {
	if len(g.paths) > 0 {
		root, err := g.RepoRoot()
		if err != nil {
			return ""
		}
		out, _ := g.runSelectedGit(root, true, "--no-optional-locks", "status", "--porcelain", "-z", "--untracked-files=all")
		return fingerprintWithStats(root, out)
	}
	return WorkingTreeFingerprint()
}

func (g *GitVCS) ListRepoFiles(dir string) ([]string, error) {
	return ListRepoFiles(dir, g.paths...)
}

func (g *GitVCS) RemoteBranches(dir string) ([]string, error) {
	return RemoteBranches(dir)
}

func (g *GitVCS) DiffNumstat(baseRef, dir string) (map[string]NumstatEntry, error) {
	if len(g.paths) > 0 {
		out, err := g.runSelectedGit(dir, true, "diff", "--no-ext-diff", "--numstat", "-z", baseRef)
		return parseNumstatZ(out), err
	}
	return DiffNumstatDir(baseRef, dir)
}

func (g *GitVCS) DiffNumstatBetweenSHAs(baseSHA, headSHA, dir string) (map[string]NumstatEntry, error) {
	return DiffNumstatBetweenSHAs(baseSHA, headSHA, dir)
}

func (g *GitVCS) FileContentAtRef(path, ref, dir string) (string, error) {
	content := FileContentAtRef(path, ref, dir)
	return content, nil
}

func (g *GitVCS) ChangedFilesBetweenSHAs(baseSHA, headSHA, dir string) ([]FileChange, error) {
	if len(g.paths) > 0 {
		out, err := g.runSelectedGit(dir, false, "diff", "--no-ext-diff", "--name-status", "-z", "-M", baseSHA, headSHA)
		return parseNameStatusZ(out), err
	}
	return ChangedFilesBetweenSHAs(baseSHA, headSHA, dir)
}

func (g *GitVCS) FileDiffBetweenSHAs(path, oldPath, baseSHA, headSHA, dir string, ignoreWhitespace bool) ([]DiffHunk, error) {
	return FileDiffBetweenSHAs(path, oldPath, baseSHA, headSHA, dir, ignoreWhitespace)
}

func (g *GitVCS) ReadFileAtSHA(sha, path, dir string) ([]byte, error) {
	return ReadFileAtSHA(sha, path, dir)
}

func (g *GitVCS) HasObject(sha, dir string) bool {
	return HasObject(sha, dir)
}

// The VCS interface uses (path, baseRef, dir) order while the underlying
// fileStatusInRepo uses (path, repoRoot, baseRef) — arguments are reordered here.
func (g *GitVCS) FileStatusInRepo(path, baseRef, repoRoot string) string {
	return fileStatusInRepo(path, repoRoot, baseRef)
}

func (g *GitVCS) HasStagingArea() bool { return true }
