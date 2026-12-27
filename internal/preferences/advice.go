package preferences

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

//go:embed assets/advice-instructions.md
var adviceInstructions string

// Advice is the decision a model proposed for one inbox suggestion, or one
// proposal of a polish run or a check for a rule, which have no
// SuggestionKey and name every rule they touch.
type Advice struct {
	SuggestionKey string   `json:"suggestion_key"`
	Action        string   `json:"action"`               // merge|separate|resolve|create|ignore|accept|retire|leave; polish: merge|reword; check: check|leave
	RuleID        string   `json:"rule_id,omitempty"`    // merge: rule kept; resolve: rule kept; accept, retire, reword: the rule
	MergedIDs     []string `json:"merged_ids,omitempty"` // polish merge: the rules folded into RuleID
	Directive     string   `json:"directive,omitempty"`  // merge (optional rewrite), create, reword
	ScopeKind     string   `json:"scope_kind,omitempty"` // merge (optional), create
	RepoKey       string   `json:"repo_key,omitempty"`
	Surfaces      []string `json:"surfaces,omitempty"` // create
	// Example is the prefer and avoid pair a merge, create or polish reword
	// gives, or a polish example proposal sets: nil leaves the rule's, an
	// empty one removes it.
	Example *RuleExample `json:"example,omitempty"`
	// ExampleDropped says why the Yard dropped the example the model gave,
	// as "example dropped: …"; the rest of the decision stands.
	ExampleDropped string `json:"example_dropped,omitempty"`
	// Check is the check a "check" action proposes for RuleID.
	Check  *CheckProposal `json:"check,omitempty"`
	Reason string         `json:"reason"`
}

// NeedsConfirmation reports whether the user must confirm before it is applied.
func (a Advice) NeedsConfirmation() bool {
	return slices.Contains([]string{"merge", "resolve", "retire", "create", "reword", "example", "check"}, a.Action)
}

// AdviceEvent is one step of a running advice call.
type AdviceEvent struct {
	Kind   string // "thinking" (Tokens set) | "note" (Text: a chunk of the model's visible notes) | "batch" (a polish run starts its next call)
	Text   string
	Tokens int
}

// Adviser names the CLI that will run.
type Adviser struct{ Host, Model, Effort string }

// Label is e.g. "claude · claude-sonnet-5-5 · medium".
func (a Adviser) Label() string { return a.Host + " · " + a.Model + " · " + a.Effort }

// LoginCommand logs the adviser's CLI in again, in the environment Advise
// runs it in, so the login is the one Advise uses. It is interactive: the
// caller hands it the terminal.
func (a Adviser) LoginCommand() *exec.Cmd {
	argv := loginCommands[a.Host]
	command := exec.Command(argv[0], argv[1:]...)
	command.Env = maintenanceChildEnv(os.Environ())
	return command
}

// adviceRunner starts the model CLI with the prompt on stdin. It returns
// the CLI's stdout while the CLI runs, and wait, which reports how it
// exited once stdout is read to its end.
type adviceRunner func(ctx context.Context, argv, env []string, dir string, stdin []byte) (stdout io.Reader, wait func() error, err error)

var (
	startAdvice   adviceRunner = execAdviceRunner
	adviceTimeout              = 5 * time.Minute
	errNoDecision              = errors.New("no decision")
	// loginCommands is what each CLI is logged in again with.
	loginCommands = map[string][]string{"claude": {"claude", "auth", "login"}, "codex": {"codex", "login"}}
)

// failureDetailRunes bounds the CLI's own failure line in the pane, which
// wraps it: long enough to keep the CLI's recovery advice whole.
const failureDetailRunes = 600

var adviceActions = map[string][]string{
	"conflict":        {"resolve", "merge", "leave"},
	"duplicate":       {"merge", "separate", "leave"},
	"observation":     {"create", "ignore", "leave"},
	"stale_candidate": {"accept", "retire", "leave"},
}

