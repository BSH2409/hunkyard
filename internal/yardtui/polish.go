package yardtui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

type polishRun struct {
	active    bool
	adviser   string
	batches   []preferences.PolishBatch
	call      int
	proposals []preferences.Advice
	dropped   int
}

// The other filters do not narrow a polish, which needs a scope's whole set of
// rules to find the ones that overlap.
func (m Model) polishScope() preferences.PolishScope {
	switch m.scopeFilter {
	case "":
		return preferences.PolishScope{}
	case "global":
		return preferences.PolishScope{ScopeKind: "global"}
	}
	return preferences.PolishScope{ScopeKind: "repository", RepoKey: m.scopeFilter}
}

func (m Model) polishScopeName() string {
	return cmp.Or(repoShortName(m.scopeFilter), "all scopes")
}

func polishExtent(batches []preferences.PolishBatch) (rules, scopes int) {
	seen := []preferences.PolishScope{}
	for _, batch := range batches {
		rules += len(batch.Rules)
		seen = append(seen, batch.Scopes()...)
	}
	slices.SortFunc(seen, func(a, b preferences.PolishScope) int {
		return cmp.Or(cmp.Compare(a.ScopeKind, b.ScopeKind), cmp.Compare(a.RepoKey, b.RepoKey))
	})
	return rules, len(slices.Compact(seen))
}

func (m Model) startPolish() (Model, *Effect) {
	batches := preferences.PolishBatches(m.inventory, m.polishScope())
	switch _, scopes := polishExtent(batches); {
	case m.adviserProblem != "":
		m.message = m.adviserProblem
	case len(batches) == 0:
		m.message = "No rules of your own to polish in " + m.polishScopeName() + "."
	case scopes > 1:
		m.showMenu, m.menuCursor = false, 0
		m.form = form{kind: formPolish, step: stepConfirm, choice: termui.AnswerNo}
	default:
		return m.beginPolish()
	}
	return m, nil
}

func (m Model) polishQuestion(width int) []termui.Line {
	batches := preferences.PolishBatches(m.inventory, m.polishScope())
	rules, scopes := polishExtent(batches)
	covers := termui.Plural(rules, "rule") + " in " + strconv.Itoa(scopes) + " scopes go to " + m.polishAdviserLabel + " in " + termui.Plural(len(batches), "call") + "."
	lines := append([]termui.Line{termui.Plain("Polish every scope?")}, termui.PlainLines(termui.Wrap(covers, width))...)
	for _, text := range termui.Wrap("To polish one scope, show it with o first. No rule changes until you apply a proposal.", width) {
		lines = append(lines, termui.Dim(text))
	}
	return lines
}

func (m Model) beginPolish() (Model, *Effect) {
	scope := m.polishScope()
	batches := preferences.PolishBatches(m.inventory, scope)
	m.form = form{}
	m.resolve = resolveRun{phase: resolveRunning, all: true, polish: polishRun{active: true, adviser: m.polishAdviserLabel, batches: batches}}
	if len(batches) > 0 {
		m.resolve.members = []resolveMember{{text: batchLabel(batches[0])}}
	}
	m.showMenu, m.menuCursor, m.message = false, 0, ""
	return m, &Effect{Kind: effectPolish, ScopeKind: scope.ScopeKind, RepoKey: scope.RepoKey}
}

func batchLabel(batch preferences.PolishBatch) string {
	names := []string{}
	for _, s := range batch.Scopes() {
		names = append(names, scopeName(scope{s.ScopeKind, s.RepoKey}))
	}
	return strings.Join(names, ", ") + " · " + termui.Plural(len(batch.Rules), "rule")
}

func (m Model) polishCallStarted() Model {
	r := &m.resolve
	if !r.polish.active || r.phase != resolveRunning {
		return m
	}
	r.polish.call++
	r.notes, r.tokens = "", 0
	if r.polish.call <= len(r.polish.batches) {
		r.members = []resolveMember{{text: batchLabel(r.polish.batches[r.polish.call-1])}}
	}
	return m
}

func (r resolveRun) polishTitle() termui.Line {
	label := r.polish.adviser
	if r.position > 0 {
		return termui.Line{{Text: "Polished with " + label, Attr: termui.AttrBold}, {Text: " · " + strconv.Itoa(r.position) + " of " + strconv.Itoa(r.total), Attr: termui.AttrDim}}
	}
	detail := " · " + strconv.Itoa(r.elapsed) + "s"
	if calls := len(r.polish.batches); calls > 1 {
		detail += " · call " + strconv.Itoa(max(1, r.polish.call)) + " of " + strconv.Itoa(calls)
	}
	return termui.Line{{Text: "Polishing with " + label, Attr: termui.AttrBold}, {Text: detail, Attr: termui.AttrDim}}
}

