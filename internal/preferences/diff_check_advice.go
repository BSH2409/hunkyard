package preferences

import (
	"context"
	_ "embed"
	"fmt"
	"slices"
	"strings"
)

//go:embed assets/check-instructions.md
var checkInstructions string

// ProposeCheck asks the adviser's CLI for a check of rule ruleID. The
// advice is "check" with a check that passed its own examples, or "leave"
// with why none fits. It saves nothing. The preview reads the history of the
// repository at dir, when the rule applies there. progress is as in Advise.
func (s *Store) ProposeCheck(ctx context.Context, adviser Adviser, ruleID, dir string, progress func(AdviceEvent)) (Advice, error) {
	inventory, err := s.Inventory(dir)
	if err != nil {
		return Advice{}, err
	}
	index := slices.IndexFunc(inventory.Rules, func(r InventoryRule) bool { return r.ID == ruleID })
	if index < 0 {
		return Advice{}, &CurationError{Code: "unknown_rule", Message: "This rule is gone; reload."}
	}
	rule := inventory.Rules[index]
	var prompt strings.Builder
	prompt.WriteString(checkInstructions + "\n## The rule")
	writeAdviceRule(&prompt, 0, rule)
	text, err := s.consult(ctx, adviser, prompt.String(), decisionMarker, progress)
	if err != nil {
		return Advice{}, err
	}
	var answer struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
		CheckProposal
	}
	if !decodeAnswer(text, decisionMarker, &answer) || answer.Action != "check" && answer.Action != "leave" {
		return Advice{}, &CurationError{Code: "no_decision", Message: adviser.Host + " gave no decision"}
	}
	advice := Advice{Action: answer.Action, RuleID: rule.ID, Reason: truncate(normalize(answer.Reason), 300)}
	if advice.Action == "leave" {
		return advice, nil
	}
	// Only the patterns a model writes are offered here: a script would run
	// on a glance at the screen.
	answer.Script, answer.Preview = "", nil
	if err := s.tested(answer.CheckProposal); err != nil {
		return Advice{}, &CurationError{Code: "invalid_decision", Message: fmt.Sprintf("%s wrote a check that does not work: %v", adviser.Host, err)}
	}
	if repoKey, err := RepositoryKey(dir); err == nil && (rule.ScopeKind == "global" || rule.RepoKey == repoKey) {
		// Without a readable history the check is still worth offering.
		answer.Preview, _ = s.previewCheck(answer.DiffCheck, dir)
	}
	advice.Check = &answer.CheckProposal
	return advice, nil
}