var adviceActionMeanings = map[string]string{
	"resolve":  "keep the rule named by `rule_id` and retire the other rules of the conflict.",
	"merge":    "keep the rule named by `rule_id` and fold the other rules into it. Optionally give a `directive` that rewrites its wording, a `scope_kind` (with `repo_key`) that changes its scope, and an `example` that sets or replaces its example (`{}` removes it; leave `example` out to keep the kept rule's).",
	"separate": "keep the rules as they are and stop suggesting them as duplicates.",
	"create":   "make a new rule from the observation. Needs `directive`, `scope_kind` (global, or repository for the observation's repository) and at least one of `surfaces`; optionally an `example`.",
	"ignore":   "drop the observation without making a rule.",
	"accept":   "confirm the candidate rule so it stays.",
	"retire":   "retire the candidate rule so it stops applying.",
	"leave":    "decide nothing; the item stays in the inbox for the developer.",
}

func noAdviser() error {
	return &CurationError{Code: "no_adviser", Message: "no claude or codex CLI found; install one or set preferences_adviser in ~/.hunkyard.config.json"}
}

// ResolveAdviser picks the CLI the Yard runs for job: the configured
// preferences_adviser host, or else the first of claude and codex on PATH,
// with the setting's model and effort for job and job's defaults for what
// it leaves empty. A configured host that is not installed is an error
// rather than a switch to the other CLI, which the developer did not
// choose.
func ResolveAdviser(p config.PreferencesAdviser, job config.AdviserJob, lookPath func(string) (string, error)) (Adviser, error) {
	host := p.Host
	if slices.Contains(config.AdviserHosts, host) {
		if _, err := lookPath(host); err != nil {
			return Adviser{}, &CurationError{Code: "no_adviser", Message: host + " is set in preferences_adviser but is not installed; install it or change the setting in ~/.hunkyard.config.json"}
		}
	} else {
		host = ""
		for _, candidate := range config.AdviserHosts {
			if _, err := lookPath(candidate); err == nil {
				host = candidate
				break
			}
		}
		if host == "" {
			return Adviser{}, noAdviser()
		}
	}
	chosen := p.For(job, host)
	return Adviser{Host: host, Model: chosen.Model, Effort: chosen.Effort}, nil
}

func adviceArgv(a Adviser) []string {
	if a.Host == "codex" {
		return []string{"codex", "exec", "-m", a.Model, "-c", fmt.Sprintf("model_reasoning_effort=%q", a.Effort), "-s", "read-only", "--skip-git-repo-check", "--ephemeral", "--json", "-"}
	}
	return []string{"claude", "-p", "--model", a.Model, "--effort", a.Effort, "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--tools", "", "--no-session-persistence"}
}

func execAdviceRunner(ctx context.Context, argv, env []string, dir string, stdin []byte) (io.Reader, func() error, error) {
	command := exec.CommandContext(ctx, argv[0], argv[1:]...)
	command.Env, command.Dir = env, dir
	command.Stdin = bytes.NewReader(stdin)
	// A process the CLI started can hold stdout open after the CLI exits or
	// is killed; stop waiting for it rather than hang.
	command.WaitDelay = 10 * time.Second
	stdout, write := io.Pipe()
	var stderr bytes.Buffer
	command.Stdout, command.Stderr = write, &stderr
	if err := command.Start(); err != nil {
		return nil, nil, err
	}
	exited := make(chan error, 1)
	go func() {
		err := command.Wait()
		if complaint := strings.TrimSpace(stderr.String()); err != nil && complaint != "" {
			err = fmt.Errorf("%w: %s", err, complaint)
		}
		write.Close()
		exited <- err
	}()
	return stdout, func() error { return <-exited }, nil
}

// Advise asks the adviser's CLI for a decision on the inbox suggestion
// suggestionKey and returns it validated. It changes no rule and records
// nothing. progress, when not nil, is called with the model's notes and
// thinking as they arrive, on the goroutine that called Advise; it should
// return promptly. A cancelled ctx stops the CLI and returns ctx's error.
func (s *Store) Advise(ctx context.Context, adviser Adviser, suggestionKey string, progress func(AdviceEvent)) (Advice, error) {
	inventory, err := s.Inventory("")
	if err != nil {
		return Advice{}, err
	}
	index := slices.IndexFunc(inventory.Suggestions, func(suggestion Suggestion) bool { return suggestion.Key == suggestionKey })
	if index < 0 {
		return Advice{}, &CurationError{Code: "unknown_suggestion", Message: "This suggestion is gone; reload."}
	}
	suggestion, host := inventory.Suggestions[index], adviser.Host
	text, err := s.consult(ctx, adviser, advicePrompt(inventory, suggestion), decisionMarker, progress)
	if err != nil {
		return Advice{}, err
	}
	advice, err := parseAdvice(text, inventory, suggestion)
	switch {
	case errors.Is(err, errNoDecision):
		return Advice{}, &CurationError{Code: "no_decision", Message: host + " gave no decision"}
	case err != nil:
		return Advice{}, &CurationError{Code: "invalid_decision", Message: host + " proposed something the Yard cannot apply: " + err.Error()}
	}
	return advice, nil
}

