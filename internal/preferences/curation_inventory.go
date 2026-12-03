package preferences

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Inventory is everything the curation UIs draw: every rule, the pending
// observations and the suggestions computed from them.
type Inventory struct {
	GenerationID string                 `json:"generation_id"`
	Rules        []InventoryRule        `json:"rules"`
	Observations []InventoryObservation `json:"observations"`
	Suggestions  []Suggestion           `json:"suggestions"`
	Repositories []string               `json:"repositories"`
	Surfaces     []string               `json:"surfaces"`
	CoreLoad     []CoreLoad             `json:"core_load"`
	Packs        []InventoryPack        `json:"packs"`
}

// RuleGrades sums a rule's graded evidence over every kind of file.
type RuleGrades struct {
	Useful    float64 `json:"useful"`
	NotUseful float64 `json:"not_useful"`
	Ignored   float64 `json:"ignored"`
}

// String is the evidence as the Yards show it.
func (g RuleGrades) String() string {
	text := fmt.Sprintf("mattered %.3g · did not %.3g", g.Useful, g.NotUseful)
	if g.Ignored > 0 {
		text += fmt.Sprintf(" · ignored %.3g", g.Ignored)
	}
	return text
}

// grades sums the rule's evidence, or is nil when it has none.
func (scores ruleScores) grades(id string) *RuleGrades {
	if len(scores[id]) == 0 {
		return nil
	}
	total := &RuleGrades{}
	for _, score := range scores[id] {
		total.Useful, total.NotUseful, total.Ignored = total.Useful+score.Useful, total.NotUseful+score.NotUseful, total.Ignored+score.Ignored
	}
	return total
}

// InventoryPack is one installed pack.
type InventoryPack struct {
	Name     string   `json:"name"`
	Title    string   `json:"title,omitempty"`
	Emoji    string   `json:"emoji,omitempty"`
	Version  string   `json:"version,omitempty"`
	Rules    int      `json:"rules"`
	Muted    int      `json:"muted"`
	Disabled bool     `json:"disabled"`
	Source   string   `json:"source,omitempty"`
	Reach    []string `json:"reach,omitempty"` // empty: every repository
}

// InventoryRule is one rule of the current generation.
type InventoryRule struct {
	ID            string       `json:"id"`
	Directive     string       `json:"directive"`
	Status        string       `json:"status"`
	Origin        string       `json:"origin"`
	ScopeKind     string       `json:"scope_kind"`
	RepoKey       string       `json:"repo_key,omitempty"`
	Surfaces      []string     `json:"surfaces"`
	IsPinned      bool         `json:"is_pinned"`
	IsAccepted    bool         `json:"is_accepted"`
	IsEditable    bool         `json:"is_editable"`          // false for imported rules
	Pack          string       `json:"pack,omitempty"`       // the pack an imported rule belongs to
	PackKey       string       `json:"pack_key,omitempty"`   // its key in that pack
	PackTitle     string       `json:"pack_title,omitempty"` // the pack's emoji and display name
	IsMuted       bool         `json:"is_muted"`             // a pack rule the user turned off
	Graded        *RuleGrades  `json:"graded,omitempty"`     // what graded edits say about a pack rule
	Observations  int          `json:"observations"`
	Sessions      int          `json:"sessions"`
	Repositories  int          `json:"repositories"`
	Explicit      int          `json:"explicit"`
	Examples      []string     `json:"examples"` // what the developer said: evidence, not the example
	Example       *RuleExample `json:"example,omitempty"`
	ConflictsWith []string     `json:"conflicts_with"`
	SupersededBy  string       `json:"superseded_by,omitempty"`
	GuardIDs      []string     `json:"guard_ids"`
	CreatedAt     string       `json:"created_at"`
	UpdatedAt     string       `json:"updated_at"`
}

// InventoryObservation is a pending observation no rule has processed yet.
type InventoryObservation struct {
	ID                string   `json:"id"`
	Source            string   `json:"source"`
	RepoKey           string   `json:"repo_key,omitempty"`
	Excerpt           string   `json:"excerpt"`
	SuggestedSurfaces []string `json:"suggested_surfaces"`
	CapturedAt        string   `json:"captured_at"`
}

// Suggestion is one inbox item with the action it proposes.
type Suggestion struct {
	Kind          string   `json:"kind"` // conflict | duplicate | observation | stale_candidate
	Key           string   `json:"key"`  // kind + ":" + first 12 hex of digest(sorted IDs joined by NUL)
	RuleIDs       []string `json:"rule_ids"`
	ObservationID string   `json:"observation_id,omitempty"`
	RetainID      string   `json:"retain_id,omitempty"`
	ScopeKind     string   `json:"scope_kind,omitempty"`
	RepoKey       string   `json:"repo_key,omitempty"`
	Reason        string   `json:"reason"`
	AgeDays       int      `json:"age_days,omitempty"` // stale_candidate: days since the rule last changed
}

// CoreLoad is what one scope's core.md loads at session start.
type CoreLoad struct {
	ScopeKind       string `json:"scope_kind"`
	RepoKey         string `json:"repo_key,omitempty"`
	Rules           int    `json:"rules"`
	EstimatedTokens int    `json:"estimated_tokens"`
	BudgetTokens    int    `json:"budget_tokens"`
}

