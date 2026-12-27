package yardtui

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

type tab int

const (
	tabToday tab = iota
	tabSuggestions
	tabRules
	tabPacks
	tabPerformance
	tabCount = 5
)

const readOnlyMessage = "imported rules are read-only"

const newStatus = "new"

type statusFilter struct {
	name    string
	matches func(Model, preferences.InventoryRule) bool
}

var statusFilters = []statusFilter{
	{"live", func(_ Model, rule preferences.InventoryRule) bool { return isLive(rule) }},
	{"candidate", hasStatus("candidate", "dormant")},
	{"active", hasStatus("active")},
	{"core", hasStatus("core")},
	{"retired", func(_ Model, rule preferences.InventoryRule) bool { return !isLive(rule) }},
	{"all", func(Model, preferences.InventoryRule) bool { return true }},
	{newStatus, Model.isLearned},
}

func isLive(rule preferences.InventoryRule) bool {
	return rule.Status != "superseded"
}

func hasStatus(statuses ...string) func(Model, preferences.InventoryRule) bool {
	return func(_ Model, rule preferences.InventoryRule) bool { return slices.Contains(statuses, rule.Status) }
}

type Model struct {
	inventory          preferences.Inventory
	frameRules         []preferences.InventoryRule
	tab                tab
	todayCursor        int
	suggestionCursor   int
	ruleCursor         int
	packCursor         int
	performanceCursor  int
	member             int
	statusFilter       int
	scopeFilter        string
	surfaceFilter      string
	packFilter         string
	layerFilter        string
	compliance         int  // index into complianceFilters
	byUseful           bool // sort each scope's rules by how often they were useful
	search             string
	selections         [tabCount]selection
	batch              batchRun
	form               form
	message            string
	showHelp           bool
	showMenu           bool
	menuCursor         int
	color              bool
	tints              rowTints
	resolve            resolveRun
	adviserLabel       string
	adviserProblem     string
	adviser            preferences.Adviser
	installedHosts     []string
	polishAdviser      preferences.Adviser
	polishAdviserLabel string
	autoPolishLabel    string
	autoPolishTip      string
	maintenanceLabel   string
	afterLogin         string
	reviews            []Review
	reviewsListed      bool
	reviewsProblem     string
	opening            string
	now                time.Time
}

func NewModel(inventory preferences.Inventory) Model {
	return Model{inventory: inventory, tab: tabSuggestions}
}

func (m Model) Loaded(inventory preferences.Inventory, status string, err error) (Model, *Effect) {
	today, _ := m.selectedTodayRow()
	m.inventory = inventory
	m = m.withTodayRow(today.id)
	m.form = form{}
	m.message = status
	m.member = 0
	m.showMenu, m.menuCursor = false, 0
	m.suggestionCursor = termui.Clamped(m.suggestionCursor, len(inventory.Suggestions))
	m.ruleCursor = termui.Clamped(m.ruleCursor, len(m.visibleRules()))
	m.packCursor = termui.Clamped(m.packCursor, len(inventory.Packs))
	m.performanceCursor = termui.Clamped(m.performanceCursor, len(inventory.Performance))
	m = m.prunedMarks()
	if m.batch.phase == batchFinishing {
		m = m.batchFinished()
		if err != nil {
			m.message += " " + err.Error()
		}
		return m, nil
	}
	if m.resolve.phase == resolveSettling {
		m.message = ""
		return m.settled(status, err)
	}
	if err != nil {
		m.message = err.Error()
	}
	return m, nil
}

func (m Model) Update(key termui.Key) (Model, *Effect) {
	if key.Name == "ctrl+c" {
		return m, &Effect{Kind: effectQuit}
	}
	if m.batching() {
		return m.updateBatch(key)
	}
	if key.Pasted && !m.form.step.isText() {
		return m, nil
	}
	if m.resolve.phase != resolveOff {
		return m.updateResolve(key)
	}
	m.message = ""
	switch {
	case m.form.kind != "":
		return m.updateForm(key)
	case m.showHelp:
		m.showHelp = false
		return m, nil
	case m.showMenu:
		return m.updateMenu(termui.KeyName(key))
	}
	return m.updateBrowse(termui.KeyName(key))
}

func (m Model) updateBrowse(name string) (Model, *Effect) {
	if move, ok := rangeMoves[name]; ok {
		if m.tab == tabToday {
			return m.updateBrowse(move)
		}
		return m.extended(move), nil
	}
	m = m.droppedAnchors()
	switch name {
	case "enter":
		if m.tab == tabToday {
			return m.openTodayRow()
		}
		m.showMenu, m.menuCursor = true, 0
	case "left", "h":
		m.tab = tab(max(0, int(m.tab)-1))
	case "right", "l":
		m.tab = tab(min(tabCount-1, int(m.tab)+1))
	case "j", "down", "k", "up", "pgdn", "pgup", "home", "end":
		m = m.withCursor(termui.MovedCursor(m.cursor(), len(m.rowIDs()), name))
	default:
		return m.dispatch(name)
	}
	return m, nil
}

