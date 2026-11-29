package yardtui

import (
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

const (
	helpIndent  = 11
	hintGap     = "   "
	pinnedHints = 2 // "? help" and "q quit" stay in the footer
)

type keyHint struct{ key, label string }

// inboxKeys mirrors the actions updateInbox accepts for each suggestion kind.
var inboxKeys = []struct{ kind, key, label string }{
	{"conflict", "c", "keep selected"},
	{"conflict", "tab", "next member"},
	{"duplicate", "m", "merge"},
	{"duplicate", "d", "keep separate"},
	{"observation", "n", "new rule"},
	{"observation", "i", "ignore"},
	{"stale_candidate", "a", "accept"},
	{"stale_candidate", "x", "retire"},
}

var ruleKeyLabels = map[string]string{"a": "accept", "g": "rescope", "e": "edit", "s": "surfaces", "p": "pin", "x": "retire", "u": "restore", " ": "mark", "m": "merge"}

var (
	filterHints  = []keyHint{{"t", "status"}, {"o", "scope"}, {"f", "surface"}, {"/", "search"}}
	globalHints  = []keyHint{{"1", "inbox"}, {"2", "rules"}, {"r", "reload"}, {"?", "help"}, {"q", "quit"}}
	chooserHints = []keyHint{{"↑↓", "move"}, {"enter", "choose"}, {"esc", "cancel"}}
	formHints    = map[formStep][]keyHint{
		stepText:     {{"enter", "confirm"}, {"esc", "cancel"}},
		stepSurfaces: {{"space", "toggle"}, {"enter", "confirm"}, {"esc", "cancel"}},
		stepConfirm:  {{"y", "yes"}, {"n", "no"}, {"esc", "cancel"}},
	}
)

// helpLines is the key table: one section per inbox kind, then the rule,
// filter and global keys, each section packed into as few lines as fit,
// and last the store generation the Yard shows.
func helpLines(width int, generation string) []line {
	type section struct {
		heading string
		hints   []keyHint
	}
	sections := []section{}
	for _, k := range inboxKeys {
		if heading := kindLabels[k.kind]; len(sections) == 0 || sections[len(sections)-1].heading != heading {
			sections = append(sections, section{heading: heading})
		}
		last := &sections[len(sections)-1]
		last.hints = append(last.hints, keyHint{k.key, k.label})
	}
	ruleHints := []keyHint{}
	for _, key := range ruleKeys {
		ruleHints = append(ruleHints, keyHint{key, ruleKeyLabels[key]})
	}
	anywhere := append(slices.Clone(globalHints), keyHint{"esc", "leave a form"}, keyHint{"ctrl+c", "quit"})
	sections = append(sections, section{"Rules", ruleHints}, section{"Filters", filterHints}, section{"Anywhere", anywhere})
	lines := []line{}
	for _, s := range sections {
		for i, text := range packHints(s.hints, width-helpIndent) {
			head := span{text: strings.Repeat(" ", helpIndent)}
			if i == 0 {
				head = span{text: padRight(" "+s.heading, helpIndent), attr: ansiDim}
			}
			lines = append(lines, line{head, {text: text}})
		}
	}
	if generation != "" {
		lines = append(lines, nil, dim(" generation "+generation))
	}
	return lines
}

// packHints joins hints into lines of at most width cells without
// splitting a key from its label.
func packHints(hints []keyHint, width int) []string {
	lines := []string{}
	current := ""
	for _, hint := range hints {
		text := hintText(hint)
		if current != "" && textWidth(current)+len(hintGap)+textWidth(text) > width {
			lines, current = append(lines, current), ""
		}
		if current != "" {
			current += hintGap
		}
		current += text
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}

// droppedHints stands in for a run of hints the footer had no room for.
var droppedHints = keyHint{key: "…"}

func hintText(hint keyHint) string {
	if hint == droppedHints {
		return hint.key
	}
	return keyDisplay(hint.key) + " " + hint.label
}

func keyDisplay(key string) string {
	if key == " " {
		return "space"
	}
	return key
}

// footer puts the keys of the item or form on the left, keys bold, and the
// global keys dim on the right; a message takes the left side.
func (m Model) footer(width int) line {
	var leading, trailing []keyHint
	switch {
	case m.showHelp:
		leading = []keyHint{{"any key", "closes help"}}
	case m.form.kind != "" && formHints[m.form.step] != nil:
		leading = formHints[m.form.step]
	case m.form.kind != "":
		leading = chooserHints
	default:
		leading, trailing = m.itemHints(), globalHints
		if m.tab == tabRules {
			leading = append(leading, filterHints...)
		}
	}
	room := width - 2
	if m.message == "" {
		left, right := fitHints(leading, trailing, room)
		return footerLine(keySpans(left), right, width)
	}
	_, right := fitHints(nil, trailing, room-textWidth(m.message)-len(hintGap))
	if len(right) > 0 {
		room -= textWidth(joinHints(right)) + len(hintGap)
	}
	return footerLine(plain(truncate(m.message, room)), right, width)
}

// footerLine is left, then right right-aligned, inside one-cell margins.
func footerLine(left line, right []keyHint, width int) line {
	footer := append(line{{text: " "}}, left...)
	if len(right) == 0 {
		return footer
	}
	gap := max(len(hintGap), width-2-lineWidth(left)-textWidth(joinHints(right)))
	return append(footer, span{text: strings.Repeat(" ", gap)}, span{text: joinHints(right), attr: ansiDim}, span{text: " "})
}

func keySpans(hints []keyHint) line {
	spans := line{}
	for i, hint := range hints {
		if i > 0 {
			spans = append(spans, span{text: hintGap})
		}
		if hint == droppedHints {
			spans = append(spans, span{text: hint.key, attr: ansiDim})
			continue
		}
		spans = append(spans, span{text: keyDisplay(hint.key), attr: ansiBold}, span{text: " " + hint.label})
	}
	return spans
}

// fitHints splits leading and trailing hints into the two sides of a
// footer width cells wide. Short of room it drops trailing hints from the
// end except the last pinnedHints, then leading ones from the end, and
// leaves droppedHints for each run of leading ones it dropped; help lists
// the trailing ones.
func fitHints(leading, trailing []keyHint, width int) (left, right []keyHint) {
	hints := slices.Concat(leading, trailing)
	dropOrder := []int{}
	for i := len(hints) - pinnedHints - 1; i >= len(leading); i-- {
		dropOrder = append(dropOrder, i)
	}
	for i := len(leading) - 1; i >= 0; i-- {
		dropOrder = append(dropOrder, i)
	}
	dropped := make([]bool, len(hints))
	fit := func() ([]keyHint, []keyHint) {
		return keptHints(leading, dropped[:len(leading)], true), keptHints(trailing, dropped[len(leading):], false)
	}
	left, right = fit()
	for _, i := range dropOrder {
		if footerWidth(left, right) <= width {
			break
		}
		dropped[i] = true
		left, right = fit()
	}
	return left, right
}

func footerWidth(left, right []keyHint) int {
	width := textWidth(joinHints(left)) + textWidth(joinHints(right))
	if len(left) > 0 && len(right) > 0 {
		width += len(hintGap)
	}
	return width
}

func keptHints(hints []keyHint, dropped []bool, marked bool) []keyHint {
	kept := []keyHint{}
	for i, hint := range hints {
		switch {
		case !dropped[i]:
			kept = append(kept, hint)
		case marked && (len(kept) == 0 || kept[len(kept)-1] != droppedHints):
			kept = append(kept, droppedHints)
		}
	}
	return kept
}

func joinHints(hints []keyHint) string {
	parts := []string{}
	for _, hint := range hints {
		parts = append(parts, hintText(hint))
	}
	return strings.Join(parts, hintGap)
}

// itemHints lists the keys the selected item accepts, asking the model's
// own refusal rules.
func (m Model) itemHints() []keyHint {
	hints := []keyHint{}
	if m.tab == tabRules {
		rule, ok := m.selectedRule()
		if !ok {
			return hints
		}
		for _, key := range ruleKeys {
			if ruleKeyRefusal(rule, key) != "" || key == "m" && len(m.marks) < 2 {
				continue
			}
			hints = append(hints, keyHint{key, ruleKeyLabel(rule, key, m.isMarked(rule.ID))})
		}
		return hints
	}
	suggestion, ok := m.selectedSuggestion()
	if !ok {
		return hints
	}
	for _, k := range inboxKeys {
		if k.kind != suggestion.Kind {
			continue
		}
		if rule, found := m.onlyRule(suggestion); k.kind == "stale_candidate" && (!found || ruleKeyRefusal(rule, k.key) != "") {
			continue
		}
		hints = append(hints, keyHint{k.key, k.label})
	}
	return hints
}

func ruleKeyLabel(rule preferences.InventoryRule, key string, marked bool) string {
	switch {
	case key == "p" && rule.IsPinned:
		return "unpin"
	case key == " " && marked:
		return "unmark"
	}
	return ruleKeyLabels[key]
}
