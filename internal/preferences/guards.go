package preferences

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

var guardKinds = []string{"staged_paths", "no_coauthor_trailer", "commit_message_format", "no_unrequested_commit", "diff_check"}

// guard ties one of the user's rules to a check at action time.
type guard struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	RuleID   string   `json:"rule_id"`
	Patterns []string `json:"patterns"`
	Match    []string `json:"match,omitempty"`
	NotMatch []string `json:"not_match,omitempty"`
}

type guardFile struct {
	SchemaVersion int     `json:"schema_version"`
	Guards        []guard `json:"guards"`
}

type override struct {
	RuleID    string `json:"rule_id"`
	ExpiresAt string `json:"expires_at"`
}

const overrideLifetime = 30 * time.Minute

var coauthorTrailer = regexp.MustCompile(`(?i)co-authored-by:`)

func (s *Store) loadGuards() []guard {
	var file guardFile
	data, err := regularFile(s.dataPath("guards.json"))
	if err != nil || json.Unmarshal(data, &file) != nil {
		return nil
	}
	return file.Guards
}

func (s *Store) writeGuards(guards []guard) error {
	if err := ensureDirectory(s.dataPath()); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(guardFile{SchemaVersion: schemaVersion, Guards: guards}, "", "  ")
	if err != nil {
		return err
	}
	return atomicReplace(s.dataPath("guards.json"), append(encoded, '\n'))
}

func (s *Store) addGuard(kind, ruleID string, patterns, match, notMatch []string) (guard, error) {
	if !slices.Contains(guardKinds, kind) {
		return guard{}, fmt.Errorf("unknown guard kind")
	}
	if s.loadActiveRule(ruleID) == nil {
		return guard{}, fmt.Errorf("guards must reference an active rule")
	}
	if (kind == "staged_paths" || kind == "commit_message_format" || kind == "diff_check") && len(patterns) == 0 {
		return guard{}, fmt.Errorf("%s needs at least one pattern", kind)
	}
	if kind == "commit_message_format" {
		if _, err := regexp.Compile(patterns[0]); err != nil {
			return guard{}, err
		}
	}
	if kind == "diff_check" && diffChecks[patterns[0]] == nil {
		return guard{}, fmt.Errorf("unknown diff check")
	}
	candidate := guard{Kind: kind, RuleID: ruleID, Patterns: patterns, Match: match, NotMatch: notMatch}
	if failure := exampleFailure(candidate); failure != "" {
		return guard{}, fmt.Errorf("%s", failure)
	}
	var added guard
	err := withFileLock(s.dataPath("guards.json")+".lock", false, func() error {
		added = candidate
		added.ID = "g_" + digest(kind + "\x00" + ruleID + "\x00" + strings.Join(patterns, "\x00"))[:12]
		guards := slices.DeleteFunc(s.loadGuards(), func(g guard) bool { return g.ID == added.ID })
		return s.writeGuards(append(guards, added))
	})
	return added, err
}

func (s *Store) removeGuard(id string) error {
	return withFileLock(s.dataPath("guards.json")+".lock", false, func() error {
		guards := s.loadGuards()
		kept := slices.DeleteFunc(slices.Clone(guards), func(g guard) bool { return g.ID == id })
		if len(kept) == len(guards) {
			return fmt.Errorf("unknown guard")
		}
		return s.writeGuards(kept)
	})
}

func (s *Store) loadActiveRule(id string) rule {
	current, err := s.loadCurrent()
	if err != nil {
		return nil
	}
	return current.findActiveRule(id)
}

func (current *generation) findActiveRule(id string) rule {
	if current == nil {
		return nil
	}
	for _, r := range current.Rules.rules {
		if r["id"] == id && (r["status"] == "active" || r["status"] == "core") {
			return r
		}
	}
	return nil
}

// allowOnce lets the next action blocked by ruleID through. Only the user
// runs it: the PreToolUse guard refuses agent tool calls that invoke it.
func (s *Store) allowOnce(ruleID string) (map[string]any, error) {
	if s.loadActiveRule(ruleID) == nil {
		return nil, fmt.Errorf("unknown or inactive rule")
	}
	expires := s.config.Clock().Add(overrideLifetime).UTC().Format(time.RFC3339)
	err := withFileLock(s.dataPath("overrides.json")+".lock", false, func() error {
		overrides := append(s.loadOverrides(), override{RuleID: ruleID, ExpiresAt: expires})
		return s.writeOverrides(overrides)
	})
	return map[string]any{"status": "success", "rule_id": ruleID, "expires_at": expires}, err
}