// consult runs the adviser's CLI on prompt and returns the model's final
// text. Its notes, which end at marker, and its thinking go to progress as
// they arrive. A failure is a CurationError with the recovery in its
// sentence; a cancelled ctx stops the CLI and returns ctx's error.
func (s *Store) consult(ctx context.Context, adviser Adviser, prompt, marker string, progress func(AdviceEvent)) (string, error) {
	if !(config.PreferencesMaintenance{Host: adviser.Host}).Supported() {
		return "", noAdviser()
	}
	host := adviser.Host
	runCtx, cancel := context.WithTimeout(ctx, adviceTimeout)
	defer cancel()
	stdout, wait, err := startAdvice(runCtx, adviceArgv(adviser), maintenanceChildEnv(os.Environ()), s.config.Root, []byte(prompt))
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", noAdviser()
	}
	text, streamErr := readAdviceStream(host, marker, stdout, progress)
	exitErr := wait()
	switch failure := errors.Join(streamErr, exitErr); {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		return "", &CurationError{Code: "adviser_timeout", Message: host + " took longer than 5 minutes"}
	case failure != nil && authFailure.MatchString(failure.Error()):
		return "", &CurationError{Code: "not_logged_in", Message: fmt.Sprintf("%s is not logged in or its login expired; log in with `%s`", host, strings.Join(loginCommands[host], " "))}
	case failure != nil && offlineFailure.MatchString(failure.Error()):
		return "", &CurationError{Code: "adviser_offline", Message: host + " could not reach its service; check the network connection"}
	case failure != nil:
		detail, _, _ := strings.Cut(strings.TrimSpace(failure.Error()), "\n")
		return "", &CurationError{Code: "adviser_failed", Message: host + " failed: " + truncate(detail, failureDetailRunes)}
	}
	return text, nil
}

// advicePrompt is the instructions, then the suggestion with its rules or
// observation, the actions its kind allows, and the known surfaces and
// repositories.
func advicePrompt(inventory Inventory, suggestion Suggestion) string {
	var prompt strings.Builder
	prompt.WriteString(adviceInstructions)
	prompt.WriteString("\n" + ruleWritingSection())
	fmt.Fprintf(&prompt, "\n## The item\n\nKind: %s\nWhy it is in the inbox: %s\n", suggestion.Kind, suggestion.Reason)
	if suggestion.Kind == "duplicate" {
		scope := suggestion.ScopeKind
		if suggestion.RepoKey != "" {
			scope += " " + suggestion.RepoKey
		}
		fmt.Fprintf(&prompt, "Hunkyard's own suggestion: keep %s (ID %s), scope %s.\n", ordinalRule(slices.Index(suggestion.RuleIDs, suggestion.RetainID)), suggestion.RetainID, scope)
	}
	if suggestion.AgeDays > 0 {
		fmt.Fprintf(&prompt, "Unchanged for %d days.\n", suggestion.AgeDays)
	}
	for place, id := range suggestion.RuleIDs {
		if i := slices.IndexFunc(inventory.Rules, func(r InventoryRule) bool { return r.ID == id }); i >= 0 {
			writeAdviceRule(&prompt, place, inventory.Rules[i])
		}
	}
	if i := slices.IndexFunc(inventory.Observations, func(o InventoryObservation) bool { return o.ID == suggestion.ObservationID }); i >= 0 {
		o := inventory.Observations[i]
		fmt.Fprintf(&prompt, "\n### Observation %s\n\nExcerpt: %s\nRepository: %s\nSuggested surfaces: %s\n", o.ID, o.Excerpt, cmp.Or(o.RepoKey, "none"), cmp.Or(strings.Join(o.SuggestedSurfaces, ", "), "none"))
	}
	prompt.WriteString("\n## Allowed actions\n\n")
	for _, action := range adviceActions[suggestion.Kind] {
		fmt.Fprintf(&prompt, "- `%s`%s: %s\n", action, adviceActionTiming(action), adviceActionMeanings[action])
	}
	fmt.Fprintf(&prompt, "\n## Known surfaces\n\n%s\n\n## Known repositories\n\n%s\n", strings.Join(inventory.Surfaces, ", "), cmp.Or(strings.Join(inventory.Repositories, ", "), "none"))
	return prompt.String()
}

