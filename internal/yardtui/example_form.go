package yardtui

import (
	"strings"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

const (
	formExample formKind = "example"

	stepExampleChoice formStep = "example choice"
	stepPrefer        formStep = "prefer"
	stepAvoid         formStep = "avoid"
)

const (
	exampleChange = iota
	exampleRemove
	exampleChoiceCount
)

var exampleChoiceTexts = [exampleChoiceCount]string{exampleChange: "Change the example", exampleRemove: "Remove the example"}

func (s formStep) isText() bool { return s == stepText || s == stepPrefer || s == stepAvoid }

func (s formStep) isExample() bool {
	return s == stepExampleChoice || s == stepPrefer || s == stepAvoid
}

func (m Model) startExample(rule preferences.InventoryRule) Model {
	f := form{kind: formExample, step: stepPrefer, ruleID: rule.ID, exampleSteps: true}
	if rule.Example != nil {
		f.step, f.exampleDraft = stepExampleChoice, *rule.Example
	}
	f.input = f.exampleDraft.Prefer
	m.form = f
	return m
}

func (f *form) withProposedExample(example *preferences.RuleExample) {
	switch {
	case example == nil:
	case example.IsRemoval():
		f.example = &preferences.RuleExample{}
	default:
		f.exampleSteps, f.exampleDraft = true, *example
	}
}

func (f *form) toExampleSteps() bool {
	if f.exampleSteps {
		f.step, f.input = stepPrefer, f.exampleDraft.Prefer
	}
	return f.exampleSteps
}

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

func exampleLines(example *preferences.RuleExample, width int) []termui.Line {
	switch {
	case example == nil:
		return nil
	case example.IsRemoval():
		return termui.Labelled("example", "removed", width)
	}
	return append(termui.Labelled("prefer", example.Prefer, width), termui.Labelled("avoid", example.Avoid, width)...)
}
