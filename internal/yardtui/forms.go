package yardtui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/preferences"
)

type formKind string

const (
	formPolish   formKind = "polish" // the question before a polish of several scopes
	formSearch   formKind = "search"
	formEdit     formKind = "edit"
	formSurfaces formKind = "surfaces"
	formRescope  formKind = "rescope"
	formRetire   formKind = "retire"
	formMerge    formKind = "merge"
	formCreate   formKind = "create"
	formAdviser  formKind = "adviser"
)

// formStep is the widget the form shows now: a text editor, a chooser over
// members or scopes, a surfaces checklist, or a Yes/No confirmation.
type formStep string

const (
	stepText     formStep = "text"
	stepRetained formStep = "retained"
	stepScope    formStep = "scope"
	stepSurfaces formStep = "surfaces"
	stepConfirm  formStep = "confirm"
	// The AI and model picker's choosers; its model id field is stepText.
	stepUse    formStep = "use"
	stepHost   formStep = "host"
	stepModel  formStep = "model"
	stepEffort formStep = "effort"
)

// A confirmation's answers, in the order the chooser shows them; No is
// selected first.
const (
	confirmYes = iota
	confirmNo
	confirmCount
)

var declinedMessages = map[formKind]string{
	formRetire: "Rule not retired.",
	formMerge:  "Rules not merged.",
	formCreate: "Rule not created.",
	formPolish: "Polish not started.",
}

type scope struct{ kind, repoKey string }

func scopeOf(rule preferences.InventoryRule) scope {
	return scope{rule.ScopeKind, rule.RepoKey}
}

// form is an open dialog; the zero form (empty kind) means none is open.
type form struct {
	kind          formKind
	step          formStep
	ruleID        string // the rule being changed
	observationID string
	input         string                    // stepText
	members       []string                  // stepRetained: the rules being merged
	retained      preferences.InventoryRule // merge, once chosen
	scopes        []scope                   // stepScope options
	options       []string                  // stepSurfaces options
	checked       []string                  // stepSurfaces: sorted checked options
	choice        int                       // cursor of stepRetained, stepScope, stepSurfaces and stepConfirm
	directive     string                    // merge and create, once confirmed
	scope         scope                     // merge: prefilled from the suggestion until chosen; create: chosen
	fromMarks     bool                      // a merge of marked rules clears the marks
	batch         []string                  // retire and rescope: the marked items the form is for
	// proposedDirective is the wording an auto-resolve proposal gives a
	// merge; the text step starts from it instead of the kept rule's.
	proposedDirective string
	adviser           preferences.Adviser // the AI and model picker's choice so far
	adviserFor        config.AdviserUse   // the jobs the picker's choice is for
	// exampleSteps adds the prefer and avoid steps after the wording;
	// exampleDraft prefills them and holds what they confirm. example is
	// the change the form ends with: nil leaves the rule's example.
	exampleSteps bool
	exampleDraft preferences.RuleExample
	example      *preferences.RuleExample
}

func (f form) choiceCount() int {
	switch f.step {
	case stepRetained:
		return len(f.members)
	case stepScope:
		return len(f.scopes)
	case stepConfirm:
		return confirmCount
	case stepExampleChoice:
		return exampleChoiceCount
	}
	return len(f.options)
}

func (m Model) updateForm(key Key) (Model, *Effect) {
	name := keyName(key)
	switch {
	case name == "esc":
		m.form = form{}
	case name == "enter" && m.form.kind == formAdviser:
		return m.advanceAdviser()
	case m.form.step.isText():
		return m.updateEditor(key)
	case m.form.step == stepConfirm:
		return m.updateConfirm(name)
	case name == "enter":
		return m.advance()
	case name == " " && m.form.step == stepSurfaces && len(m.form.options) > 0:
		m.form.checked = toggled(m.form.checked, m.form.options[m.form.choice])
	default:
		m.form.choice = movedCursor(m.form.choice, m.form.choiceCount(), name)
	}
	return m, nil
}

func (m Model) updateEditor(key Key) (Model, *Effect) {
	switch {
	case key.Name == "enter":
		return m.advance()
	case key.Name == "backspace":
		runes := []rune(m.form.input)
		m.form.input = string(runes[:max(0, len(runes)-1)])
	case key.Name == "" && unicode.IsPrint(key.Rune):
		m.form.input += string(key.Rune)
	}
	return m, nil
}

