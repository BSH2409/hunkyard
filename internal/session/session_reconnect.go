package session

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/daemon"
)

// startDaemonForReconnect is daemon.StartDaemonInDir in production; tests may replace it.
var startDaemonForReconnect = daemon.StartDaemonInDir

// Test hooks for migrateLegacyOutputReconnect error paths.
var (
	migrateMkdirAll = os.MkdirAll
	migrateRename   = os.Rename
	userHomeDir     = os.UserHomeDir
)

// ReconnectCommand returns the hunkyard CLI command to reconnect to an existing review
// session. Works from any cwd; use for file, git, live, and preview modes.
func ReconnectCommand(sessionKey string) string {
	if sessionKey == "" {
		return "hunkyard"
	}
	return "hunkyard --session " + sessionKey
}

// PlanReconnectCommand returns the CLI command to submit a revised plan and
// start the next review round. Plan content must be piped or passed as a file.
func PlanReconnectCommand(slug string) string {
	if slug == "" {
		return "hunkyard plan"
	}
	return "hunkyard plan --name " + slug
}

// NextRoundCommand returns the command agents should run after addressing feedback.
// It is empty while a plan hook waits: that agent resubmits the plan instead.
func NextRoundCommand(sess *Session) string {
	if sess.PlanHook() != "" {
		return ""
	}
	if sess != nil && sess.Mode == "plan" {
		if slug := filepath.Base(sess.PlanDir); slug != "" && slug != "." {
			return PlanReconnectCommand(slug)
		}
	}
	if sess == nil {
		return "hunkyard"
	}
	return ReconnectCommand(sess.SessionKey)
}

// daemonArgsFromCliArgs rebuilds _serve argv from stored cli_args in a review file.
func daemonArgsFromCliArgs(sessionKey string, cliArgs []string) []string {
	args := []string{"--session-key", sessionKey, "--quiet"}
	if len(cliArgs) == 0 {
		return args
	}
	// _serve takes the live origin and preview file as flags; a positional
	// argument would start a files review of a path named after them.
	if len(cliArgs) >= 2 && cliArgs[0] == "live" {
		return append(args, "--live-origin", cliArgs[1])
	}
	if len(cliArgs) >= 2 && cliArgs[0] == "preview" {
		return append(args, "--preview-file", cliArgs[1])
	}
	switch {
	case strings.HasPrefix(cliArgs[0], "pr:"):
		return append(append(args, "--pr", strings.TrimPrefix(cliArgs[0], "pr:")), cliArgs[1:]...)
	case strings.HasPrefix(cliArgs[0], "range:"):
		return append(append(args, "--range", strings.TrimPrefix(cliArgs[0], "range:")), cliArgs[1:]...)
	}
	return append(args, cliArgs...)
}

// resolveReconnectReviewDir picks the review folder for a dead-daemon reconnect.
// Prefers the stale session registry's review_path (needed for --output reviews).
func resolveReconnectReviewDir(key string, stale daemon.SessionEntry) (string, error) {
	if stale.ReviewPath != "" {
		hunkyardPath := ReviewPathsFor(stale.ReviewPath).Review
		if _, err := os.Stat(hunkyardPath); err != nil {
			if _, paused := ReadPausedMarker(stale.ReviewPath); paused && os.IsNotExist(err) {
				return stale.ReviewPath, nil
			}
			if _, closed := ReadClosedRecord(stale.ReviewPath); closed && os.IsNotExist(err) {
				return stale.ReviewPath, nil
			}
			if os.IsNotExist(err) {
				return "", fmt.Errorf("no review found for session %s at %s", key, stale.ReviewPath)
			}
			return "", fmt.Errorf("stat review for session %s: %w", key, err)
		}
		return stale.ReviewPath, nil
	}
	if dir, paused := PausedReviewDir(key); paused {
		return dir, nil
	}
	return daemon.ReviewDir(key)
}

// daemonArgsForReconnect rebuilds _serve argv including flags not stored in cli_args.
func daemonArgsForReconnect(sessionKey string, cliArgs []string, stale daemon.SessionEntry, reviewDir string) []string {
	args := daemonArgsFromCliArgs(sessionKey, cliArgs)
	args = appendReconnectPathFlags(sessionKey, args, reviewDir)
	args = daemon.AppendCommonDaemonFlags(args, daemon.CommonDaemonFlags{
		Host:                        stale.Host,
		PublicURL:                   stale.PublicURL,
		AllowUnauthenticatedNetwork: config.NeedsUnauthenticatedNetworkAck(stale.Host, stale.PublicURL),
	})
	return args
}

// appendReconnectPathFlags adds --output or --plan-dir/--name when the review
// folder is outside the default ~/.hunkyard/reviews/<key> layout.
func appendReconnectPathFlags(sessionKey string, args []string, reviewDir string) []string {
	defaultDir, err := daemon.ReviewDir(sessionKey)
	if err == nil && filepath.Clean(reviewDir) == filepath.Clean(defaultDir) {
		return args
	}
	if planArgs := planReconnectFlags(reviewDir); planArgs != nil {
		return append(args, planArgs...)
	}
	// Custom data root: {root}/reviews/<key> → --output {root}
	if filepath.Base(reviewDir) == sessionKey && filepath.Base(filepath.Dir(reviewDir)) == "reviews" {
		root := filepath.Dir(filepath.Dir(reviewDir))
		if root != "" && root != "." {
			return append(args, "--output", root)
		}
	}
	if outArgs := migrateLegacyOutputReconnect(sessionKey, reviewDir); outArgs != nil {
		return append(args, outArgs...)
	}
	return args
}

