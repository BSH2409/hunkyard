package preferences

import (
	"cmp"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/shellscript"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// packShadowMissingStep measures pausing a command that goes ahead without
// the step a rule asks for first. It only records what it would have done:
// at most one pause for each step in a context.
const packShadowMissingStep = "missing-step"

// actionStep is a step to take before an action, and the pack rules asking
// for it.
type actionStep struct {
	name  string
	rules [][2]string // pack, rule key
}

var (
	stepCheckTarget = actionStep{"check-target", [][2]string{{"shared-conduct", "confirm-active-target"}}}
	stepReadDiff    = actionStep{"read-diff", [][2]string{{"shared-reviews", "review-final-diff"}, {"shared-security", "report-secrets-without-echoing"}}}
	stepStateChecks = actionStep{"state-checks", [][2]string{{"shared-reviews", "summarize-review-context"}}}
)

// actionStepState is what a context has seen of a step: the working trees
// it was taken for, and the first action with it and without it.
type actionStepState struct {
	TakenIn []string `json:"taken_in,omitempty"`
	Met     bool     `json:"met,omitempty"`
	Missed  bool     `json:"missed,omitempty"`
}

// anyTree marks a step that holds for every working tree, such as an account
// check, or one taken in a folder that is not known to be in one.
const anyTree = "any"

func (step actionStepState) takenFor(tree string) bool {
	if tree == anyTree {
		return len(step.TakenIn) > 0
	}
	return slices.Contains(step.TakenIn, tree) || slices.Contains(step.TakenIn, anyTree)
}

func sameSteps(a, b map[string]actionStepState) bool {
	return maps.EqualFunc(a, b, func(x, y actionStepState) bool {
		return x.Met == y.Met && x.Missed == y.Missed && slices.Equal(x.TakenIn, y.TakenIn)
	})
}

// workingTreeKey stands for the working tree that holds dir, or is empty.
func workingTreeKey(dir string) string {
	root := workingTreeRoot(dir)
	if root == "" {
		return ""
	}
	return digest(root)[:12]
}

const pullRequestBodyLimit = 1 << 20

var (
	forgeCommand   = regexp.MustCompile(`\b(?:git|gh)\b`)
	namedAccount   = regexp.MustCompile(`\b(?:GH|GITHUB)_TOKEN=`)
	disownedChecks = regexp.MustCompile(`(?i)\b(?:no|not|without|never)\s+(?:\w+\s+){0,2}?(?:tests?|tested|testing|verified|verification|checked|checks|ran|run)\b`)
	statedChecks   = regexp.MustCompile("(?im)" + strings.Join([]string{
		`\bverif(?:y|ied|ies|ying|ication)\b`,
		`\b(?:re)?tested\b|\b(?:ran|checked|reproduced)\b`,
		`\btest(?:s|ing)?\s+(?:plan|run|ran|cover\w*)\b`,
		`\b(?:tests?|specs?|suites?|checks?|lint|build|ci|budgets?|examples?)\b[^.\n]{0,40}\bpass(?:es|ed|ing)?\b`,
		`\b0 (?:failures|errors)\b`,
		"`[^`\n]*\\b(?:test|rspec|pytest|lint)\\b[^`\n]*`",
		`^#+\s*(?:tests?|testing)\b`,
	}, "|"))
	forgeAccountChecks = []string{"auth status", "repo view", "api user"}
	forgeSubjects      = []string{"pr", "issue", "release"}
	forgeWriteVerbs    = []string{"create", "comment", "edit", "review", "close", "merge"}
)

// stepAction is a command that a step should come before, and the folder it
// runs in.
type stepAction struct {
	step  actionStep
	taken bool
	dir   string
}

// stepObserver reads one shell command in the order it runs.
type stepObserver struct {
	cwd     string
	files   map[string]string
	steps   map[string]actionStepState
	actions []stepAction
}

// observeSteps adds the steps a command takes to steps, and returns the
// actions in it that a step should come before.
func observeSteps(command, cwd string, steps map[string]actionStepState) []stepAction {
	commands := shellscript.Read(command)
	o := &stepObserver{cwd: cwd, files: scriptFiles(commands), steps: steps}
	if namedAccount.MatchString(command) {
		o.take(stepCheckTarget, anyTree)
	}
	for _, run := range commands {
		o.observe(run)
	}
	return o.actions
}

func (o *stepObserver) take(step actionStep, tree string) {
	state := o.steps[step.name]
	if !slices.Contains(state.TakenIn, tree) {
		state.TakenIn = append(slices.Clone(state.TakenIn), tree)
		o.steps[step.name] = state
	}
}

func (o *stepObserver) need(step actionStep, dir, tree string) {
	o.actions = append(o.actions, stepAction{step, o.steps[step.name].takenFor(tree), dir})
}

// place resolves the folder a command runs in and its working tree. The
// shell's folder stands in for one that does not exist yet.
func (o *stepObserver) place(dir string) (folder, tree string) {
	folder = shellscript.Resolve(o.cwd, dir)
	if _, err := os.Stat(folder); err != nil {
		return o.cwd, anyTree
	}
	return folder, cmp.Or(workingTreeKey(folder), anyTree)
}

func (o *stepObserver) observe(run shellscript.Command) {
	if gitDir, git, isGit := shellscript.GitSubcommand(run.Words, run.Dir); isGit {
		dir, tree := o.place(gitDir)
		o.observeGit(git[0], dir, tree)
	} else if path.Base(run.Words[0]) == "gh" && len(run.Words) > 2 {
		o.observeForge(run)
	}
}

func (o *stepObserver) observeGit(subcommand, dir, tree string) {
	switch subcommand {
	case "diff", "show":
		o.take(stepReadDiff, tree)
	case "remote":
		o.take(stepCheckTarget, tree)
	case "commit":
		o.need(stepReadDiff, dir, tree)
	case "push":
		o.need(stepCheckTarget, dir, tree)
	}
}

func (o *stepObserver) observeForge(run shellscript.Command) {
	subject, verb := run.Words[1], run.Words[2]
	if slices.Contains(forgeAccountChecks, subject+" "+verb) {
		o.take(stepCheckTarget, anyTree)
	}
	if !slices.Contains(forgeSubjects, subject) || !slices.Contains(forgeWriteVerbs, verb) {
		return
	}
	dir, tree := o.place(run.Dir)
	o.need(stepCheckTarget, dir, tree)
	if subject != "pr" || verb != "create" {
		return
	}
	if body, found := o.pullRequestBody(run); found {
		stated := statedChecks.MatchString(disownedChecks.ReplaceAllString(body, ""))
		o.actions = append(o.actions, stepAction{stepStateChecks, stated, dir})
	}
}

// pullRequestBody finds the text given to gh pr create: on the command
// line, on its input, or in a file the command writes or that exists.
func (o *stepObserver) pullRequestBody(run shellscript.Command) (string, bool) {
	for i, word := range run.Words {
		flag, value, joined := strings.Cut(word, "=")
		if !joined && i+1 < len(run.Words) {
			value = run.Words[i+1]
		}
		switch flag {
		case "--body", "-b":
			return value, value != "" && !strings.HasPrefix(value, shellscript.Unresolved)
		case "--body-file", "-F":
			if value == "-" {
				return run.Input, run.Input != ""
			}
			return o.bodyFile(shellscript.Resolve(run.Dir, value))
		}
	}
	return "", false
}

func (o *stepObserver) bodyFile(name string) (string, bool) {
	if body, written := o.files[name]; written {
		return body, true
	}
	file := shellscript.Resolve(o.cwd, name)
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() || info.Size() > pullRequestBodyLimit {
		return "", false
	}
	body, err := os.ReadFile(file)
	return string(body), err == nil
}

func missingStepObserved() bool {
	if !telemetry.Enabled() {
		return false
	}
	_, shadowModes := packPromptDeliveryConfig()
	return slices.Contains(shadowModes, packShadowMissingStep)
}

// advanceSteps adds a command to what a context has seen, and returns the
// actions that are its first with, or its first without, their step.
func advanceSteps(seen map[string]actionStepState, command, cwd string) (steps map[string]actionStepState, firsts []stepAction) {
	steps = map[string]actionStepState{}
	maps.Copy(steps, seen)
	for _, action := range observeSteps(command, cwd, steps) {
		step := steps[action.step.name]
		if action.taken && step.Met || !action.taken && step.Missed {
			continue
		}
		step.Met, step.Missed = step.Met || action.taken, step.Missed || !action.taken
		steps[action.step.name] = step
		firsts = append(firsts, action)
	}
	return steps, firsts
}

func (s *Store) recordMissingSteps(payload map[string]any, command string) {
	session, cwd := hookContextID(payload), textField(payload["cwd"])
	if session == "" || !forgeCommand.MatchString(command) || !missingStepObserved() {
		return
	}
	state := s.loadSession(session)
	if steps, _ := advanceSteps(state.ActionSteps, command, cwd); sameSteps(steps, state.ActionSteps) {
		return
	}
	var firsts []stepAction
	if s.updateSession(session, func(current *sessionState) {
		current.ActionSteps, firsts = advanceSteps(current.ActionSteps, command, cwd)
		state = *current
	}) != nil {
		return
	}
	s.traceIdentity(session, "")
	for _, action := range firsts {
		s.recordStepAction(action, state)
	}
}

// rulesAsking counts the rules in effect in dir that ask for step, and those
// of them the context holds.
func (s *Store) rulesAsking(step actionStep, dir string, state sessionState) (rules, held int) {
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return 0, 0
	}
	repo, _ := RepositoryKey(dir)
	for _, r := range s.deliverableRules(current.Rules.rules, dir, repo) {
		if !inScope(r, repo) || r["status"] != "active" && r["status"] != "core" || !slices.Contains(step.rules, [2]string{textField(r["pack"]), textField(r["pack_key"])}) {
			continue
		}
		rules++
		if state.isPresent(r) {
			held++
		}
	}
	return rules, held
}

