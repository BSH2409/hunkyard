package yardtui

import (
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/termui"
)

type menuItem struct {
	label    string
	key      string
	shortcut string
	member   int
	stays    bool
}

var menuHints = []termui.KeyHint{{Key: "↑↓", Label: "move"}, {Key: "enter", Label: "run"}, {Key: "esc", Label: "close"}}

const menuHeadlineRows = 2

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
