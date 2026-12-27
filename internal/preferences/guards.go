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
	// Check defines a diff_check of the user's own, named by Patterns[0]. A
	// Hunkyard that does not read it knows no check of that name and skips
	// the guard.
	Check *DiffCheck `json:"check,omitempty"`
}

// diffCheck is the check a diff_check guard runs.
func (g guard) diffCheck() (DiffCheck, bool) {
	if g.Kind != "diff_check" || len(g.Patterns) == 0 {
		return DiffCheck{}, false
	}
	if g.Check != nil {
		return *g.Check, g.Check.Name == g.Patterns[0] && g.Check.validate() == nil
	}
	check, known := builtInChecks[g.Patterns[0]]
	check.Name = g.Patterns[0]
	return check, known
}

type guardFile struct {
	SchemaVersion int     `json:"schema_version"`
	Guards        []guard `json:"guards"`
}

// override lets actions blocked by a rule through: the next one, or every
// one in Session (hashed) when that is set.
type override struct {
	RuleID    string `json:"rule_id"`
	ExpiresAt string `json:"expires_at"`
	Session   string `json:"session,omitempty"`
}

const (
	overrideLifetime        = 30 * time.Minute
	sessionOverrideLifetime = 24 * time.Hour
)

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
	if (kind == "staged_paths" || kind == "commit_message_format" || kind == "diff_check") && len(patterns) == 0 {
		return guard{}, fmt.Errorf("%s needs at least one pattern", kind)
	}
	if kind == "commit_message_format" {
		if _, err := regexp.Compile(patterns[0]); err != nil {
			return guard{}, err
		}
	}
	if kind == "diff_check" {
		if _, builtIn := builtInChecks[patterns[0]]; !builtIn {
			return guard{}, fmt.Errorf("unknown diff check")
		}
	}
	return s.saveGuard(guard{Kind: kind, RuleID: ruleID, Patterns: patterns, Match: match, NotMatch: notMatch})
}

// saveGuard adds g once its examples hold, replacing the guard of the same
// kind, rule and patterns.
func (s *Store) saveGuard(g guard) (guard, error) {
	if !slices.Contains(guardKinds, g.Kind) {
		return guard{}, fmt.Errorf("unknown guard kind")
	}
	if s.loadActiveRule(g.RuleID) == nil {
		return guard{}, fmt.Errorf("guards must reference an active rule")
	}
	if failure := s.exampleFailure(g); failure != "" {
		return guard{}, fmt.Errorf("%s", failure)
	}
	g.ID = "g_" + digest(g.Kind + "\x00" + g.RuleID + "\x00" + strings.Join(g.Patterns, "\x00"))[:12]
	return g, withFileLock(s.dataPath("guards.json")+".lock", false, func() error {
		guards := s.loadGuards()
		if err := g.refuseRedefinition(guards); err != nil {
			return err
		}
		return s.writeGuards(append(slices.DeleteFunc(guards, func(other guard) bool { return other.ID == g.ID }), g))
	})
}

// refuseRedefinition keeps a check's name for one definition. An agent may
// add a guard but not remove one, so replacing a check would be a way
// around it.
func (g guard) refuseRedefinition(guards []guard) error {
	for _, other := range guards {
		if g.Check != nil && other.Check != nil && other.Check.Name == g.Check.Name && !g.Check.sameAs(*other.Check) {
			return fmt.Errorf("a check named %s exists with another definition; use another name, or have the user run: hunkyard preferences guard remove %s", g.Check.Name, other.ID)
		}
	}
	return nil
}

