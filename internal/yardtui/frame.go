package yardtui

import (
	"fmt"
	"strings"
)

// wheelStep is how many rows one notch of the wheel moves the selection.
const wheelStep = 3

type clickKind int

const (
	clickNone   clickKind = iota
	clickKey              // press key
	clickRow              // select list row index; on the selected row, open the menu
	clickMember           // select the conflict member index
	clickMenu             // run menu row index
	clickChoice           // choose (or toggle) row index of the form's chooser or checklist
	clickHeader           // a group header of the list: the wheel scrolls over it, a click does nothing
	clickMark             // mark or unmark list row index
)

// click is what a click on a span means.
type click struct {
	kind  clickKind
	key   string
	index int
}

// region is a run of cells [from, to) on row where a click means click.
type region struct {
	row, from, to int
	click         click
}

// frame is one screen: its lines and where they can be clicked.
type frame struct {
	lines   []line
	regions []region
}

// View draws the model as exactly height lines of at most width cells.
func (m Model) View(width, height int) []string {
	f := m.frame(width, height)
	rendered := make([]string, len(f.lines))
	for i, ln := range f.lines {
		rendered[i] = render(ln, m.color)
	}
	return rendered
}

// frame lays out the screen. The regions are read off the spans of its
// lines, so a click lands where the text it stands for is drawn.
func (m Model) frame(width, height int) frame {
	if height <= 0 {
		return frame{lines: []line{}}
	}
	if width <= 0 {
		return frame{lines: make([]line, height)}
	}
	if m.tab == tabRules {
		m.frameRules = m.visibleRules()
	}
	l := newLayout(width)
	entries, cursor, empty := m.listEntries(l.listWidth)
	listLength := max(1, len(entries))
	if m.showHelp {
		listLength = len(helpLines(l.listWidth, m.inventory.GenerationID, m.adviserLabel, m.polishAdviserLabel, m.autoPolishLabel, m.autoPolishTip))
	}
	area := m.areaLines(l.areaWidth, height)
	need, keep := m.areaNeeds(len(area), listLength, l.areaWidth)
	if m.showHelp && !l.side {
		// Stacked, help is a screen of its own: no rule lines or detail.
		l.listRows = max(0, height-2)
	} else {
		l = l.allocate(max(0, height-2), listLength, len(area), need, keep)
	}
	position := ""
	if !m.showHelp && len(entries) > l.listRows {
		// The last row is an item, so its index counts the items.
		position = fmt.Sprintf("%d/%d", entries[cursor].index+1, entries[len(entries)-1].index+1)
	}
	if marked := len(m.marks()); marked > 0 && !m.showHelp {
		position = strings.TrimSuffix(fmt.Sprintf("%d marked · %s", marked, position), " · ")
	}

	screen := []line{m.header(width)}
	if l.rules {
		screen = append(screen, l.ruleLine(width, "┬", position))
	}
	screen = append(screen, m.body(l, width, m.listArea(entries, cursor, empty, l.listWidth, l.listRows))...)
	if l.rules {
		screen = append(screen, l.ruleLine(width, "┴", ""))
	}
	if height > 1 {
		screen = append(screen, m.footer(width))
	}
	for i, ln := range screen {
		screen[i] = clip(ln, width)
	}
	return frame{lines: screen, regions: regionsOf(screen)}
}

// areaNeeds is how many rows the open form, resolve view or menu needs
// in an area of length lines, and how many rows it leaves the list of
// listLength rows; browsing needs none and leaves the list one.
func (m Model) areaNeeds(length, listLength, width int) (need, keep int) {
	switch {
	case m.form.kind != "":
		return length, 1
	case m.resolve.showing():
		return length, min(listLength, resolveListRows)
	case m.showMenu:
		menu, _ := m.menuLines(width)
		return min(length, len(menu)+2), min(listLength, menuListRows)
	}
	return 0, 1
}

