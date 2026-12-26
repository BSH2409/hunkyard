package yardtui

import (
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/termui"
)

// menuItem is one row of the actions menu. Running it dispatches key, as
// pressing that key would.
type menuItem struct {
	label    string
	key      string
	shortcut string // the key shown at the right; blank on a conflict's Keep rows
	member   int    // the conflict member a Keep row keeps; -1 on every other row
	stays    bool   // a filter that cycles: running it leaves the menu open
}

var menuHints = []termui.KeyHint{{Key: "↑↓", Label: "move"}, {Key: "enter", Label: "run"}, {Key: "esc", Label: "close"}}

// menuHeadlineRows is how many lines of the item's headline stay above a
// menu that leaves no room for its whole detail.
const menuHeadlineRows = 2

// headline is what the selected item is, wrapped: a rule's directive, a
// pack's name, an observation's excerpt, a stale candidate's directive, or the reason a
// conflict or duplicate is suggested.
func (m Model) headline(width int) []termui.Line {
	if rule, ok := m.selectedRule(); ok {
		return termui.PlainLines(termui.Wrap(rule.Directive, width))
	}
	if pack, ok := m.selectedPack(); ok {
		return termui.PlainLines(termui.Wrap(packTitle(pack), width))
	}
	if m.tab != tabSuggestions {
		return nil
	}
	suggestion, ok := m.selectedSuggestion()
	switch {
	case !ok:
		return nil
	case suggestion.Kind == "observation":
		return termui.PlainLines(termui.Wrap(`"`+m.observation(suggestion.ObservationID).Excerpt+`"`, width))
	case len(suggestion.RuleIDs) > 1 && suggestion.Reason != "":
		return termui.PlainLines(termui.Wrap(suggestion.Reason, width))
	}
	return termui.PlainLines(termui.Wrap(strings.Join(m.directivesOf(suggestion), " "), width))
}

// menuItems is the menu's rows: the item's actions, then from viewStart the
// tab's. readOnly is set for an imported rule, whose actions are replaced
// by a note. While the tab has marks the first group is instead the
// actions that work on them, each with the count it fits, and Clear marks.
func (m Model) menuItems() (items []menuItem, viewStart int, readOnly bool) {
	if len(m.marks()) > 0 {
		items = m.markedMenuItems()
		return append(items, m.viewMenuItems()...), len(items), false
	}
	if suggestion, ok := m.selectedSuggestion(); ok && m.tab == tabSuggestions && suggestion.Kind == "conflict" {
		directives := m.directivesOf(suggestion)
		for i := range directives {
			items = append(items, menuItem{label: "Keep: " + distinguishing(directives, i), key: "c", member: i})
		}
	}
	if rule, ok := m.selectedRule(); ok && !rule.IsEditable {
		readOnly = true
	}
	for _, a := range actionsIn(m.itemContexts()) {
		if a.menu != "" && a.applies(m) {
			items = append(items, m.menuItemFor(a))
		}
	}
	viewStart = len(items)
	return append(items, m.viewMenuItems()...), viewStart, readOnly
}

func (m Model) viewMenuItems() []menuItem {
	items := []menuItem{}
	for _, a := range actionsIn(m.viewContexts()) {
		if a.menu != "" && a.applies(m) {
			items = append(items, m.menuItemFor(a))
		}
	}
	return items
}

// markedMenuItems is "Accept 4 marked" for each action that works on the
// marks and fits enough of them, then Clear marks.
func (m Model) markedMenuItems() []menuItem {
	items := []menuItem{}
	for _, a := range m.batchActions() {
		if m.offered(a) {
			item := m.menuItemFor(a)
			item.label += " " + strconv.Itoa(len(m.fitting(a))) + " marked"
			items = append(items, item)
		}
	}
	for _, a := range actionsIn([]string{onMarks}) {
		items = append(items, m.menuItemFor(a))
	}
	return items
}

