package session

import "fmt"

type CLIReviewConfig struct {
	Port               int
	Host               string
	PortExplicit       bool
	HostExplicit       bool
	Files              []string
	Focus              *Focus
	PlanDir            string
	NoOpen             bool
	OpenCmd            string
	Quiet              bool
	NoIntegrationCheck bool
	VCSOverride        string
	BaseBranch         string
	IgnorePatterns     []string
	SkillsFile         string
	SessionID          string
}

var (
	ResolveServerConfigFn func(args []string) (*CLIReviewConfig, error)
	PreflightCheckFn      func(sc *CLIReviewConfig) string
)

func FocusKeyArgs(sc *CLIReviewConfig) []string {
	if sc == nil {
		return nil
	}
	return ReviewKeyArgs(sc.Focus, sc.Files)
}

// The launching client and the daemon must both derive the key from it, or
// the client looks up a session and owner record the daemon never wrote.
// PR-keyed daemons reuse the same review file across head changes. DiffScope
// is not part of the key, so the picker can toggle scopes within one session.
func ReviewKeyArgs(focus *Focus, files []string) []string {
	if focus == nil || focus.Kind != FocusRange {
		return files
	}
	if focus.ChangeNumber > 0 {
		return []string{PRFocusKey(focus.ChangeNumber, focus.RemoteBaseProject, focus.RemoteHost)}
	}
	if focus.RangeMode == "merge_base" {
		return []string{fmt.Sprintf("range:%s...%s", focus.RequestedBaseSHA, focus.HeadSHA)}
	}
	return []string{fmt.Sprintf("range:%s..%s", focus.BaseSHA, focus.HeadSHA)}
}
