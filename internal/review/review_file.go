package review

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/localonly"
	"github.com/BSH2409/hunkyard/internal/reviewpath"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

var errReviewFileNotFoundForBranch = errors.New("no review file found for branch")

var errReviewFileAmbiguousForBranch = errors.New("multiple review files match branch")

func ResolveReviewPath(outputDir string) (string, error) {
	return ResolveReviewPathWithArgs(outputDir, nil)
}

func resolveCommandReviewPathWithArgs(explicitOutput, configuredOutput string, fileArgs []string) (string, error) {
	cwd, err := daemon.ResolvedCWD()
	if err != nil {
		return "", err
	}
	if explicitOutput != "" {
		return identityUnderDataRoot(explicitOutput, fileArgs)
	}
	path, err := ResolveReviewPathFromDaemon(cwd)
	if err != nil {
		return "", err
	}
	if path != "" {
		return path, nil
	}
	if configuredOutput != "" {
		return identityUnderDataRoot(configuredOutput, fileArgs)
	}
	return ResolveReviewPathWithArgs("", fileArgs)
}

func ResolveCommandReviewPathWithSession(sessionID, explicitOutput, configuredOutput string) (string, error) {
	return resolveCommandReviewPathWithSession(sessionID, explicitOutput, configuredOutput, nil)
}

func resolveCommandReviewPathWithSession(sessionID, explicitOutput, configuredOutput string, fileArgs []string) (string, error) {
	if sessionID != "" {
		if explicitOutput != "" {
			return "", fmt.Errorf("--session cannot be used with --output")
		}
		return ResolveSessionReviewPath(sessionID)
	}
	return resolveCommandReviewPathWithArgs(explicitOutput, configuredOutput, fileArgs)
}

func ResolveSessionReviewPath(sessionID string) (string, error) {
	if !daemon.ValidSessionKey(sessionID) {
		return "", daemon.InvalidSessionIDError(sessionID)
	}
	if localonly.Enabled() {
		if _, err := daemon.LoadSessionOwner(sessionID); err != nil {
			return "", err
		}
	}
	entry, alive := daemon.FindAliveSession(sessionID)
	if !alive {
		return "", fmt.Errorf("no active review session %s", sessionID)
	}
	if entry.ReviewPath == "" {
		return "", fmt.Errorf("active review session %s has no review path", sessionID)
	}
	return entry.ReviewPath, nil
}

func ResolveReviewPathWithArgs(outputDir string, fileArgs []string) (string, error) {
	if outputDir != "" {
		return identityUnderDataRoot(outputDir, fileArgs)
	}

	cwd, err := daemon.ResolvedCWD()
	if err != nil {
		return "", err
	}

	path, err := ResolveReviewPathFromDaemon(cwd)
	if err != nil {
		return "", err
	}
	if path != "" {
		return path, nil
	}

	key := sessionKeyForArgs(cwd, fileArgs)
	return daemon.ReviewDir(key)
}

// When a daemon is alive for this cwd, its session key wins — file/live/PR/range
// reviews key differently from plain git mode, and re-deriving from local
// context would fork a sibling review under the same data root.
func identityUnderDataRoot(dataRoot string, fileArgs []string) (string, error) {
	cwd, err := daemon.ResolvedCWD()
	if err != nil {
		return "", err
	}
	key, err := sessionKeyFromDaemon(cwd)
	if err != nil {
		return "", err
	}
	if key != "" {
		return reviewpath.Identity(dataRoot, key)
	}
	return reviewpath.Identity(dataRoot, sessionKeyForArgs(cwd, fileArgs))
}

func sessionKeyFromDaemon(cwd string) (string, error) {
	path, err := ResolveReviewPathFromDaemon(cwd)
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}
	base := filepath.Base(path)
	if base == ".hunkyard" {
		return "", nil // plan-mode identity is not a session key
	}
	if daemon.ValidSessionKey(base) {
		return base, nil
	}
	return "", nil
}

func sessionKeyForArgs(cwd string, fileArgs []string) string {
	if len(fileArgs) > 0 {
		return daemon.SessionKey(cwd, "", fileArgs)
	}
	branch := ""
	if vc := vcs.DetectVCS(""); vc != nil {
		branch = vc.CurrentBranch()
	}
	return daemon.SessionKey(cwd, branch, nil)
}