func (s *Store) removeGuard(id string) error {
	return withFileLock(s.dataPath("guards.json")+".lock", false, func() error {
		guards := s.loadGuards()
		kept := slices.DeleteFunc(slices.Clone(guards), func(g guard) bool { return g.ID == id })
		if len(kept) == len(guards) {
			return fmt.Errorf("unknown guard")
		}
		if err := s.writeGuards(kept); err != nil {
			return err
		}
		s.removeUnusedCheckScripts(kept)
		return nil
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
	return s.grantOverride(override{RuleID: ruleID}, overrideLifetime)
}

// allowForSession lets every action blocked by ruleID through in one session,
// its subagents included. Like allowOnce, only the user runs it.
func (s *Store) allowForSession(ruleID, session string) (map[string]any, error) {
	return s.grantOverride(override{RuleID: ruleID, Session: digest(session)}, sessionOverrideLifetime)
}

func (s *Store) grantOverride(granted override, lifetime time.Duration) (map[string]any, error) {
	if s.loadActiveRule(granted.RuleID) == nil {
		return nil, fmt.Errorf("unknown or inactive rule")
	}
	granted.ExpiresAt = s.config.Clock().Add(lifetime).UTC().Format(time.RFC3339)
	err := withFileLock(s.dataPath("overrides.json")+".lock", false, func() error {
		return s.writeOverrides(append(s.loadOverrides(), granted))
	})
	return map[string]any{"status": "success", "rule_id": granted.RuleID, "expires_at": granted.ExpiresAt}, err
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

// pathsToCommit lists what a commit will contain. The index is read before the
// shell command runs, so the staging and unstaging that comes before the
// commit in the same command is applied to it here.
func pathsToCommit(action gitAction, command, shellDir, dir string) []string {
	paths := gitLines(dir, "diff", "--cached", "--name-only")
	for _, run := range readShellCommands(command)[:action.Position] {
		segmentDir, rest, ok := gitSubcommand(run.words, resolveDir(shellDir, run.dir))
		if !ok {
			continue
		}
		paths = append(paths, pathsAdded(rest, segmentDir)...)
		unstaged := pathsUnstaged(rest, segmentDir)
		paths = slices.DeleteFunc(paths, func(name string) bool { return slices.Contains(unstaged, name) })
	}
	if action.All {
		paths = append(paths, gitLines(dir, "diff", "--name-only")...)
	}
	if len(action.Paths) == 0 {
		return paths
	}
	// A file still untracked now is committed only if the command adds it.
	specs := append([]string{"--"}, action.Paths...)
	untracked := gitLines(dir, append([]string{"ls-files", "--full-name", "--others"}, specs...)...)
	paths = slices.DeleteFunc(paths, func(name string) bool { return !slices.Contains(untracked, name) })
	return append(paths, gitLines(dir, append([]string{"diff", "HEAD", "--name-only"}, specs...)...)...)
}

// wholeRepository is the pathspec for every file, from any directory in it.
const wholeRepository = ":/"

// pathsAdded lists what a `git add` stages, including a file still in the
// index that an earlier part of the command unstages.
func pathsAdded(words []string, dir string) []string {
	specs, trackedOnly := addedSpecs(words)
	if len(specs) == 0 {
		return nil
	}
	changed, stagedNow := []string{"ls-files", "--full-name", "--modified"}, []string{"diff", "--cached", "--name-only"}
	if trackedOnly {
		stagedNow = append(stagedNow, "--diff-filter=a")
	} else {
		changed = append(changed, "--others", "--exclude-standard")
	}
	specs = append([]string{"--"}, specs...)
	return append(gitLines(dir, append(changed, specs...)...), gitLines(dir, append(stagedNow, specs...)...)...)
}

// pathsUnstaged lists the changed files a command takes out of the commit.
func pathsUnstaged(words []string, dir string) []string {
	specs := unstagedSpecs(words)
	if len(specs) == 0 {
		return nil
	}
	specs = append([]string{"--"}, specs...)
	return append(gitLines(dir, append([]string{"diff", "--cached", "--name-only"}, specs...)...),
		gitLines(dir, append([]string{"ls-files", "--full-name", "--others", "--modified", "--exclude-standard"}, specs...)...)...)
}

// addedSpecs gives the pathspecs a `git add` stages, and whether it skips
// untracked files; none when the words are not a `git add` or only the shell
// can tell its paths.
func addedSpecs(words []string) (specs []string, trackedOnly bool) {
	if words[0] != "add" {
		return nil, false
	}
	everything := false
	for _, arg := range words[1:] {
		switch {
		case arg == "-u" || arg == "--update":
			trackedOnly = true
		case arg == "-A" || arg == "--all":
			everything = true
		case strings.HasPrefix(arg, "-") || strings.Contains(arg, unresolvedText):
		default:
			specs = append(specs, arg)
		}
	}
	if len(specs) == 0 && (trackedOnly || everything) {
		specs = []string{wholeRepository}
	}
	return specs, trackedOnly
}

// unstagingCommands only take paths out of the commit when they have one of
// the required flags, if any, and no flag beyond the allowed ones.
var unstagingCommands = map[string]struct{ required, allowed []string }{
	"restore": {[]string{"--staged", "-S"}, []string{"--staged", "-S", "--worktree", "-W", "--quiet", "-q", "--"}},
	"reset":   {nil, []string{"--mixed", "--quiet", "-q", "--"}},
	"rm":      {[]string{"--cached"}, []string{"--cached", "-r", "--force", "-f", "--quiet", "-q", "--"}},
}

// unstagedSpecs gives the pathspecs a `git restore --staged`, `git reset` or
// `git rm --cached` takes out of the commit; none for any other command, and
// for one whose effect is not certain.
func unstagedSpecs(words []string) []string {
	flags, known := unstagingCommands[words[0]]
	if !known || flags.required != nil && !slices.ContainsFunc(words, func(word string) bool { return slices.Contains(flags.required, word) }) {
		return nil
	}
	var specs []string
	for i, arg := range words[1:] {
		switch {
		case strings.Contains(arg, unresolvedText):
			return nil
		case words[0] == "reset" && arg == "HEAD" && !slices.Contains(words[1:i+1], "--"):
		case !strings.HasPrefix(arg, "-"):
			specs = append(specs, arg)
		case !slices.Contains(flags.allowed, arg):
			return nil
		}
	}
	if len(specs) == 0 && words[0] == "reset" {
		return []string{wholeRepository}
	}
	return specs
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
		// Relative git -C paths in the command resolve against the shell's
		// directory, not the one the commit itself was already resolved to.
		shellDir := cwd
		if shellDir == "" {
			shellDir = dir
		}
		for _, name := range pathsToCommit(action, command, shellDir, dir) {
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
	payload := readHookPayload(input)
	deny := func(reason string) {
		response["hookSpecificOutput"] = map[string]any{"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason}
		s.announce(response, commandBlocked, 0, textField(payload["session_id"]), reason)
	}
	if payload == nil || os.Getenv("LEARN_PREFERENCES_MAINTENANCE") == "1" {
		s.trace.skip()
		return
	}
	s.traceIdentity(textField(payload["session_id"]), "")
	toolName := textField(payload["tool_name"])
	if editTools[toolName] {
		// Before the live rules, which the arm would otherwise find held.
		s.recordFileTouches(payload, toolName)
		if output := s.injectEditRules(response, payload); output != nil {
			response["hookSpecificOutput"] = output
		}
		s.forgetDiffRead(payload)
		return
	}
	command := shellCommandText(record(payload["tool_input"])["command"])
	if command == "" {
		if toolName == readTool {
			s.recordFileTouches(payload, toolName)
			return
		}
		s.trace.skip()
		return
	}
	if runsPreferenceOverride(command) {
		deny("Only the user can grant preference overrides, change what a rule enforces or add a script check. Ask them to run the command themselves with ! in front, such as: ! hunkyard preferences allow <rule-id> --once")
		return
	}
	if verdict := s.guardCommand(payload, command); verdict.blocked {
		deny(verdict.message(textField(payload["session_id"])))
		return
	}
	s.recordMissingSteps(payload, command)
	s.recordFileTouches(payload, toolName)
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

// message tells the agent what to change and what the user can run instead.
// The command that allows a whole session needs its id, so it is left out
// when there is none.
func (v guardVerdict) message(session string) string {
	text := fmt.Sprintf("Blocked by your preference %q (%s): %s. If the user wants this anyway, ask them to run: ! hunkyard preferences allow %s --once", v.directive, v.ruleID, v.finding, v.ruleID)
	if session != "" {
		text += fmt.Sprintf(" (or, to allow it for the rest of this session: ! hunkyard preferences allow %s --session %s)", v.ruleID, session)
	}
	return text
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
	if !s.consumeOverrides(ruleIDs, session) {
		blocker := blockers[0]
		for _, v := range blockers {
			if !s.hasOverride(v.ruleID, session) {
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

func (o override) expired(now time.Time) bool {
	expires, err := time.Parse(time.RFC3339, o.ExpiresAt)
	return err != nil || !now.Before(expires)
}

// covers reports whether o lets an action blocked by ruleID through in session.
func (o override) covers(ruleID, session string, now time.Time) bool {
	return !o.expired(now) && o.RuleID == ruleID && (o.Session == "" || o.Session == digest(session))
}

// consumeOverrides reports whether every rule in ruleIDs has an unexpired
// override, under one file lock. A rule allowed for the session spends
// nothing; any other spends one allow-once. With any rule uncovered nothing
// is spent.
func (s *Store) consumeOverrides(ruleIDs []string, session string) bool {
	consumed := false
	err := withFileLock(s.dataPath("overrides.json")+".lock", false, func() error {
		now := s.config.Clock()
		kept := slices.DeleteFunc(s.loadOverrides(), func(o override) bool { return o.expired(now) })
		for _, ruleID := range sortedUnique(ruleIDs) {
			covering := func(forSession bool) int {
				return slices.IndexFunc(kept, func(o override) bool { return o.covers(ruleID, session, now) && (o.Session != "") == forSession })
			}
			if covering(true) >= 0 {
				continue
			}
			once := covering(false)
			if once < 0 {
				return nil
			}
			kept = slices.Delete(kept, once, once+1)
		}
		consumed = true
		return s.writeOverrides(kept)
	})
	return consumed && err == nil
}

// hasOverride reports whether an unexpired override lets ruleID through in
// session, without spending it.
func (s *Store) hasOverride(ruleID, session string) bool {
	now := s.config.Clock()
	return slices.ContainsFunc(s.loadOverrides(), func(o override) bool { return o.covers(ruleID, session, now) })
}

// exampleTriggers evaluates one guard example without git or side effects:
// a repository path for staged_paths, "path:content" of a new file for
// diff_check, and a shell command for the other kinds (with no commit
// requested).
func (s *Store) exampleTriggers(g guard, example string) (bool, error) {
	switch g.Kind {
	case "staged_paths":
		return slices.ContainsFunc(g.Patterns, func(pattern string) bool { return matchGuardPattern(pattern, example) }), nil
	case "diff_check":
		check, known := g.diffCheck()
		if !known {
			return false, fmt.Errorf("unknown or invalid diff check")
		}
		findings, err := s.runCheck(check, []ChangedFile{exampleFile(example)})
		return len(findings) > 0, err
	}
	return slices.ContainsFunc(gitActions(example), func(action gitAction) bool {
		return guardFinding(g, action, example, "", "", sessionState{}) != ""
	}), nil
}

func (s *Store) exampleFailure(g guard) string {
	for i, example := range slices.Concat(g.Match, g.NotMatch) {
		triggers, err := s.exampleTriggers(g, example)
		isMatch := i < len(g.Match)
		switch {
		case err != nil:
			return err.Error()
		case isMatch && !triggers:
			return fmt.Sprintf("match example %q does not trigger the guard", example)
		case !isMatch && triggers:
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
		if failure := s.exampleFailure(g); failure != "" {
			result["status"], result["failure"] = "fail", failure
		}
		results = append(results, result)
	}
	return results
}