// updateConfirm answers with y or n, or with enter on the answer the
// chooser has selected; up, down, left and right move between the two.
func (m Model) updateConfirm(name string) (Model, *Effect) {
	switch {
	case name == "y", name == "enter" && m.form.choice == confirmYes:
		return m.advance()
	case name == "n", name == "enter":
		m.message = declinedMessages[m.form.kind]
		if len(m.form.batch) > 0 {
			m.message = "Rules not retired."
		}
		m.form = form{}
	case name == "left":
		m.form.choice = confirmYes
	case name == "right":
		m.form.choice = confirmNo
	default:
		m.form.choice = movedCursor(m.form.choice, confirmCount, name)
	}
	return m, nil
}

// stepRefusal is why the form's current step cannot be confirmed as it is,
// or "".
func (f form) stepRefusal() string {
	switch {
	case f.step == stepText && f.kind != formSearch && strings.TrimSpace(f.input) == "":
		return "A directive cannot be empty."
	case f.step == stepText && f.kind != formSearch && utf8.RuneCountInString(collapsed(f.input)) > maxDirectiveRunes:
		// The engine refuses a longer directive everywhere but a rule added
		// by hand, so the form refuses it for all of them.
		return "A directive can be at most " + strconv.Itoa(maxDirectiveRunes) + " characters."
	case f.step == stepSurfaces && len(f.checked) == 0:
		return "Choose at least one surface."
	case (f.step == stepPrefer || f.step == stepAvoid) && strings.TrimSpace(f.input) == "":
		return "The " + string(f.step) + " side cannot be empty."
	case (f.step == stepPrefer || f.step == stepAvoid) && utf8.RuneCountInString(collapsed(f.input)) > preferences.MaxExampleRunes:
		return "The " + string(f.step) + " side can be at most " + strconv.Itoa(preferences.MaxExampleRunes) + " characters."
	}
	return ""
}

// advance confirms the current step: it ends the form with an effect or
// moves it to its next step.
func (m Model) advance() (Model, *Effect) {
	f := m.form
	if refusal := f.stepRefusal(); refusal != "" {
		m.message = refusal
		return m, nil
	}
	if f.step.isExample() {
		return m.advanceExample()
	}
	switch f.kind {
	case formPolish:
		return m.beginPolish()
	case formSearch:
		m.search, m.ruleCursor, m.form = f.input, 0, form{}
		return m, nil
	case formEdit:
		m.form.directive = strings.TrimSpace(f.input)
		if m.form.toExampleSteps() {
			return m, nil
		}
		return m.finished(Effect{Kind: effectEdit, RuleID: f.ruleID, Edit: preferences.RuleEdit{Directive: m.form.directive, Example: f.example}})
	case formSurfaces:
		return m.finished(Effect{Kind: effectEdit, RuleID: f.ruleID, Edit: preferences.RuleEdit{Surfaces: slices.Clone(f.checked)}})
	case formRescope:
		chosen := f.scopes[f.choice]
		if len(f.batch) > 0 {
			return m.rescopeBatch(f.batch, chosen)
		}
		return m.finished(Effect{Kind: effectRescope, RuleID: f.ruleID, ScopeKind: chosen.kind, RepoKey: chosen.repoKey})
	case formRetire:
		if len(f.batch) > 0 {
			return ruleBatch(effectRetire, "Retiring %d of %d…", "Retired %d")(m, f.batch)
		}
		return m.finished(Effect{Kind: effectRetire, RuleID: f.ruleID})
	case formMerge:
		return m.advanceMerge()
	}
	return m.advanceCreate()
}

func (m Model) finished(effect Effect) (Model, *Effect) {
	m.form = form{}
	return m, &effect
}

func (m Model) startMarkedMerge(members []string) Model {
	m = m.startMerge(members, "", scope{})
	m.form.fromMarks = m.form.kind == formMerge
	return m
}

// startMerge opens the merge form with retainID chosen; an empty prefill
// scope means the retained rule's.
func (m Model) startMerge(members []string, retainID string, prefill scope) Model {
	if len(members) < 2 {
		m.message = mergeNeedsTwo
		return m
	}
	m.form = form{
		kind:    formMerge,
		step:    stepRetained,
		members: slices.Clone(members),
		choice:  max(0, slices.Index(members, retainID)),
		scopes:  m.scopeChoices(),
		scope:   prefill,
	}
	return m
}

