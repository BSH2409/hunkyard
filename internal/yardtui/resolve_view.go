package yardtui

import (
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/termui"
)

// hints is the footer while a run is on screen.
func (r resolveRun) hints() []termui.KeyHint {
	switch r.phase {
	case resolvePending:
		hints := []termui.KeyHint{{Key: "y", Label: "apply"}}
		if r.editable() {
			hints = append(hints, termui.KeyHint{Key: "e", Label: "edit first"})
		}
		return append(hints, termui.KeyHint{Key: "n", Label: "discard"}, stopHint)
	case resolveShown:
		if r.canLogIn {
			return []termui.KeyHint{{Key: "l", Label: "log in here"}, {Key: "any key", Label: "continues"}}
		}
		return []termui.KeyHint{{Key: "any key", Label: "continues"}}
	}
	return []termui.KeyHint{stopHint}
}

// resolveLines is the run in rows rows of width cells: the log of a
// run-all, the title, the item, the model's notes and the decision. Short
// of rows the notes give way first, then the log, then the item; the title
// and the decision stay.
func (m Model) resolveLines(width, rows int) []termui.Line {
	r := m.resolve
	block := m.resolveBlock(width)
	if len(block) > 0 {
		block = append([]termui.Line{nil}, block...)
	}
	block = block[:min(len(block), max(0, rows-1))]
	room := max(0, rows-1-len(block))
	item := section(m.resolveItem(width), room)
	room -= len(item)
	log := r.logLines(width)
	log = log[max(0, len(log)-room):]
	room -= len(log)
	// The notes follow their tail, so the newest line is always in view.
	notes := r.noteLines(width)
	notes = section(notes[max(0, len(notes)-max(0, room-1)):], room)
	return append(append(append(append(log, r.title(m.adviserLabel)), item...), notes...), block...)
}

// section is lines under a blank line, cut to room rows; without room for
// a line besides the blank it is left out.
func section(lines []termui.Line, room int) []termui.Line {
	if len(lines) == 0 || room < 2 {
		return nil
	}
	return append([]termui.Line{nil}, lines[:min(len(lines), room-1)]...)
}

// title is "Resolving with claude · haiku" and, dim, the seconds the call
// has taken and the item's place in a run-all.
func (r resolveRun) title(label string) termui.Line {
	if r.polish.active {
		return r.polishTitle()
	}
	detail := " · " + strconv.Itoa(r.elapsed) + "s"
	if r.all {
		detail += " · " + strconv.Itoa(r.position) + " of " + strconv.Itoa(r.total)
	}
	doing := "Resolving"
	if r.isCheck {
		doing = "Writing a check"
	}
	return termui.Line{{Text: doing + " with " + label, Attr: termui.AttrBold}, {Text: detail, Attr: termui.AttrDim}}
}

func (r resolveRun) logLines(width int) []termui.Line {
	lines := []termui.Line{}
	for _, entry := range r.log[max(0, len(r.log)-maxResolveLog):] {
		lines = append(lines, termui.Plain(termui.Truncate(entry, width)))
	}
	return lines
}

// resolveItem is each member's directive cut to two lines beside its
// marker, ▸ on the rule the proposal keeps, with the words one of two
// members has and the other lacks in bold; or the observation's excerpt.
// A reword shows its rule's whole wording, the words it drops in bold.
func (m Model) resolveItem(width int) []termui.Line {
	r := m.resolve
	kept := r.retainID
	if r.advice.Action != "" {
		kept = r.advice.RuleID
	}
	texts := r.memberTexts()
	isReword := r.advice.Action == "reword"
	lines := []termui.Line{}
	for i, member := range r.members {
		var bold map[string]bool
		if len(texts) == 2 {
			bold = distinctWords(texts[i], texts[1-i])
		}
		if isReword {
			bold = distinctWords(texts[i], termui.Collapsed(r.advice.Directive))
		}
		wrapped := boldWords(member.text, max(1, width-2), bold)
		if len(wrapped) > 2 && !isReword {
			wrapped = []termui.Line{wrapped[0], termui.Clip(slices.Concat(wrapped[1], termui.Line{{Text: " "}}, wrapped[2]), max(1, width-2))}
		}
		for j, ln := range wrapped {
			marker := "  "
			if j == 0 && member.id != "" && member.id == kept {
				marker = "▸ "
			}
			lines = append(lines, append(termui.Line{{Text: marker}}, ln...))
		}
	}
	return lines
}

