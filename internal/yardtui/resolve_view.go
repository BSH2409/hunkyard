package yardtui

import (
	"slices"
	"strconv"
	"strings"
)

// hints is the footer while a run is on screen.
func (r resolveRun) hints() []keyHint {
	switch r.phase {
	case resolvePending:
		hints := []keyHint{{"y", "apply"}}
		if r.editable() {
			hints = append(hints, keyHint{"e", "edit first"})
		}
		return append(hints, keyHint{"n", "discard"}, stopHint)
	case resolveShown:
		if r.canLogIn {
			return []keyHint{{"l", "log in here"}, {"any key", "continues"}}
		}
		return []keyHint{{"any key", "continues"}}
	}
	return []keyHint{stopHint}
}

// resolveLines is the run in rows rows of width cells: the log of a
// run-all, the title, the item, the model's notes and the decision. Short
// of rows the notes give way first, then the log, then the item; the title
// and the decision stay.
func (m Model) resolveLines(width, rows int) []line {
	r := m.resolve
	block := m.resolveBlock(width)
	if len(block) > 0 {
		block = append([]line{nil}, block...)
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
func section(lines []line, room int) []line {
	if len(lines) == 0 || room < 2 {
		return nil
	}
	return append([]line{nil}, lines[:min(len(lines), room-1)]...)
}

// title is "Resolving with claude · haiku" and, dim, the seconds the call
// has taken and the item's place in a run-all.
func (r resolveRun) title(label string) line {
	if r.polish.active {
		return r.polishTitle()
	}
	detail := " · " + strconv.Itoa(r.elapsed) + "s"
	if r.all {
		detail += " · " + strconv.Itoa(r.position) + " of " + strconv.Itoa(r.total)
	}
	return line{{text: "Resolving with " + label, attr: ansiBold}, {text: detail, attr: ansiDim}}
}

func (r resolveRun) logLines(width int) []line {
	lines := []line{}
	for _, entry := range r.log[max(0, len(r.log)-maxResolveLog):] {
		lines = append(lines, plain(truncate(entry, width)))
	}
	return lines
}

// resolveItem is each member's directive cut to two lines beside its
// marker, ▸ on the rule the proposal keeps, with the words one of two
// members has and the other lacks in bold; or the observation's excerpt.
// A reword shows its rule's whole wording, the words it drops in bold.
func (m Model) resolveItem(width int) []line {
	r := m.resolve
	kept := r.retainID
	if r.advice.Action != "" {
		kept = r.advice.RuleID
	}
	texts := r.memberTexts()
	isReword := r.advice.Action == "reword"
	lines := []line{}
	for i, member := range r.members {
		var bold map[string]bool
		if len(texts) == 2 {
			bold = distinctWords(texts[i], texts[1-i])
		}
		if isReword {
			bold = distinctWords(texts[i], collapsed(r.advice.Directive))
		}
		wrapped := boldWords(member.text, max(1, width-2), bold)
		if len(wrapped) > 2 && !isReword {
			wrapped = []line{wrapped[0], clip(slices.Concat(wrapped[1], line{{text: " "}}, wrapped[2]), max(1, width-2))}
		}
		for j, ln := range wrapped {
			marker := "  "
			if j == 0 && member.id != "" && member.id == kept {
				marker = "▸ "
			}
			lines = append(lines, append(line{{text: marker}}, ln...))
		}
	}
	return lines
}

// noteLines is the model's notes wrapped; before the first note,
// "thinking…" and the token count when one has arrived.
func (r resolveRun) noteLines(width int) []line {
	lines := []line{}
	for _, paragraph := range strings.Split(r.notes, "\n") {
		lines = append(lines, plainLines(wrap(paragraph, width))...)
	}
	switch {
	case len(lines) > 0:
		return lines
	case r.phase != resolveRunning:
		return nil
	case r.tokens > 0:
		return []line{dim("thinking… " + strconv.Itoa(r.tokens) + " tokens")}
	}
	return []line{dim("thinking…")}
}

// resolveBlock is the decision: PROPOSAL, APPLIED or LEFT AS IS with the
// action in words, then a row for each thing the action sets, and why when
// the decision gives a reason. An error is one sentence in the conflict
// colour instead.
func (m Model) resolveBlock(width int) []line {
	r := m.resolve
	if r.failure != "" {
		lines := []line{}
		for _, text := range wrap(r.failure, width) {
			lines = append(lines, line{{text: text, attr: ansiRed}})
		}
		return lines
	}
	advice := r.advice
	if advice.Action == "" {
		return nil
	}
	head := line{{text: "PROPOSAL", attr: ansiBold}, {text: "  " + adviceWords[advice.Action]}}
	switch {
	case advice.Action == "leave":
		head = line{{text: "LEFT AS IS", attr: ansiBold}}
	case r.auto:
		head[0].text = "APPLIED"
	}
	lines := []line{head}
	if index := r.memberIndex(advice.RuleID); index >= 0 && (advice.Action == "merge" || advice.Action == "resolve") {
		lines = append(lines, labelled("keep", truncate(distinguishing(r.memberTexts(), index), max(1, width-labelWidth)), width)...)
	}
	if advice.Directive != "" {
		lines = append(lines, labelled("wording", advice.Directive, width)...)
	}
	lines = append(lines, exampleLines(advice.Example, width)...)
	if advice.ExampleDropped != "" {
		for _, text := range wrap(advice.ExampleDropped, width) {
			lines = append(lines, line{{text: text, attr: ansiYellow}})
		}
	}
	if advice.ScopeKind != "" {
		lines = append(lines, labelled("scope", scopeName(scope{advice.ScopeKind, advice.RepoKey}), width)...)
	}
	if len(advice.Surfaces) > 0 {
		lines = append(lines, labelled("surfaces", strings.Join(advice.Surfaces, ", "), width)...)
	}
	if advice.Reason != "" {
		lines = append(lines, labelled("why", advice.Reason, width)...)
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
		texts = append(texts, collapsed(member.text))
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
