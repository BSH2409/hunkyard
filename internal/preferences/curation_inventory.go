package preferences

import (
	"cmp"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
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
	Performance  []PerformanceItem      `json:"performance"`
}

// RuleGrades sums a rule's graded evidence over every kind of file.
type RuleGrades struct {
	Useful    float64    `json:"useful"`
	NotUseful float64    `json:"not_useful"`
	Ignored   float64    `json:"ignored"`
	Followed  float64    `json:"followed"`
	Ranks     []RuleRank `json:"ranks,omitempty"`
}

type RuleRank struct {
	Language string  `json:"language"`
	Score    float64 `json:"score"`
}

// complianceMinimum is how many graded edits with the rule in context it
// takes before its compliance means anything.
const complianceMinimum = 3

// Compliance is the share of graded edits holding the rule that followed
// it, and the number of those edits; ok is false below complianceMinimum.
func (g RuleGrades) Compliance() (share float64, edits int, ok bool) {
	edits = int(g.Followed + g.Ignored)
	if edits < complianceMinimum {
		return 0, edits, false
	}
	return g.Followed / (g.Followed + g.Ignored), edits, true
}

// grades sums the rule's evidence, or is nil when it has none.
func (scores ruleScores) grades(id string, placements map[string]packPlacement, now time.Time) *RuleGrades {
	if len(scores[id]) == 0 {
		return nil
	}
	total := &RuleGrades{}
	placement, placed := placements[id]
	for _, bucket := range slices.Sorted(maps.Keys(scores[id])) {
		score := scores[id][bucket]
		total.Useful, total.NotUseful = total.Useful+score.Useful, total.NotUseful+score.NotUseful
		total.Ignored, total.Followed = total.Ignored+score.Ignored, total.Followed+score.Followed
		if placed && (placement.file.Tier == "" || placement.file.Tier == packTierEdit) {
			language := bucket
			if bucket == anyBucket {
				language = "all files"
			}
			total.Ranks = append(total.Ranks, RuleRank{Language: language, Score: scores.rank(id, bucket, placement, now)})
		}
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
	// Delivered counts the pack's rules sessions received in the last
	// week, one per rule and session; Tokens is what they cost.
	Delivered int `json:"delivered"`
	Tokens    int `json:"tokens"`
	Displaced int `json:"displaced"` // rules a personal rule hides here
}

// InventoryRule is one rule of the current generation.
type InventoryRule struct {
	ID         string   `json:"id"`
	Directive  string   `json:"directive"`
	Status     string   `json:"status"`
	Origin     string   `json:"origin"`
	ScopeKind  string   `json:"scope_kind"`
	RepoKey    string   `json:"repo_key,omitempty"`
	Surfaces   []string `json:"surfaces"`
	IsPinned   bool     `json:"is_pinned"`
	IsAccepted bool     `json:"is_accepted"`
	IsEditable bool     `json:"is_editable"`          // false for imported rules
	Pack       string   `json:"pack,omitempty"`       // the pack an imported rule belongs to
	PackKey    string   `json:"pack_key,omitempty"`   // its key in that pack
	PackTitle  string   `json:"pack_title,omitempty"` // the pack's emoji and display name
	IsMuted    bool     `json:"is_muted"`             // a pack rule the user turned off
	Layer      string   `json:"layer"`                // the selection layer the rule ranks in
	// NotDelivered says why a pack rule does not reach sessions in the
	// repository the inventory was read in: muted, pack_not_active_here or
	// displaced_by_personal.
	NotDelivered string      `json:"not_delivered,omitempty"`
	Graded       *RuleGrades `json:"graded,omitempty"` // what graded edits say about a pack rule
	// SentSessions is how many sessions received the rule in the last week,
	// and SentTokens about what that cost.
	SentSessions int `json:"sent_sessions,omitempty"`
	SentTokens   int `json:"sent_tokens,omitempty"`
	// SaidAgain counts last week's observations of the rule since it was
	// made or last changed; SaidAgainSent those from a session that
	// received it.
	SaidAgain     int          `json:"said_again,omitempty"`
	SaidAgainSent int          `json:"said_again_sent,omitempty"`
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

// Inventory reads every rule as the curation UIs draw it, judging whether
// each pack rule is delivered in the repository at cwd ("" is the working
// directory).
func (s *Store) Inventory(cwd string) (Inventory, error) {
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
	registry, scores := s.loadPackRegistry(), s.loadRuleScores()
	placements, now := registry.placements(), s.config.Clock()
	undelivered, err := s.undeliveredPackRules(rules, cwd)
	if err != nil {
		return Inventory{}, err
	}
	use := s.recentUse()
	repositories := []string{}
	for _, r := range rules {
		item := inventoryRule(r, sortedUnique(guardIDs[textField(r["id"])]))
		if entry, installed := registry.Packs[item.Pack]; installed {
			item.PackTitle = packDisplayName(item.Pack, entry)
		}
		item.Graded = scores.grades(item.ID, placements, now)
		item.NotDelivered = undelivered[item.ID].reason
		item.SentSessions = len(use.sends[item.ID])
		item.SentTokens = item.SentSessions * estimatedTokens(personaBullet(r))
		item.SaidAgain, item.SaidAgainSent = use.saidAgain(r)
		inventory.Rules = append(inventory.Rules, item)
		if item.RepoKey != "" {
			repositories = append(repositories, item.RepoKey)
		}
	}
	packs := registry.entries(rules)
	inventory.Packs = inventoryPacks(packs, undelivered, packDeliveries(inventory.Rules))
	inventory.Performance = s.performance(inventory.Rules, packs, scores, use)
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

// inventoryPacks lists entries, the installed packs, with what they delivered and how
// many of their rules personal rules displace.
func inventoryPacks(entries []packEntry, undelivered map[string]undelivered, deliveries map[string]packDelivery) []InventoryPack {
	packs := []InventoryPack{}
	for _, entry := range entries {
		delivered := deliveries[entry.Name]
		pack := InventoryPack{
			Name:      entry.Name,
			Title:     entry.Title,
			Emoji:     entry.Emoji,
			Version:   entry.Version,
			Rules:     entry.Rules,
			Muted:     len(entry.Muted),
			Disabled:  entry.Disabled,
			Delivered: delivered.rules,
			Tokens:    delivered.tokens,
		}
		for _, reason := range undelivered {
			if reason.pack == entry.Name && reason.reason == "displaced_by_personal" {
				pack.Displaced++
			}
		}
		if entry.Source != nil {
			pack.Source = cmp.Or(entry.Source.Git, entry.Source.Path)
		}
		for _, reach := range entry.Reach {
			pack.Reach = append(pack.Reach, cmp.Or(reach.PathPrefix, reach.Remote))
		}
		packs = append(packs, pack)
	}
	return packs
}

// undelivered is why one pack rule does not reach sessions.
type undelivered struct {
	pack, reason string
}

// undeliveredPackRules says, for each pack rule of rules that sessions in
// the repository at cwd do not receive, why: the selector's own reach,
// scope and personal-rule checks decide it.
func (s *Store) undeliveredPackRules(rules []rule, cwd string) (map[string]undelivered, error) {
	if !slices.ContainsFunc(rules, importedDefault) {
		return nil, nil
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	repoKey, err := RepositoryKey(cwd)
	if err != nil {
		return nil, err
	}
	reachable := map[string]bool{}
	for _, r := range s.reachableRules(rules, cwd) {
		reachable[textField(r["id"])] = true
	}
	inPlay, directives := []rule{}, map[string]bool{}
	for _, r := range rules {
		if !inScope(r, repoKey) {
			continue
		}
		if !importedDefault(r) {
			if r["status"] != "active" && r["status"] != "core" {
				continue
			}
			directives[directiveKey(r)] = true
		}
		inPlay = append(inPlay, r)
	}
	displaced := displacedPackRules(inPlay, directives)
	reasons := map[string]undelivered{}
	for _, r := range rules {
		if !importedDefault(r) {
			continue
		}
		id, pack := textField(r["id"]), textField(r["pack"])
		if reason := undeliveredReason(r, reachable[id] && inScope(r, repoKey), displaced[id]); reason != "" {
			reasons[id] = undelivered{pack: pack, reason: reason}
		}
	}
	return reasons, nil
}

// undeliveredReason names why the pack rule r is not delivered, in the order
// the checks apply, or "" when it is.
func undeliveredReason(r rule, active, displaced bool) string {
	_, muted := r["retired_at"]
	switch {
	case muted:
		return "muted"
	case !active:
		return "pack_not_active_here"
	case displaced:
		return "displaced_by_personal"
	}
	return ""
}

// packDelivery is what one pack's rules cost the sessions that received
// them.
type packDelivery struct {
	rules, tokens int
}

// packDeliveries sums, per pack, what sessions received of its rules.
func packDeliveries(rules []InventoryRule) map[string]packDelivery {
	deliveries := map[string]packDelivery{}
	for _, r := range rules {
		if r.Pack != "" {
			delivery := deliveries[r.Pack]
			delivery.rules += r.SentSessions
			delivery.tokens += r.SentTokens
			deliveries[r.Pack] = delivery
		}
	}
	return deliveries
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
		Layer:         selectionLayers[selectionGroup(r)],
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
