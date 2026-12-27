package yardtui

import (
	"slices"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

type selection struct {
	marked  []string
	ranging bool
	anchor  int
	base    []string
}

// J and K are for terminals that send no shifted arrows.
var rangeMoves = map[string]string{
	"shift+down": "down", "J": "down", "shift+up": "up", "K": "up",
	"shift+pgdn": "pgdn", "shift+pgup": "pgup", "shift+end": "end", "shift+home": "home",
}

func (m Model) marks() []string {
	return m.selections[m.tab].marked
}

func (m Model) isMarked(id string) bool {
	return slices.Contains(m.marks(), id)
}

func (m Model) rowIDs() []string {
	ids := []string{}
	switch m.tab {
	case tabToday:
		for _, row := range m.todayRows() {
			ids = append(ids, row.id)
		}
		return ids
	case tabRules:
		for _, rule := range m.visibleRules() {
			ids = append(ids, rule.ID)
		}
		return ids
	case tabPacks:
		for _, pack := range m.inventory.Packs {
			ids = append(ids, pack.Name)
		}
		return ids
	case tabPerformance:
		for _, item := range m.inventory.Performance {
			ids = append(ids, performanceItemID(item))
		}
		return ids
	}
	for _, suggestion := range m.inventory.Suggestions {
		ids = append(ids, suggestion.Key)
	}
	return ids
}

func (m Model) cursor() int {
	switch m.tab {
	case tabToday:
		return m.todayCursor
	case tabRules:
		return m.ruleCursor
	case tabPacks:
		return m.packCursor
	case tabPerformance:
		return m.performanceCursor
	}
	return m.suggestionCursor
}

func (m Model) withCursor(cursor int) Model {
	switch m.tab {
	case tabToday:
		m.todayCursor = cursor
	case tabRules:
		m.ruleCursor = cursor
	case tabPacks:
		m.packCursor = cursor
	case tabPerformance:
		m.performanceCursor = cursor
	default:
		m.suggestionCursor, m.member = cursor, 0
	}
	return m
}

func (m Model) selectedID() (string, bool) {
	ids := m.rowIDs()
	if cursor := m.cursor(); cursor < len(ids) {
		return ids[cursor], true
	}
	return "", false
}

func (m Model) toggledMark(index int) Model {
	ids := m.rowIDs()
	if index < 0 || index >= len(ids) {
		return m
	}
	m = m.droppedAnchors()
	m.selections[m.tab].marked = toggled(m.marks(), ids[index])
	return m
}

func (m Model) extended(move string) Model {
	ids := m.rowIDs()
	if len(ids) == 0 {
		return m
	}
	s := m.selections[m.tab]
	if !s.ranging {
		s = selection{marked: s.marked, ranging: true, anchor: m.cursor(), base: s.marked}
	}
	cursor := termui.MovedCursor(m.cursor(), len(ids), move)
	low, high := min(s.anchor, cursor), max(s.anchor, cursor)
	s.marked = sortedUnique(slices.Concat(s.base, ids[low:high+1]))
	m.selections[m.tab] = s
	return m.withCursor(cursor)
}

func (m Model) droppedAnchors() Model {
	for i := range m.selections {
		m.selections[i] = selection{marked: m.selections[i].marked}
	}
	return m
}

func (m Model) clearedMarks() Model {
	m.selections[m.tab] = selection{}
	return m
}

func (m Model) prunedMarks() Model {
	m = m.droppedAnchors()
	keep := map[tab]func(string) bool{
		tabSuggestions: func(key string) bool { return m.suggestionIndex(key) >= 0 },
		tabRules:       func(id string) bool { _, ok := m.rule(id); return ok },
		tabPerformance: func(id string) bool {
			return slices.ContainsFunc(m.inventory.Performance, func(item preferences.PerformanceItem) bool { return performanceItemID(item) == id })
		},
	}
	for t, exists := range keep {
		m.selections[t].marked = slices.DeleteFunc(slices.Clone(m.selections[t].marked), func(id string) bool { return !exists(id) })
	}
	return m
}

func (m Model) markedInOrder() []string {
	unlisted := map[string]bool{}
	for _, id := range m.marks() {
		unlisted[id] = true
	}
	ordered := []string{}
	take := func(id string) {
		if unlisted[id] {
			ordered, unlisted[id] = append(ordered, id), false
		}
	}
	for _, id := range m.rowIDs() {
		take(id)
	}
	if m.tab == tabRules {
		for _, rule := range m.inventory.Rules {
			take(rule.ID)
		}
	}
	return ordered
}

func (m Model) markedRule(id string) (preferences.InventoryRule, bool) {
	if m.tab == tabRules || m.tab == tabPerformance {
		return m.rule(id)
	}
	suggestion, ok := m.markedSuggestion(id)
	if !ok || suggestion.Kind != "stale_candidate" {
		return preferences.InventoryRule{}, false
	}
	return m.onlyRule(suggestion)
}

func (m Model) markedSuggestion(key string) (preferences.Suggestion, bool) {
	index := m.suggestionIndex(key)
	if m.tab != tabSuggestions || index < 0 {
		return preferences.Suggestion{}, false
	}
	return m.inventory.Suggestions[index], true
}