func (m Model) menuItemFor(a action) menuItem {
	_, label := a.labelsFor(m)
	return menuItem{label: label, key: a.key, shortcut: a.key, member: -1, stays: a.cycles}
}

// updateMenu moves the menu cursor and runs rows. Any other key a browse
// shortcut stands for closes the menu and runs as in browse mode; the rest
// do nothing.
func (m Model) updateMenu(name string) (Model, *Effect) {
	items, _, _ := m.menuItems()
	switch name {
	case "esc":
		m.showMenu, m.menuCursor = false, 0
	case "enter":
		if m.menuCursor >= len(items) {
			m.showMenu, m.menuCursor = false, 0
			return m, nil
		}
		return m.runMenuItem(items[m.menuCursor])
	case "j", "down", "k", "up", "pgdn", "pgup", "home", "end":
		m.menuCursor = termui.MovedCursor(m.menuCursor, len(items), name)
	default:
		if _, ok := m.actionFor(name); ok || slices.Contains([]string{"left", "right", "h", "l"}, name) {
			m.showMenu, m.menuCursor = false, 0
			return m.updateBrowse(name)
		}
	}
	return m, nil
}

// runMenuItem closes the menu and dispatches the row's key; a filter row
// that cycles leaves the menu open with the cursor on it.
func (m Model) runMenuItem(item menuItem) (Model, *Effect) {
	m.showMenu, m.menuCursor = false, 0
	if item.member >= 0 {
		m.member = item.member
	}
	m, effect := m.dispatch(item.key)
	if item.stays {
		items, _, _ := m.menuItems()
		m.showMenu = true
		m.menuCursor = max(0, slices.IndexFunc(items, func(other menuItem) bool { return other.key == item.key }))
	}
	return m, effect
}

// menuLines draws the menu in width cells: the item's rows or the
// read-only note, a rule, then the tab's rows. at is the cursor's line.
func (m Model) menuLines(width int) (lines []termui.Line, at int) {
	items, viewStart, readOnly := m.menuItems()
	for i, item := range items {
		if i == viewStart {
			if readOnly {
				lines = append(lines, termui.Dim(readOnlyMessage))
			}
			if i > 0 || readOnly {
				lines = append(lines, termui.Dim(strings.Repeat("─", width)))
			}
		}
		if i == m.menuCursor {
			at = len(lines)
		}
		lines = append(lines, termui.Clickable(menuRow(item, i == m.menuCursor, width), termui.Click{Kind: clickMenu, Index: i}))
	}
	return lines, at
}

// menuRow is the label on the left and the shortcut dim on the right; the
// selected row is marked and reversed across the width.
func menuRow(item menuItem, selected bool, width int) termui.Line {
	shortcut := termui.KeyDisplay(item.shortcut)
	room := max(1, width-2-termui.TextWidth(shortcut)-1)
	marker := "  "
	if selected {
		marker = "▸ "
	}
	ln := termui.Line{{Text: marker + termui.PadRight(termui.Truncate(item.label, room), room) + " "}, {Text: shortcut, Attr: termui.AttrDim}}
	if selected {
		ln = termui.Styled(ln, termui.AttrReverse)
	}
	return ln
}

// menuArea is the item over the menu: its whole detail when both fit, and
// otherwise its headline, of which it keeps at least two lines before the
// menu takes rows. Menu rows that do not fit scroll with the cursor.
func (m Model) menuArea(width, rows int) []termui.Line {
	menu, at := m.menuLines(width)
	detail := m.detailLines(width)
	room := rows - len(menu) - 1
	if len(detail) > room {
		detail = m.headline(width)
	}
	area := []termui.Line{}
	if len(detail) > 0 && rows >= 3 {
		keep := min(len(detail), max(menuHeadlineRows, room), rows-2)
		area = append(slices.Clone(detail[:keep]), nil)
	}
	shown := max(0, rows-len(area))
	start := termui.WindowStart(at, len(menu), shown)
	return append(area, menu[start:min(len(menu), start+shown)]...)
}
