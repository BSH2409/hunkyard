package yardtui

import (
	"cmp"
	"slices"
	"strings"
)

const (
	helpIndent  = 11
	hintGap     = "   "
	pinnedHints = 2 // "? help" and "q quit" stay in the footer
)

type keyHint struct{ key, label string }

var (
	menuHint = keyHint{"enter", "actions"}
	tabsHint = keyHint{"←→", "tabs"}
	// moveHints are the keys that move rather than act; help lists them first.
	moveHints    = []keyHint{{"↑↓ j k", "move"}, {"pgup pgdn", "page"}, {"home end", "first and last"}, {"←→ h l 0-4", "tabs"}, {"enter", "actions, or open on Today"}}
	stopHint     = keyHint{"esc", "stop"}
	chooserHints = []keyHint{{"↑↓", "move"}, {"enter", "choose"}, {"esc", "cancel"}}
	formHints    = map[formStep][]keyHint{
		stepText:     {{"enter", "confirm"}, {"esc", "cancel"}},
		stepPrefer:   {{"enter", "confirm"}, {"esc", "cancel"}},
		stepAvoid:    {{"enter", "confirm"}, {"esc", "cancel"}},
		stepSurfaces: {{" ", "toggle"}, {"enter", "confirm"}, {"esc", "cancel"}},
		stepConfirm:  {{"↑↓", "move"}, {"enter", "choose"}, {"y", "yes"}, {"n", "no"}, {"esc", "cancel"}},
	}
)

// selectHints are the keys that mark rows; help lists them after the
// actions.
var selectHints = []keyHint{{" ", "mark"}, {"shift+↑↓ J K", "mark a run"}, {"shift+pgup pgdn", "mark a page"}, {"shift+home end", "mark to the first or last"}, {"esc", "clear marks"}}

// helpSections orders the help screen: one section per place actions
// apply, a suggestion kind under its label, the others under these headings.
var (
	helpSections    = []string{"conflict", "duplicate", "observation", "stale_candidate", onSuggestion, onRule, onRules, onFilter, onPack, onSuggestionsTab, onAnywhere}
	contextHeadings = map[string]string{onSuggestion: "Any item", onRule: "Rules", onRules: "Rules tab", onFilter: "Filters", onPack: "Packs", onSuggestionsTab: "All items", onAnywhere: "Anywhere"}
)

// helpLines is the key table, one section per place actions apply, each
// packed into as few lines as fit, the keys that move and open the menu
// with the ones that apply anywhere, then the keys that mark rows and the
// actions that work on marks, and last the advisers auto resolve
// and Polish run, when automatic maintenance and auto polish run next with
// the tip to turn auto polish on while it is off, and the store generation
// the Yard shows.
func helpLines(width int, generation, adviser, polishAdviser, maintenance, autoPolish, autoPolishTip string) []line {
	lines := helpSection("Move", moveHints, width)
	for _, on := range helpSections {
		hints := []keyHint{}
		for _, a := range actionsIn([]string{on}) {
			if isTabKey(a.key) {
				continue // among the keys that move
			}
			hints = append(hints, keyHint{a.key, a.hint})
		}
		if on == onAnywhere {
			hints = append(hints, keyHint{"esc", "leave a form"}, keyHint{"ctrl+c", "quit"})
		}
		lines = append(lines, helpSection(cmp.Or(kindLabels[on], contextHeadings[on]), hints, width)...)
	}
	lines = slices.Concat(lines, helpSection("Select", selectHints, width), helpSection("Marked", batchHints(), width))
	// Last, so a screen too short for help loses them first.
	lines = append(lines, nil, dim(" auto resolve: "+cmp.Or(adviser, "none")), dim(" polish: "+cmp.Or(polishAdviser, "none")), dim(" maintenance: "+cmp.Or(maintenance, "off")), dim(" auto polish: "+cmp.Or(autoPolish, "off")))
	for _, text := range wrap(autoPolishTip, width-2) {
		lines = append(lines, dim(" "+text))
	}
	if generation != "" {
		lines = append(lines, dim(" generation "+generation))
	}
	return lines
}

// isTabKey is whether key opens a tab.
func isTabKey(key string) bool {
	return slices.ContainsFunc(headerTabs[:], func(t headerTab) bool { return t.key == key })
}