// adviceActionTiming tells the model whether an action takes effect by
// itself or waits for the developer, so it proposes rather than abstains.
// leave changes nothing and gets no note.
func adviceActionTiming(action string) string {
	switch {
	case action == "leave":
		return ""
	case Advice{Action: action}.NeedsConfirmation():
		return " (shown to the developer as a proposal and applied only if they confirm)"
	default:
		return " (applies at once)"
	}
}

// ordinals name a rule by its place among the item's rules, as the
// instructions ask the model to in its notes.
var ordinals = []string{"first", "second", "third", "fourth", "fifth", "sixth", "seventh", "eighth", "ninth", "tenth"}

// ordinalRule is "the second rule" for place 1; past the tenth, "rule 11".
func ordinalRule(place int) string {
	if place >= 0 && place < len(ordinals) {
		return "the " + ordinals[place] + " rule"
	}
	return fmt.Sprintf("rule %d", place+1)
}

// writeAdviceRule lists the rule at place (from 0) among the item's rules,
// numbered from 1 and named as the notes should name it.
func writeAdviceRule(prompt *strings.Builder, place int, r InventoryRule) {
	scope := r.ScopeKind
	if r.RepoKey != "" {
		scope += " " + r.RepoKey
	}
	fmt.Fprintf(prompt, "\n### Rule %d: %s\n\nID: %s\nDirective: %s\nScope: %s\nStatus: %s\nSurfaces: %s\nEvidence: %d observations in %d sessions, %d explicit\n", place+1, ordinalRule(place), r.ID, r.Directive, scope, r.Status, strings.Join(r.Surfaces, ", "), r.Observations, r.Sessions, r.Explicit)
	writeRuleExample(prompt, r.Example)
	for _, example := range r.Examples[:min(len(r.Examples), 2)] {
		fmt.Fprintf(prompt, "The developer said: %s\n", example)
	}
}

// parseAdvice finds the decision in a model's final text, after the last
// marker or, when the marker is missing, as the text's last JSON object, and
// validates it against the suggestion. It returns errNoDecision when there
// is none, and otherwise an error saying what the Yard cannot apply.
func parseAdvice(text string, inventory Inventory, suggestion Suggestion) (Advice, error) {
	var advice Advice
	if !decodeAnswer(text, decisionMarker, &advice) || advice.Action == "" {
		return Advice{}, errNoDecision
	}
	advice.SuggestionKey = suggestion.Key
	if err := validateAdvice(&advice, inventory, suggestion); err != nil {
		return Advice{}, err
	}
	return advice, nil
}

// decodeAnswer reads into answer the JSON object after the last marker in
// a model's final text or, when the marker is missing, the text's last JSON
// object. It reports whether there was one that fits answer.
func decodeAnswer(text, marker string, answer any) bool {
	if i := strings.LastIndex(text, marker); i >= 0 {
		object, err := extractProposalJSON([]byte(text[i+len(marker):]))
		return err == nil && json.Unmarshal(object, answer) == nil
	}
	end := strings.LastIndexByte(text, '}')
	for start := strings.LastIndexByte(text[:end+1], '{'); end >= 0 && start >= 0; start = strings.LastIndexByte(text[:start], '{') {
		if object := []byte(text[start : end+1]); json.Valid(object) {
			return json.Unmarshal(object, answer) == nil
		}
	}
	return false
}