func ruleKeyRefusal(rule preferences.InventoryRule, name string) string {
	switch {
	case !rule.IsEditable:
		return readOnlyMessage
	case name == "a" && rule.Status != "candidate" && rule.Status != "dormant":
		return "Only candidate or dormant rules can be accepted."
	case name == "u" && (rule.Status != "superseded" || rule.SupersededBy != ""):
		return "Only a rule you retired can be restored."
	case name != "a" && name != "u" && rule.Status == "superseded":
		return "This rule is retired or merged into another."
	}
	return ""
}

func doesNothingMessage(name string) string {
	if name == " " {
		name = "space"
	}
	return name + " does nothing here; press ? for help."
}

func (m Model) visibleRules() []preferences.InventoryRule {
	if m.frameRules != nil {
		return m.frameRules
	}
	visible := []preferences.InventoryRule{}
	for _, rule := range m.inventory.Rules {
		if m.isVisible(rule) {
			visible = append(visible, rule)
		}
	}
	slices.SortStableFunc(visible, func(a, b preferences.InventoryRule) int {
		if order := strings.Compare(groupKey(scopeOf(a)), groupKey(scopeOf(b))); order != 0 || !m.byUseful {
			return order
		}
		return cmp.Compare(usefulCount(b.Graded), usefulCount(a.Graded))
	})
	return visible
}

func groupKey(s scope) string {
	if s.kind == "global" {
		return ""
	}
	return repoShortName(s.repoKey) + "\x00" + s.repoKey
}

func (m Model) isVisible(rule preferences.InventoryRule) bool {
	query := strings.ToLower(m.search)
	return statusFilters[m.statusFilter].matches(m, rule) &&
		complianceFilters[m.compliance].matches(gradedCompliance(rule.Graded)) &&
		(m.scopeFilter == "" || m.scopeFilter == "global" && rule.ScopeKind == "global" || rule.ScopeKind == "repository" && rule.RepoKey == m.scopeFilter) &&
		(m.surfaceFilter == "" || slices.Contains(rule.Surfaces, m.surfaceFilter)) &&
		(m.packFilter == "" || rule.Pack == m.packFilter) &&
		(m.layerFilter == "" || rule.Layer == m.layerFilter) &&
		(strings.Contains(strings.ToLower(rule.Directive), query) || strings.Contains(strings.ToLower(rule.ID), query))
}

func (m Model) selectedRule() (preferences.InventoryRule, bool) {
	if m.tab == tabPerformance {
		item, _ := m.selectedPerformanceItem()
		return m.rule(item.RuleID)
	}
	if visible := m.visibleRules(); m.tab == tabRules && m.ruleCursor < len(visible) {
		return visible[m.ruleCursor], true
	}
	return preferences.InventoryRule{}, false
}

func (m Model) selectedPack() (preferences.InventoryPack, bool) {
	switch m.tab {
	case tabPacks:
		if m.packCursor < len(m.inventory.Packs) {
			return m.inventory.Packs[m.packCursor], true
		}
	case tabPerformance:
		item, _ := m.selectedPerformanceItem()
		for _, pack := range m.inventory.Packs {
			if pack.Name == item.Pack {
				return pack, true
			}
		}
	}
	return preferences.InventoryPack{}, false
}

func (m Model) selectedSuggestion() (preferences.Suggestion, bool) {
	if m.suggestionCursor >= len(m.inventory.Suggestions) {
		return preferences.Suggestion{}, false
	}
	return m.inventory.Suggestions[m.suggestionCursor], true
}

func (m Model) rule(id string) (preferences.InventoryRule, bool) {
	for _, rule := range m.inventory.Rules {
		if rule.ID == id {
			return rule, true
		}
	}
	return preferences.InventoryRule{}, false
}

func (m Model) onlyRule(suggestion preferences.Suggestion) (preferences.InventoryRule, bool) {
	if len(suggestion.RuleIDs) != 1 {
		return preferences.InventoryRule{}, false
	}
	return m.rule(suggestion.RuleIDs[0])
}

func (m Model) surfacesInUse() []string {
	used := []string{}
	for _, rule := range m.inventory.Rules {
		used = append(used, rule.Surfaces...)
	}
	return sortedUnique(used)
}

func (m Model) packsInUse() []string {
	used := []string{}
	for _, rule := range m.inventory.Rules {
		if rule.Pack != "" {
			used = append(used, rule.Pack)
		}
	}
	return sortedUnique(used)
}

func (m Model) layersInUse() []string {
	used := []string{}
	for _, rule := range m.inventory.Rules {
		if rule.Layer != "" {
			used = append(used, rule.Layer)
		}
	}
	return sortedUnique(used)
}

func nextOption(options []string, current string) string {
	return options[(slices.Index(options, current)+1)%len(options)]
}

func sortedUnique(values []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(values)))
}

func toggled(values []string, value string) []string {
	if slices.Contains(values, value) {
		return slices.DeleteFunc(slices.Clone(values), func(v string) bool { return v == value })
	}
	return sortedUnique(append(slices.Clone(values), value))
}
