package yardtui

import (
	"strings"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// The example form (E), and the prefer and avoid steps that "Edit first"
// adds after the wording of a proposal that gives an example.
const (
	formExample formKind = "example"

	stepExampleChoice formStep = "example choice" // change or remove the rule's example
	stepPrefer        formStep = "prefer"
	stepAvoid         formStep = "avoid"
)

// The example choice's answers, in the order the chooser shows them.
const (
	exampleChange = iota
	exampleRemove
	exampleChoiceCount
)

var exampleChoiceTexts = [exampleChoiceCount]string{exampleChange: "Change the example", exampleRemove: "Remove the example"}

// isText is whether the step is a text field.
func (s formStep) isText() bool { return s == stepText || s == stepPrefer || s == stepAvoid }

func (s formStep) isExample() bool {
	return s == stepExampleChoice || s == stepPrefer || s == stepAvoid
}

// startExample is E: the prefer step prefilled from rule's example, after
// a choice between changing and removing it when the rule has one.
func (m Model) startExample(rule preferences.InventoryRule) Model {
	f := form{kind: formExample, step: stepPrefer, ruleID: rule.ID, exampleSteps: true}
	if rule.Example != nil {
		f.step, f.exampleDraft = stepExampleChoice, *rule.Example
	}
	f.input = f.exampleDraft.Prefer
	m.form = f
	return m
}

// withProposedExample makes the form end with the example a proposal
// gives: a removal passes through as it is, and an example to set adds
// the prefer and avoid steps, prefilled from it, after the wording.
func (f *form) withProposedExample(example *preferences.RuleExample) {
	switch {
	case example == nil:
	case example.IsRemoval():
		f.example = &preferences.RuleExample{}
	default:
		f.exampleSteps, f.exampleDraft = true, *example
	}
}

// toExampleSteps moves a form whose wording is confirmed to its prefer
// step, when it has one.
func (f *form) toExampleSteps() bool {
	if f.exampleSteps {
		f.step, f.input = stepPrefer, f.exampleDraft.Prefer
	}
	return f.exampleSteps
}

// advanceExample confirms a prefer, avoid or example choice step. Once the
// example is decided the form goes on to what follows its wording.
func (m Model) advanceExample() (Model, *Effect) {
	f := &m.form
	switch {
	case f.step == stepExampleChoice && f.choice == exampleRemove:
		f.example = &preferences.RuleExample{}
	case f.step == stepExampleChoice:
		f.step, f.input = stepPrefer, f.exampleDraft.Prefer
		return m, nil
	case f.step == stepPrefer:
		f.exampleDraft.Prefer, f.step, f.input = strings.TrimSpace(f.input), stepAvoid, f.exampleDraft.Avoid
		return m, nil
	default:
		f.exampleDraft.Avoid = strings.TrimSpace(f.input)
		example := f.exampleDraft
		f.example = &example
	}
	switch f.kind {
	case formMerge:
		f.choice, f.step = scopeIndex(f.scopes, f.scope), stepScope
	case formCreate:
		f.step = stepScope
	default:
		return m.finished(Effect{Kind: effectEdit, RuleID: f.ruleID, Edit: preferences.RuleEdit{Directive: f.directive, Example: f.example}})
	}
	return m, nil
}

// exampleLines is the prefer and avoid rows of an example, or a removal's
// one row, for a rule's detail, a proposal and a confirmation.
func exampleLines(example *preferences.RuleExample, width int) []termui.Line {
	switch {
	case example == nil:
		return nil
	case example.IsRemoval():
		return termui.Labelled("example", "removed", width)
	}
	return append(termui.Labelled("prefer", example.Prefer, width), termui.Labelled("avoid", example.Avoid, width)...)
}
