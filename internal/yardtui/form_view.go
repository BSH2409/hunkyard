package yardtui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/BSH2409/hunkyard/internal/preferences"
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
func (m Model) formLines(width, rows int) []line {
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
	head := []line{{{text: title, attr: ansiBold}}, nil}
	if rows-len(head) < min(len(m.formBody(width, rows)), 2) {
		return m.formBody(width, rows)
	}
	return append(head, m.formBody(width, rows-len(head))...)
}

func (m Model) formBody(width, rows int) []line {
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
		field := editorLines(label, m.form.input, width)
		if label != "search" && label != "model" && rows > len(field) {
			field = append(field, counterLine(m.form.input, limit, width))
		}
		// Short of rows the field keeps its end, where the cursor is.
		return field[max(0, len(field)-rows):]
	case stepConfirm:
		answers := m.answerLines()
		summary := m.confirmSummary(width)
		if len(summary)+1+len(answers) <= rows {
			return slices.Concat(summary, []line{nil}, answers)
		}
		return append(summary[:max(0, rows-len(answers))], answers...)
	}
	return m.choiceLines(rows)
}

// editorLines shows the whole input wrapped beside its label, with the
// cursor block at the end; the label goes first when the field is too
// narrow for it.
func editorLines(label, input string, width int) []line {
	head := span{}
	if prefix := label + ": "; textWidth(prefix)+2 <= width {
		head = span{text: prefix, attr: ansiDim}
	}
	fieldWidth := max(1, width-textWidth(head.text))
	texts := wrap(input, fieldWidth)
	cursor := "█"
	if r, _ := utf8.DecodeLastRuneInString(input); len(texts) > 0 && unicode.IsSpace(r) {
		cursor = " █"
	}
	if len(texts) == 0 {
		texts = []string{""}
	}
	if last := len(texts) - 1; textWidth(texts[last]+cursor) <= fieldWidth {
		texts[last] += cursor
	} else {
		texts = append(texts, "█")
	}
	indent := span{text: strings.Repeat(" ", textWidth(head.text))}
	lines := []line{}
	for i, text := range texts {
		if i == 0 {
			lines = append(lines, line{head, {text: text}})
			continue
		}
		lines = append(lines, line{indent, {text: text}})
	}
	return lines
}

// counterLine is the field's length right-aligned, counted as the engine
// counts it, red past limit.
func counterLine(input string, limit, width int) line {
	length := utf8.RuneCountInString(collapsed(input))
	counter := span{text: strconv.Itoa(length) + "/" + strconv.Itoa(limit), attr: ansiDim}
	if length > limit {
		counter.attr = ansiRed
	}
	return line{{text: strings.Repeat(" ", max(0, width-textWidth(counter.text)))}, counter}
}

func (m Model) confirmSummary(width int) []line {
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
		return append([]line{plain("Retire this rule?")}, plainLines(wrap(directive, width))...)
	case formMerge:
		lines := append([]line{plain("Merge " + strconv.Itoa(len(f.members)) + " rules into this one:")}, plainLines(wrap(f.directive, width))...)
		lines = append(lines, exampleLines(f.example, width)...)
		return append(lines, labelled("scope", scopeName(f.scope), width)...)
	case formPolish:
		return m.polishQuestion(width)
	}
	lines := append([]line{plain("Create this rule:")}, plainLines(wrap(f.directive, width))...)
	lines = append(lines, exampleLines(f.example, width)...)
	lines = append(lines, labelled("scope", scopeName(f.scope), width)...)
	return append(lines, labelled("load", strings.Join(f.checked, ", "), width)...)
}

// retireBatchSummary asks once for every marked rule retire fits, counting
// the marks it skips, and lists their directives a line each.
func (m Model) retireBatchSummary(width int) []line {
	f := m.form
	question := "Retire " + plural(len(f.batch), "marked rule") + "?"
	if skipped := len(m.marks()) - len(f.batch); skipped > 0 {
		question = "Retire " + strconv.Itoa(len(f.batch)) + " of the " + strconv.Itoa(len(m.marks())) + " marked rules? The others cannot be retired."
	}
	lines := plainLines(wrap(question, width))
	for _, id := range f.batch {
		if rule, ok := m.markedRule(id); ok {
			lines = append(lines, plain(truncate("· "+collapsed(rule.Directive), width)))
		}
	}
	return lines
}

// answerLines is the Yes/No chooser under a confirmation; a click on an
// answer gives it.
func (m Model) answerLines() []line {
	lines := []line{}
	for i, answer := range []keyHint{confirmYes: {"y", "Yes"}, confirmNo: {"n", "No"}} {
		ln := plain("  " + answer.label)
		if i == m.form.choice {
			ln = line{{text: "▸ " + answer.label, attr: ansiReverse}}
		}
		lines = append(lines, clickable(ln, click{kind: clickKey, key: answer.key}))
	}
	return lines
}

func (m Model) choiceLines(rows int) []line {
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
	lines := []line{}
	start := windowStart(f.choice, len(texts), rows)
	for i := start; i < min(len(texts), start+rows); i++ {
		note := ""
		if notes[i] != "" {
			note = "  " + notes[i]
		}
		ln := plain("  " + texts[i])
		if note != "" {
			ln = append(ln, span{text: note, attr: ansiDim})
		}
		if unavailable[i] {
			ln = dim("  " + texts[i] + note)
		}
		if i == f.choice {
			ln = line{{text: "▸ " + texts[i] + note, attr: ansiReverse}}
		}
		lines = append(lines, clickable(ln, click{kind: clickChoice, index: i}))
	}
	return lines
}
