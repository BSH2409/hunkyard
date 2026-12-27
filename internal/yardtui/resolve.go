package yardtui

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// resolvePhase is where an auto resolve stands; resolveOff means none runs.
type resolvePhase int

const (
	resolveOff      resolvePhase = iota
	resolveRunning               // the model CLI is deciding
	resolvePending               // a proposal waits for y, e or n
	resolveEditing               // the form e opened is up; the proposal waits behind it
	resolveSettling              // the loop applies the outcome and reloads
	resolveShown                 // a single item's result stays until the next key
)

type resolveOutcome int

const (
	outcomeApplied resolveOutcome = iota
	outcomeDiscarded
	outcomeLeft
	outcomeCount
)

// maxResolveLog is how many finished items a run-all lists above its title.
const maxResolveLog = 4

var (
	runAllKinds = []string{"conflict", "duplicate", "observation"}
	// adviceWords says an action in a proposal, adviceDone in the run's log.
	adviceWords = map[string]string{"merge": "merge", "separate": "keep separate", "resolve": "keep one", "create": "new rule", "ignore": "ignore", "accept": "accept", "retire": "retire", "reword": "reword", "example": "example", "check": "new check"}
	adviceDone  = map[string]string{"merge": "merged", "separate": "kept separate", "resolve": "kept one", "create": "created a rule", "ignore": "ignored", "accept": "accepted", "retire": "retired", "reword": "reworded", "example": "changed the example"}
	tallyWords  = [outcomeCount]string{outcomeApplied: "applied", outcomeDiscarded: "discarded", outcomeLeft: "left as is"}
)

const (
	stoppedMessage = "Auto resolve stopped."
	goneMessage    = "This suggestion is gone; press r to reload."
)

// resolveMember is one rule of the item being resolved (id empty for an
// observation's excerpt), kept so the pane can show it after it changes.
type resolveMember struct{ id, text string }

// resolveRun is an auto resolve of one item, or of every one from *, or a
// check being written for a rule.
type resolveRun struct {
	phase    resolvePhase
	all      bool     // a run over every suggestion
	queue    []string // suggestion keys not yet started
	total    int      // the queue's length when the run began
	position int      // the item's place in the run, from 1
	key      string
	retainID string // a duplicate's suggested keep, marked until a proposal names one
	members  []resolveMember
	polish   polishRun
	isCheck  bool // the model writes a check for one rule
	elapsed  int
	notes    string
	tokens   int
	advice   preferences.Advice // Action is empty until the decision arrives
	auto     bool               // applied without a y
	outcome  resolveOutcome     // what settling records
	failure  string             // the sentence an error gave
	canLogIn bool               // the error was the adviser's login; l logs in here
	log      []string           // finished items, newest last
	tally    [outcomeCount]int
}

// showing is whether the pane shows the run; while the form e opened is
// up, the form shows instead.
func (r resolveRun) showing() bool {
	return r.phase != resolveOff && r.phase != resolveEditing
}

// tallied is "3 applied, 1 left as is", without the outcomes that did not
// happen.
func (r resolveRun) tallied() string {
	parts := []string{}
	for outcome, count := range r.tally {
		if count > 0 {
			parts = append(parts, strconv.Itoa(count)+" "+tallyWords[outcome])
		}
	}
	return strings.Join(parts, ", ")
}

// startResolve is A: auto resolve the selected item.
func (m Model) startResolve() (Model, *Effect) {
	if m.adviserProblem != "" {
		m.message = m.adviserProblem
		return m, nil
	}
	suggestion, _ := m.selectedSuggestion()
	m.resolve = resolveRun{}
	return m.startItem(suggestion)
}

// startResolveAll is *: auto resolve every conflict, duplicate and pending
// observation, in list order.
func (m Model) startResolveAll() (Model, *Effect) {
	queue := []string{}
	for _, suggestion := range m.inventory.Suggestions {
		if slices.Contains(runAllKinds, suggestion.Kind) {
			queue = append(queue, suggestion.Key)
		}
	}
	switch {
	case m.adviserProblem != "":
		m.message = m.adviserProblem
		return m, nil
	case len(queue) == 0:
		m.message = "Nothing to resolve: no conflict, duplicate or pending item."
		return m, nil
	}
	m.resolve = resolveRun{all: true, queue: queue, total: len(queue)}
	return m.nextItem()
}

// nextItem starts the next queued item that is still suggested, or ends
// the run with its tally. A polish goes on with its next proposal.
func (m Model) nextItem() (Model, *Effect) {
	if m.resolve.polish.active {
		return m.nextProposal()
	}
	for len(m.resolve.queue) > 0 {
		key := m.resolve.queue[0]
		m.resolve.queue = m.resolve.queue[1:]
		if index := m.suggestionIndex(key); index >= 0 {
			m.resolve.position = m.resolve.total - len(m.resolve.queue)
			return m.startItem(m.inventory.Suggestions[index])
		}
	}
	m.message = "Auto resolve: nothing changed."
	if tally := m.resolve.tallied(); tally != "" {
		m.message = "Auto resolve: " + tally + "."
	}
	m.resolve = resolveRun{}
	return m, nil
}

