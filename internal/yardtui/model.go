package yardtui

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

// Key is one keypress: a printable Rune, or a Name ("up", "down", "left",
// "right", "pgup", "pgdn", "home", "end", each of up, down, pgup, pgdn, home
// and end with "shift+" before it, "enter", "esc", "backspace", "tab",
// "ctrl+c"), or a Mouse event with the other fields empty. Pasted marks a
// Rune that arrived inside a bracketed paste; only a text field takes it,
// so pasted text never runs as commands.
type Key struct {
	Rune   rune
	Name   string
	Pasted bool
	Mouse  *Mouse
}

// Mouse is a press of the left button (Wheel 0) or one notch of the wheel
// (Wheel -1 up, 1 down) on cell X, Y, counted from 0 at the top left.
type Mouse struct{ X, Y, Wheel int }

func keyName(k Key) string {
	if k.Name != "" {
		return k.Name
	}
	return string(k.Rune)
}

// keyFor is the Key a key name stands for, as keyName would name it.
func keyFor(name string) Key {
	if runes := []rune(name); len(runes) == 1 {
		return Key{Rune: runes[0]}
	}
	return Key{Name: name}
}

type tab int

const (
	tabToday tab = iota
	tabSuggestions
	tabRules
	tabPacks
	tabPerformance
	tabCount = 5
)

const pageStep = 10

const readOnlyMessage = "imported rules are read-only"

// newStatus names the filter for the rules learned lately.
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

// isLive is false for a rule retired or merged into another.
func isLive(rule preferences.InventoryRule) bool {
	return rule.Status != "superseded"
}

func hasStatus(statuses ...string) func(Model, preferences.InventoryRule) bool {
	return func(_ Model, rule preferences.InventoryRule) bool { return slices.Contains(statuses, rule.Status) }
}

// Model is the Yard's whole screen state. Update never changes its receiver.
type Model struct {
	inventory         preferences.Inventory
	frameRules        []preferences.InventoryRule
	tab               tab
	todayCursor       int // index into todayRows()
	suggestionCursor  int // index into inventory.Suggestions
	ruleCursor        int // index into visibleRules()
	packCursor        int // index into inventory.Packs
	performanceCursor int // index into inventory.Performance
	member            int // the selected rule of the conflict under suggestionCursor
	statusFilter      int // index into statusFilters
	scopeFilter       string
	surfaceFilter     string
	packFilter        string // a pack's name, or "" for every rule
	layerFilter       string // a selection layer, or "" for every one
	compliance        int    // index into complianceFilters
	byUseful          bool   // sort each scope's rules by how often they were useful
	search            string
	selections        [tabCount]selection // each tab's marks
	batch             batchRun
	form              form
	message           string
	showHelp          bool
	showMenu          bool // the actions menu is open in the detail pane
	menuCursor        int  // index into menuItems()
	color             bool // draw colours; set once from the environment by Run
	tints             rowTints
	resolve           resolveRun
	// adviserLabel names the model CLI auto resolve runs; adviserProblem,
	// when set, says why there is none. adviser is the one auto resolve
	// runs (zero when there is none) and installedHosts the adviser CLIs on
	// PATH, which the AI and model picker starts from. The loop sets them at
	// start and AdviserChosen when the picker switches the adviser.
	adviserLabel   string
	adviserProblem string
	adviser        preferences.Adviser
	installedHosts []string
	// polishAdviser is the adviser Polish runs, and polishAdviserLabel names
	// it: the same CLI with the polish job's model and effort. The loop
	// sets them with the others.
	polishAdviser      preferences.Adviser
	polishAdviserLabel string
	// autoPolishLabel says when auto polish runs next, or "off", and
	// autoPolishTip suggests turning it on while it is off and has work;
	// help shows both.
	autoPolishLabel string
	autoPolishTip   string
	// maintenanceLabel says when automatic maintenance runs next; help
	// shows it above auto polish. The loop sets both labels at start and
	// after every reload.
	maintenanceLabel string
	// afterLogin is what to press once the login a failed run asked for is
	// done.
	afterLogin string
	// reviews is what the last list that worked found. reviewsProblem says
	// why the latest list failed, and reviewsListed is false until one ends.
	reviews        []Review
	reviewsListed  bool
	reviewsProblem string
	opening        string    // says which review is being opened; "" when none is
	now            time.Time // when the loop last read the reviews or the inventory
}

