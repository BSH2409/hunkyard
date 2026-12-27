package yardtui

import (
	"cmp"
	"slices"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// Where an action applies: a suggestion kind ("conflict", "duplicate",
// "observation", "stale_candidate") or one of these.
const (
	onSuggestion     = "suggestion"      // any suggestion
	onRule           = "rule"            // the rule selected on Rules or Performance
	onPack           = "pack"            // the pack selected on Packs or Performance
	onFilter         = "filter"          // the Rules tab's filters
	onRules          = "rules"           // the Rules tab as a whole
	onSuggestionsTab = "suggestions tab" // the Suggestions tab as a whole
	onAnywhere       = "anywhere"
	onMarks          = "marks" // the current tab while it has marks
)

// action is one thing browse mode does. Its key runs it; the footer and
// help show hint, the actions menu shows menu, and an empty menu label
// keeps it out of the menu. While the tab has marks, an action with batch
// works on the marked items it fits instead of the selected one, and a
// single one, which needs a choice per item, refuses.
type action struct {
	key, hint, menu string
	on              []string
	cycles          bool                            // a filter that steps through its values: its menu row stays open
	refusal         func(Model) string              // why it cannot run now, or ""; nil when it always can
	labels          func(Model) (hint, menu string) // labels that follow the state; nil keeps hint and menu
	run             func(Model) (Model, *Effect)
	batch           *batchSpec
	single          bool
}

// needsGrades refuses the compliance filter and the useful sort while no
// rule has grades, unless one of them is already on.
func needsGrades(m Model) string {
	if m.compliance != 0 || m.byUseful || slices.ContainsFunc(m.inventory.Rules, func(rule preferences.InventoryRule) bool { return rule.Graded != nil }) {
		return ""
	}
	return "No rule has been graded yet."
}

var (
	conflictOnly       = []string{"conflict"}
	duplicateOnly      = []string{"duplicate"}
	pendingOnly        = []string{"observation"}
	staleOrRule        = []string{"stale_candidate", onRule}
	ruleOnly           = []string{onRule}
	packOnly           = []string{onPack}
	filterOnly         = []string{onFilter}
	rulesOnly          = []string{onRules}
	anyItem            = []string{onSuggestion}
	suggestionsTabOnly = []string{onSuggestionsTab}
	anywhere           = []string{onAnywhere}
	itemOrRule         = []string{onSuggestion, onRule}
	marksOnly          = []string{onMarks}
)

// actions is every action in the order the footer, the menu and help list
// them. A key may stand for different actions where they do not overlap.
var actions = []action{
	{key: "c", on: conflictOnly, hint: "keep selected", single: true, run: func(m Model) (Model, *Effect) {
		suggestion, _ := m.selectedSuggestion()
		if m.member >= len(suggestion.RuleIDs) {
			return m, nil
		}
		return m, &Effect{Kind: effectResolve, RuleID: suggestion.RuleIDs[m.member]}
	}},
	{key: "tab", on: conflictOnly, hint: "next member", run: func(m Model) (Model, *Effect) {
		suggestion, _ := m.selectedSuggestion()
		m.member = (m.member + 1) % max(1, len(suggestion.RuleIDs))
		return m, nil
	}},
	{key: "m", on: duplicateOnly, hint: "merge", menu: "Merge", single: true, run: func(m Model) (Model, *Effect) {
		suggestion, _ := m.selectedSuggestion()
		return m.startMerge(suggestion.RuleIDs, suggestion.RetainID, scope{suggestion.ScopeKind, suggestion.RepoKey}), nil
	}},
	{
		key: "d", on: duplicateOnly, hint: "keep separate", menu: "Keep separate",
		batch: &batchSpec{fits: fitsKind("duplicate"), begin: separateBatch},
		run: func(m Model) (Model, *Effect) {
			suggestion, _ := m.selectedSuggestion()
			return m, &Effect{Kind: effectSeparate, RuleIDs: slices.Clone(suggestion.RuleIDs)}
		},
	},
	{key: "n", on: pendingOnly, hint: "new rule", menu: "New rule", single: true, run: func(m Model) (Model, *Effect) {
		suggestion, _ := m.selectedSuggestion()
		return m.startCreate(suggestion.ObservationID), nil
	}},
	{
		key: "i", on: pendingOnly, hint: "ignore", menu: "Ignore",
		batch: &batchSpec{fits: fitsKind("observation"), begin: ignoreBatch},
		run: func(m Model) (Model, *Effect) {
			suggestion, _ := m.selectedSuggestion()
			return m, &Effect{Kind: effectIgnore, ObservationID: suggestion.ObservationID}
		},
	},
	{
		key: "a", on: staleOrRule, hint: "accept", menu: "Accept", refusal: ruleRefusal("a"),
		batch: &batchSpec{fits: fitsRule("a"), begin: ruleBatch(effectAccept, "Accepting %d of %d…", "Accepted %d")},
		run: withRule(func(m Model, rule preferences.InventoryRule) (Model, *Effect) {
			return m, &Effect{Kind: effectAccept, RuleID: rule.ID}
		}),
	},
	{key: "g", on: ruleOnly, hint: "rescope", menu: "Rescope", refusal: ruleRefusal("g"), batch: &batchSpec{fits: fitsRule("g"), begin: chooseBatchScope}, run: withRule(func(m Model, rule preferences.InventoryRule) (Model, *Effect) {
		scopes := m.scopeChoices()
		m.form = form{kind: formRescope, step: stepScope, ruleID: rule.ID, scopes: scopes, choice: scopeIndex(scopes, scopeOf(rule))}
		return m, nil
	})},
	{key: "e", on: ruleOnly, hint: "edit", menu: "Edit directive", refusal: ruleRefusal("e"), single: true, run: withRule(func(m Model, rule preferences.InventoryRule) (Model, *Effect) {
		m.form = form{kind: formEdit, step: stepText, ruleID: rule.ID, input: rule.Directive}
		return m, nil
	})},
	{key: "E", on: ruleOnly, hint: "example", menu: "Example", refusal: ruleRefusal("E"), single: true, run: withRule(func(m Model, rule preferences.InventoryRule) (Model, *Effect) {
		return m.startExample(rule), nil
	})},
	{key: "W", on: ruleOnly, hint: "check", menu: "Write a check", refusal: checkRefusal, single: true, run: withRule(Model.startCheck)},
	{key: "s", on: ruleOnly, hint: "surfaces", menu: "Surfaces", refusal: ruleRefusal("s"), single: true, run: withRule(func(m Model, rule preferences.InventoryRule) (Model, *Effect) {
		m.form = form{kind: formSurfaces, step: stepSurfaces, ruleID: rule.ID, options: m.inventory.Surfaces, checked: sortedUnique(rule.Surfaces)}
		return m, nil
	})},
	{
		key: "p", on: ruleOnly, hint: "pin", menu: "Pin", refusal: ruleRefusal("p"),
		batch: &batchSpec{fits: fitsRule("p"), narrow: pinned, begin: pinBatch},
		labels: func(m Model) (string, string) {
			if rule, _ := m.actionRule(); len(m.marks()) == 0 && rule.IsPinned || len(m.marks()) > 0 && m.unpinsMarked() {
				return "unpin", "Unpin"
			}
			return "pin", "Pin"
		},
		run: withRule(func(m Model, rule preferences.InventoryRule) (Model, *Effect) {
			if rule.IsPinned {
				return m, &Effect{Kind: effectUnpin, RuleID: rule.ID}
			}
			return m, &Effect{Kind: effectPin, RuleID: rule.ID}
		}),
	},
	{key: "x", on: staleOrRule, hint: "retire", menu: "Retire", refusal: ruleRefusal("x"), batch: &batchSpec{fits: fitsRule("x"), begin: confirmRetireBatch}, run: withRule(func(m Model, rule preferences.InventoryRule) (Model, *Effect) {
		m.form = form{kind: formRetire, step: stepConfirm, ruleID: rule.ID, choice: termui.AnswerNo}
		return m, nil
	})},
	{key: "u", on: ruleOnly, hint: "restore", menu: "Restore", refusal: ruleRefusal("u"), batch: &batchSpec{fits: fitsRule("u"), begin: ruleBatch(effectRestore, "Restoring %d of %d…", "Restored %d")}, run: withRule(func(m Model, rule preferences.InventoryRule) (Model, *Effect) {
		return m, &Effect{Kind: effectRestore, RuleID: rule.ID}
	})},
	{
		key: "z", on: ruleOnly, hint: "mute", menu: "Mute", single: true,
		refusal: func(m Model) string {
			rule, missing := m.actionRule()
			if missing == "" && rule.Pack == "" {
				return "Only a pack rule can be muted."
			}
			return missing
		},
		labels: func(m Model) (string, string) {
			if rule, _ := m.actionRule(); rule.IsMuted {
				return "unmute", "Unmute"
			}
			return "mute", "Mute"
		},
		run: withRule(func(m Model, rule preferences.InventoryRule) (Model, *Effect) {
			kind := map[bool]EffectKind{true: effectUnmute, false: effectMute}[rule.IsMuted]
			return m, &Effect{Kind: kind, Pack: rule.Pack, RuleID: rule.ID}
		}),
	},
	{
		key: "d", on: packOnly, hint: "disable", menu: "Disable",
		refusal: func(m Model) string {
			pack, ok := m.selectedPack()
			switch {
			case !ok:
				return "No pack is selected."
			case pack.Source == "":
				return "Only a pack installed from a source can be turned off; remove it with hunkyard preferences pack remove."
			}
			return ""
		},
		labels: func(m Model) (string, string) {
			if pack, _ := m.selectedPack(); pack.Disabled {
				return "enable", "Enable"
			}
			return "disable", "Disable"
		},
		run: func(m Model) (Model, *Effect) {
			pack, _ := m.selectedPack()
			kind := map[bool]EffectKind{true: effectEnablePack, false: effectDisablePack}[pack.Disabled]
			return m, &Effect{Kind: kind, Pack: pack.Name}
		},
	},
	{
		key: " ", on: itemOrRule, hint: "mark", menu: "Mark",
		refusal: func(m Model) string {
			if _, ok := m.selectedID(); !ok {
				return "Nothing is selected."
			}
			return ""
		},
		labels: func(m Model) (string, string) {
			if id, _ := m.selectedID(); m.isMarked(id) {
				return "unmark", "Unmark"
			}
			return "mark", "Mark"
		},
		run: func(m Model) (Model, *Effect) { return m.toggledMark(m.cursor()), nil },
	},
	{key: "esc", on: marksOnly, hint: "clear marks", menu: "Clear marks", run: func(m Model) (Model, *Effect) { return m.clearedMarks(), nil }},
	{
		key: "m", on: ruleOnly, hint: "merge", menu: "Merge",
		refusal: func(m Model) string {
			if refusal := ruleRefusal("m")(m); refusal != "" {
				return refusal
			}
			return mergeNeedsTwo
		},
		batch: &batchSpec{fits: fitsRule("m"), minimum: 2, begin: mergeMarked},
	},
	{key: "A", on: anyItem, hint: "auto resolve", menu: "Auto resolve", batch: &batchSpec{fits: fitsKind(onSuggestion), begin: resolveMarked}, run: Model.startResolve},
	{key: "*", on: suggestionsTabOnly, hint: "resolve all", menu: "Resolve all", run: Model.startResolveAll},
	{key: "n", on: rulesOnly, hint: "new rule", menu: "New rule", run: func(m Model) (Model, *Effect) { return m.startCreate(""), nil }},
	{
		key: "P", on: rulesOnly, hint: "polish", menu: "Polish",
		labels: func(m Model) (string, string) { return "polish", "Polish: " + m.polishScopeName() },
		run:    Model.startPolish,
	},
	{
		key: "t", on: filterOnly, hint: "status", menu: "Status", cycles: true,
		labels: func(m Model) (string, string) { return "status", "Status: " + statusFilters[m.statusFilter].name },
		run: func(m Model) (Model, *Effect) {
			m.statusFilter, m.ruleCursor = (m.statusFilter+1)%len(statusFilters), 0
			return m, nil
		},
	},
	{
		key: "o", on: filterOnly, hint: "scope", menu: "Scope", cycles: true,
		labels: func(m Model) (string, string) {
			return "scope", "Scope: " + cmp.Or(repoShortName(m.scopeFilter), "all")
		},
		run: func(m Model) (Model, *Effect) {
			m.scopeFilter, m.ruleCursor = nextOption(append([]string{"", "global"}, m.inventory.Repositories...), m.scopeFilter), 0
			return m, nil
		},
	},
	{
		key: "f", on: filterOnly, hint: "surface", menu: "Surface", cycles: true,
		labels: func(m Model) (string, string) { return "surface", "Surface: " + cmp.Or(m.surfaceFilter, "all") },
		run: func(m Model) (Model, *Effect) {
			m.surfaceFilter, m.ruleCursor = nextOption(append([]string{""}, m.surfacesInUse()...), m.surfaceFilter), 0
			return m, nil
		},
	},
	{
		key: "b", on: filterOnly, hint: "pack", menu: "Pack", cycles: true,
		refusal: func(m Model) string {
			if m.packFilter == "" && len(m.packsInUse()) == 0 {
				return "No rule comes from a pack."
			}
			return ""
		},
		labels: func(m Model) (string, string) { return "pack", "Pack: " + m.packName(m.packFilter) },
		run: func(m Model) (Model, *Effect) {
			m.packFilter, m.ruleCursor = nextOption(append([]string{""}, m.packsInUse()...), m.packFilter), 0
			return m, nil
		},
	},
	{
		key: "L", on: filterOnly, hint: "layer", menu: "Layer", cycles: true,
		refusal: func(m Model) string {
			if m.layerFilter == "" && len(m.layersInUse()) < 2 {
				return "Every rule ranks in one layer."
			}
			return ""
		},
		labels: func(m Model) (string, string) { return "layer", "Layer: " + layerName(m.layerFilter) },
		run: func(m Model) (Model, *Effect) {
			m.layerFilter, m.ruleCursor = nextOption(append([]string{""}, m.layersInUse()...), m.layerFilter), 0
			return m, nil
		},
	},
	{
		key: "C", on: rulesOnly, hint: "compliance", menu: "Compliance", cycles: true,
		refusal: needsGrades,
		labels: func(m Model) (string, string) {
			return "compliance", "Compliance: " + complianceFilters[m.compliance].name
		},
		run: func(m Model) (Model, *Effect) {
			m.compliance, m.ruleCursor = (m.compliance+1)%len(complianceFilters), 0
			return m, nil
		},
	},
	{
		key: "U", on: rulesOnly, hint: "sort by useful", menu: "Sort by useful", cycles: true,
		refusal: needsGrades,
		labels: func(m Model) (string, string) {
			if m.byUseful {
				return "sort scope", "Sort: by useful"
			}
			return "sort useful", "Sort: by scope"
		},
		run: func(m Model) (Model, *Effect) {
			m.byUseful, m.ruleCursor = !m.byUseful, 0
			return m, nil
		},
	},
	{key: "/", on: filterOnly, hint: "search", menu: "Search", run: func(m Model) (Model, *Effect) {
		m.form = form{kind: formSearch, step: stepText, input: m.search}
		return m, nil
	}},
	{
		key: "M", on: anywhere, hint: "model", menu: "AI and model",
		refusal: func(m Model) string {
			if m.resolve.phase != resolveOff {
				return resolveRunningRefusal
			}
			return ""
		},
		run: func(m Model) (Model, *Effect) { return m.startAdviserPicker(), nil },
	},
	{key: "0", on: anywhere, hint: "today", run: func(m Model) (Model, *Effect) {
		m.tab = tabToday
		return m, nil
	}},
	{key: "1", on: anywhere, hint: "suggestions", run: func(m Model) (Model, *Effect) {
		m.tab = tabSuggestions
		return m, nil
	}},
	{key: "2", on: anywhere, hint: "rules", run: func(m Model) (Model, *Effect) {
		m.tab = tabRules
		return m, nil
	}},
	{key: "3", on: anywhere, hint: "packs", run: func(m Model) (Model, *Effect) {
		m.tab = tabPacks
		return m, nil
	}},
	{key: "4", on: anywhere, hint: "performance", run: func(m Model) (Model, *Effect) {
		m.tab = tabPerformance
		return m, nil
	}},
	{key: "N", on: anywhere, hint: "maintain now", menu: "Maintain now", run: func(m Model) (Model, *Effect) { return m, &Effect{Kind: effectMaintainNow} }},
	{key: "O", on: anywhere, hint: "polish now", menu: "Auto polish now", run: func(m Model) (Model, *Effect) { return m, &Effect{Kind: effectPolishNow} }},
	{key: "D", on: anywhere, hint: "setup", menu: "Setup and settings", run: func(m Model) (Model, *Effect) { return m, &Effect{Kind: effectDoctor} }},
	{key: "r", on: anywhere, hint: "reload", menu: "Reload", run: func(m Model) (Model, *Effect) { return m, &Effect{Kind: effectReload} }},
	{key: "?", on: anywhere, hint: "help", menu: "Help", run: func(m Model) (Model, *Effect) {
		m.showHelp = true
		return m, nil
	}},
	{key: "q", on: anywhere, hint: "quit", menu: "Quit", run: func(m Model) (Model, *Effect) { return m, &Effect{Kind: effectQuit} }},
}

const (
	mergeNeedsTwo      = "A merge needs at least two rules; mark them with space."
	mergeFitsOneMarked = "Only 1 of the %d marked can be merged; pack rules and retired rules cannot."
)

// withRule runs f on the rule the selection is about; the action's refusal
// has made sure there is one.
func withRule(f func(Model, preferences.InventoryRule) (Model, *Effect)) func(Model) (Model, *Effect) {
	return func(m Model) (Model, *Effect) {
		rule, _ := m.actionRule()
		return f(m, rule)
	}
}

func ruleRefusal(key string) func(Model) string {
	return func(m Model) string {
		rule, missing := m.actionRule()
		if missing != "" {
			return missing
		}
		return ruleKeyRefusal(rule, key)
	}
}

// actionRule is the rule a rule action changes: the selected rule on Rules
// and Performance, a stale candidate's rule on Suggestions. Without one it says why.
func (m Model) actionRule() (preferences.InventoryRule, string) {
	if m.tab == tabRules || m.tab == tabPerformance {
		if rule, ok := m.selectedRule(); ok {
			return rule, ""
		}
		return preferences.InventoryRule{}, "No rule is selected."
	}
	suggestion, _ := m.selectedSuggestion()
	if rule, ok := m.onlyRule(suggestion); ok {
		return rule, ""
	}
	return preferences.InventoryRule{}, "This rule is gone; press r to reload."
}

func (a action) applies(m Model) bool {
	return a.refusal == nil || a.refusal(m) == ""
}

func (a action) labelsFor(m Model) (hint, menu string) {
	if a.labels == nil {
		return a.hint, a.menu
	}
	return a.labels(m)
}

// itemContexts is where the selected item's actions apply, viewContexts
// where the tab's own do.
func (m Model) itemContexts() []string {
	contexts := []string{}
	if suggestion, ok := m.selectedSuggestion(); ok && m.tab == tabSuggestions {
		contexts = append(contexts, suggestion.Kind, onSuggestion)
	}
	if _, ok := m.selectedRule(); ok || m.tab == tabRules {
		contexts = append(contexts, onRule)
	}
	if _, ok := m.selectedPack(); ok {
		contexts = append(contexts, onPack)
	}
	if len(m.marks()) > 0 {
		contexts = append(contexts, onMarks)
	}
	return contexts
}

func (m Model) viewContexts() []string {
	switch m.tab {
	case tabRules:
		return []string{onRules, onFilter, onAnywhere}
	case tabToday, tabPacks, tabPerformance:
		return []string{onAnywhere}
	}
	return []string{onSuggestionsTab, onAnywhere}
}

// actionsIn is the actions that apply in any of contexts, in table order.
func actionsIn(contexts []string) []action {
	found := []action{}
	for _, a := range actions {
		if slices.ContainsFunc(a.on, func(on string) bool { return slices.Contains(contexts, on) }) {
			found = append(found, a)
		}
	}
	return found
}

// actionFor is the action key stands for where the selection is; with
// marks, an action that works on them comes first, whatever is selected.
func (m Model) actionFor(key string) (action, bool) {
	found := actionsIn(slices.Concat(m.itemContexts(), m.viewContexts()))
	if len(m.marks()) > 0 {
		found = slices.Concat(m.batchActions(), found)
	}
	index := slices.IndexFunc(found, func(a action) bool { return a.key == key })
	if index < 0 {
		return action{}, false
	}
	return found[index], true
}

// dispatch runs the action key is the shortcut of where the selection is,
// or says why it cannot.
func (m Model) dispatch(key string) (Model, *Effect) {
	a, ok := m.actionFor(key)
	switch {
	case !ok && m.tab == tabSuggestions && len(m.inventory.Suggestions) == 0:
		m.message = "There are no suggestions."
	case !ok && m.tab == tabPacks && len(m.inventory.Packs) == 0:
		m.message = "No packs are installed."
	case !ok:
		m.message = doesNothingMessage(key)
	case a.batch != nil && len(m.marks()) > 0:
		return m.startBatch(a)
	case a.single && len(m.marks()) > 0:
		m.message = singleOnly(a)
	case !a.applies(m):
		m.message = a.refusal(m)
	default:
		return a.run(m)
	}
	return m, nil
}