// startItem moves the cursor to suggestion and asks the loop to run the
// model CLI on it.
func (m Model) startItem(suggestion preferences.Suggestion) (Model, *Effect) {
	r := &m.resolve
	r.phase, r.key, r.retainID, r.members = resolveRunning, suggestion.Key, suggestion.RetainID, m.resolveMembers(suggestion)
	r.elapsed, r.notes, r.tokens, r.advice, r.auto, r.failure = 0, "", 0, preferences.Advice{}, false, ""
	m.suggestionCursor, m.member = max(0, m.suggestionIndex(suggestion.Key)), 0
	m.showMenu, m.menuCursor, m.message = false, 0, ""
	return m, &Effect{Kind: effectAdvise, SuggestionKey: suggestion.Key}
}

func (m Model) resolveMembers(suggestion preferences.Suggestion) []resolveMember {
	if suggestion.Kind == "observation" {
		return []resolveMember{{text: `"` + m.observation(suggestion.ObservationID).Excerpt + `"`}}
	}
	members := []resolveMember{}
	for _, id := range suggestion.RuleIDs {
		text := id
		if rule, ok := m.rule(id); ok {
			text = rule.Directive
		}
		members = append(members, resolveMember{id: id, text: text})
	}
	return members
}

func (m Model) suggestionIndex(key string) int {
	return slices.IndexFunc(m.inventory.Suggestions, func(s preferences.Suggestion) bool { return s.Key == key })
}

// AdviceProgress takes the model CLI's notes and thinking totals, in the
// order they arrived.
func (m Model) AdviceProgress(events ...preferences.AdviceEvent) (Model, *Effect) {
	if m.resolve.phase != resolveRunning {
		return m, nil
	}
	for _, event := range events {
		switch event.Kind {
		case "thinking":
			m.resolve.tokens = event.Tokens
		case "note":
			m.resolve.notes += event.Text
		case "batch":
			m = m.polishCallStarted()
		}
	}
	return m, nil
}

// Elapsed is how many seconds the running call has taken.
func (m Model) Elapsed(seconds int) (Model, *Effect) {
	if m.resolve.phase == resolveRunning {
		m.resolve.elapsed = seconds
	}
	return m, nil
}

// AdviceFinished takes the decision, or the error that ended the call. A
// decision that cannot stop a rule applying or add one is applied at once;
// the others wait for y.
func (m Model) AdviceFinished(advice preferences.Advice, err error) (Model, *Effect) {
	if m.resolve.phase != resolveRunning {
		return m, nil
	}
	if err != nil {
		return m.callFailed(err), nil
	}
	m.resolve.advice = advice
	switch {
	case advice.Action == "leave":
		return m.settle(outcomeLeft)
	case advice.NeedsConfirmation():
		m.resolve.phase = resolvePending
		return m, nil
	}
	m.resolve.auto = true
	return m.apply()
}

// apply asks the loop to apply the decision.
func (m Model) apply() (Model, *Effect) {
	effect := adviceEffect(m.resolve.advice, m.inventory)
	if effect == nil {
		return m.failed(goneMessage), nil
	}
	m.resolve.phase, m.resolve.outcome = resolveSettling, outcomeApplied
	return m, effect
}

// settle ends an item that changes no rule. A single item's leave stays on
// screen and its discard ends the run; in a run-all the inventory is read
// again before the next item.
func (m Model) settle(outcome resolveOutcome) (Model, *Effect) {
	switch {
	case m.resolve.all:
		m.resolve.phase, m.resolve.outcome = resolveSettling, outcome
		return m, &Effect{Kind: effectReload}
	case outcome == outcomeDiscarded:
		m.resolve, m.message = resolveRun{}, "Proposal discarded."
	default:
		m.resolve.phase = resolveShown
	}
	return m, nil
}

// callFailed shows the error that ended a model call; when it is the
// adviser's login, l logs in here.
func (m Model) callFailed(err error) Model {
	m = m.failed(err.Error())
	var refusal *preferences.CurationError
	m.resolve.canLogIn = errors.As(err, &refusal) && refusal.Code == "not_logged_in"
	return m
}

// failed shows sentence in place of the decision and stops a run-all.
func (m Model) failed(sentence string) Model {
	m.resolve.phase, m.resolve.failure, m.resolve.queue = resolveShown, sentence, nil
	return m
}

// settled records the item the loop has applied and reloaded, then starts
// the next one of a run-all. A single item applied by itself stays on
// screen; one the user confirmed ends with the curation's status.
func (m Model) settled(status string, err error) (Model, *Effect) {
	r := &m.resolve
	if err != nil {
		return m.failed(err.Error()), nil
	}
	r.tally[r.outcome]++
	switch {
	case r.all:
		r.log = append(slices.Clone(r.log[max(0, len(r.log)-maxResolveLog+1):]), m.logLine())
		return m.nextItem()
	case r.auto:
		r.phase = resolveShown
	default:
		m.resolve, m.message = resolveRun{}, status
	}
	return m, nil
}