// validateAdvice checks a decision and normalizes it in place, dropping the
// fields its action does not use.
func validateAdvice(advice *Advice, inventory Inventory, suggestion Suggestion) error {
	allowed := adviceActions[suggestion.Kind]
	if !slices.Contains(allowed, advice.Action) {
		return fmt.Errorf("%q is not an action for a %s; use %s or %s", advice.Action, strings.ReplaceAll(suggestion.Kind, "_", " "), strings.Join(allowed[:len(allowed)-1], ", "), allowed[len(allowed)-1])
	}
	// The reason is optional: the notes streamed before the decision
	// already say why, and a decision without one is still an answer.
	advice.Reason = truncate(normalize(advice.Reason), 300)
	// An inbox item's rules are its suggestion's; only a polish names them.
	advice.MergedIDs, advice.ExampleDropped = nil, ""
	switch advice.Action {
	case "merge", "resolve", "accept", "retire":
		if err := checkAdviceRule(advice, suggestion); err != nil {
			return err
		}
	default:
		advice.RuleID = ""
	}
	var err error
	switch advice.Action {
	case "merge":
		advice.Surfaces = nil
		if err = checkAdviceShape(advice, inventory, ""); err == nil {
			settleProposedExample(advice, inventoryExample(inventory, advice.RuleID))
		}
		return err
	case "create":
		if err = checkAdviceRuleToCreate(advice, inventory, suggestion); err == nil {
			settleProposedExample(advice, nil)
		}
		return err
	}
	advice.Directive, advice.ScopeKind, advice.RepoKey, advice.Surfaces, advice.Example = "", "", "", nil, nil
	return nil
}

// inventoryExample is the example of the inventory's rule id, or nil.
func inventoryExample(inventory Inventory, id string) *RuleExample {
	if i := slices.IndexFunc(inventory.Rules, func(r InventoryRule) bool { return r.ID == id }); i >= 0 {
		return inventory.Rules[i].Example
	}
	return nil
}

func checkAdviceRule(advice *Advice, suggestion Suggestion) error {
	if advice.RuleID == "" && (advice.Action == "accept" || advice.Action == "retire") && len(suggestion.RuleIDs) == 1 {
		advice.RuleID = suggestion.RuleIDs[0]
	}
	switch {
	case advice.RuleID == "":
		return fmt.Errorf("%s needs the rule_id of the rule to keep", advice.Action)
	case !slices.Contains(suggestion.RuleIDs, advice.RuleID):
		return fmt.Errorf("%q is not one of this item's rules", advice.RuleID)
	}
	return nil
}

// checkAdviceShape checks the directive and scope a merge or create gives.
// observationRepo, when set, is the only repository a scope may name.
func checkAdviceShape(advice *Advice, inventory Inventory, observationRepo string) error {
	if advice.Directive != "" {
		directive, err := checkedDirective(advice.Directive, "")
		if err != nil {
			return errors.New("the directive must be 1 to 240 characters with no private details")
		}
		advice.Directive = directive
	}
	switch advice.ScopeKind {
	case "", "global":
		advice.RepoKey = ""
	case "repository":
		if advice.RepoKey == "" {
			advice.RepoKey = observationRepo
		}
		if observationRepo != "" && advice.RepoKey != observationRepo {
			return fmt.Errorf("a new rule is global or in the observation's repository %s", observationRepo)
		}
		if _, err := checkedScope(advice.ScopeKind, advice.RepoKey, ""); err != nil || !slices.Contains(inventory.Repositories, advice.RepoKey) {
			return fmt.Errorf("repository %q is not one Hunkyard knows", advice.RepoKey)
		}
	default:
		return fmt.Errorf("scope %q is not global or repository", advice.ScopeKind)
	}
	return nil
}

func checkAdviceRuleToCreate(advice *Advice, inventory Inventory, suggestion Suggestion) error {
	observationRepo := ""
	if i := slices.IndexFunc(inventory.Observations, func(o InventoryObservation) bool { return o.ID == suggestion.ObservationID }); i >= 0 {
		observationRepo = inventory.Observations[i].RepoKey
	}
	switch {
	case normalize(advice.Directive) == "":
		return errors.New("a new rule needs a directive")
	case advice.ScopeKind == "":
		return errors.New("a new rule needs a scope")
	case advice.ScopeKind == "repository" && observationRepo == "":
		return errors.New("the observation has no repository; a new rule from it is global")
	case len(advice.Surfaces) == 0:
		return errors.New("a new rule needs at least one surface")
	}
	for _, surface := range advice.Surfaces {
		if !slices.Contains(inventory.Surfaces, surface) {
			return fmt.Errorf("%q is not a known surface", surface)
		}
	}
	advice.Surfaces = sortedUnique(advice.Surfaces)
	return checkAdviceShape(advice, inventory, observationRepo)
}