// noteLines is the model's notes wrapped; before the first note,
// "thinking…" and the token count when one has arrived.
func (r resolveRun) noteLines(width int) []termui.Line {
	lines := []termui.Line{}
	for _, paragraph := range strings.Split(r.notes, "\n") {
		lines = append(lines, termui.PlainLines(termui.Wrap(paragraph, width))...)
	}
	switch {
	case len(lines) > 0:
		return lines
	case r.phase != resolveRunning:
		return nil
	case r.tokens > 0:
		return []termui.Line{termui.Dim("thinking… " + strconv.Itoa(r.tokens) + " tokens")}
	}
	return []termui.Line{termui.Dim("thinking…")}
}

// resolveBlock is the decision: PROPOSAL, APPLIED or LEFT AS IS with the
// action in words, then a row for each thing the action sets, and why when
// the decision gives a reason. An error is one sentence in the conflict
// colour instead.
func (m Model) resolveBlock(width int) []termui.Line {
	r := m.resolve
	if r.failure != "" {
		lines := []termui.Line{}
		for _, text := range termui.Wrap(r.failure, width) {
			lines = append(lines, termui.Line{{Text: text, Attr: termui.AttrRed}})
		}
		return lines
	}
	advice := r.advice
	if advice.Action == "" {
		return nil
	}
	head := termui.Line{{Text: "PROPOSAL", Attr: termui.AttrBold}, {Text: "  " + adviceWords[advice.Action]}}
	switch {
	case advice.Action == "leave":
		head = termui.Line{{Text: "LEFT AS IS", Attr: termui.AttrBold}}
	case r.auto:
		head[0].Text = "APPLIED"
	}
	lines := []termui.Line{head}
	if index := r.memberIndex(advice.RuleID); index >= 0 && (advice.Action == "merge" || advice.Action == "resolve") {
		lines = append(lines, termui.Labelled("keep", termui.Truncate(distinguishing(r.memberTexts(), index), max(1, width-termui.LabelWidth)), width)...)
	}
	if advice.Directive != "" {
		lines = append(lines, termui.Labelled("wording", advice.Directive, width)...)
	}
	lines = append(lines, exampleLines(advice.Example, width)...)
	if advice.ExampleDropped != "" {
		for _, text := range termui.Wrap(advice.ExampleDropped, width) {
			lines = append(lines, termui.Line{{Text: text, Attr: termui.AttrYellow}})
		}
	}
	if advice.ScopeKind != "" {
		lines = append(lines, termui.Labelled("scope", scopeName(scope{advice.ScopeKind, advice.RepoKey}), width)...)
	}
	if len(advice.Surfaces) > 0 {
		lines = append(lines, termui.Labelled("surfaces", strings.Join(advice.Surfaces, ", "), width)...)
	}
	lines = append(lines, checkLines(advice.Check, width)...)
	if advice.Reason != "" {
		lines = append(lines, termui.Labelled("why", advice.Reason, width)...)
	}
	return lines
}

// memberIndex is the place of rule id among the members, or -1.
func (r resolveRun) memberIndex(id string) int {
	return slices.IndexFunc(r.members, func(member resolveMember) bool { return id != "" && member.id == id })
}

func (r resolveRun) memberTexts() []string {
	texts := []string{}
	for _, member := range r.members {
		texts = append(texts, termui.Collapsed(member.text))
	}
	return texts
}

// firstWords is the start of text, at most six words, with "…" when cut.
func firstWords(text string) string {
	words := strings.Fields(text)
	if len(words) <= 6 {
		return strings.Join(words, " ")
	}
	return strings.Join(words[:6], " ") + "…"
}