// logLine is "✓ kept separate · Prefix commit subjects with the…"; a
// decision that keeps or acts on one member names that member as told
// apart from the others.
func (m Model) logLine() string {
	r := m.resolve
	what := map[resolveOutcome]string{outcomeApplied: "✓ " + adviceDone[r.advice.Action], outcomeDiscarded: "✗ discarded", outcomeLeft: "– left as is"}[r.outcome]
	if index := r.memberIndex(r.advice.RuleID); index >= 0 {
		return what + " · " + distinguishing(r.memberTexts(), index)
	}
	if len(r.members) == 0 {
		return what
	}
	return what + " · " + firstWords(r.members[0].text)
}

// updateResolve takes a key while a run is on screen: esc stops it, y, e
// and n answer a proposal, and a shown result goes on any key. Every other
// key does nothing, so a stray key cannot change rules mid-run.
func (m Model) updateResolve(key termui.Key) (Model, *Effect) {
	name := termui.KeyName(key)
	switch m.resolve.phase {
	case resolveShown:
		if name == "l" && m.resolve.canLogIn {
			again := m.resolve.againHint()
			m = m.dismissed()
			m.afterLogin = again
			return m, &Effect{Kind: effectLogin}
		}
		return m.dismissed(), nil
	case resolveEditing:
		return m.updateEditing(key)
	case resolveRunning:
		if name == "esc" {
			return m.stopped(), &Effect{Kind: effectStopAdvice}
		}
	case resolvePending:
		switch {
		case name == "esc":
			return m.stopped(), nil
		case name == "y":
			return m.apply()
		case name == "n":
			return m.settle(outcomeDiscarded)
		case name == "e" && m.resolve.editable():
			return m.editProposal()
		}
	}
	return m, nil
}

// editable is whether e can open the proposal in a form.
func (r resolveRun) editable() bool {
	return slices.Contains([]string{"merge", "create", "reword", "example"}, r.advice.Action)
}

func (m Model) stopped() Model {
	if m.resolve.polish.active {
		return m.polishStopped()
	}
	m.message = stoppedMessage
	if m.resolve.isCheck {
		m.message = checkStoppedMessage
	}
	if tally := m.resolve.tallied(); tally != "" {
		m.message = "Auto resolve stopped: " + tally + "."
	}
	m.resolve = resolveRun{}
	return m
}

// dismissed closes a shown result; a run-all that an error stopped leaves
// its tally in the footer. A polish goes on with its next proposal.
func (m Model) dismissed() Model {
	if m.resolve.polish.active {
		return m.polishDismissed()
	}
	m.message = ""
	if tally := m.resolve.tallied(); m.resolve.all && tally != "" {
		m.message = "Auto resolve: " + tally + "."
	}
	m.resolve = resolveRun{}
	return m
}

// editProposal opens the merge or create form filled from the proposal.
func (m Model) editProposal() (Model, *Effect) {
	advice := m.resolve.advice
	if m.resolve.polish.active {
		return m.editPolishProposal()
	}
	index := m.suggestionIndex(m.resolve.key)
	if index < 0 {
		return m.failed(goneMessage), nil
	}
	suggestion := m.inventory.Suggestions[index]
	proposed := scope{advice.ScopeKind, advice.RepoKey}
	if advice.Action == "merge" {
		m = m.startMerge(suggestion.RuleIDs, advice.RuleID, proposed)
		m.form.proposedDirective = advice.Directive
	} else {
		m = m.startCreate(suggestion.ObservationID)
		if m.form.kind == formCreate {
			m.form.input, m.form.choice, m.form.checked = advice.Directive, scopeIndex(m.form.scopes, proposed), sortedUnique(advice.Surfaces)
		}
	}
	m.form.withProposedExample(advice.Example)
	if m.form.kind == "" {
		return m.failed(m.message), nil
	}
	m.resolve.phase = resolveEditing
	return m, nil
}

// updateEditing runs the form e opened. Finishing it applies the result as
// the decision; cancelling or declining it returns to the proposal.
func (m Model) updateEditing(key termui.Key) (Model, *Effect) {
	m.message = ""
	m, effect := m.updateForm(key)
	switch {
	case m.form.kind != "":
	case effect == nil:
		m.resolve.phase, m.message = resolvePending, ""
	default:
		m.resolve.phase, m.resolve.outcome = resolveSettling, outcomeApplied
	}
	return m, effect
}

// resolveClicked is a click while the run is on screen: a shown result goes,
// a footer hint presses its key, and other clicks do nothing.
func (m Model) resolveClicked(target termui.Click, hit bool) (Model, *Effect) {
	switch {
	case hit && target.Kind == termui.ClickKey:
		return m.Update(termui.KeyNamed(target.Key))
	case m.resolve.phase == resolveShown:
		return m.dismissed(), nil
	}
	return m, nil
}

// LoggedIn takes how logging the adviser's CLI in went.
func (m Model) LoggedIn(err error) (Model, *Effect) {
	m.message = "Logged in. " + m.afterLogin
	m.afterLogin = ""
	if err != nil {
		m.message = "Login did not finish: " + err.Error()
	}
	return m, nil
}
