package preferences

import (
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

func inventoryOf(t *testing.T, s *Store) Inventory {
	t.Helper()
	inventory, err := s.Inventory()
	if err != nil {
		t.Fatal(err)
	}
	return inventory
}

func jsonKeys(t *testing.T, value any) []string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	keys := []string{}
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func agedCandidate(directive, repoKey string, days int) rule {
	r := candidateRule(directive, "repository", repoKey, "ruby")
	stamp := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC).AddDate(0, 0, -days).Format(time.RFC3339)
	r["created_at"], r["updated_at"] = stamp, stamp
	return r
}

func TestInventoryEmptyStore(t *testing.T) {
	inventory := inventoryOf(t, testStore(t))
	encoded, err := json.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"generation_id":""`, `"rules":[]`, `"observations":[]`, `"suggestions":[]`, `"repositories":[]`, `"surfaces":["api","architecture",`, `"core_load":[{"scope_kind":"global","rules":0,"estimated_tokens":0,"budget_tokens":600}]`} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("inventory %s lacks %s", encoded, want)
		}
	}
	if len(inventory.Surfaces) != 19 {
		t.Errorf("surfaces = %v, want 19", inventory.Surfaces)
	}
	t.Run("pending observation before the first generation", func(t *testing.T) {
		s := testStore(t)
		captured, err := s.Capture(captureInput())
		if err != nil {
			t.Fatal(err)
		}
		inventory := inventoryOf(t, s)
		if len(inventory.Observations) != 1 || inventory.Observations[0].ID != captured.ID || len(inventory.Suggestions) != 1 || inventory.Suggestions[0].ObservationID != captured.ID {
			t.Fatalf("inventory = %+v", inventory)
		}
		if !slices.Equal(inventory.Repositories, []string{"blogvault-a1b2c3d4e5f6"}) {
			t.Fatalf("repositories = %v", inventory.Repositories)
		}
	})
}

func TestInventoryRules(t *testing.T) {
	const orion = "orion-a1b2c3d4e5f6"
	pinned := observedRule(t, "Never stage plan files.", orion, "obs_plan", "devops")
	pinned["accepted_at"] = "2026-08-01T09:00:00Z"
	pinned["pinned_at"] = "2026-08-02T09:00:00Z"
	pinned["updated_at"] = "2026-08-02T09:00:00Z"
	imported := teamRule(t, "Return early from handlers.", "api")
	s := testStore(t)
	seedRules(t, s, pinned, imported)
	if err := s.writeGuards([]guard{{ID: "g_plan", Kind: "staged_paths", RuleID: textField(pinned["id"]), Patterns: []string{"*-plan.md"}}}); err != nil {
		t.Fatal(err)
	}
	inventory := inventoryOf(t, s)
	current, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	if inventory.GenerationID != current.ID || len(inventory.Rules) != 2 {
		t.Fatalf("inventory = %+v", inventory)
	}
	stored := currentRule(t, s, textField(pinned["id"]))
	want := InventoryRule{
		ID: textField(pinned["id"]), Directive: "Never stage plan files.", Status: "core", Origin: "inferred",
		ScopeKind: "repository", RepoKey: orion, Surfaces: []string{"devops"},
		IsPinned: true, IsAccepted: true, IsEditable: true,
		Observations: 1, Sessions: 1, Repositories: 1, Explicit: 1, Examples: []string{}, ConflictsWith: []string{},
		GuardIDs: []string{"g_plan"}, CreatedAt: textField(stored["created_at"]), UpdatedAt: "2026-08-02T09:00:00Z",
	}
	if got := inventory.Rules[1]; !reflect.DeepEqual(got, want) {
		t.Fatalf("pinned rule\n got %+v\nwant %+v", got, want)
	}
	if team := inventory.Rules[0]; team.ID != textField(imported["id"]) || team.IsEditable || team.Origin != "team_pack" || team.ScopeKind != "global" || team.GuardIDs == nil {
		t.Fatalf("team rule = %+v", team)
	}
	if keys := jsonKeys(t, inventory.Rules[1]); !slices.Equal(keys, []string{"conflicts_with", "created_at", "directive", "examples", "explicit", "guard_ids", "id", "is_accepted", "is_editable", "is_muted", "is_pinned", "observations", "origin", "repo_key", "repositories", "scope_kind", "sessions", "status", "surfaces", "updated_at"}) {
		t.Fatalf("rule keys = %v", keys)
	}
	if keys := jsonKeys(t, inventory); !slices.Equal(keys, []string{"core_load", "generation_id", "observations", "packs", "repositories", "rules", "suggestions", "surfaces"}) {
		t.Fatalf("inventory keys = %v", keys)
	}
	if !slices.Equal(inventory.Repositories, []string{orion}) {
		t.Fatalf("repositories = %v", inventory.Repositories)
	}
	wantLoad := []CoreLoad{
		{ScopeKind: "global", BudgetTokens: 600},
		{ScopeKind: "repository", RepoKey: orion, Rules: 1, EstimatedTokens: estimatedTokens(personaMarkdown([]rule{stored})), BudgetTokens: 600},
	}
	if !reflect.DeepEqual(inventory.CoreLoad, wantLoad) {
		t.Fatalf("core load = %+v", inventory.CoreLoad)
	}
}

// suggestionStore holds one fixture for every suggestion kind, keyed by a
// short name for each rule.
func suggestionStore(t *testing.T) (*Store, map[string]rule) {
	t.Helper()
	const orion, milo, blogvault = "orion-a1b2c3d4e5f6", "milo-a1b2c3d4e5f6", "blogvault-a1b2c3d4e5f6"
	rules := map[string]rule{
		"refs":           observedRule(t, "Format repository commit subjects as Refs #<issue_number>: <message> when an issue number exists.", orion, "obs_refs", "communication"),
		"refs plain":     observedRule(t, "Format repository commit subjects as plain sentences.", orion, "obs_refs_plain", "communication"),
		"tests milo":     observedRule(t, "Keep test files out of commits and pushes; leave them local unless explicitly requested.", milo, "obs_tests_milo", "devops"),
		"tests orion":    observedRule(t, "Keep test files out of commits and pushes; leave them local unless explicitly requested.", orion, "obs_tests_orion", "devops"),
		"tabs blogvault": observedRule(t, "Use tabs for indentation in BlogVault Ruby files, including new files.", blogvault, "obs_tabs_blogvault", "ruby"),
		"tabs orion":     observedRule(t, "Use tabs for indentation in Orion Ruby files, including new files.", orion, "obs_tabs_orion", "ruby"),
		"unrelated":      observedRule(t, "Prefer early returns over nested conditionals.", milo, "obs_unrelated", "ruby"),
		"stale":          agedCandidate("Name boolean helpers with a question prefix.", milo, 31),
		"fresh":          agedCandidate("Wrap SQL keywords in uppercase.", milo, 29),
	}
	conflicted(rules["refs"], rules["refs plain"])
	s := testStore(t)
	all := []rule{}
	for _, r := range rules {
		all = append(all, r)
	}
	seedRules(t, s, all...)
	if _, err := s.Capture(captureInput()); err != nil {
		t.Fatal(err)
	}
	return s, rules
}

func suggestionKinds(inventory Inventory) []string {
	kinds := []string{}
	for _, suggestion := range inventory.Suggestions {
		kinds = append(kinds, suggestion.Kind)
	}
	return kinds
}

func suggestionKeys(inventory Inventory) []string {
	keys := []string{}
	for _, suggestion := range inventory.Suggestions {
		keys = append(keys, suggestion.Key)
	}
	return keys
}

func ruleIDs(rules ...rule) []string {
	ids := []string{}
	for _, r := range rules {
		ids = append(ids, textField(r["id"]))
	}
	sort.Strings(ids)
	return ids
}

func TestInventorySuggestions(t *testing.T) {
	s, rules := suggestionStore(t)
	inventory := inventoryOf(t, s)
	if kinds := suggestionKinds(inventory); !slices.Equal(kinds, []string{"conflict", "duplicate", "duplicate", "observation", "stale_candidate"}) {
		t.Fatalf("kinds = %v", kinds)
	}
	byKind := map[string][]Suggestion{}
	for _, suggestion := range inventory.Suggestions {
		byKind[suggestion.Kind] = append(byKind[suggestion.Kind], suggestion)
		if !strings.HasPrefix(suggestion.Key, suggestion.Kind+":") || len(suggestion.Key) != len(suggestion.Kind)+13 || suggestion.Reason == "" || suggestion.RuleIDs == nil {
			t.Errorf("suggestion = %+v", suggestion)
		}
		if slices.Contains(suggestion.RuleIDs, textField(rules["unrelated"]["id"])) || slices.Contains(suggestion.RuleIDs, textField(rules["fresh"]["id"])) {
			t.Errorf("suggestion %+v names a rule it should not", suggestion)
		}
	}
	if got := byKind["conflict"][0].RuleIDs; !slices.Equal(got, ruleIDs(rules["refs"], rules["refs plain"])) {
		t.Errorf("conflict rules = %v", got)
	}
	duplicates := [][]string{byKind["duplicate"][0].RuleIDs, byKind["duplicate"][1].RuleIDs}
	for _, want := range [][]string{ruleIDs(rules["tests milo"], rules["tests orion"]), ruleIDs(rules["tabs blogvault"], rules["tabs orion"])} {
		if !slices.ContainsFunc(duplicates, func(got []string) bool { return slices.Equal(got, want) }) {
			t.Errorf("duplicates %v lack %v", duplicates, want)
		}
	}
	for _, duplicate := range byKind["duplicate"] {
		if duplicate.ScopeKind != "global" || duplicate.RepoKey != "" || !slices.Contains(duplicate.RuleIDs, duplicate.RetainID) {
			t.Errorf("duplicate = %+v", duplicate)
		}
	}
	if observation := byKind["observation"][0]; observation.ObservationID != inventory.Observations[0].ID || len(observation.RuleIDs) != 0 {
		t.Errorf("observation suggestion = %+v", observation)
	}
	if stale := byKind["stale_candidate"][0]; !slices.Equal(stale.RuleIDs, ruleIDs(rules["stale"])) || !strings.Contains(stale.Reason, "31 days") || stale.AgeDays != 31 {
		t.Errorf("stale suggestion = %+v", stale)
	}
	if keys := jsonKeys(t, byKind["duplicate"][0]); !slices.Equal(keys, []string{"key", "kind", "reason", "retain_id", "rule_ids", "scope_kind"}) {
		t.Errorf("duplicate keys = %v", keys)
	}
	if again := inventoryOf(t, s); !slices.Equal(suggestionKeys(again), suggestionKeys(inventory)) {
		t.Errorf("keys changed between reads: %v then %v", suggestionKeys(inventory), suggestionKeys(again))
	}
	if !slices.Equal(inventory.Repositories, []string{"blogvault-a1b2c3d4e5f6", "milo-a1b2c3d4e5f6", "orion-a1b2c3d4e5f6"}) {
		t.Errorf("repositories = %v", inventory.Repositories)
	}
	t.Run("a stale duplicate is suggested once", func(t *testing.T) {
		s := testStore(t)
		const milo = "milo-a1b2c3d4e5f6"
		seedRules(t, s, agedCandidate("Name boolean helpers with a question prefix.", milo, 40), agedCandidate("Name boolean helpers with a question prefix!", milo, 40))
		if kinds := suggestionKinds(inventoryOf(t, s)); !slices.Equal(kinds, []string{"duplicate"}) {
			t.Fatalf("kinds = %v", kinds)
		}
	})
}

func TestInventoryRetainsGuardedRule(t *testing.T) {
	const orion = "orion-a1b2c3d4e5f6"
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	withObservations := func(r rule, explicit bool, ids ...string) rule {
		for _, id := range ids {
			if err := addObservation(r, map[string]any{"id": id, "session_key": "s_" + id, "repo_key": orion}, explicit, now); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	for _, tc := range []struct {
		name          string
		retained      rule
		other         rule
		guardRetained bool
	}{
		{name: "a guard beats explicit evidence", retained: candidateRule("Never stage plan files.", "repository", orion, "devops"), other: withObservations(candidateRule("Never stage plan files!", "repository", orion, "devops"), true, "obs_a", "obs_b"), guardRetained: true},
		{name: "explicit evidence beats observations", retained: withObservations(candidateRule("Never stage plan files.", "repository", orion, "devops"), true, "obs_a"), other: withObservations(candidateRule("Never stage plan files!", "repository", orion, "devops"), false, "obs_b", "obs_c")},
		{name: "observations beat recency", retained: withObservations(candidateRule("Never stage plan files.", "repository", orion, "devops"), false, "obs_a"), other: agedCandidate("Never stage plan files!", orion, -1)},
		{name: "newest without evidence", retained: candidateRule("Never stage plan files.", "repository", orion, "devops"), other: agedCandidate("Never stage plan files!", orion, 3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			seedRules(t, s, tc.retained, tc.other)
			if tc.guardRetained {
				if err := s.writeGuards([]guard{{ID: "g_plan", Kind: "staged_paths", RuleID: textField(tc.retained["id"]), Patterns: []string{"*-plan.md"}}}); err != nil {
					t.Fatal(err)
				}
			}
			inventory := inventoryOf(t, s)
			if len(inventory.Suggestions) != 1 {
				t.Fatalf("suggestions = %+v", inventory.Suggestions)
			}
			duplicate := inventory.Suggestions[0]
			if duplicate.Kind != "duplicate" || duplicate.RetainID != textField(tc.retained["id"]) || duplicate.ScopeKind != "repository" || duplicate.RepoKey != orion {
				t.Fatalf("duplicate = %+v, want retain %s", duplicate, tc.retained["id"])
			}
		})
	}
}

func TestInventoryHonoursSeparations(t *testing.T) {
	s, rules := suggestionStore(t)
	tabs := ruleIDs(rules["tabs blogvault"], rules["tabs orion"])
	if _, err := s.SeparateRules(tabs); err != nil {
		t.Fatal(err)
	}
	inventory := inventoryOf(t, s)
	if kinds := suggestionKinds(inventory); !slices.Equal(kinds, []string{"conflict", "duplicate", "observation", "stale_candidate"}) {
		t.Fatalf("kinds = %v", kinds)
	}
	for _, suggestion := range inventory.Suggestions {
		if slices.Equal(suggestion.RuleIDs, tabs) {
			t.Fatalf("separated rules are still suggested: %+v", suggestion)
		}
	}
}
