package preferences

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/clicmd"
)

var curationCommands = strings.Fields("list accept rescope merge edit pin unpin restore resolve separate ignore create")

// runCurationCLI handles the hand-curation commands in curationCommands.
//
//nolint:gocyclo // One case per curation command keeps each beside its arguments.
func runCurationCLI(args []string, stdout io.Writer) int {
	emit := func(value any) { _ = json.NewEncoder(stdout).Encode(value) }
	usage := func() int {
		emit(map[string]any{"status": "usage", "error_class": "LearnPreferences::CLIUsageError"})
		return 2
	}
	command := args[0]
	takes := func(commands ...string) bool { return slices.Contains(commands, command) }
	parser := flag.NewFlagSet(command, flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	root := parser.String("root", "", "Canonical preference root")
	parser.Bool("json", false, "JSON output")
	var into, directive, scope, repoKey, cwd string
	var from, selected []string
	var prefer, avoid *string
	var noExample bool
	if takes("merge", "create") {
		parser.Func("from", "Rule merged into --into, or the observation a rule is created from", func(value string) error { from = append(from, value); return nil })
	}
	if takes("merge") {
		parser.StringVar(&into, "into", "", "Rule that is kept")
	}
	if takes("merge", "edit", "create") {
		parser.StringVar(&directive, "directive", "", "Directive text")
		parser.Func("surface", "Canonical surface", func(value string) error { selected = append(selected, value); return nil })
	}
	if takes("merge", "edit", "create") {
		parser.Func("prefer", "Example side that follows the rule", func(value string) error { prefer = &value; return nil })
		parser.Func("avoid", "Example side the rule replaces", func(value string) error { avoid = &value; return nil })
	}
	if takes("merge", "edit") {
		parser.BoolVar(&noExample, "no-example", false, "Remove the rule's example")
	}
	if takes("rescope", "merge", "create") {
		parser.StringVar(&scope, "scope", "", "global or repository")
		parser.StringVar(&repoKey, "repo-key", "", "Repository identity")
	}
	if takes("rescope", "create", "list") {
		parser.StringVar(&cwd, "cwd", "", "Repository directory")
	}
	if parser.Parse(clicmd.ReorderFlagsFirst(args[1:], map[string]bool{"json": true, "no-example": true})) != nil {
		return usage()
	}
	if (prefer == nil) != (avoid == nil) || noExample && prefer != nil {
		return usage()
	}
	if repoKey != "" && (cwd != "" || command == "merge" && scope != "repository") {
		return usage()
	}
	byHand := command == "create" && len(from) == 0
	if (command == "rescope" || byHand) && scope == "repository" && repoKey == "" && cwd == "" {
		cwd, _ = os.Getwd()
	}
	if cwd != "" && command != "list" {
		var err error
		if repoKey, err = RepositoryKey(cwd); err != nil || repoKey == "" {
			return usage()
		}
	}
	ids := parser.Args()
	var result any
	var curated CurationResult
	example, err := exampleFlags(prefer, avoid, noExample)
	var s *Store
	if err == nil {
		s, err = Open(Config{Root: *root})
	}
	if err == nil {
		switch {
		case command == "list" && len(ids) == 0:
			result, err = s.Inventory(cwd)
		case command == "accept" && len(ids) == 1:
			curated, err = s.AcceptRule(ids[0])
		case command == "pin" && len(ids) == 1:
			curated, err = s.PinRule(ids[0])
		case command == "unpin" && len(ids) == 1:
			curated, err = s.UnpinRule(ids[0])
		case command == "restore" && len(ids) == 1:
			curated, err = s.RestoreRule(ids[0])
		case command == "resolve" && len(ids) == 1:
			curated, err = s.ResolveConflict(ids[0])
		case command == "rescope" && len(ids) == 1 && scope != "":
			curated, err = s.RescopeRule(ids[0], scope, repoKey)
		case command == "merge" && len(ids) == 0 && into != "" && len(from) > 0:
			curated, err = s.MergeRules(RuleMerge{RetainedID: into, MergedIDs: from, Directive: directive, ScopeKind: scope, RepoKey: repoKey, Surfaces: selected, Example: example})
		case command == "edit" && len(ids) == 1:
			curated, err = s.EditRule(ids[0], RuleEdit{Directive: directive, Surfaces: selected, Example: example})
		case command == "separate" && len(ids) >= 2:
			curated, err = s.SeparateRules(ids)
		case command == "ignore" && len(ids) == 1:
			curated, err = s.IgnoreObservation(ids[0])
		case command == "create" && len(ids) == 0 && len(from) == 1 && directive != "" && scope != "" && len(selected) > 0:
			curated, err = s.CreateRuleFromObservation(ObservationRule{ObservationID: from[0], Directive: directive, ScopeKind: scope, RepoKey: repoKey, Surfaces: selected, Example: example})
		case byHand && len(ids) == 0 && directive != "" && (scope == "global" && repoKey == "" || scope == "repository") && len(selected) > 0 && example == nil:
			curated, err = s.createByHand(directive, scope, repoKey, selected)
		default:
			return usage()
		}
	}
	if err != nil {
		rejection := map[string]any{"status": "rejected", "error_class": "LearnPreferences::ValidationError", "error": err.Error(), "rule_id": nil}
		var refusal *CurationError
		if errors.As(err, &refusal) {
			rejection["error_code"], rejection["rule_id"] = refusal.Code, nullableString(refusal.RuleID)
		}
		emit(rejection)
		return 3
	}
	if result == nil {
		result = curated
	}
	emit(result)
	return 0
}

// createByHand adds a rule no observation stands behind, as the Yard's n
// does: the engine needs the words the rule came from, and they are the
// directive. A capture it ignores (private details, say) is a refusal.
func (s *Store) createByHand(directive, scope, repoKey string, surfaces []string) (CurationResult, error) {
	captured, err := s.YardCreateRule(directive, scope, repoKey, "", surfaces, directive)
	switch {
	case err != nil:
		return CurationResult{}, err
	case captured.Action == "ignored":
		return CurationResult{}, &CurationError{Code: captured.Reason, Message: "The rule was not created: " + strings.ReplaceAll(captured.Reason, "_", " ") + "."}
	}
	return CurationResult{Status: "success", Action: "created", RuleID: captured.RuleID}, nil
}

// exampleFlags is the example change --prefer and --avoid (given together)
// or --no-example ask for, or nil when they ask for none. An example given
// on the command line is checked here, so that two empty sides are a
// refusal rather than a removal.
func exampleFlags(prefer, avoid *string, noExample bool) (*RuleExample, error) {
	switch {
	case noExample:
		return &RuleExample{}, nil
	case prefer == nil:
		return nil, nil
	}
	checked, err := checkExample(RuleExample{Prefer: *prefer, Avoid: *avoid}, "")
	if err != nil {
		return nil, err
	}
	return &checked, nil
}