func (s *Store) loadOverrides() []override {
	var overrides []override
	data, err := regularFile(s.dataPath("overrides.json"))
	if err != nil || json.Unmarshal(data, &overrides) != nil {
		return nil
	}
	return overrides
}

func (s *Store) writeOverrides(overrides []override) error {
	encoded, err := json.Marshal(overrides)
	if err != nil {
		return err
	}
	return atomicReplace(s.dataPath("overrides.json"), append(encoded, '\n'))
}

func gitLines(dir string, args ...string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return nil
	}
	return strings.Fields(string(out))
}

// pathsStagedByCommand lists the new and modified files a `git add` earlier in
// the same shell command will stage: the index is read before the command
// runs, so `git add . && git commit` would otherwise pass unchecked.
func pathsStagedByCommand(command, dir string) []string {
	var paths []string
	for _, run := range readShellCommands(command) {
		segmentDir, rest, ok := gitSubcommand(run.words, resolveDir(dir, run.dir))
		if !ok || rest[0] != "add" {
			continue
		}
		var specs []string
		for _, arg := range rest[1:] {
			switch {
			case arg == "-A" || arg == "--all" || arg == "-u" || arg == "--update":
				specs = append(specs, ".")
			case strings.HasPrefix(arg, "-") || strings.Contains(arg, unresolvedText):
			default:
				specs = append(specs, arg)
			}
		}
		if len(specs) == 0 {
			continue
		}
		paths = append(paths, gitLines(segmentDir, append([]string{"ls-files", "--full-name", "--others", "--modified", "--exclude-standard", "--"}, specs...)...)...)
	}
	return paths
}

// gitSubcommand splits a `git [-C dir] [-c k=v] <subcommand> ...` command into
// the directory it runs in and the words from the subcommand on. A directory
// only the shell can tell is left out.
func gitSubcommand(words []string, dir string) (segmentDir string, rest []string, ok bool) {
	if len(words) < 2 || path.Base(words[0]) != "git" {
		return "", nil, false
	}
	segmentDir = dir
	i := 1
	for i < len(words) && strings.HasPrefix(words[i], "-") {
		if (words[i] == "-C" || words[i] == "-c") && i+1 < len(words) {
			if words[i] == "-C" && !strings.Contains(words[i+1], unresolvedText) {
				segmentDir = resolveDir(segmentDir, words[i+1])
			}
			i++
		}
		i++
	}
	if i >= len(words) {
		return "", nil, false
	}
	return segmentDir, words[i:], true
}

// guardFinding explains why a guard blocks an action, or "" when it passes.
//
//nolint:gocyclo // One case per guard kind keeps each check beside its message.
func guardFinding(g guard, action gitAction, command, cwd, dir string, state sessionState) string {
	switch g.Kind {
	case "staged_paths":
		if action.Verb != "commit" {
			return ""
		}
		paths := gitLines(dir, "diff", "--cached", "--name-only")
		if action.All {
			paths = append(paths, gitLines(dir, "diff", "--name-only")...)
		}
		// Relative git -C paths in the command resolve against the shell's
		// directory, not the one the commit itself was already resolved to.
		shellDir := cwd
		if shellDir == "" {
			shellDir = dir
		}
		paths = append(paths, pathsStagedByCommand(command, shellDir)...)
		for _, name := range paths {
			for _, pattern := range g.Patterns {
				if matchGuardPattern(pattern, name) {
					return fmt.Sprintf("the commit includes %s. Unstage it (git restore --staged %s) and commit only the code", name, name)
				}
			}
		}
	case "no_coauthor_trailer":
		if action.Verb == "commit" && (coauthorTrailer.MatchString(action.Message) || coauthorTrailer.MatchString(command)) {
			return "the commit message has a Co-authored-by trailer. Remove the trailer"
		}
	case "commit_message_format":
		if action.Verb == "commit" && action.Message != "" && len(g.Patterns) > 0 {
			if pattern, err := regexp.Compile(g.Patterns[0]); err == nil && !pattern.MatchString(action.Message) {
				return fmt.Sprintf("the commit message does not match %s. Rewrite the message in that format", g.Patterns[0])
			}
		}
	case "no_unrequested_commit":
		if !state.CommitRequested {
			return fmt.Sprintf("the user has not asked for a %s in this session. Leave the changes uncommitted and ask the user", action.Verb)
		}
	}
	return ""
}

