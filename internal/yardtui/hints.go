package yardtui

import (
	"cmp"
	"slices"

	"github.com/BSH2409/hunkyard/internal/termui"
)

var (
	menuHint = termui.KeyHint{Key: "enter", Label: "actions"}
	tabsHint = termui.KeyHint{Key: "←→", Label: "tabs"}
	// moveHints are the keys that move rather than act; help lists them first.
	moveHints    = []termui.KeyHint{{Key: "↑↓ j k", Label: "move"}, {Key: "pgup pgdn", Label: "page"}, {Key: "home end", Label: "first and last"}, {Key: "←→ h l 0-4", Label: "tabs"}, {Key: "enter", Label: "actions, or open on Today"}}
	stopHint     = termui.KeyHint{Key: "esc", Label: "stop"}
	chooserHints = []termui.KeyHint{{Key: "↑↓", Label: "move"}, {Key: "enter", Label: "choose"}, {Key: "esc", Label: "cancel"}}
	formHints    = map[formStep][]termui.KeyHint{
		stepText:     {{Key: "enter", Label: "confirm"}, {Key: "esc", Label: "cancel"}},
		stepPrefer:   {{Key: "enter", Label: "confirm"}, {Key: "esc", Label: "cancel"}},
		stepAvoid:    {{Key: "enter", Label: "confirm"}, {Key: "esc", Label: "cancel"}},
		stepSurfaces: {{Key: " ", Label: "toggle"}, {Key: "enter", Label: "confirm"}, {Key: "esc", Label: "cancel"}},
		stepConfirm:  {{Key: "↑↓", Label: "move"}, {Key: "enter", Label: "choose"}, {Key: "y", Label: "yes"}, {Key: "n", Label: "no"}, {Key: "esc", Label: "cancel"}},
	}
)

// selectHints are the keys that mark rows; help lists them after the
// actions.
var selectHints = []termui.KeyHint{{Key: " ", Label: "mark"}, {Key: "shift+↑↓ J K", Label: "mark a run"}, {Key: "shift+pgup pgdn", Label: "mark a page"}, {Key: "shift+home end", Label: "mark to the first or last"}, {Key: "esc", Label: "clear marks"}}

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
func helpLines(width int, generation, adviser, polishAdviser, maintenance, autoPolish, autoPolishTip string) []termui.Line {
	lines := termui.HelpSection("Move", moveHints, width)
	for _, on := range helpSections {
		hints := []termui.KeyHint{}
		for _, a := range actionsIn([]string{on}) {
			if isTabKey(a.key) {
				continue // among the keys that move
			}
			hints = append(hints, termui.KeyHint{Key: a.key, Label: a.hint})
		}
		if on == onAnywhere {
			hints = append(hints, termui.KeyHint{Key: "esc", Label: "leave a form"}, termui.KeyHint{Key: "ctrl+c", Label: "quit"})
		}
		lines = append(lines, termui.HelpSection(cmp.Or(kindLabels[on], contextHeadings[on]), hints, width)...)
	}
	lines = slices.Concat(lines, termui.HelpSection("Select", selectHints, width), termui.HelpSection("Marked", batchHints(), width))
	// Last, so a screen too short for help loses them first.
	lines = append(lines, nil, termui.Dim(" auto resolve: "+cmp.Or(adviser, "none")), termui.Dim(" polish: "+cmp.Or(polishAdviser, "none")), termui.Dim(" maintenance: "+cmp.Or(maintenance, "off")), termui.Dim(" auto polish: "+cmp.Or(autoPolish, "off")))
	for _, text := range termui.Wrap(autoPolishTip, width-2) {
		lines = append(lines, termui.Dim(" "+text))
	}
	if generation != "" {
		lines = append(lines, termui.Dim(" generation "+generation))
	}
	return lines
}

// isTabKey is whether key opens a tab.
func isTabKey(key string) bool {
	return slices.ContainsFunc(headerTabs[:], func(t termui.Tab) bool { return t.Key == key })
}

// batchHints is the keys that act on every marked item they fit, each once.
func batchHints() []termui.KeyHint {
	hints := []termui.KeyHint{}
	for _, a := range actions {
		if hint := (termui.KeyHint{Key: a.key, Label: a.hint}); a.batch != nil && !slices.Contains(hints, hint) {
			hints = append(hints, hint)
		}
	}
	return hints
}

// footer puts the keys of the item or form on the left, keys bold, and the
// global keys dim on the right; a message takes the left side.
func (m Model) footer(width int) termui.Line {
	var leading, trailing []termui.KeyHint
	switch {
	case m.showHelp:
		leading = []termui.KeyHint{{Key: "any key", Label: "closes help"}}
	case m.form.kind != "" && formHints[m.form.step] != nil:
		leading = formHints[m.form.step]
	case m.form.kind != "":
		leading = chooserHints
	case m.resolve.showing():
		leading = m.resolve.hints()
	case m.batching():
		trailing = []termui.KeyHint{stopHint}
	case m.showMenu:
		leading = menuHints
	default:
		leading, trailing = m.browseHints()
	}
	room := width - 2
	message := m.footerMessage()
	if message == "" {
		left, right := termui.FitHints(leading, trailing, room)
		return termui.FooterLine(termui.KeySpans(left, termui.AttrBold, ""), right, width)
	}
	_, right := termui.FitHints(nil, trailing, room-termui.TextWidth(message)-len(termui.HintGap))
	if len(right) > 0 {
		room -= termui.TextWidth(termui.JoinHints(right)) + len(termui.HintGap)
	}
	return termui.FooterLine(termui.Plain(termui.Truncate(message, room)), right, width)
}

// isTabWide is whether actions on apply to the whole tab rather than the
// selected item: the footer puts them on the global side.
func isTabWide(on string) bool { return on == onSuggestionsTab || on == onRules || on == onAnywhere }

// browseHints is the menu key and the keys of the actions that apply to
// the selected item and the filters, then those that apply to the whole
// tab or anywhere. With marks, the actions that work on them come first and
// those that work on one item only are left out.
func (m Model) browseHints() (leading, trailing []termui.KeyHint) {
	marked := len(m.marks()) > 0
	if marked {
		for _, a := range m.batchActions() {
			if m.offered(a) {
				label, _ := a.labelsFor(m)
				leading = append(leading, termui.KeyHint{Key: a.key, Label: label})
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
			if a.key == headerTabs[0].Key {
				trailing = append(trailing, tabsHint) // one hint for them all
			}
			continue
		}
		if !a.applies(m) || marked && (a.batch != nil || a.single) {
			continue
		}
		label, _ := a.labelsFor(m)
		if slices.ContainsFunc(a.on, isTabWide) {
			trailing = append(trailing, termui.KeyHint{Key: a.key, Label: label})
			continue
		}
		leading = append(leading, termui.KeyHint{Key: a.key, Label: label})
	}
	return leading, trailing
}
