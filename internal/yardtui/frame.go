package yardtui

import (
	"fmt"
	"strings"

	"github.com/BSH2409/hunkyard/internal/termui"
)

const (
	clickMember = termui.ClickCustom + iota // select the conflict member index
	clickMenu                               // run menu row index
	clickMark                               // mark or unmark list row index
)

// View draws the model as exactly height lines of at most width cells.
func (m Model) View(width, height int) []string {
	return m.frame(width, height).Rendered(m.color)
}

// frame lays out the screen.
func (m Model) frame(width, height int) termui.Frame {
	if height <= 0 {
		return termui.Frame{Lines: []termui.Line{}}
	}
	if width <= 0 {
		return termui.Frame{Lines: make([]termui.Line, height)}
	}
	if m.tab == tabRules {
		m.frameRules = m.visibleRules()
	}
	l := termui.NewLayout(width)
	entries, cursor, empty := m.listEntries(l.ListWidth)
	listLength := max(1, len(entries))
	if m.showHelp {
		listLength = len(helpLines(l.ListWidth, m.inventory.GenerationID, m.adviserLabel, m.polishAdviserLabel, m.maintenanceLabel, m.autoPolishLabel, m.autoPolishTip))
	}
	area := m.areaLines(l.AreaWidth, height)
	need, keep := m.areaNeeds(len(area), listLength, l.AreaWidth)
	if m.showHelp && !l.Side {
		// Stacked, help is a screen of its own: no rule lines or detail.
		l.ListRows = max(0, height-2)
	} else {
		l = l.Allocate(max(0, height-2), listLength, len(area), need, keep)
	}
	position := ""
	if !m.showHelp && len(entries) > l.ListRows {
		// The last row is an item, so its index counts the items.
		position = fmt.Sprintf("%d/%d", entries[cursor].Index+1, entries[len(entries)-1].Index+1)
	}
	if marked := len(m.marks()); marked > 0 && !m.showHelp {
		position = strings.TrimSuffix(fmt.Sprintf("%d marked · %s", marked, position), " · ")
	}

	screen := []termui.Line{m.header(width)}
	if l.Rules {
		screen = append(screen, l.RuleLine(width, "┬", position))
	}
	screen = append(screen, l.Body(width, m.listArea(entries, cursor, empty, l.ListWidth, l.ListRows), m.areaLines)...)
	if l.Rules {
		screen = append(screen, l.RuleLine(width, "┴", ""))
	}
	if height > 1 {
		screen = append(screen, m.footer(width))
	}
	return termui.NewFrame(screen, width)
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
	target, ok := m.frame(width, height).At(x, y)
	if m.resolve.showing() {
		return m.resolveClicked(target, ok)
	}
	if !ok || target.Kind == termui.ClickHeader {
		return m, nil
	}
	m.message = ""
	switch target.Kind {
	case termui.ClickKey:
		return m.Update(termui.KeyNamed(target.Key))
	case termui.ClickRow:
		return m.clickedRow(target.Index)
	case clickMark:
		m.showMenu, m.menuCursor = false, 0
		return m.toggledMark(target.Index), nil
	case clickMember:
		m.member = target.Index
	case clickMenu:
		m.menuCursor = target.Index
		return m.Update(termui.Key{Name: "enter"})
	case termui.ClickChoice:
		return m.clickedChoice(target.Index)
	}
	return m, nil
}

// clickedRow selects list row index; a click on the selected row opens the
// actions menu.
func (m Model) clickedRow(index int) (Model, *Effect) {
	m.showMenu, m.menuCursor = false, 0
	if index == m.cursor() {
		return m.Update(termui.Key{Name: "enter"})
	}
	return m.droppedAnchors().withCursor(index), nil
}

// clickedChoice toggles a checklist row, or selects a chooser row and
// confirms it when it was already selected.
func (m Model) clickedChoice(index int) (Model, *Effect) {
	switch {
	case m.form.step == stepSurfaces:
		m.form.choice = index
		return m.Update(termui.Key{Rune: ' '})
	case index == m.form.choice:
		return m.Update(termui.Key{Name: "enter"})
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
	if target, ok := m.frame(width, height).At(x, y); !ok || target.Kind != termui.ClickRow && target.Kind != termui.ClickHeader && target.Kind != clickMark {
		return m, nil
	}
	m.message = ""
	m.showMenu, m.menuCursor = false, 0
	m = m.droppedAnchors()
	return m.withCursor(termui.Clamped(m.cursor()+termui.WheelStep*delta, len(m.rowIDs()))), nil
}