func (s *Store) Inventory() (Inventory, error) {
	current, err := s.loadCurrent()
	if err != nil {
		return Inventory{}, err
	}
	pending, err := s.pendingEntries()
	if err != nil {
		return Inventory{}, err
	}
	inventory := Inventory{Rules: []InventoryRule{}, Observations: []InventoryObservation{}, Surfaces: slices.Clone(surfaces)}
	rules, processed := []rule{}, []string{}
	if current != nil {
		inventory.GenerationID = current.ID
		rules, processed = slices.Clone(current.Rules.rules), current.ProcessedIDs
	}
	slices.SortFunc(rules, func(a, b rule) int {
		return cmp.Or(strings.Compare(textField(b["updated_at"]), textField(a["updated_at"])), strings.Compare(textField(a["id"]), textField(b["id"])))
	})
	guardIDs := map[string][]string{}
	for _, g := range s.loadGuards() {
		guardIDs[g.RuleID] = append(guardIDs[g.RuleID], g.ID)
	}
	packs, scores := s.loadPackRegistry().Packs, s.loadRuleScores()
	inventory.Packs = []InventoryPack{}
	for _, entry := range s.listPacks() {
		pack := InventoryPack{Name: entry.Name, Title: entry.Title, Emoji: entry.Emoji, Version: entry.Version, Rules: entry.Rules, Muted: len(entry.Muted), Disabled: entry.Disabled}
		if entry.Source != nil {
			pack.Source = cmp.Or(entry.Source.Git, entry.Source.Path)
		}
		for _, reach := range entry.Reach {
			pack.Reach = append(pack.Reach, cmp.Or(reach.PathPrefix, reach.Remote))
		}
		inventory.Packs = append(inventory.Packs, pack)
	}
	repositories := []string{}
	for _, r := range rules {
		item := inventoryRule(r, sortedUnique(guardIDs[textField(r["id"])]))
		if entry, installed := packs[item.Pack]; installed {
			item.PackTitle = packDisplayName(item.Pack, entry)
		}
		item.Graded = scores.grades(item.ID)
		inventory.Rules = append(inventory.Rules, item)
		if item.RepoKey != "" {
			repositories = append(repositories, item.RepoKey)
		}
	}
	for _, o := range pending {
		if slices.Contains(processed, o.ID) {
			continue
		}
		item := InventoryObservation{ID: o.ID, Source: o.Source, SuggestedSurfaces: append([]string{}, o.SuggestedSurfaces...), CapturedAt: o.CapturedAt}
		if o.RepoKey != nil {
			item.RepoKey = *o.RepoKey
			repositories = append(repositories, item.RepoKey)
		}
		if o.SafeExcerpt != nil {
			item.Excerpt = *o.SafeExcerpt
		}
		inventory.Observations = append(inventory.Observations, item)
	}
	slices.SortFunc(inventory.Observations, func(a, b InventoryObservation) int {
		return cmp.Or(strings.Compare(b.CapturedAt, a.CapturedAt), strings.Compare(a.ID, b.ID))
	})
	inventory.Repositories = sortedUnique(repositories)
	inventory.Suggestions = s.suggestions(rules, inventory.Rules, inventory.Observations)
	inventory.CoreLoad = coreLoad(rules)
	return inventory, nil
}

// packDisplayName is a pack as the Yards name it: its emoji and title, or
// its plain name.
func packDisplayName(name string, entry packEntry) string {
	return strings.TrimSpace(entry.Emoji + " " + cmp.Or(entry.Title, strings.TrimPrefix(name, "shared-")))
}

func inventoryRule(r rule, guardIDs []string) InventoryRule {
	scope, evidence := record(r["scope"]), record(r["evidence"])
	count := func(name string) int { n, _ := integer(evidence[name]); return n }
	_, pinned := r["pinned_at"]
	_, accepted := r["accepted_at"]
	_, retired := r["retired_at"]
	return InventoryRule{
		Pack:          textField(r["pack"]),
		PackKey:       textField(r["pack_key"]),
		IsMuted:       retired && r["origin"] == "team_pack",
		ID:            textField(r["id"]),
		Directive:     textField(r["directive"]),
		Status:        textField(r["status"]),
		Origin:        textField(r["origin"]),
		ScopeKind:     textField(scope["kind"]),
		RepoKey:       textField(scope["repo_key"]),
		Surfaces:      append([]string{}, stringValues(r["surfaces"])...),
		IsPinned:      pinned,
		IsAccepted:    accepted,
		IsEditable:    !importedDefault(r),
		Observations:  count("observation_count"),
		Sessions:      count("session_count"),
		Repositories:  count("repository_count"),
		Explicit:      count("explicit_count"),
		Examples:      append([]string{}, stringValues(r["examples"])...),
		Example:       ruleExampleOf(r),
		ConflictsWith: append([]string{}, stringValues(r["conflicts_with"])...),
		SupersededBy:  textField(r["superseded_by"]),
		GuardIDs:      guardIDs,
		CreatedAt:     textField(r["created_at"]),
		UpdatedAt:     textField(r["updated_at"]),
	}
}

// coreLoad reports, per scope, the live core rules that scope's core.md
// would load: always the global scope, then each repository with one.
func coreLoad(rules []rule) []CoreLoad {
	byRepo := map[string][]rule{"": {}}
	for _, r := range rules {
		if status := r["status"]; !isCoreRule(r) || status != "core" && status != "active" {
			continue
		}
		repoKey := ""
		if scope := record(r["scope"]); scope["kind"] == "repository" {
			repoKey = textField(scope["repo_key"])
		}
		byRepo[repoKey] = append(byRepo[repoKey], r)
	}
	loads := []CoreLoad{}
	for _, repoKey := range slices.Sorted(maps.Keys(byRepo)) {
		load := CoreLoad{ScopeKind: "global", RepoKey: repoKey, Rules: len(byRepo[repoKey]), BudgetTokens: coreBudgetTokens}
		if repoKey != "" {
			load.ScopeKind = "repository"
		}
		if load.Rules > 0 {
			load.EstimatedTokens = estimatedTokens(personaMarkdown(byRepo[repoKey]))
		}
		loads = append(loads, load)
	}
	return loads
}
