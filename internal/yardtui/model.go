package yardtui

import (
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

// Key is one keypress: a printable Rune, or a Name
// ("up","down","pgup","pgdn","home","end","enter","esc","backspace","tab","ctrl+c").
// Pasted marks a Rune that arrived inside a bracketed paste; only a text
// field takes it, so pasted text never runs as commands.
type Key struct {
	Rune   rune
	Name   string
	Pasted bool
}

func keyName(k Key) string {
	if k.Name != "" {
		return k.Name
	}
	return string(k.Rune)
}

type tab int

const (
	tabInbox tab = iota
	tabRules
)

const pageStep = 10

const readOnlyMessage = "imported rules are read-only"

var statusFilters = []struct {
	name    string
	matches func(preferences.InventoryRule) bool
}{
	{"live", isLive},
	{"candidate", hasStatus("candidate", "dormant")},
	{"active", hasStatus("active")},
	{"core", hasStatus("core")},
	{"retired", func(rule preferences.InventoryRule) bool { return !isLive(rule) }},
	{"all", func(preferences.InventoryRule) bool { return true }},
}

// isLive is false for a rule retired or merged into another.
func isLive(rule preferences.InventoryRule) bool {
	return rule.Status != "superseded"
}

func hasStatus(statuses ...string) func(preferences.InventoryRule) bool {
	return func(rule preferences.InventoryRule) bool { return slices.Contains(statuses, rule.Status) }
}

var ruleKeys = []string{"a", "g", "e", "s", "p", "x", "u", " ", "m"}

// Model is the Yard's whole screen state. Update never changes its receiver.
type Model struct {
	inventory     preferences.Inventory
	tab           tab
	inboxCursor   int // index into inventory.Suggestions
	ruleCursor    int // index into visibleRules()
	member        int // the selected rule of the conflict under inboxCursor
	statusFilter  int // index into statusFilters
	scopeFilter   string
	surfaceFilter string
	search        string
	marks         []string // sorted rule IDs marked for a merge
	form          form
	message       string
	showHelp      bool
	color         bool // draw colours; set once from the environment by Run
}

func NewModel(inventory preferences.Inventory) Model {
	return Model{inventory: inventory, tab: tabInbox}
}

// Loaded swaps in the inventory read after an effect and shows status.
func (m Model) Loaded(inventory preferences.Inventory, status string) Model {
	m.inventory = inventory
	m.form = form{}
	m.message = status
	m.member = 0
	m.inboxCursor = clamped(m.inboxCursor, len(inventory.Suggestions))
	m.ruleCursor = clamped(m.ruleCursor, len(m.visibleRules()))
	m.marks = slices.DeleteFunc(slices.Clone(m.marks), func(id string) bool {
		_, ok := m.rule(id)
		return !ok
	})
	return m
}

func (m Model) Update(key Key) (Model, *Effect) {
	if key.Name == "ctrl+c" {
		return m, &Effect{Kind: effectQuit}
	}
	if key.Pasted && m.form.step != stepText {
		return m, nil
	}
	m.message = ""
	switch {
	case m.form.kind != "":
		return m.updateForm(key)
	case m.showHelp:
		m.showHelp = false
		return m, nil
	}
	return m.updateBrowse(keyName(key))
}

func (m Model) updateBrowse(name string) (Model, *Effect) {
	switch name {
	case "q":
		return m, &Effect{Kind: effectQuit}
	case "r":
		return m, &Effect{Kind: effectReload}
	case "?":
		m.showHelp = true
	case "1":
		m.tab = tabInbox
	case "2":
		m.tab = tabRules
	case "j", "down", "k", "up", "pgdn", "pgup", "home", "end":
		if m.tab == tabInbox {
			m.inboxCursor = movedCursor(m.inboxCursor, len(m.inventory.Suggestions), name)
			m.member = 0
		} else {
			m.ruleCursor = movedCursor(m.ruleCursor, len(m.visibleRules()), name)
		}
	default:
		if m.tab == tabRules {
			return m.updateRules(name)
		}
		return m.updateInbox(name)
	}
	return m, nil
}

func (m Model) updateRules(name string) (Model, *Effect) {
	switch name {
	case "t":
		m.statusFilter = (m.statusFilter + 1) % len(statusFilters)
	case "o":
		m.scopeFilter = nextOption(append([]string{"", "global"}, m.inventory.Repositories...), m.scopeFilter)
	case "f":
		m.surfaceFilter = nextOption(append([]string{""}, m.surfacesInUse()...), m.surfaceFilter)
	case "/":
		m.form = form{kind: formSearch, step: stepText, input: m.search}
		return m, nil
	default:
		if !slices.Contains(ruleKeys, name) {
			m.message = doesNothingMessage(name)
			return m, nil
		}
		rule, ok := m.selectedRule()
		if !ok {
			m.message = "No rule is selected."
			return m, nil
		}
		return m.updateRule(rule, name)
	}
	m.ruleCursor = 0
	return m, nil
}

func (m Model) updateRule(rule preferences.InventoryRule, name string) (Model, *Effect) {
	if refusal := ruleKeyRefusal(rule, name); refusal != "" {
		m.message = refusal
		return m, nil
	}
	switch name {
	case "a":
		return m, &Effect{Kind: effectAccept, RuleID: rule.ID}
	case "p":
		if rule.IsPinned {
			return m, &Effect{Kind: effectUnpin, RuleID: rule.ID}
		}
		return m, &Effect{Kind: effectPin, RuleID: rule.ID}
	case "u":
		return m, &Effect{Kind: effectRestore, RuleID: rule.ID}
	case "x":
		m.form = form{kind: formRetire, step: stepConfirm, ruleID: rule.ID}
	case "e":
		m.form = form{kind: formEdit, step: stepText, ruleID: rule.ID, input: rule.Directive}
	case "s":
		m.form = form{kind: formSurfaces, step: stepSurfaces, ruleID: rule.ID, options: m.inventory.Surfaces, checked: sortedUnique(rule.Surfaces)}
	case "g":
		scopes := m.scopeChoices()
		m.form = form{kind: formRescope, step: stepScope, ruleID: rule.ID, scopes: scopes, choice: scopeIndex(scopes, scopeOf(rule))}
	case " ":
		m.marks = toggled(m.marks, rule.ID)
	case "m":
		return m.startMarkedMerge(), nil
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

func (m Model) updateInbox(name string) (Model, *Effect) {
	suggestion, ok := m.selectedSuggestion()
	if !ok {
		m.message = "The inbox is empty."
		return m, nil
	}
	switch suggestion.Kind + " " + name {
	case "stale_candidate a", "stale_candidate x":
		rule, ok := m.onlyRule(suggestion)
		if !ok {
			m.message = "This rule is gone; press r to reload."
			return m, nil
		}
		return m.updateRule(rule, name)
	case "conflict tab":
		m.member = (m.member + 1) % max(1, len(suggestion.RuleIDs))
	case "conflict c":
		if m.member < len(suggestion.RuleIDs) {
			return m, &Effect{Kind: effectResolve, RuleID: suggestion.RuleIDs[m.member]}
		}
	case "duplicate m":
		return m.startMerge(suggestion.RuleIDs, suggestion.RetainID, scope{suggestion.ScopeKind, suggestion.RepoKey}), nil
	case "duplicate d":
		return m, &Effect{Kind: effectSeparate, RuleIDs: slices.Clone(suggestion.RuleIDs)}
	case "observation n":
		return m.startCreate(suggestion.ObservationID), nil
	case "observation i":
		return m, &Effect{Kind: effectIgnore, ObservationID: suggestion.ObservationID}
	default:
		m.message = doesNothingMessage(name)
	}
	return m, nil
}

func doesNothingMessage(name string) string {
	if name == " " {
		name = "space"
	}
	return name + " does nothing here; press ? for help."
}

func (m Model) visibleRules() []preferences.InventoryRule {
	visible := []preferences.InventoryRule{}
	for _, rule := range m.inventory.Rules {
		if m.isVisible(rule) {
			visible = append(visible, rule)
		}
	}
	return visible
}

func (m Model) isVisible(rule preferences.InventoryRule) bool {
	query := strings.ToLower(m.search)
	return statusFilters[m.statusFilter].matches(rule) &&
		(m.scopeFilter == "" || m.scopeFilter == "global" && rule.ScopeKind == "global" || rule.ScopeKind == "repository" && rule.RepoKey == m.scopeFilter) &&
		(m.surfaceFilter == "" || slices.Contains(rule.Surfaces, m.surfaceFilter)) &&
		(strings.Contains(strings.ToLower(rule.Directive), query) || strings.Contains(strings.ToLower(rule.ID), query))
}

func (m Model) selectedRule() (preferences.InventoryRule, bool) {
	visible := m.visibleRules()
	if m.ruleCursor >= len(visible) {
		return preferences.InventoryRule{}, false
	}
	return visible[m.ruleCursor], true
}

func (m Model) selectedSuggestion() (preferences.Suggestion, bool) {
	if m.inboxCursor >= len(m.inventory.Suggestions) {
		return preferences.Suggestion{}, false
	}
	return m.inventory.Suggestions[m.inboxCursor], true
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

func (m Model) isMarked(id string) bool {
	return slices.Contains(m.marks, id)
}

// surfacesInUse is every surface some rule in the inventory has, sorted.
func (m Model) surfacesInUse() []string {
	used := []string{}
	for _, rule := range m.inventory.Rules {
		used = append(used, rule.Surfaces...)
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