func shellCommandText(value any) string {
	switch command := value.(type) {
	case string:
		return command
	case []any:
		parts := stringValues(command)
		if len(parts) > 0 && shellInterpreters[filepath.Base(parts[0])] {
			for i := 1; i+1 < len(parts); i++ {
				if strings.HasPrefix(parts[i], "-") && strings.HasSuffix(parts[i], "c") {
					return parts[i+1]
				}
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

func (s *Store) preToolUseHook(input io.Reader, output io.Writer) {
	response := map[string]any{"continue": true}
	defer func() { _ = json.NewEncoder(output).Encode(response) }()
	deny := func(reason string) {
		response["hookSpecificOutput"] = map[string]any{"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason}
		response["systemMessage"] = s.announce(commandBlocked, 0, reason)
	}
	payload := readHookPayload(input)
	if payload == nil || os.Getenv("LEARN_PREFERENCES_MAINTENANCE") == "1" {
		s.trace.skip()
		return
	}
	s.traceIdentity(textField(payload["session_id"]), "")
	if editTools[textField(payload["tool_name"])] {
		output, announcement := s.injectEditRules(payload)
		if output != nil {
			response["hookSpecificOutput"] = output
		}
		if announcement != "" {
			response["systemMessage"] = announcement
		}
		s.forgetDiffRead(payload)
		return
	}
	command := shellCommandText(record(payload["tool_input"])["command"])
	if command == "" {
		s.trace.skip()
		return
	}
	if runsPreferenceOverride(command) {
		deny("Only the user can grant preference overrides. Ask them to run: ! hunkyard preferences allow <rule-id> --once")
		return
	}
	if verdict := s.guardCommand(payload, command); verdict.blocked {
		deny(verdict.message())
		return
	}
	s.recordMissingSteps(payload, command)
}

// guardCommand checks the git commits and pushes in a command.
func (s *Store) guardCommand(payload map[string]any, command string) guardVerdict {
	actions := gitActions(command)
	if len(actions) == 0 {
		s.trace.skip()
		return guardVerdict{}
	}
	if info, err := os.Lstat(s.dataPath()); err != nil || !info.IsDir() {
		s.trace.skip()
		return guardVerdict{}
	}
	guards := s.loadGuards()
	if len(guards) == 0 {
		s.trace.skip()
		return guardVerdict{}
	}
	session := textField(payload["session_id"])
	return s.evaluateCommand(guards, actions, command, textField(payload["cwd"]), s.loadSession(session), session, true)
}

type guardVerdict struct {
	blocked                  bool
	ruleID, guardID, finding string
	directive, repo          string
}

func (v guardVerdict) message() string {
	return fmt.Sprintf("Blocked by your preference %q (%s): %s. If the user wants this anyway, ask them to run: ! hunkyard preferences allow %s --once", v.directive, v.ruleID, v.finding, v.ruleID)
}

// evaluateCommand applies in-scope guards to every git action of a command. With apply set
// it consumes overrides and writes activity; without it (preferences check)
// it only reports.
func (s *Store) evaluateCommand(guards []guard, actions []gitAction, command, cwd string, state sessionState, session string, apply bool) (verdict guardVerdict) {
	if len(guards) == 0 {
		return guardVerdict{}
	}
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return guardVerdict{}
	}
	defer func() {
		if telemetry.Enabled() {
			telemetry.Record("guard", map[string]any{"rule_count": len(guards), "blocked": verdict.blocked, "dry_run": !apply})
		}
	}()
	var blockers []guardVerdict
	for _, action := range actions {
		for _, found := range guardBlockers(current, guards, action, command, cwd, state) {
			if !slices.ContainsFunc(blockers, func(v guardVerdict) bool { return v.guardID == found.guardID }) {
				blockers = append(blockers, found)
			}
		}
	}
	if len(blockers) == 0 {
		return guardVerdict{}
	}
	if !apply {
		return blockers[0]
	}
	return s.applyGuardVerdicts(blockers, session)
}

// guardBlockers lists the guards that block one git action.
func guardBlockers(current *generation, guards []guard, action gitAction, command, cwd string, state sessionState) []guardVerdict {
	dir := cwd
	if action.Dir != "" {
		dir = resolveDir(cwd, action.Dir)
	}
	// Rules apply by the repository the action runs in (`git -C other`),
	// not the one the agent's shell sits in.
	repo, _ := RepositoryKey(dir)
	var blockers []guardVerdict
	for _, g := range guards {
		r := current.findActiveRule(g.RuleID)
		if r == nil {
			continue
		}
		if scope := record(r["scope"]); scope["kind"] == "repository" && scope["repo_key"] != repo {
			continue
		}
		if finding := guardFinding(g, action, command, cwd, dir, state); finding != "" {
			blockers = append(blockers, guardVerdict{blocked: true, ruleID: g.RuleID, guardID: g.ID, finding: finding, directive: textField(r["directive"]), repo: repo})
		}
	}
	return blockers
}

func (s *Store) applyGuardVerdicts(blockers []guardVerdict, session string) guardVerdict {
	// The command passes only when every blocking rule has an allow-once, and
	// the overrides are spent together under one lock: two commands racing on
	// one allow-once cannot both pass, and a command that stays blocked spends
	// nothing.
	ruleIDs := make([]string, 0, len(blockers))
	for _, v := range blockers {
		ruleIDs = append(ruleIDs, v.ruleID)
	}
	if !s.consumeOverrides(ruleIDs) {
		blocker := blockers[0]
		for _, v := range blockers {
			if !s.hasOverride(v.ruleID) {
				blocker = v
				break
			}
		}
		_ = s.recordActivity(ActivityEvent{Kind: activityBlocked, RuleID: blocker.ruleID, RepoKey: blocker.repo, SessionKey: digest(session), Detail: blocker.finding})
		return blocker
	}
	for _, v := range blockers {
		_ = s.recordActivity(ActivityEvent{Kind: activityOverridden, RuleID: v.ruleID, RepoKey: v.repo, SessionKey: digest(session), Detail: v.finding})
	}
	return guardVerdict{}
}

// consumeOverrides spends one unexpired allow-once for each distinct rule in
// ruleIDs, all under one file lock, and reports whether every rule had one.
// With any rule uncovered nothing is spent.
func (s *Store) consumeOverrides(ruleIDs []string) bool {
	consumed := false
	err := withFileLock(s.dataPath("overrides.json")+".lock", false, func() error {
		now := s.config.Clock()
		live := []override{}
		for _, o := range s.loadOverrides() {
			if expires, err := time.Parse(time.RFC3339, o.ExpiresAt); err == nil && now.Before(expires) {
				live = append(live, o)
			}
		}
		spent := map[string]bool{}
		kept := []override{}
		for _, o := range live {
			if !spent[o.RuleID] && slices.Contains(ruleIDs, o.RuleID) {
				spent[o.RuleID] = true
				continue
			}
			kept = append(kept, o)
		}
		for _, id := range ruleIDs {
			if !spent[id] {
				return nil
			}
		}
		consumed = true
		return s.writeOverrides(kept)
	})
	return consumed && err == nil
}

// hasOverride reports whether an unexpired allow-once exists for ruleID,
// without spending it.
func (s *Store) hasOverride(ruleID string) bool {
	now := s.config.Clock()
	for _, o := range s.loadOverrides() {
		if expires, err := time.Parse(time.RFC3339, o.ExpiresAt); err == nil && now.Before(expires) && o.RuleID == ruleID {
			return true
		}
	}
	return false
}

// exampleTriggers evaluates one guard example without git or side effects:
// a repository path for staged_paths, "path:line" for diff_check, and a
// shell command for the other kinds (with no commit requested).
func exampleTriggers(g guard, example string) bool {
	switch g.Kind {
	case "staged_paths":
		for _, pattern := range g.Patterns {
			if matchGuardPattern(pattern, example) {
				return true
			}
		}
		return false
	case "diff_check":
		path, line, _ := strings.Cut(example, ":")
		check := diffChecks[g.Patterns[0]]
		return check != nil && len(check(path, []string{line})) > 0
	}
	return slices.ContainsFunc(gitActions(example), func(action gitAction) bool {
		return guardFinding(g, action, example, "", "", sessionState{}) != ""
	})
}

func exampleFailure(g guard) string {
	for _, example := range g.Match {
		if !exampleTriggers(g, example) {
			return fmt.Sprintf("match example %q does not trigger the guard", example)
		}
	}
	for _, example := range g.NotMatch {
		if exampleTriggers(g, example) {
			return fmt.Sprintf("not-match example %q triggers the guard", example)
		}
	}
	return ""
}

// testGuards re-runs every stored guard's examples.
func (s *Store) testGuards() []map[string]any {
	results := []map[string]any{}
	for _, g := range s.loadGuards() {
		result := map[string]any{"guard_id": g.ID, "rule_id": g.RuleID, "kind": g.Kind, "status": "pass", "examples": len(g.Match) + len(g.NotMatch)}
		if failure := exampleFailure(g); failure != "" {
			result["status"], result["failure"] = "fail", failure
		}
		results = append(results, result)
	}
	return results
}