// batchHints is the keys that act on every marked item they fit, each once.
func batchHints() []keyHint {
	hints := []keyHint{}
	for _, a := range actions {
		if hint := (keyHint{a.key, a.hint}); a.batch != nil && !slices.Contains(hints, hint) {
			hints = append(hints, hint)
		}
	}
	return hints
}

// helpSection is hints packed into as few lines as fit beside heading.
func helpSection(heading string, hints []keyHint, width int) []line {
	lines := []line{}
	for i, text := range packHints(hints, width-helpIndent) {
		head := span{text: strings.Repeat(" ", helpIndent)}
		if i == 0 {
			head = span{text: padRight(" "+heading, helpIndent), attr: ansiDim}
		}
		lines = append(lines, line{head, {text: text}})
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

// hintClick is what a click on a hint means: its key, unless the hint
// describes keys ("↑↓", "any key") rather than naming one.
func hintClick(hint keyHint) click {
	if hint == droppedHints || strings.ContainsAny(hint.key, "↑↓←→") || hint.key == "any key" {
		return click{}
	}
	return click{kind: clickKey, key: hint.key}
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
	case m.resolve.showing():
		leading = m.resolve.hints()
	case m.batching():
		trailing = []keyHint{stopHint}
	case m.showMenu:
		leading = menuHints
	default:
		leading, trailing = m.browseHints()
	}
	room := width - 2
	message := m.footerMessage()
	if message == "" {
		left, right := fitHints(leading, trailing, room)
		return footerLine(keySpans(left, ansiBold, ""), right, width)
	}
	_, right := fitHints(nil, trailing, room-textWidth(message)-len(hintGap))
	if len(right) > 0 {
		room -= textWidth(joinHints(right)) + len(hintGap)
	}
	return footerLine(plain(truncate(message, room)), right, width)
}

// footerLine is left, then right right-aligned, inside one-cell margins.
func footerLine(left line, right []keyHint, width int) line {
	footer := append(line{{text: " "}}, left...)
	if len(right) == 0 {
		return footer
	}
	gap := max(len(hintGap), width-2-lineWidth(left)-textWidth(joinHints(right)))
	return slices.Concat(footer, line{{text: strings.Repeat(" ", gap)}}, keySpans(right, ansiDim, ansiDim), line{{text: " "}})
}

// keySpans draws hints, each key in keyAttr and its label in labelAttr; a
// click on a hint presses its key.
func keySpans(hints []keyHint, keyAttr, labelAttr string) line {
	spans := line{}
	for i, hint := range hints {
		if i > 0 {
			spans = append(spans, span{text: hintGap, attr: labelAttr})
		}
		if hint == droppedHints {
			spans = append(spans, span{text: hint.key, attr: ansiDim})
			continue
		}
		spans = append(spans, clickable(line{{text: keyDisplay(hint.key), attr: keyAttr}, {text: " " + hint.label, attr: labelAttr}}, hintClick(hint))...)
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

// isTabWide is whether actions on apply to the whole tab rather than the
// selected item: the footer puts them on the global side.
func isTabWide(on string) bool { return on == onSuggestionsTab || on == onRules || on == onAnywhere }

// browseHints is the menu key and the keys of the actions that apply to
// the selected item and the filters, then those that apply to the whole
// tab or anywhere. With marks, the actions that work on them come first and
// those that work on one item only are left out.
func (m Model) browseHints() (leading, trailing []keyHint) {
	marked := len(m.marks()) > 0
	if marked {
		for _, a := range m.batchActions() {
			if m.offered(a) {
				label, _ := a.labelsFor(m)
				leading = append(leading, keyHint{a.key, label})
			}
		}
	}
	if m.tab != tabToday {
		leading = append(leading, menuHint)
	} else if hint, ok := m.todayEnterHint(); ok {
		leading = append(leading, hint)
	}
	for _, a := range actionsIn(slices.Concat(m.itemContexts(), m.viewContexts())) {
		if isTabKey(a.key) {
			if a.key == headerTabs[0].key {
				trailing = append(trailing, tabsHint) // one hint for them all
			}
			continue
		}
		if !a.applies(m) || marked && (a.batch != nil || a.single) {
			continue
		}
		label, _ := a.labelsFor(m)
		if slices.ContainsFunc(a.on, isTabWide) {
			trailing = append(trailing, keyHint{a.key, label})
			continue
		}
		leading = append(leading, keyHint{a.key, label})
	}
	return leading, trailing
}
