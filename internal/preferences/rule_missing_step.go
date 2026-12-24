package preferences

import (
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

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

// actionStepState is what a context has seen of a step: that it was taken,
// and the first action with it and without it.
type actionStepState struct {
	Taken  bool `json:"taken,omitempty"`
	Met    bool `json:"met,omitempty"`
	Missed bool `json:"missed,omitempty"`
}

var (
	forgeCommand       = regexp.MustCompile(`\b(?:git|gh)\b`)
	namedAccount       = regexp.MustCompile(`\b(?:GH|GITHUB)_TOKEN=`)
	substitutedEnv     = regexp.MustCompile(`\b\w+=\$\([^()]*\)`)
	statedChecks       = regexp.MustCompile(`(?i)verif|test|checked`)
	forgeAccountChecks = []string{"auth status", "repo view", "api user"}
	forgeSubjects      = []string{"pr", "issue", "release"}
	forgeWriteVerbs    = []string{"create", "comment", "edit", "review", "close", "merge"}
)

// stepAction is a command that a step should come before.
type stepAction struct {
	step  actionStep
	taken bool
}

// observeSteps reads a shell command in order, noting the steps it takes in
// taken, and returns the actions in it that a step should come before.
func observeSteps(command string, taken map[string]bool) []stepAction {
	var actions []stepAction
	if namedAccount.MatchString(command) {
		taken[stepCheckTarget.name] = true
	}
	simpleCommands(substitutedEnv.ReplaceAllString(command, ""), func(words []string, _ string) bool {
		words = append([]string{path.Base(words[0])}, words[1:]...)
		if _, git, ok := gitSubcommand(words, ""); ok {
			switch git[0] {
			case "diff", "show":
				taken[stepReadDiff.name] = true
			case "remote":
				taken[stepCheckTarget.name] = true
			case "commit":
				actions = append(actions, stepAction{stepReadDiff, taken[stepReadDiff.name]})
			case "push":
				actions = append(actions, stepAction{stepCheckTarget, taken[stepCheckTarget.name]})
			}
		} else if words[0] == "gh" && len(words) > 2 {
			actions = append(actions, observeForgeCommand(words, taken)...)
		}
		return false
	})
	return actions
}

func observeForgeCommand(words []string, taken map[string]bool) []stepAction {
	subject, verb := words[1], words[2]
	if slices.Contains(forgeAccountChecks, subject+" "+verb) {
		taken[stepCheckTarget.name] = true
	}
	if !slices.Contains(forgeSubjects, subject) || !slices.Contains(forgeWriteVerbs, verb) {
		return nil
	}
	actions := []stepAction{{stepCheckTarget, taken[stepCheckTarget.name]}}
	if body, given := forgeBody(words); given && subject == "pr" && verb == "create" {
		actions = append(actions, stepAction{stepStateChecks, statedChecks.MatchString(body)})
	}
	return actions
}

// forgeBody is the text a gh command passes on its command line.
func forgeBody(words []string) (string, bool) {
	for i, word := range words {
		if (word == "--body" || word == "-b") && i+1 < len(words) {
			return words[i+1], true
		}
		if body, ok := strings.CutPrefix(word, "--body="); ok {
			return body, true
		}
	}
	return "", false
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
func advanceSteps(seen map[string]actionStepState, command string) (steps map[string]actionStepState, firsts []stepAction) {
	taken, steps := map[string]bool{}, map[string]actionStepState{}
	for name, step := range seen {
		taken[name], steps[name] = step.Taken, step
	}
	for _, action := range observeSteps(command, taken) {
		step := steps[action.step.name]
		if action.taken && step.Met || !action.taken && step.Missed {
			continue
		}
		step.Met, step.Missed = step.Met || action.taken, step.Missed || !action.taken
		steps[action.step.name] = step
		firsts = append(firsts, action)
	}
	for name, done := range taken {
		if !done {
			continue
		}
		step := steps[name]
		step.Taken = true
		steps[name] = step
	}
	return steps, firsts
}

func (s *Store) recordMissingSteps(payload map[string]any, command string) {
	session := hookContextID(payload)
	if session == "" || !forgeCommand.MatchString(command) || !missingStepObserved() {
		return
	}
	state := s.loadSession(session)
	if steps, _ := advanceSteps(state.ActionSteps, command); maps.Equal(steps, state.ActionSteps) {
		return
	}
	var firsts []stepAction
	if s.updateSession(session, func(current *sessionState) {
		current.ActionSteps, firsts = advanceSteps(current.ActionSteps, command)
		state = *current
	}) != nil {
		return
	}
	s.traceIdentity(session, "")
	for _, action := range firsts {
		s.recordStepAction(action, textField(payload["cwd"]), state)
	}
}

func (s *Store) recordStepAction(action stepAction, cwd string, state sessionState) {
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return
	}
	repo, _ := RepositoryKey(cwd)
	rules, held := 0, 0
	for _, r := range s.deliverableRules(current.Rules.rules, cwd, repo) {
		if !inScope(r, repo) || r["status"] != "active" && r["status"] != "core" || !slices.Contains(action.step.rules, [2]string{textField(r["pack"]), textField(r["pack_key"])}) {
			continue
		}
		rules++
		if state.isPresent(r) {
			held++
		}
	}
	if rules == 0 {
		return
	}
	telemetry.Record("step_shadow", map[string]any{
		"shadow_mode": packShadowMissingStep, "step": action.step.name, "would_pause": !action.taken,
		"rule_count": rules, "held_rules": held, "context_epoch": state.Epoch,
	})
}

// forgetDiffRead makes the next commit need the diff read again.
func (s *Store) forgetDiffRead(session string) {
	if session == "" || !s.loadSession(session).ActionSteps[stepReadDiff.name].Taken || !missingStepObserved() {
		return
	}
	_ = s.updateSession(session, func(state *sessionState) {
		if step, seen := state.ActionSteps[stepReadDiff.name]; seen {
			step.Taken = false
			state.ActionSteps[stepReadDiff.name] = step
		}
	})
}