func NewModel(inventory preferences.Inventory) Model {
	return Model{inventory: inventory, tab: tabSuggestions}
}

// Loaded swaps in the inventory read after an effect and shows status, or
// err when the effect or the read failed. During an auto resolve it records
// the item the effect settled and may start the next.
func (m Model) Loaded(inventory preferences.Inventory, status string, err error) (Model, *Effect) {
	today, _ := m.selectedTodayRow()
	m.inventory = inventory
	m = m.withTodayRow(today.id)
	m.form = form{}
	m.message = status
	m.member = 0
	m.showMenu, m.menuCursor = false, 0
	m.suggestionCursor = clamped(m.suggestionCursor, len(inventory.Suggestions))
	m.ruleCursor = clamped(m.ruleCursor, len(m.visibleRules()))
	m.packCursor = clamped(m.packCursor, len(inventory.Packs))
	m.performanceCursor = clamped(m.performanceCursor, len(inventory.Performance))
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

func (m Model) Update(key Key) (Model, *Effect) {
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
		return m.updateMenu(keyName(key))
	}
	return m.updateBrowse(keyName(key))
}

// updateBrowse moves the selection, marks a run of rows, opens the menu and
// switches tabs; every other key runs the action it is the shortcut of.
// Every key but those that mark a run ends the run.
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
		m = m.withCursor(movedCursor(m.cursor(), len(m.rowIDs()), name))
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

// visibleRules is the rules the filters show, grouped by scope: global
// first, then repositories by short name, each in the engine's order.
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

// groupKey sorts global first and a repository by its short name; the full
// key keeps two repositories of one name apart.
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

// selectedRule is the rule selected on Rules or Performance.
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

// selectedPack is the pack selected on Packs or Performance.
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

// surfacesInUse is every surface some rule in the inventory has, sorted.
func (m Model) surfacesInUse() []string {
	used := []string{}
	for _, rule := range m.inventory.Rules {
		used = append(used, rule.Surfaces...)
	}
	return sortedUnique(used)
}

// packsInUse is every pack some rule in the inventory comes from, sorted.
func (m Model) packsInUse() []string {
	used := []string{}
	for _, rule := range m.inventory.Rules {
		if rule.Pack != "" {
			used = append(used, rule.Pack)
		}
	}
	return sortedUnique(used)
}

// layersInUse is every selection layer some rule ranks in, sorted.
func (m Model) layersInUse() []string {
	used := []string{}
	for _, rule := range m.inventory.Rules {
		if rule.Layer != "" {
			used = append(used, rule.Layer)
		}
	}
	return sortedUnique(used)
}

func movedCursor(cursor, count int, name string) int {
	switch name {
	case "j", "down":
		cursor++
	case "k", "up":
		cursor--
	case "pgdn":
		cursor += pageStep
	case "pgup":
		cursor -= pageStep
	case "home":
		cursor = 0
	case "end":
		cursor = count - 1
	}
	return clamped(cursor, count)
}

func clamped(cursor, count int) int {
	return max(0, min(cursor, count-1))
}

func nextOption(options []string, current string) string {
	return options[(slices.Index(options, current)+1)%len(options)]
}

func sortedUnique(values []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(values)))
}

// toggled returns a sorted copy of values with value added or removed.
func toggled(values []string, value string) []string {
	if slices.Contains(values, value) {
		return slices.DeleteFunc(slices.Clone(values), func(v string) bool { return v == value })
	}
	return sortedUnique(append(slices.Clone(values), value))
}
