package vcs

import "context"

type VCS interface {
	Name() string
	RepoRoot() (string, error)
	CurrentBranch() string
	DefaultBranch() string
	SetDefaultBranchOverride(branch string)
	GetDefaultBranchOverride() string
	MergeBase(ref string) (string, error)
	MergeBaseOf(a, b, dir string) (string, error)
	DefaultBaseRef() string
	WorkingTreeChangesAgainstHEAD(dir string) ([]FileChange, error)
	ChangedFilesFromBaseInDir(baseRef, dir string) ([]FileChange, error)
	ChangedFilesScoped(scope, baseRef string) ([]FileChange, error)
	ChangedFilesForCommit(sha, dir string) ([]FileChange, error)
	FileDiffUnified(path, baseRef, dir string, ignoreWhitespace bool) ([]DiffHunk, error)
	FileDiffUnifiedCtx(ctx context.Context, path, baseRef, dir string, ignoreWhitespace bool) ([]DiffHunk, error)
	FileDiffScoped(path, scope, baseRef, dir string, ignoreWhitespace bool) ([]DiffHunk, error)
	FileDiffForCommit(path, sha, dir string, ignoreWhitespace bool) ([]DiffHunk, error)
	CommitLog(baseRef, headRef, dir string) ([]CommitInfo, error)
	WorkingTreeFingerprint() string
	ListRepoFiles(dir string) ([]string, error)
	RemoteBranches(dir string) ([]string, error)
	DiffNumstat(baseRef, dir string) (map[string]NumstatEntry, error)
	DiffNumstatBetweenSHAs(baseSHA, headSHA, dir string) (map[string]NumstatEntry, error)
	FileContentAtRef(path, ref, dir string) (string, error)
	ChangedFilesBetweenSHAs(baseSHA, headSHA, dir string) ([]FileChange, error)
	FileDiffBetweenSHAs(path, oldPath, baseSHA, headSHA, dir string, ignoreWhitespace bool) ([]DiffHunk, error)
	ReadFileAtSHA(sha, path, dir string) ([]byte, error)
	HasObject(sha, dir string) bool
	FileStatusInRepo(path, baseRef, dir string) string
	HasStagingArea() bool
}

type InitialChangeSnapshotter interface {
	InitialChangesAndScopes(baseRef, dir string) (changes []FileChange, scopes []string, ok bool, err error)
}

func DetectVCS(vcsOverride string) VCS {
	if (vcsOverride == "" || vcsOverride == "git") && IsGitRepo() {
		return &GitVCS{}
	}
	return nil
}