func (s *Store) recordStepAction(action stepAction, state sessionState) {
	rules, held := s.rulesAsking(action.step, action.dir, state)
	if rules == 0 {
		return
	}
	telemetry.Record("step_shadow", map[string]any{
		"shadow_mode": packShadowMissingStep, "step": action.step.name, "would_pause": !action.taken,
		"rule_count": rules, "held_rules": held, "context_epoch": state.Epoch,
	})
}

// forgetDiffRead makes the next commit in the edited files' working trees
// need the diff read again.
func (s *Store) forgetDiffRead(payload map[string]any) {
	session, cwd := hookContextID(payload), textField(payload["cwd"])
	if session == "" || len(s.loadSession(session).ActionSteps[stepReadDiff.name].TakenIn) == 0 || !missingStepObserved() {
		return
	}
	edited := []string{anyTree}
	for _, name := range editedPaths(textField(payload["tool_name"]), record(payload["tool_input"])) {
		if !filepath.IsAbs(name) {
			name = filepath.Join(cwd, name)
		}
		if tree := workingTreeKey(filepath.Dir(name)); tree != "" {
			edited = append(edited, tree)
		}
	}
	if len(edited) == 1 {
		return
	}
	_ = s.updateSession(session, func(state *sessionState) {
		if step, seen := state.ActionSteps[stepReadDiff.name]; seen {
			step.TakenIn = slices.DeleteFunc(step.TakenIn, func(tree string) bool { return slices.Contains(edited, tree) })
			state.ActionSteps[stepReadDiff.name] = step
		}
	})
}
