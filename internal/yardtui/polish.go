package yardtui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// polishRun is what makes a resolveRun a polish: the model's calls over
// the rules of the scope the Rules tab shows, then a walk over the
// proposals they made, each a PROPOSAL that waits for y, e or n. The run is
// a run over a queue (all is set), so settling an item moves on by itself.
type polishRun struct {
	active    bool
	adviser   string                    // the label of the adviser the run began with
	batches   []preferences.PolishBatch // the calls, as planned when the run began
	call      int                       // the call running, from 1
	proposals []preferences.Advice      // made and not yet shown
	dropped   int                       // made, but not ones the Yard can apply to the rules as they are
}

// polishScope is the scope the Rules tab's scope filter shows: every scope
// when the filter is off. The other filters do not narrow a polish, which
// needs a scope's whole set of rules to find the ones that overlap.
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

// polishExtent is how many rules and scopes the calls cover.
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

// startPolish is P: polish the rules of the scope the tab shows. A polish
// of several scopes says how much it covers and asks first.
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

// polishQuestion is what the confirmation of a polish of several scopes
// says it covers.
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

// beginPolish asks the loop to run the model CLI on the scope's rules.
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

// batchLabel is "global, milo · 75 rules".
func batchLabel(batch preferences.PolishBatch) string {
	names := []string{}
	for _, s := range batch.Scopes() {
		names = append(names, scopeName(scope{s.ScopeKind, s.RepoKey}))
	}
	return strings.Join(names, ", ") + " · " + termui.Plural(len(batch.Rules), "rule")
}

// polishCallStarted shows the next call's scopes in place of the last
// call's notes.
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

// polishTitle is "Polishing with claude · haiku" with the seconds and, when
// there are several, the call; once the proposals are walked, "Polished
// with claude · haiku" and the proposal's place among them.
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

// PolishFinished takes the proposals of a polish run, or the error that
// ended it, and starts the walk. Proposals that calls made before a
// failure are walked after the failure is read. Nothing is applied here:
// every proposal waits for y.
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

// nextProposal shows the next proposal whose rules are all still live, or
// ends the run with its tally.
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

// proposalMembers is the rules a proposal touches, the kept one first; it
// is not ok when one of them is gone, retired, merged away or imported.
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

// polishEffect is the Effect that applies a polish proposal: the merge of
// the rules it names, or the edit that rewords its rule or changes its
// example. It is nil when the rule kept or edited is gone.
func polishEffect(proposal preferences.Advice, rules []preferences.InventoryRule) *Effect {
	if proposal.Action == "merge" {
		return mergeEffect(proposal, append([]string{proposal.RuleID}, proposal.MergedIDs...), rules)
	}
	if !slices.ContainsFunc(rules, func(rule preferences.InventoryRule) bool { return rule.ID == proposal.RuleID }) {
		return nil
	}
	return &Effect{Kind: effectEdit, RuleID: proposal.RuleID, Edit: preferences.RuleEdit{Directive: proposal.Directive, Example: proposal.Example}}
}

// editPolishProposal opens the merge form, the directive editor or the
// example form filled from the proposal; the example a merge or reword
// gives follows its wording.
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

// againHint is what the footer says to press after a login that the run's
// failure asked for.
func (r resolveRun) againHint() string {
	switch {
	case r.polish.active:
		return "Press P to polish again."
	case r.isCheck:
		return "Press W to write the check again."
	}
	return "Press A to resolve the item again."
}

// polishEnded is how the footer sums a polish up: how and its tally, as
// "Polish: 2 applied, 1 discarded, 1 dropped.", or nothing when no
// proposal was settled or dropped.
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

// polishDismissed closes what a polish showed until a key: a failure or
// that nothing was proposed. A proposal that could not be applied counts as
// left as is, and the walk goes on with the next one.
func (m Model) polishDismissed() Model {
	if r := &m.resolve; r.failure != "" && r.position > 0 {
		r.tally[outcomeLeft]++
	}
	m, _ = m.nextProposal()
	return m
}