// regionsOf measures each line's clickable spans, joining neighbours that
// mean the same click.
func regionsOf(lines []line) []region {
	regions := []region{}
	for row, ln := range lines {
		column := 0
		for _, s := range ln {
			width := textWidth(s.text)
			last := len(regions) - 1
			switch {
			case s.click.kind == clickNone || width == 0:
			case last >= 0 && regions[last].row == row && regions[last].to == column && regions[last].click == s.click:
				regions[last].to += width
			default:
				regions = append(regions, region{row: row, from: column, to: column + width, click: s.click})
			}
			column += width
		}
	}
	return regions
}

func (f frame) at(x, y int) (click, bool) {
	for _, r := range f.regions {
		if r.row == y && r.from <= x && x < r.to {
			return r.click, true
		}
	}
	return click{}, false
}

// Clicked is a left click on cell x, y of the width by height frame. It
// does what the key the clicked text stands for does; a click anywhere on
// help closes it, and a click on nothing does nothing.
func (m Model) Clicked(x, y, width, height int) (Model, *Effect) {
	if m.batching() {
		return m, nil
	}
	if m.showHelp {
		m.showHelp, m.message = false, ""
		return m, nil
	}
	target, ok := m.frame(width, height).at(x, y)
	if m.resolve.showing() {
		return m.resolveClicked(target, ok)
	}
	if !ok || target.kind == clickHeader {
		return m, nil
	}
	m.message = ""
	switch target.kind {
	case clickKey:
		return m.Update(keyFor(target.key))
	case clickRow:
		return m.clickedRow(target.index)
	case clickMark:
		m.showMenu, m.menuCursor = false, 0
		return m.toggledMark(target.index), nil
	case clickMember:
		m.member = target.index
	case clickMenu:
		m.menuCursor = target.index
		return m.Update(Key{Name: "enter"})
	case clickChoice:
		return m.clickedChoice(target.index)
	}
	return m, nil
}

// clickedRow selects list row index; a click on the selected row opens the
// actions menu.
func (m Model) clickedRow(index int) (Model, *Effect) {
	selected := m.inboxCursor
	if m.tab == tabRules {
		selected = m.ruleCursor
	}
	m.showMenu, m.menuCursor = false, 0
	if index == selected {
		return m.Update(Key{Name: "enter"})
	}
	m = m.droppedAnchors()
	if m.tab == tabRules {
		m.ruleCursor = index
	} else {
		m.inboxCursor, m.member = index, 0
	}
	return m, nil
}

// clickedChoice toggles a checklist row, or selects a chooser row and
// confirms it when it was already selected.
func (m Model) clickedChoice(index int) (Model, *Effect) {
	switch {
	case m.form.step == stepSurfaces:
		m.form.choice = index
		return m.Update(Key{Rune: ' '})
	case index == m.form.choice:
		return m.Update(Key{Name: "enter"})
	}
	m.form.choice = index
	return m, nil
}

// Scrolled is delta notches of the wheel (negative is up) on cell x, y of
// the width by height frame: over the list it moves the selection
// wheelStep rows a notch, and elsewhere it does nothing.
func (m Model) Scrolled(x, y, delta, width, height int) (Model, *Effect) {
	if m.resolve.phase != resolveOff || m.batching() {
		return m, nil
	}
	if target, ok := m.frame(width, height).at(x, y); !ok || target.kind != clickRow && target.kind != clickHeader && target.kind != clickMark {
		return m, nil
	}
	m.message = ""
	m.showMenu, m.menuCursor = false, 0
	m = m.droppedAnchors()
	if m.tab == tabRules {
		m.ruleCursor = clamped(m.ruleCursor+wheelStep*delta, len(m.visibleRules()))
	} else {
		m.inboxCursor, m.member = clamped(m.inboxCursor+wheelStep*delta, len(m.inventory.Suggestions)), 0
	}
	return m, nil
}