func (m Model) advanceMerge() (Model, *Effect) {
	f := &m.form
	switch f.step {
	case stepRetained:
		retained, ok := m.rule(f.members[f.choice])
		if !ok {
			m.message, m.form = "This rule is gone; press r to reload.", form{}
			return m, nil
		}
		f.retained, f.input, f.step = retained, cmp.Or(f.proposedDirective, retained.Directive), stepText
	case stepText:
		if f.scope == (scope{}) {
			f.scope = scopeOf(f.retained)
		}
		f.directive = strings.TrimSpace(f.input)
		if !f.toExampleSteps() {
			f.choice, f.step = scopeIndex(f.scopes, f.scope), stepScope
		}
	case stepScope:
		f.scope, f.choice, f.step = f.scopes[f.choice], confirmNo, stepConfirm
	case stepConfirm:
		merge := preferences.RuleMerge{RetainedID: f.retained.ID, Example: f.example}
		for _, id := range f.members {
			if id != f.retained.ID {
				merge.MergedIDs = append(merge.MergedIDs, id)
			}
		}
		if f.directive != f.retained.Directive {
			merge.Directive = f.directive
		}
		if f.scope != scopeOf(f.retained) {
			merge.ScopeKind, merge.RepoKey = f.scope.kind, f.scope.repoKey
		}
		if f.fromMarks {
			m.selections[tabRules] = selection{}
		}
		return m.finished(Effect{Kind: effectMerge, Merge: merge})
	}
	return m, nil
}

// startCreate opens the new rule form. From an observation it prefills the
// excerpt as directive, the observation's repository (when it has one) as
// scope, and its suggested surfaces. Without one (observationID "") it
// starts empty, offers every scope and preselects the one the scope filter
// shows, or global.
func (m Model) startCreate(observationID string) Model {
	f := form{kind: formCreate, step: stepText, observationID: observationID, options: m.inventory.Surfaces}
	if observationID == "" {
		filtered := scope{"repository", m.scopeFilter}
		if m.scopeFilter == "global" {
			filtered = scope{kind: "global"}
		}
		f.scopes = m.scopeChoices()
		f.choice = scopeIndex(f.scopes, filtered)
		m.form = f
		return m
	}
	index := slices.IndexFunc(m.inventory.Observations, func(o preferences.InventoryObservation) bool { return o.ID == observationID })
	if index < 0 {
		m.message = "This observation is gone; press r to reload."
		return m
	}
	observation := m.inventory.Observations[index]
	f.scopes = []scope{{kind: "global"}}
	if observation.RepoKey != "" {
		f.scopes = append(f.scopes, scope{"repository", observation.RepoKey})
	}
	f.input, f.choice, f.checked = observation.Excerpt, len(f.scopes)-1, sortedUnique(observation.SuggestedSurfaces)
	m.form = f
	return m
}

func (m Model) advanceCreate() (Model, *Effect) {
	f := &m.form
	switch f.step {
	case stepText:
		f.directive = strings.TrimSpace(f.input)
		if !f.toExampleSteps() {
			f.step = stepScope
		}
	case stepScope:
		f.scope, f.choice, f.step = f.scopes[f.choice], 0, stepSurfaces
	case stepSurfaces:
		f.choice, f.step = confirmNo, stepConfirm
	case stepConfirm:
		return m.finished(Effect{Kind: effectCreate, ObservationID: f.observationID, NewRule: preferences.ObservationRule{
			ObservationID: f.observationID,
			Directive:     f.directive,
			ScopeKind:     f.scope.kind,
			RepoKey:       f.scope.repoKey,
			Surfaces:      slices.Clone(f.checked),
			Example:       f.example,
		}})
	}
	return m, nil
}

// scopeChoices is global, then each known repository.
func (m Model) scopeChoices() []scope {
	scopes := []scope{{kind: "global"}}
	for _, repoKey := range m.inventory.Repositories {
		scopes = append(scopes, scope{"repository", repoKey})
	}
	return scopes
}

func scopeIndex(scopes []scope, target scope) int {
	return max(0, slices.Index(scopes, target))
}
