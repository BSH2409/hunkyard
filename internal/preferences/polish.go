package preferences

import (
	"cmp"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// polishSkill is the hunkyard-preferences-polish skill as it ships;
// `go generate ./...` copies it here from integrations/preferences-polish.
//
//go:embed assets/polish-skill.md
var polishSkill string

//go:embed assets/polish-answer.md
var polishAnswer string

const (
	polishMarker = "PROPOSALS:"
	// polishAgentHeading starts the part of the skill that tells an agent
	// in a session where to read the rules and how to report. The Yard
	// sends the rules itself and asks for polishAnswer's format instead.
	polishAgentHeading = "\n## In an agent session\n"
	// polishExampleRunes bounds what the developer said that is sent with a rule.
	polishExampleRunes = 200
)

// polishBatchRules is the most rules one model call reviews. A call can
// only merge the rules it sees, so the cap is as high as a model still
// compares every rule with every other and answers inside the call's
// timeout.
var polishBatchRules = 80

// PolishScope is the scope a polish covers: global, one repository, or,
// as the zero value, every scope.
type PolishScope struct {
	ScopeKind string `json:"scope_kind"`
	RepoKey   string `json:"repo_key,omitempty"`
}

// PolishBatch is the rules one model call of a polish reviews, scope after
// scope.
type PolishBatch struct{ Rules []InventoryRule }

// Scopes is the scopes of the batch's rules, in order.
func (b PolishBatch) Scopes() []PolishScope {
	scopes := []PolishScope{}
	for _, r := range b.Rules {
		if scope := (PolishScope{r.ScopeKind, r.RepoKey}); !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	return scopes
}

// PolishResult is what a polish run proposes. Each proposal is an Advice
// without a SuggestionKey whose Action is merge (RuleID kept, MergedIDs
// folded into it, Directive the new wording or empty to keep the kept
// rule's, ScopeKind global when the scope changes), reword (RuleID,
// Directive) or example (RuleID, Example only). A merge or reword may
// carry an Example too.
type PolishResult struct {
	Proposals []Advice
	Dropped   int // proposals the model made that the Yard cannot apply
	Rules     int // rules the finished calls reviewed
}

// isPolishable is whether r is a live personal rule: not imported, and not
// retired or merged into another.
func isPolishable(r InventoryRule) bool {
	return r.IsEditable && r.Status != "superseded"
}

// PolishBatches is the model calls a polish of scope makes: the live
// personal rules by scope, global first, a call taking whole scopes while
// they fit polishBatchRules. A scope with more rules is split evenly, its
// rules ordered by surface so that rules on one subject share a call.
func PolishBatches(inventory Inventory, scope PolishScope) []PolishBatch {
	rules := []InventoryRule{}
	for _, r := range inventory.Rules {
		if isPolishable(r) && (scope == PolishScope{} || scope == PolishScope{r.ScopeKind, r.RepoKey}) {
			rules = append(rules, r)
		}
	}
	slices.SortStableFunc(rules, func(a, b InventoryRule) int {
		return cmp.Or(
			cmp.Compare(a.RepoKey, b.RepoKey), // global has no repository key
			slices.Compare(a.Surfaces, b.Surfaces),
			strings.Compare(strings.ToLower(a.Directive), strings.ToLower(b.Directive)),
			strings.Compare(a.ID, b.ID),
		)
	})
	batches := []PolishBatch{}
	open := []InventoryRule{}
	flush := func() {
		if len(open) > 0 {
			batches, open = append(batches, PolishBatch{open}), nil
		}
	}
	for len(rules) > 0 {
		end := 1
		for end < len(rules) && rules[end].RepoKey == rules[0].RepoKey && rules[end].ScopeKind == rules[0].ScopeKind {
			end++
		}
		group := rules[:end]
		rules = rules[end:]
		if len(open)+len(group) > polishBatchRules {
			flush()
		}
		for calls := (len(group) + polishBatchRules - 1) / polishBatchRules; calls > 1; calls-- {
			size := (len(group) + calls - 1) / calls
			batches, group = append(batches, PolishBatch{group[:size]}), group[size:]
		}
		open = append(open, group...)
	}
	flush()
	return batches
}

// Polish asks the adviser's CLI to review the live personal rules of scope
// and returns the merges and rewordings it proposes, validated. It changes
// no rule and records nothing: applying a proposal is the caller's job.
// progress, when not nil, gets a "batch" event as each model call starts,
// then that call's notes and thinking as they arrive. When a call fails
// after others finished, their proposals come back with the error. A
// cancelled ctx stops the CLI and returns ctx's error.
func (s *Store) Polish(ctx context.Context, adviser Adviser, scope PolishScope, progress func(AdviceEvent)) (PolishResult, error) {
	inventory, err := s.Inventory("")
	if err != nil {
		return PolishResult{}, err
	}
	batches := PolishBatches(inventory, scope)
	if len(batches) == 0 {
		return PolishResult{}, &CurationError{Code: "nothing_to_polish", Message: "There are no rules of your own to polish here."}
	}
	result := PolishResult{}
	for _, batch := range batches {
		if progress != nil {
			progress(AdviceEvent{Kind: "batch"})
		}
		if err := s.polishBatch(ctx, adviser, batch, progress, &result); err != nil {
			return result, err
		}
	}
	return result, nil
}

// polishBatch makes the model call for batch and adds its validated
// proposals to result.
func (s *Store) polishBatch(ctx context.Context, adviser Adviser, batch PolishBatch, progress func(AdviceEvent), result *PolishResult) error {
	text, err := s.consult(ctx, adviser, polishPrompt(batch), polishMarker, progress)
	if err != nil {
		return err
	}
	proposals, dropped, err := parsePolish(text, batch)
	if err != nil {
		return &CurationError{Code: "no_decision", Message: adviser.Host + " gave no proposals"}
	}
	result.Proposals = append(result.Proposals, proposals...)
	result.Dropped += dropped
	result.Rules += len(batch.Rules)
	return nil
}

// polishMethod is the skill's method: its text without the front matter
// and the part for an agent session.
func polishMethod() string {
	method := polishSkill
	if _, afterOpening, ok := strings.Cut(method, "---\n"); ok {
		_, method, _ = strings.Cut(afterOpening, "\n---\n")
	}
	method, _, _ = strings.Cut(method, polishAgentHeading)
	return strings.TrimSpace(method) + "\n"
}

// polishPrompt is the skill's method, the rule-writing convention it judges
// by, how to answer the Yard, and the batch's rules under their scopes.
func polishPrompt(batch PolishBatch) string {
	var prompt strings.Builder
	prompt.WriteString(polishMethod())
	prompt.WriteString("\n" + ruleWritingSection() + "\n")
	prompt.WriteString(polishAnswer)
	prompt.WriteString("\n## The rules\n\nEvery ID below is one you may use.\n")
	scope := PolishScope{}
	for _, r := range batch.Rules {
		if ruleScope := (PolishScope{r.ScopeKind, r.RepoKey}); ruleScope != scope {
			scope = ruleScope
			fmt.Fprintf(&prompt, "\n### Scope: %s\n", strings.TrimSpace(r.ScopeKind+" "+r.RepoKey))
		}
		status := r.Status
		if r.IsPinned {
			status += ", pinned"
		}
		fmt.Fprintf(&prompt, "\nID: %s\nDirective: %s\nSurfaces: %s\nStatus: %s\nEvidence: %d observations in %d sessions, %d explicit\n", r.ID, r.Directive, cmp.Or(strings.Join(r.Surfaces, ", "), "none"), status, r.Observations, r.Sessions, r.Explicit)
		writeRuleExample(&prompt, r.Example)
		if len(r.Examples) > 0 {
			fmt.Fprintf(&prompt, "The developer said: %s\n", truncate(normalize(r.Examples[0]), polishExampleRunes))
		}
	}
	return prompt.String()
}

// parsePolish finds the proposals in a model's final text and returns the
// ones the Yard can apply to the batch's rules, and how many it dropped. It
// is an error when the text has no list of proposals; an empty list is the
// answer that nothing needs changing.
func parsePolish(text string, batch PolishBatch) (proposals []Advice, dropped int, err error) {
	var answer struct {
		Proposals *[]Advice `json:"proposals"`
	}
	if !decodeAnswer(text, polishMarker, &answer) || answer.Proposals == nil {
		return nil, 0, errNoDecision
	}
	rules := map[string]InventoryRule{}
	for _, r := range batch.Rules {
		rules[r.ID] = r
	}
	proposed := map[string]bool{}
	for _, proposal := range *answer.Proposals {
		if validatePolish(&proposal, rules, proposed) != nil {
			dropped++
			continue
		}
		proposals = append(proposals, proposal)
	}
	return proposals, dropped, nil
}

// validatePolish checks one proposal against the rules the model was sent
// and normalizes it in place: the fields its action does not use are
// dropped, and so is a scope that is the kept rule's own. An invalid
// example is dropped from a merge or reword, which stands without it, and
// takes an example proposal with it. proposed is the rules earlier
// proposals touch; a valid proposal adds its own.
func validatePolish(proposal *Advice, rules map[string]InventoryRule, proposed map[string]bool) error {
	if !slices.Contains([]string{"merge", "reword", "example"}, proposal.Action) {
		return fmt.Errorf("%q is not merge, reword or example", proposal.Action)
	}
	kept, ok := rules[proposal.RuleID]
	if !ok {
		return fmt.Errorf("%q is not one of the rules", proposal.RuleID)
	}
	proposal.SuggestionKey, proposal.Surfaces, proposal.ExampleDropped = "", nil, ""
	proposal.Reason = truncate(normalize(proposal.Reason), 300)
	if proposal.Action == "merge" {
		if err := checkPolishMerge(proposal, kept, rules); err != nil {
			return err
		}
	} else {
		if len(proposal.MergedIDs) > 0 {
			return errors.New("a reword or an example names one rule")
		}
		proposal.ScopeKind, proposal.RepoKey = "", ""
	}
	if err := checkPolishExample(proposal, kept); err != nil {
		return err
	}
	members := append([]string{proposal.RuleID}, proposal.MergedIDs...)
	for _, id := range members {
		if proposed[id] {
			return fmt.Errorf("rule %s is already in another proposal", id)
		}
	}
	if proposal.Directive != "" || proposal.Action == "reword" {
		directive, err := checkedDirective(proposal.Directive, proposal.RuleID)
		if err != nil {
			return errors.New("the wording must be 1 to 240 characters with no private details")
		}
		if proposal.Action == "reword" && directive == normalize(kept.Directive) {
			return errors.New("the wording is the rule's own")
		}
		proposal.Directive = directive
	}
	for _, id := range members {
		proposed[id] = true
	}
	return nil
}

// checkPolishExample settles the example a proposal gives against kept's.
// A reword that keeps the wording and gives an example is an example
// proposal, which needs an example that changes the rule's.
func checkPolishExample(proposal *Advice, kept InventoryRule) error {
	if wording := normalize(proposal.Directive); proposal.Action == "reword" && proposal.Example != nil && (wording == "" || wording == normalize(kept.Directive)) {
		proposal.Action = "example"
	}
	changes := settleProposedExample(proposal, kept.Example)
	switch {
	case proposal.Action != "example" || changes:
	case proposal.ExampleDropped != "":
		return errors.New(proposal.ExampleDropped)
	default:
		return errors.New("the example is the rule's own")
	}
	if proposal.Action == "example" {
		proposal.Directive = ""
	}
	return nil
}

// checkPolishMerge checks the rules a merge folds into kept and its scope:
// rules of one scope stay there or become global, and rules of several
// scopes merge only into a rule the proposal says is global.
func checkPolishMerge(proposal *Advice, kept InventoryRule, rules map[string]InventoryRule) error {
	if len(proposal.MergedIDs) == 0 {
		return errors.New("a merge needs the rules to fold into the kept rule")
	}
	isOneScope := true
	for i, id := range proposal.MergedIDs {
		merged, ok := rules[id]
		switch {
		case !ok:
			return fmt.Errorf("%q is not one of the rules", id)
		case id == proposal.RuleID || slices.Contains(proposal.MergedIDs[:i], id):
			return fmt.Errorf("rule %s is named twice", id)
		}
		isOneScope = isOneScope && merged.ScopeKind == kept.ScopeKind && merged.RepoKey == kept.RepoKey
	}
	switch {
	case proposal.ScopeKind == "global":
		proposal.RepoKey = ""
		if isOneScope && kept.ScopeKind == "global" {
			proposal.ScopeKind = ""
		}
	case !isOneScope:
		return errors.New("rules of different scopes merge only into a global rule")
	case proposal.ScopeKind == "" || proposal.ScopeKind == kept.ScopeKind && cmp.Or(proposal.RepoKey, kept.RepoKey) == kept.RepoKey:
		proposal.ScopeKind, proposal.RepoKey = "", ""
	default:
		return errors.New("a merge keeps its rules' scope or becomes global")
	}
	return nil
}
