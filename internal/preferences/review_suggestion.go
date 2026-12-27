package preferences

import (
	"cmp"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// The agent does not see the line, and nothing opens by itself.

const (
	suggestionMinLines    = 100
	suggestionAgainLines  = 1000
	suggestionAgainAfter  = 24 * time.Hour
	suggestionLimit       = 2
	suggestionLogKeptFor  = 30 * 24 * time.Hour
	reviewSuggestionsShow = "show"
)

var (
	sendsCommits      = regexp.MustCompile(`\bpush\b|\bpr\s+create\b`)
	interfaceFile     = regexp.MustCompile(`\.(?:html?|css|s[ac]ss|less|vue|svelte|astro|[jt]sx|erb|haml|slim|hbs|ejs)$`)
	interfaceScript   = regexp.MustCompile(`(?:^|/)(?:web|frontend|client|components|javascript|views|pages)/(?:.*/)?[^/]+\.[mc]?[jt]s$`)
	testOrBundledFile = regexp.MustCompile(`(?:^|/)(?:tests?|specs?|__tests__|fixtures|vendor|node_modules)/|[._](?:test|spec|min)\.[^/]+$`)
)

type branchReading struct {
	OpenedLines    map[string]int `json:"opened_lines,omitempty"`
	Suggested      int            `json:"suggested,omitempty"`
	SuggestedAt    string         `json:"suggested_at,omitempty"`
	SuggestedLines int            `json:"suggested_lines,omitempty"`
	UpdatedAt      string         `json:"updated_at"`
}

var reviewIsOpen = func(root string) bool { return false }

func SetReviewIsOpen(isOpen func(root string) bool) { reviewIsOpen = isOpen }

func ReviewSuggestionsOn() bool { return reviewSuggestionMode() != "" }

func reviewSuggestionMode() string {
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	return global.ReviewSuggestions
}

func isInterfaceFile(name string) bool {
	return (interfaceFile.MatchString(name) || interfaceScript.MatchString(name)) && !testOrBundledFile.MatchString(name)
}

func (s *Store) notePushedBranch(event string, payload map[string]any, command string) {
	session := textField(payload["session_id"])
	if session == "" || !sendsCommits.MatchString(command) || !ReviewSuggestionsOn() ||
		toolOutcome(s.hostKind, event, textField(payload["tool_name"]), payload) == "failed" {
		return
	}
	// Codex sends a shell call's output as text, Claude Code as a record.
	response := record(payload["tool_response"])
	output := textField(payload["tool_response"]) + textField(response["stdout"]) + textField(response["stderr"])
	pushed, found := lastPush(command, textField(payload["cwd"]), output)
	if !found {
		return
	}
	_ = s.updateSession(session, func(state *sessionState) { state.PushedBranch = &pushed })
}

func (s *Store) suggestReview(response, payload map[string]any) {
	session := textField(payload["session_id"])
	tasks, _ := payload["background_tasks"].([]any)
	if session == "" || response["decision"] != nil || len(tasks) > 0 {
		return
	}
	state := s.loadSession(session)
	mode := reviewSuggestionMode()
	if state.PushedBranch == nil || mode == "" {
		return
	}
	pushed := *state.PushedBranch
	if reviewIsOpen(workingTreeRoot(pushed.Folder)) {
		return
	}
	repo, _ := RepositoryKey(pushed.Folder)
	changed := linesChanged(pushed.Base, pushed.Commit, pushed.Folder)
	var unopened unopenedChange
	suggested := false
	if s.updateBranchReading(repo, pushed.Branch, func(reading *branchReading) {
		unopened = reading.unopened(changed)
		if state.ReviewSuggestions >= suggestionLimit || !reading.allowsSuggestion(unopened.lines, s.config.Clock()) {
			return
		}
		suggested = true
		reading.Suggested++
		reading.SuggestedAt = s.config.Clock().UTC().Format(time.RFC3339)
		reading.SuggestedLines = unopened.lines
	}) != nil {
		return
	}
	_ = s.updateSession(session, func(stored *sessionState) {
		if stored.PushedBranch != nil && *stored.PushedBranch == pushed {
			stored.PushedBranch = nil
		}
		if suggested {
			stored.ReviewSuggestions++
		}
	})
	if !suggested {
		return
	}
	telemetry.Record("review_suggestion", map[string]any{
		"shown": mode == reviewSuggestionsShow, "changed_lines": unopened.lines, "changed_files": unopened.files, "interface_files": unopened.interfaceFiles,
	})
	if mode == reviewSuggestionsShow {
		response["systemMessage"] = unopened.suggestion(s.hostKind, pushed.Range)
	}
}

type unopenedChange struct{ lines, files, interfaceFiles int }

func (reading branchReading) unopened(changed map[string]int) unopenedChange {
	var rest unopenedChange
	for name, lines := range changed {
		grown := lines - reading.OpenedLines[name]
		if grown <= 0 {
			continue
		}
		rest.lines += grown
		rest.files++
		if isInterfaceFile(name) {
			rest.interfaceFiles++
		}
	}
	return rest
}

func (reading branchReading) allowsSuggestion(lines int, now time.Time) bool {
	if reading.Suggested == 0 {
		return lines >= suggestionMinLines
	}
	last, err := time.Parse(time.RFC3339, reading.SuggestedAt)
	return err == nil && reading.Suggested < suggestionLimit && now.Sub(last) >= suggestionAgainAfter && lines >= reading.SuggestedLines+suggestionAgainLines
}

func (rest unopenedChange) suggestion(host, commits string) string {
	command := "/hunkyard"
	if host == "codex" {
		command = "$hunkyard"
	}
	plural := func(count int, noun string) string {
		if count == 1 {
			return "1 " + noun
		}
		return fmt.Sprintf("%d %ss", count, noun)
	}
	line := fmt.Sprintf("You haven't opened %d changed lines in %s of this push in Hunkyard. To read them yourself, type %s %s", rest.lines, plural(rest.files, "file"), command, commits)
	if rest.interfaceFiles > 0 {
		line += fmt.Sprintf("\nThe push changes %s. To comment on the running app instead, type %s live and its address", plural(rest.interfaceFiles, "UI file"), command)
	}
	return line
}

func linesChanged(base, commit, dir string) map[string]int {
	changed := map[string]int{}
	fields := strings.Split(gitOutput(dir, "diff", "--numstat", "-z", "-M", base, commit), "\x00")
	for i := 0; i < len(fields); i++ {
		counts := strings.SplitN(fields[i], "\t", 3)
		if len(counts) != 3 {
			continue
		}
		name := counts[2]
		// A rename leaves the name empty and gives the old and new one next.
		if name == "" && i+2 < len(fields) {
			name = fields[i+2]
			i += 2
		}
		added, _ := strconv.Atoi(counts[0])
		removed, _ := strconv.Atoi(counts[1])
		if (languageOf(name) != "" || isInterfaceFile(name)) && !strings.Contains(path.Base(name), ".min.") {
			changed[name] = added + removed
		}
	}
	return changed
}

func (s *Store) NoteOpenedReview(repo, branch string, linesByFile map[string]int) error {
	return s.updateBranchReading(repo, branch, func(reading *branchReading) {
		if reading.OpenedLines == nil {
			reading.OpenedLines = map[string]int{}
		}
		for name, lines := range linesByFile {
			reading.OpenedLines[name] = max(reading.OpenedLines[name], lines)
		}
		reading.Suggested, reading.SuggestedAt, reading.SuggestedLines = 0, "", 0
	})
}

func (s *Store) updateBranchReading(repo, branch string, update func(*branchReading)) error {
	name := s.dataPath("review-suggestions", "branches.json")
	return withFileLock(name+".lock", false, func() error {
		readings := map[string]branchReading{}
		if data, err := regularFile(name); err == nil {
			_ = json.Unmarshal(data, &readings)
		}
		now := s.config.Clock().UTC()
		oldest := now.Add(-suggestionLogKeptFor).Format(time.RFC3339)
		for key, reading := range readings {
			if reading.UpdatedAt < oldest {
				delete(readings, key)
			}
		}
		key := digest(repo + "\x00" + branch)
		reading := readings[key]
		update(&reading)
		reading.UpdatedAt = now.Format(time.RFC3339)
		readings[key] = reading
		encoded, err := json.Marshal(readings)
		if err != nil {
			return err
		}
		return atomicReplace(name, encoded)
	})
}

func ReviewedBranch(root, commitRange, checkedOut string) string {
	head := commitRange[strings.LastIndex(commitRange, "..")+1:]
	head = strings.TrimPrefix(head, ".")
	if commitRange == "" || head == "" || head == "HEAD" {
		return checkedOut
	}
	return cmp.Or(strings.TrimSpace(gitOutput(root, "rev-parse", "--abbrev-ref", "--verify", "--quiet", head)), checkedOut)
}