func AmbiguousSessionsError(keys []string) error {
	return fmt.Errorf("multiple active review sessions match this directory and branch (%s); choose one with --session <id> (run `hunkyard status` to list them)", strings.Join(keys, ", "))
}

// A sole cwd (or repo-root) session is accepted regardless of
// branch — important on detached HEAD where CurrentBranch() is "HEAD" but the
// session still records the real branch name. When multiple sessions exist and
// none match the current branch, all unfiltered candidates are returned so the
// caller can surface ambiguity rather than silently falling through.
func MatchingLiveSessions(cwd, branch string, backend vcs.VCS) ([]daemon.SessionEntry, []string, error) {
	sessions, keys, err := daemon.ListSessionsForCWDWithKeys(cwd)
	if err != nil {
		return nil, nil, err
	}
	sessions, keys = narrowMatchingSessions(sessions, keys, branch)
	if len(sessions) > 0 || backend == nil {
		return sessions, keys, nil
	}
	repoRoot, rootErr := backend.RepoRoot()
	if rootErr != nil {
		// Soft-fail like `hunkyard status`: missing repo root is "no repo sessions".
		return nil, nil, nil //nolint:nilerr // intentional soft-fail
	}
	if repoRoot == "" || repoRoot == cwd {
		return nil, nil, nil
	}
	sessions, keys = daemon.ListSessionsForRepoRoot(repoRoot)
	sessions, keys = narrowMatchingSessions(sessions, keys, branch)
	return sessions, keys, nil
}

func narrowMatchingSessions(sessions []daemon.SessionEntry, keys []string, branch string) ([]daemon.SessionEntry, []string) {
	if len(sessions) <= 1 {
		return sessions, keys
	}
	matched, matchedKeys := daemon.SessionsForBranch(sessions, keys, branch)
	if len(matched) == 0 {
		return sessions, keys
	}
	return matched, matchedKeys
}

func ResolveReviewPathFromDaemon(cwd string) (string, error) {
	branch := ""
	backend := vcs.DetectVCS("")
	if backend != nil {
		branch = backend.CurrentBranch()
	}
	sessions, keys, err := MatchingLiveSessions(cwd, branch, backend)
	if err != nil {
		return "", err
	}
	return ResolveReviewPathFromSessions(sessions, keys)
}

func ResolveReviewPathFromSessions(sessions []daemon.SessionEntry, keys []string) (string, error) {
	if len(sessions) > 1 {
		return "", AmbiguousSessionsError(keys)
	}
	if len(sessions) == 1 && sessions[0].ReviewPath != "" {
		return sessions[0].ReviewPath, nil
	}
	return "", nil
}

type reviewPaths = session.ReviewPaths

var ReviewPathsFor = session.ReviewPathsFor

func LoadHunkyardJSON(hunkyardPath string) (HunkyardJSON, error) {
	var cj HunkyardJSON

	// MIGRATION-REMOVAL: trigger v3->v4 folder migration on read.
	if err := session.EnsureReviewFolder(hunkyardPath); err != nil {
		return cj, fmt.Errorf("review folder migration: %w", err)
	}

	reviewPath := ReviewPathsFor(hunkyardPath).Review
	if data, err := session.ReadFileShared(reviewPath); err == nil {
		if err := json.Unmarshal(data, &cj); err != nil {
			return cj, fmt.Errorf("invalid existing review file: %w", err)
		}
	} else if os.IsNotExist(err) {
		branch := vcs.CurrentBranch()
		cfg := config.LoadConfig(filepath.Dir(hunkyardPath))
		base := cfg.BaseBranch
		if base == "" {
			base = vcs.DefaultBaseRef()
		}
		baseRef, _ := vcs.MergeBase(base)
		// Record the directory so `hunkyard resume` can restart this review's
		// daemon here. Headless `hunkyard comment` often creates the review file
		// before any daemon runs, and this is the same cwd the review's
		// identity was derived from.
		cwd, _ := daemon.ResolvedCWD()
		root, _ := vcs.RepoRoot()
		cj = HunkyardJSON{
			Branch:      branch,
			BaseRef:     baseRef,
			ReviewRound: 1,
			CWD:         cwd,
			Root:        root,
			Files:       make(map[string]session.HunkyardJSONFile),
		}
	} else {
		return cj, fmt.Errorf("reading review file: %w", err)
	}
	return cj, nil
}

