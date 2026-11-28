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
// filter and global keys, each section packed into as few lines as fit.
func helpLines(width int) []line {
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

func hintText(hint keyHint) string {
	return keyDisplay(hint.key) + " " + hint.label
}

func keyDisplay(key string) string {
	if key == " " {
		return "space"
	}
	return key
}

func (m Model) footer(width int) line {
	if m.message != "" {
		return plain(" " + m.message)
	}
	switch {
	case m.showHelp:
		return dim(" " + fitHints([]keyHint{{"any key", "closes help"}}, nil, width-1))
	case m.form.kind != "" && formHints[m.form.step] != nil:
		return dim(" " + fitHints(formHints[m.form.step], nil, width-1))
	case m.form.kind != "":
		return dim(" " + fitHints(chooserHints, nil, width-1))
	}
	hints := m.itemHints()
	if m.tab == tabRules {
		hints = append(hints, filterHints...)
	}
	return dim(" " + fitHints(hints, globalHints, width-1))
}

// fitHints joins leading then trailing hints in width cells. Short of room
// it drops leading hints from the end, then trailing ones except the last
// pinnedHints, and marks each run of dropped hints with "…".
func fitHints(leading, trailing []keyHint, width int) string {
	hints := slices.Concat(leading, trailing)
	dropOrder := []int{}
	for i := len(leading) - 1; i >= 0; i-- {
		dropOrder = append(dropOrder, i)
	}
	for i := len(hints) - pinnedHints - 1; i >= len(leading); i-- {
		dropOrder = append(dropOrder, i)
	}
	dropped := make([]bool, len(hints))
	text := joinHints(hints, dropped)
	for _, i := range dropOrder {
		if textWidth(text) <= width {
			break
		}
		dropped[i] = true
		text = joinHints(hints, dropped)
	}
	return text
}

func joinHints(hints []keyHint, dropped []bool) string {
	parts := []string{}
	for i, hint := range hints {
		switch {
		case !dropped[i]:
			parts = append(parts, hintText(hint))
		case len(parts) == 0 || parts[len(parts)-1] != "…":
			parts = append(parts, "…")
		}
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