func planReconnectFlags(reviewDir string) []string {
	home, err := userHomeDir()
	if err != nil {
		return nil
	}
	plansRoot := filepath.Join(home, ".hunkyard", "plans")
	parent := filepath.Dir(reviewDir)
	if !strings.HasSuffix(filepath.ToSlash(reviewDir), "/.hunkyard") {
		return nil
	}
	if !strings.HasPrefix(filepath.Clean(parent), filepath.Clean(plansRoot)+string(filepath.Separator)) {
		return nil
	}
	slug := filepath.Base(parent)
	if slug == "" || slug == "." {
		return nil
	}
	return []string{"--plan-dir", parent, "--name", slug}
}

// migrateLegacyOutputReconnect moves {root}/.hunkyard → {root}/reviews/<key> and
// returns --output flags, or nil if this is not a legacy output identity.
func migrateLegacyOutputReconnect(sessionKey, reviewDir string) []string {
	if !strings.HasSuffix(filepath.ToSlash(reviewDir), "/.hunkyard") {
		return nil
	}
	root := filepath.Dir(reviewDir)
	if root == "" || root == "." {
		return nil
	}
	dest := filepath.Join(root, "reviews", sessionKey)
	if _, err := os.Stat(dest); err == nil {
		fmt.Fprintf(os.Stderr, "hunkyard: warning: legacy review at %s ignored; %s already exists\n", reviewDir, dest)
		return []string{"--output", root}
	}
	if err := migrateMkdirAll(filepath.Dir(dest), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "hunkyard: warning: could not migrate legacy review %s: %v\n", reviewDir, err)
		return nil
	}
	if err := migrateRename(reviewDir, dest); err != nil {
		fmt.Fprintf(os.Stderr, "hunkyard: warning: could not migrate legacy review %s → %s: %v\n", reviewDir, dest, err)
		return nil
	}
	fmt.Fprintf(os.Stderr, "hunkyard: migrated legacy review %s → %s\n", reviewDir, dest)
	return []string{"--output", root}
}

// reconnectDir returns the directory the restarted daemon should run in.
// Reviews written before review.json recorded a cwd fall back to ours, which
// is where they could only ever be resumed from anyway.
func reconnectDir(cj HunkyardJSON, stale daemon.SessionEntry) (string, error) {
	dir := cj.CWD
	if dir == "" {
		dir = stale.CWD
	}
	if dir == "" {
		return "", nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("review directory %s is unavailable: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("review directory %s is not a directory", dir)
	}
	return dir, nil
}

// readReconnectReview reads what a restart needs from a review folder. A
// paused or approval-closed review with no comments has no review.json (an
// empty review deletes it), so its paused marker or closed record supplies
// the directory and CLI arguments.
func readReconnectReview(key, revDir string) (HunkyardJSON, error) {
	var cj HunkyardJSON
	data, err := os.ReadFile(ReviewPathsFor(revDir).Review)
	if err != nil && os.IsNotExist(err) && recoverInterruptedMigration(revDir) {
		data, err = os.ReadFile(ReviewPathsFor(revDir).Review)
	}
	if err != nil {
		if os.IsNotExist(err) {
			if marker, paused := ReadPausedMarker(revDir); paused {
				return HunkyardJSON{CWD: marker.CWD, CliArgs: marker.CliArgs}, nil
			}
			if record, closed := ReadClosedRecord(revDir); closed {
				return HunkyardJSON{CWD: record.CWD, CliArgs: record.CliArgs}, nil
			}
			return cj, fmt.Errorf("no review found for session %s", key)
		}
		return cj, fmt.Errorf("reading review for session %s: %w", key, err)
	}
	if err := json.Unmarshal(data, &cj); err != nil {
		return cj, fmt.Errorf("parsing review for session %s: %w", key, err)
	}
	return cj, nil
}

// reconnectDeadSession restarts a daemon for an existing review folder.
func reconnectDeadSession(key string, stale daemon.SessionEntry, quiet bool, overrides ...string) (daemon.SessionEntry, error) {
	revDir, err := resolveReconnectReviewDir(key, stale)
	if err != nil {
		return daemon.SessionEntry{}, err
	}
	cj, err := readReconnectReview(key, revDir)
	if err != nil {
		return daemon.SessionEntry{}, err
	}
	stale, overrides = pausedResumeArgs(revDir, stale, overrides)
	daemonArgs := append(daemonArgsForReconnect(key, cj.CliArgs, stale, revDir), overrides...)
	dir, err := reconnectDir(cj, stale)
	if err != nil {
		return daemon.SessionEntry{}, err
	}
	entry, err := startDaemonForReconnect(key, daemonArgs, dir)
	if err != nil {
		return daemon.SessionEntry{}, err
	}
	if !quiet {
		fmt.Fprintf(os.Stderr, "Restarted hunkyard daemon at %s (session %s, PID %d)\n", entry.BaseURL(), key, entry.PID)
		HintMissingIntegrations()
	}
	return entry, nil
}

// pausedResumeArgs brings a paused review back where it was: on its recorded
// host, and on its recorded port when that is still free, so an open tab
// reconnects by itself. A taken port falls back to a free one (the restart
// prints the new URL); an explicit --port always wins.
func pausedResumeArgs(revDir string, stale daemon.SessionEntry, overrides []string) (daemon.SessionEntry, []string) {
	marker, paused := ReadPausedMarker(revDir)
	if !paused {
		return stale, overrides
	}
	if stale.Host == "" {
		stale.Host = marker.Host
	}
	if slices.Contains(overrides, "--port") {
		return stale, overrides
	}
	port := "0"
	host := marker.Host
	if host == "" {
		host = "127.0.0.1"
	}
	if marker.Port > 0 {
		if ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(marker.Port))); err == nil {
			ln.Close()
			port = strconv.Itoa(marker.Port)
		}
	}
	return stale, append(append([]string(nil), overrides...), "--port", port)
}