func SaveHunkyardJSON(hunkyardPath string, cj HunkyardJSON) error {
	return session.SaveHunkyardJSON(hunkyardPath, cj)
}

func clearReviewFolder(identity string) error {
	if err := os.RemoveAll(identity); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func walkReviewIdentities(visit func(identity string, data []byte) error) error {
	dir, err := daemon.ReviewsDir()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, de := range entries {
		name := de.Name()
		if de.IsDir() {
			folder := filepath.Join(dir, name)
			data, readErr := session.ReadFileShared(filepath.Join(folder, "review.json"))
			if readErr != nil {
				if !os.IsNotExist(readErr) {
					fmt.Fprintf(os.Stderr, "hunkyard: warning: could not read %s/review.json: %v\n", folder, readErr)
				}
				continue
			}
			if err := visit(folder, data); err != nil {
				return err
			}
			continue
		}
		// MIGRATION-REMOVAL: legacy v3 flat-file scan.
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		path := filepath.Join(dir, name)
		data, readErr := session.ReadFileShared(path)
		if readErr != nil {
			continue
		}
		if err := visit(path, data); err != nil {
			return err
		}
	}
	return nil
}

func findReviewFileByCommentID(commentID string, excludePath string) (string, error) {
	var matchPath string
	walkErr := walkReviewIdentities(func(identity string, data []byte) error {
		if identity == excludePath {
			return nil
		}
		if !bytes.Contains(data, []byte(commentID)) {
			return nil
		}
		var cj HunkyardJSON
		if err := json.Unmarshal(data, &cj); err != nil {
			// Malformed review file; warn and skip so a single corrupt
			// file doesn't abort the scan or silently hide regressions.
			fmt.Fprintf(os.Stderr, "hunkyard: warning: malformed review JSON at %s: %v\n", identity, err)
			return nil //nolint:nilerr // intentional skip on parse failure
		}
		if !cjContainsCommentID(&cj, commentID) {
			return nil
		}
		if matchPath != "" {
			return fmt.Errorf("comment %q found in multiple review files", commentID)
		}
		matchPath = identity
		return nil
	})
	if walkErr != nil {
		return "", walkErr
	}
	if matchPath == "" {
		return "", fmt.Errorf("comment %q not found in any review file", commentID)
	}
	return matchPath, nil
}

// Matching is purely on the "branch" field, so two repos
// with reviews on the same branch name could theoretically collide. In
// practice the caller has already constrained the PR number to cwd's repo
// via `gh pr view` (which uses the cwd's git remote), so a single-match
// across all reviews is the right one.
func findReviewFileByBranch(branch, excludePath string) (string, error) {
	if branch == "" {
		return "", fmt.Errorf("branch is required")
	}
	var matchPath string
	walkErr := walkReviewIdentities(func(identity string, data []byte) error {
		if identity == excludePath {
			return nil
		}
		var cj HunkyardJSON
		if err := json.Unmarshal(data, &cj); err != nil {
			fmt.Fprintf(os.Stderr, "hunkyard: warning: malformed review JSON at %s: %v\n", identity, err)
			return nil //nolint:nilerr // intentional skip on parse failure
		}
		if cj.Branch != branch {
			return nil
		}
		if matchPath != "" {
			return fmt.Errorf("%w: %q", errReviewFileAmbiguousForBranch, branch)
		}
		matchPath = identity
		return nil
	})
	if walkErr != nil {
		return "", walkErr
	}
	if matchPath == "" {
		return "", fmt.Errorf("%w: %q", errReviewFileNotFoundForBranch, branch)
	}
	return matchPath, nil
}

func cjContainsCommentID(cj *HunkyardJSON, id string) bool {
	for _, c := range cj.ReviewComments {
		if c.ID == id {
			return true
		}
	}
	for _, cf := range cj.Files {
		for _, c := range cf.Comments {
			if c.ID == id {
				return true
			}
		}
	}
	return false
}
