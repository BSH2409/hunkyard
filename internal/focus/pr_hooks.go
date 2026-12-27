package focus

import "github.com/BSH2409/hunkyard/internal/vcs"

type ChangeResolveInfo struct {
	URL               string
	Number            int
	Title             string
	BaseRefOid        string
	HeadRefOid        string
	BaseRefName       string
	HeadRefName       string
	HeadRepoURL       string
	BaseRepoProject   string
	HeadRepoProject   string
	HeadRepoHost      string
	IsCrossRepository bool
}

var (
	// The raw CLI value is passed through so URL-derived owner/repo survives.
	FetchPRHook     func(spec string) (ChangeResolveInfo, error)
	IsStackedPRHook func(info ChangeResolveInfo, v vcs.VCS) bool
)

// PR resolution is wired from cmd/hunkyard to break focus↔github cycles.
func SetPRResolveHooks(
	fetch func(spec string) (ChangeResolveInfo, error),
	stacked func(info ChangeResolveInfo, v vcs.VCS) bool,
) {
	FetchPRHook = fetch
	IsStackedPRHook = stacked
}
