package yardtui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// maxDirectiveRunes is the engine's limit on a directive's length.
const maxDirectiveRunes = 240

var formTitles = map[formKind]string{
	formPolish: "Polish rules",
	formSearch: "Search rules", formEdit: "Edit directive", formSurfaces: "Surfaces", formRescope: "Rescope",
	formRetire: "Retire rule", formMerge: "Merge rules", formCreate: "New rule", formAdviser: "AI and model",
	formExample: "Example",
}

var stepPrompts = map[formStep]string{
	stepRetained: "keep which rule?", stepScope: "which scope?", stepSurfaces: "load on which surfaces?",
	stepUse: "use for", stepHost: "which AI?", stepModel: "which model?", stepEffort: "which effort?",
	stepExampleChoice: "change or remove?", stepPrefer: "the way the rule asks for", stepAvoid: "the way the rule replaces",
}

// formLines draws the open form in rows rows; short of rows it drops the
// title before the widget.
func (m Model) formLines(width, rows int) []termui.Line {
	title := formTitles[m.form.kind]
	if m.form.step.isExample() {
		title = formTitles[formExample]
	}
	if m.form.kind == formAdviser {
		title = m.form.adviserTitle()
	}
	if len(m.form.batch) > 0 {
		title = strings.TrimSuffix(formTitles[m.form.kind], " rule") + " " + strconv.Itoa(len(m.form.batch)) + " marked"
	}
	if prompt := stepPrompts[m.form.step]; prompt != "" {
		title += " · " + prompt
	}
	head := []termui.Line{{{Text: title, Attr: termui.AttrBold}}, nil}
	if rows-len(head) < min(len(m.formBody(width, rows)), 2) {
		return m.formBody(width, rows)
	}
	return append(head, m.formBody(width, rows-len(head))...)
}

func (m Model) formBody(width, rows int) []termui.Line {
	switch m.form.step {
	case stepText, stepPrefer, stepAvoid:
		label, limit := "directive", maxDirectiveRunes
		switch {
		case m.form.step != stepText:
			label, limit = string(m.form.step), preferences.MaxExampleRunes
		case m.form.kind == formSearch:
			label = "search"
		case m.form.kind == formAdviser:
			label = "model"
		}
		field := termui.EditorLines(label, m.form.input, width)
		if label != "search" && label != "model" && rows > len(field) {
			field = append(field, counterLine(m.form.input, limit, width))
		}
		// Short of rows the field keeps its end, where the cursor is.
		return field[max(0, len(field)-rows):]
	case stepConfirm:
		answers := termui.AnswerLines(m.form.choice)
		summary := m.confirmSummary(width)
		if len(summary)+1+len(answers) <= rows {
			return slices.Concat(summary, []termui.Line{nil}, answers)
		}
		return append(summary[:max(0, rows-len(answers))], answers...)
	}
	return m.choiceLines(rows)
}

// counterLine is the field's length right-aligned, counted as the engine
// counts it, red past limit.
func counterLine(input string, limit, width int) termui.Line {
	length := utf8.RuneCountInString(termui.Collapsed(input))
	counter := termui.Span{Text: strconv.Itoa(length) + "/" + strconv.Itoa(limit), Attr: termui.AttrDim}
	if length > limit {
		counter.Attr = termui.AttrRed
	}
	return termui.Line{{Text: strings.Repeat(" ", max(0, width-termui.TextWidth(counter.Text)))}, counter}
}

func (m Model) confirmSummary(width int) []termui.Line {
	f := m.form
	switch f.kind {
	case formRetire:
		if len(f.batch) > 0 {
			return m.retireBatchSummary(width)
		}
		directive := f.ruleID
		if rule, ok := m.rule(f.ruleID); ok {
			directive = rule.Directive
		}
		return append([]termui.Line{termui.Plain("Retire this rule?")}, termui.PlainLines(termui.Wrap(directive, width))...)
	case formMerge:
		lines := append([]termui.Line{termui.Plain("Merge " + strconv.Itoa(len(f.members)) + " rules into this one:")}, termui.PlainLines(termui.Wrap(f.directive, width))...)
		lines = append(lines, exampleLines(f.example, width)...)
		return append(lines, termui.Labelled("scope", scopeName(f.scope), width)...)
	case formPolish:
		return m.polishQuestion(width)
	}
	lines := append([]termui.Line{termui.Plain("Create this rule:")}, termui.PlainLines(termui.Wrap(f.directive, width))...)
	lines = append(lines, exampleLines(f.example, width)...)
	lines = append(lines, termui.Labelled("scope", scopeName(f.scope), width)...)
	return append(lines, termui.Labelled("load", strings.Join(f.checked, ", "), width)...)
}

// retireBatchSummary asks once for every marked rule retire fits, counting
// the marks it skips, and lists their directives a line each.
func (m Model) retireBatchSummary(width int) []termui.Line {
	f := m.form
	question := "Retire " + termui.Plural(len(f.batch), "marked rule") + "?"
	if skipped := len(m.marks()) - len(f.batch); skipped > 0 {
		question = "Retire " + strconv.Itoa(len(f.batch)) + " of the " + strconv.Itoa(len(m.marks())) + " marked rules? The others cannot be retired."
	}
	lines := termui.PlainLines(termui.Wrap(question, width))
	for _, id := range f.batch {
		if rule, ok := m.markedRule(id); ok {
			lines = append(lines, termui.Plain(termui.Truncate("· "+termui.Collapsed(rule.Directive), width)))
		}
	}
	return lines
}

func (m Model) choiceLines(rows int) []termui.Line {
	f := m.form
	texts := []string{}
	notes, unavailable := map[int]string{}, map[int]bool{} // dim words after a row; rows that cannot be chosen
	switch f.step {
	case stepUse, stepHost, stepModel, stepEffort:
		texts, notes, unavailable = m.adviserChoices()
	case stepRetained:
		for _, id := range f.members {
			rule, _ := m.rule(id)
			texts = append(texts, cmp.Or(rule.Directive, id))
		}
	case stepScope:
		for _, s := range f.scopes {
			texts = append(texts, scopeName(s))
		}
	case stepExampleChoice:
		texts = exampleChoiceTexts[:]
	default:
		for _, option := range f.options {
			box := "[ ] "
			if slices.Contains(f.checked, option) {
				box = "[x] "
			}
			texts = append(texts, box+option)
		}
	}
	choices := make([]termui.ChoiceRow, len(texts))
	for i, text := range texts {
		choices[i] = termui.ChoiceRow{Text: text, Note: notes[i], Unavailable: unavailable[i]}
	}
	return termui.ChooserLines(choices, f.choice, rows)
}
