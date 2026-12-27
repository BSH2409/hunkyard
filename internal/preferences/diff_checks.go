package preferences

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

func gitOutput(dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// workingDiffDigest fingerprints uncommitted changes so a turn that changed
// nothing, or that was already reviewed, is not reviewed again.
func workingDiffDigest(dir string) string {
	var state strings.Builder
	state.WriteString(gitOutput(dir, append([]string{"diff", "HEAD"}, plainDiff...)...))
	for _, name := range untrackedFiles(dir) {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil {
			fmt.Fprintf(&state, "\x00%s %d %d", name, info.Size(), info.ModTime().UnixNano())
		}
	}
	return digest(state.String())
}

const untrackedFileLimit = 256 * 1024

func untrackedFiles(dir string) []string {
	names := gitOutput(dir, "ls-files", "--others", "--exclude-standard", "-z")
	return strings.FieldsFunc(names, func(r rune) bool { return r == 0 })
}

// key identifies an added line by file and content, so a line the user had
// already written before the turn is not attributed to the agent.
func (l AddedLine) key() string {
	return digest(l.Path + "\x00" + l.Text)[:16]
}

// plainDiff are the git arguments that keep the diff settings in effect out
// of a patch. localonly sets an empty diff.external, with which git fails on
// any change unless --no-ext-diff is given.
var plainDiff = []string{"-U0", "--no-color", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/"}

var hunkHeader = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// readPatch calls added for each line a -U0 patch adds and other for each
// line outside its hunks.
func readPatch(patch io.Reader, added func(AddedLine), other func(string)) error {
	count := func(text string) int {
		if text == "" {
			return 1
		}
		n, _ := strconv.Atoi(text)
		return n
	}
	path, number, removals, additions := "", 0, 0, 0
	scanner := bufio.NewScanner(patch)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		switch header := hunkHeader.FindStringSubmatch(line); {
		case removals > 0 && strings.HasPrefix(line, "-"):
			removals--
		case additions > 0 && strings.HasPrefix(line, "+"):
			added(AddedLine{Path: path, Number: number, Text: line[1:]})
			number, additions = number+1, additions-1
		case header != nil:
			removals, additions = count(header[1]), count(header[3])
			number, _ = strconv.Atoi(header[2])
		case strings.HasPrefix(line, "+++ "):
			// Git ends a name that has spaces with a tab.
			path = strings.TrimSuffix(strings.TrimPrefix(line, "+++ b/"), "\t")
		default:
			other(line)
		}
	}
	return scanner.Err()
}

// changedFiles is the uncommitted changes of the repository at dir, with each
// file's content.
func changedFiles(dir string) []ChangedFile {
	root := strings.TrimSpace(gitOutput(dir, "rev-parse", "--show-toplevel"))
	var files []ChangedFile
	patch := gitOutput(dir, append([]string{"-c", "core.quotepath=off", "diff", "HEAD"}, plainDiff...)...)
	_ = readPatch(strings.NewReader(patch), func(line AddedLine) {
		if len(files) == 0 || files[len(files)-1].Path != line.Path {
			content, _ := os.ReadFile(filepath.Join(root, line.Path))
			files = append(files, ChangedFile{Path: line.Path, Content: string(content)})
		}
		last := &files[len(files)-1]
		last.Added = append(last.Added, line)
	}, func(string) {})
	// New files the agent has not staged are not in `git diff HEAD`; every
	// line of a small untracked text file counts as added.
	for _, name := range untrackedFiles(dir) {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() || info.Size() > untrackedFileLimit {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		files = append(files, newFile(filepath.ToSlash(name), string(data)))
	}
	return files
}

//nolint:gocyclo // Guard selection, turn baselines, and finding collection share one advisory hook boundary.
func (s *Store) stopHook(input io.Reader, output io.Writer) {
	response := map[string]any{"continue": true}
	defer func() { _ = json.NewEncoder(output).Encode(response) }()
	payload := readHookPayload(input)
	if payload == nil || payload["stop_hook_active"] == true || os.Getenv("LEARN_PREFERENCES_MAINTENANCE") == "1" {
		s.trace.skip()
		return
	}
	defer s.suggestReview(response, payload)
	if reason := s.claimUnseenPublication(textField(payload["session_id"])); reason != "" {
		response["decision"] = "block"
		response["reason"] = reason
		s.announce(response, reviewDelivered, 0, textField(payload["session_id"]), reason)
		return
	}
	cwd, session := textField(payload["cwd"]), textField(payload["session_id"])
	repo, _ := RepositoryKey(cwd)
	s.traceIdentity(session, repo)
	checks := s.diffChecksFor(repo)
	if len(checks) == 0 {
		s.trace.skip()
		return
	}
	state := s.loadSession(session)
	current := workingDiffDigest(cwd)
	if current == state.TurnDiffDigest || current == state.StopBlockedTurn {
		return
	}
	existing := map[string]bool{}
	for _, key := range state.TurnAddedLines {
		existing[key] = true
	}
	changed := changedFiles(cwd)
	for i := range changed {
		changed[i].Added = slices.DeleteFunc(changed[i].Added, func(line AddedLine) bool { return existing[line.key()] })
	}
	var findings []string
	found, failures := s.diffFindings(checks, changed)
	defer func() { noteCheckFailures(response, failures) }()
	for _, finding := range found {
		findings = append(findings, fmt.Sprintf("%s:%d %s (%q)", finding.Path, finding.Line, finding.Message, finding.Directive))
	}
	if len(findings) == 0 {
		return
	}
	_ = s.updateSession(session, func(stored *sessionState) { stored.StopBlockedTurn = current })
	_ = s.recordActivity(ActivityEvent{Kind: activityBlocked, RepoKey: repo, SessionKey: digest(session), Detail: strings.Join(findings, "; ")})
	response["decision"] = "block"
	response["reason"] = "Before finishing, fix these preference violations:\n- " + strings.Join(findings, "\n- ")
	s.announce(response, checksFailed, 0, session, current)
}

// noteCheckFailures tells the user about checks that did not run. The turn
// ends anyway.
func noteCheckFailures(response map[string]any, failures []error) {
	if len(failures) == 0 {
		return
	}
	message := strings.TrimSpace(textField(response["systemMessage"]) + "\nHunkyard skipped a check that does not run: " + errors.Join(failures...).Error())
	response["systemMessage"] = message
}

// claimUnseenPublication returns a stop reason when a review this session owns
// has a published batch the agent has not been told about yet, so feedback
// published mid-turn is never left unread.
func (s *Store) claimUnseenPublication(session string) string {
	notices := s.ownedReviewNotices(session)
	if len(notices) == 0 {
		return ""
	}
	for _, notice := range notices {
		if notice.Pending == 0 || !s.claimBatch(session, notice.BatchID, "") {
			continue
		}
		return fmt.Sprintf("The reviewer published Hunkyard review %s (%s). Run: hunkyard feedback await --session %s --json and process it before finishing.", notice.ReviewID, notice.Disposition, notice.ReviewID)
	}
	return ""
}