func (m Model) PolishFinished(result preferences.PolishResult, err error) (Model, *Effect) {
	r := &m.resolve
	if !r.polish.active || r.phase != resolveRunning {
		return m, nil
	}
	r.polish.proposals, r.polish.dropped = result.Proposals, result.Dropped
	r.total = len(result.Proposals)
	switch {
	case err != nil:
		m = m.callFailed(err)
		if total := m.resolve.total; total > 0 {
			m.resolve.failure += "; the calls that finished made " + termui.Plural(total, "proposal") + ", shown next."
		}
		return m, nil
	case r.total == 0:
		r.phase, r.advice = resolveShown, preferences.Advice{Action: "leave", Reason: "No change proposed for the " + termui.Plural(result.Rules, "rule") + " reviewed."}
		if result.Dropped > 0 {
			r.advice.Reason = "None of the " + termui.Plural(result.Dropped, "change") + " proposed can be applied to the rules as they are."
		}
		return m, nil
	}
	return m.nextProposal()
}

func (m Model) nextProposal() (Model, *Effect) {
	r := &m.resolve
	for len(r.polish.proposals) > 0 {
		proposal := r.polish.proposals[0]
		r.polish.proposals = r.polish.proposals[1:]
		r.position = r.total - len(r.polish.proposals)
		members, ok := m.proposalMembers(proposal)
		if !ok {
			r.polish.dropped++
			continue
		}
		r.phase, r.advice, r.members = resolvePending, proposal, members
		r.key, r.retainID, r.elapsed, r.notes, r.tokens, r.auto, r.failure = "", "", 0, "", 0, false, ""
		m.showMenu, m.menuCursor, m.message = false, 0, ""
		if index := slices.IndexFunc(m.visibleRules(), func(rule preferences.InventoryRule) bool { return rule.ID == proposal.RuleID }); index >= 0 {
			m.ruleCursor = index
		}
		return m, nil
	}
	m.message = r.polishEnded("Polish", "Polish: nothing changed.")
	m.resolve = resolveRun{}
	return m, nil
}

func (m Model) proposalMembers(proposal preferences.Advice) ([]resolveMember, bool) {
	members := []resolveMember{}
	for _, id := range append([]string{proposal.RuleID}, proposal.MergedIDs...) {
		rule, ok := m.rule(id)
		if !ok || !rule.IsEditable || !isLive(rule) {
			return nil, false
		}
		members = append(members, resolveMember{id: id, text: rule.Directive})
	}
	return members, true
}

func polishEffect(proposal preferences.Advice, rules []preferences.InventoryRule) *Effect {
	if proposal.Action == "merge" {
		return mergeEffect(proposal, append([]string{proposal.RuleID}, proposal.MergedIDs...), rules)
	}
	if !slices.ContainsFunc(rules, func(rule preferences.InventoryRule) bool { return rule.ID == proposal.RuleID }) {
		return nil
	}
	return &Effect{Kind: effectEdit, RuleID: proposal.RuleID, Edit: preferences.RuleEdit{Directive: proposal.Directive, Example: proposal.Example}}
}

func (m Model) editPolishProposal() (Model, *Effect) {
	proposal := m.resolve.advice
	switch proposal.Action {
	case "merge":
		m = m.startMerge(append([]string{proposal.RuleID}, proposal.MergedIDs...), proposal.RuleID, scope{proposal.ScopeKind, proposal.RepoKey})
		m.form.proposedDirective = proposal.Directive
	case "example":
		rule, ok := m.rule(proposal.RuleID)
		if !ok {
			return m.failed(goneMessage), nil
		}
		m = m.startExample(rule)
		if example := proposal.Example; example.IsRemoval() {
			m.form.choice = exampleRemove
		} else {
			m.form.step, m.form.exampleDraft, m.form.input = stepPrefer, *example, example.Prefer
		}
		m.resolve.phase = resolveEditing
		return m, nil
	default:
		m.form = form{kind: formEdit, step: stepText, ruleID: proposal.RuleID, input: proposal.Directive}
	}
	m.form.withProposedExample(proposal.Example)
	m.resolve.phase = resolveEditing
	return m, nil
}

func (r resolveRun) againHint() string {
	switch {
	case r.polish.active:
		return "Press P to polish again."
	case r.isCheck:
		return "Press W to write the check again."
	}
	return "Press A to resolve the item again."
}

func (r resolveRun) polishEnded(how, nothing string) string {
	parts := []string{}
	if tally := r.tallied(); tally != "" {
		parts = append(parts, tally)
	}
	if r.polish.dropped > 0 {
		parts = append(parts, strconv.Itoa(r.polish.dropped)+" dropped")
	}
	if len(parts) == 0 {
		return nothing
	}
	return how + ": " + strings.Join(parts, ", ") + "."
}

func (m Model) polishStopped() Model {
	m.message = m.resolve.polishEnded("Polish stopped", "Polish stopped.")
	m.resolve = resolveRun{}
	return m
}

func (m Model) polishDismissed() Model {
	if r := &m.resolve; r.failure != "" && r.position > 0 {
		r.tally[outcomeLeft]++
	}
	m, _ = m.nextProposal()
	return m
}
