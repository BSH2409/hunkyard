package preferences

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func seedRules(t *testing.T, s *Store, rules ...rule) {
	t.Helper()
	normalized, err := normalizeRules(append([]rule{}, rules...), s.config.Clock())
	if err != nil {
		t.Fatal(err)
	}
	files, manifest := renderPersona(normalized)
	if _, err := s.commitGeneration(generation{Rules: validatedRuleSet{issuer: s, rules: normalized}, ProcessedIDs: []string{}, SourcePacks: map[string]any{}, PersonaFiles: files, Manifest: manifest}); err != nil {
		t.Fatal(err)
	}
}

func candidateRule(directive, scopeKind, repoKey string, surfaces ...string) rule {
	scope := map[string]any{"kind": scopeKind, "repo_key": nil}
	if repoKey != "" {
		scope["repo_key"] = repoKey
	}
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	r := newRule(directive, scope, sortedUnique(surfaces), "inferred", now)
	if err := recomputeRule(r, now); err != nil {
		panic(err)
	}
	return r
}

func currentRule(t *testing.T, s *Store, id string) rule {
	t.Helper()
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		t.Fatalf("no current generation: %v", err)
	}
	for _, r := range current.Rules.rules {
		if r["id"] == id {
			return r
		}
	}
	t.Fatalf("rule %s is not in the current generation", id)
	return nil
}

func curationCode(err error) string {
	var refusal *CurationError
	if errors.As(err, &refusal) {
		return refusal.Code
	}
	return ""
}

func TestAcceptRule(t *testing.T) {
	s := testStore(t)
	candidate := candidateRule("Prefer early returns.", "global", "", "ruby")
	seedRules(t, s, candidate)
	id := textField(candidate["id"])
	result, err := s.AcceptRule(id)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "success" || result.Action != "accepted" || result.RuleID != id || result.GenerationID == "" {
		t.Fatalf("result = %+v", result)
	}
	accepted := currentRule(t, s, id)
	if accepted["status"] != "active" || accepted["accepted_at"] == nil {
		t.Fatalf("accepted rule = %v", accepted)
	}
	if count, _ := integer(record(accepted["evidence"])["observation_count"]); count != 0 {
		t.Fatalf("accept recorded %d observations", count)
	}
	if _, err := s.AcceptRule(id); curationCode(err) != "not_candidate" {
		t.Fatalf("accepting an active rule: %v", err)
	}
}

func TestPinAndUnpinRule(t *testing.T) {
	s := testStore(t)
	candidate := candidateRule("Prefer early returns.", "global", "", "ruby")
	imported := teamRule(t, "Return early from handlers.", "api")
	seedRules(t, s, candidate, imported)
	id := textField(candidate["id"])
	result, err := s.PinRule(id)
	if err != nil || result.Action != "pinned" {
		t.Fatalf("pin: %+v %v", result, err)
	}
	if pinned := currentRule(t, s, id); pinned["status"] != "core" || pinned["pinned_at"] == nil {
		t.Fatalf("pinned rule = %v", pinned)
	}
	result, err = s.UnpinRule(id)
	if err != nil || result.Action != "unpinned" {
		t.Fatalf("unpin: %+v %v", result, err)
	}
	if unpinned := currentRule(t, s, id); unpinned["status"] != "candidate" || unpinned["pinned_at"] != nil {
		t.Fatalf("unpinned rule = %v", unpinned)
	}
	if _, err := s.PinRule(textField(imported["id"])); curationCode(err) != "imported_rule" {
		t.Fatalf("pinning an imported rule: %v", err)
	}
	t.Run("core budget", func(t *testing.T) {
		s := testStore(t)
		rules := []rule{}
		for i := range 12 {
			prefix := fmt.Sprintf("Rule %02d ", i)
			rules = append(rules, candidateRule(prefix+strings.Repeat("a", 240-len(prefix)), "global", "", "ruby"))
		}
		seedRules(t, s, rules...)
		pinned := []string{}
		var refused error
		var refusedID string
		for _, r := range rules {
			id := textField(r["id"])
			if _, err := s.PinRule(id); err != nil {
				refused, refusedID = err, id
				break
			}
			pinned = append(pinned, id)
		}
		if curationCode(refused) != "core_budget_exceeded" || !strings.Contains(refused.Error(), "600") {
			t.Fatalf("over-budget pin: %v", refused)
		}
		if len(pinned) < 5 {
			t.Fatalf("only %d pins fit the budget", len(pinned))
		}
		if currentRule(t, s, refusedID)["pinned_at"] != nil {
			t.Fatal("refused pin was stored")
		}
		current, err := s.loadCurrent()
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range pinned {
			if !strings.Contains(current.PersonaFiles["core.md"], textField(currentRule(t, s, id)["directive"])) {
				t.Fatalf("pinned rule %s dropped from core.md", id)
			}
		}
	})
}

func TestRestoreRule(t *testing.T) {
	s := testStore(t)
	accepted := candidateRule("Prefer early returns.", "global", "", "ruby")
	accepted["accepted_at"] = "2026-08-19T12:00:00Z"
	never := candidateRule("Prefer guard clauses.", "global", "", "ruby")
	successor := candidateRule("Prefer small functions.", "global", "", "ruby")
	superseded := candidateRule("Prefer short functions.", "global", "", "ruby")
	superseded["retired_at"] = "2026-08-19T12:00:00Z"
	superseded["superseded_by"] = successor["id"]
	seedRules(t, s, accepted, never, successor, superseded)
	id := textField(accepted["id"])
	if _, err := s.retire(id); err != nil {
		t.Fatal(err)
	}
	result, err := s.RestoreRule(id)
	if err != nil || result.Action != "restored" {
		t.Fatalf("restore: %+v %v", result, err)
	}
	if restored := currentRule(t, s, id); restored["status"] != "active" || restored["retired_at"] != nil {
		t.Fatalf("restored rule = %v", restored)
	}
	for _, r := range []rule{never, superseded} {
		if _, err := s.RestoreRule(textField(r["id"])); curationCode(err) != "not_retired" {
			t.Fatalf("restoring %s: %v", r["directive"], err)
		}
	}
}

func TestEditRule(t *testing.T) {
	tests := []struct {
		name          string
		edit          RuleEdit
		wantCode      string
		wantDirective string
		wantSurfaces  []string
	}{
		{name: "new directive", edit: RuleEdit{Directive: "Prefer guard clauses."}, wantDirective: "Prefer guard clauses.", wantSurfaces: []string{"ruby"}},
		{name: "directive normalized", edit: RuleEdit{Directive: "  Prefer   early returns. "}, wantDirective: "Prefer early returns.", wantSurfaces: []string{"ruby"}},
		{name: "new surfaces", edit: RuleEdit{Surfaces: []string{"testing", "api"}}, wantDirective: "Prefer early returns in handlers.", wantSurfaces: []string{"api", "testing"}},
		{name: "directive too long", edit: RuleEdit{Directive: strings.Repeat("a", 241)}, wantCode: "invalid_directive"},
		{name: "directive blank", edit: RuleEdit{Directive: "   "}, wantCode: "invalid_directive"},
		{name: "directive with a secret", edit: RuleEdit{Directive: "Use password=hunter2 for staging."}, wantCode: "invalid_directive"},
		{name: "directive the sanitizer rewrites", edit: RuleEdit{Directive: "Ask dev@example.com before deploys."}, wantCode: "invalid_directive"},
		{name: "unknown surface", edit: RuleEdit{Surfaces: []string{"cobol"}}, wantCode: "invalid_surfaces"},
		{name: "empty edit", edit: RuleEdit{}, wantCode: "nothing_to_change"},
		{name: "same directive and surfaces", edit: RuleEdit{Directive: "Prefer early returns in handlers.", Surfaces: []string{"ruby"}}, wantCode: "nothing_to_change"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := testStore(t)
			seeded := candidateRule("Prefer early returns in handlers.", "repository", "orion-a1b2c3d4e5f6", "ruby")
			seedRules(t, s, seeded)
			id := textField(seeded["id"])
			original := currentRule(t, s, id)
			result, err := s.EditRule(id, tt.edit)
			if tt.wantCode != "" {
				if curationCode(err) != tt.wantCode {
					t.Fatalf("err = %v, want %s", err, tt.wantCode)
				}
				return
			}
			if err != nil || result.Action != "edited" || result.RuleID != id {
				t.Fatalf("edit: %+v %v", result, err)
			}
			edited := currentRule(t, s, id)
			if edited["directive"] != tt.wantDirective || !slices.Equal(stringValues(edited["surfaces"]), tt.wantSurfaces) {
				t.Fatalf("edited rule = %v", edited)
			}
			if !sameValue(edited["scope"], original["scope"]) || !sameValue(edited["evidence"], original["evidence"]) || !sameValue(edited["observations"], original["observations"]) {
				t.Fatalf("edit changed scope or evidence: %v", edited)
			}
		})
	}
}

func TestCurateRefusals(t *testing.T) {
	retired := candidateRule("Prefer early returns.", "global", "", "ruby")
	retired["retired_at"] = "2026-08-19T12:00:00Z"
	tests := []struct {
		name     string
		rules    []rule
		ruleID   string
		wantCode string
	}{
		{name: "empty store", ruleID: textField(retired["id"]), wantCode: "no_rules"},
		{name: "unknown rule", rules: []rule{retired}, ruleID: "rule_missing", wantCode: "unknown_rule"},
		{name: "superseded rule", rules: []rule{retired}, ruleID: textField(retired["id"]), wantCode: "not_live"},
	}
	operations := map[string]func(*Store, string) (CurationResult, error){
		"accept": (*Store).AcceptRule,
		"pin":    (*Store).PinRule,
		"unpin":  (*Store).UnpinRule,
		"edit": func(s *Store, id string) (CurationResult, error) {
			return s.EditRule(id, RuleEdit{Directive: "Prefer guard clauses."})
		},
		"rescope": func(s *Store, id string) (CurationResult, error) {
			return s.RescopeRule(id, "repository", "orion-a1b2c3d4e5f6")
		},
	}
	for _, tt := range tests {
		for name, operation := range operations {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				s := testStore(t)
				if tt.rules != nil {
					seedRules(t, s, tt.rules...)
				}
				before, err := s.loadCurrent()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := operation(s, tt.ruleID); curationCode(err) != tt.wantCode {
					t.Fatalf("err = %v, want %s", err, tt.wantCode)
				}
				after, err := s.loadCurrent()
				if err != nil {
					t.Fatal(err)
				}
				if before != nil && after.ID != before.ID {
					t.Fatal("a refused curation committed a generation")
				}
			})
		}
	}
}

func TestCurateKeepsStoreHealthy(t *testing.T) {
	s := testStore(t)
	tick := s.config.Clock()
	s.config.Clock = func() time.Time { tick = tick.Add(time.Second); return tick }
	captureRule(t, s, "Prefer early returns.", "ruby")
	id := ruleIDFor(t, s, "early returns")
	for range 25 {
		if _, err := s.PinRule(id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UnpinRule(id); err != nil {
			t.Fatal(err)
		}
	}
	if audit := s.audit(false); audit.Status != "success" {
		t.Fatalf("audit after curation: %+v", audit)
	}
	entries, err := os.ReadDir(s.dataPath("generations"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) > curationGenerationsKept {
		t.Fatalf("%d generation folders kept", len(entries))
	}
	events, err := s.Activity(1)
	if err != nil || len(events) != 1 || events[0].Kind != activityCurated || events[0].Detail != "unpinned" || events[0].RuleID != id {
		t.Fatalf("last activity = %+v %v", events, err)
	}
}

func TestRescopeRule(t *testing.T) {
	const repo = "orion-a1b2c3d4e5f6"
	local := candidateRule("Prefer early returns.", "repository", repo, "ruby")
	global := candidateRule("Prefer guard clauses.", "global", "", "ruby")
	globalTwin := candidateRule("prefer early returns.", "global", "", "api")
	retiredTwin := candidateRule("Prefer early returns.", "global", "", "api")
	retiredTwin["retired_at"] = "2026-08-19T12:00:00Z"
	imported := teamRule(t, "Return early from handlers.", "api")
	tests := []struct {
		name       string
		rules      []rule
		ruleID     string
		scopeKind  string
		repoKey    string
		wantScope  map[string]any
		wantCode   string
		wantRuleID string
	}{
		{name: "repository to global", rules: []rule{local, global}, ruleID: textField(local["id"]), scopeKind: "global", wantScope: map[string]any{"kind": "global", "repo_key": nil}},
		{name: "global to repository", rules: []rule{local, global}, ruleID: textField(global["id"]), scopeKind: "repository", repoKey: repo, wantScope: map[string]any{"kind": "repository", "repo_key": repo}},
		{name: "retired twin at target", rules: []rule{local, retiredTwin}, ruleID: textField(local["id"]), scopeKind: "global", wantScope: map[string]any{"kind": "global", "repo_key": nil}},
		{name: "bad repository key", rules: []rule{global}, ruleID: textField(global["id"]), scopeKind: "repository", repoKey: "Orion", wantCode: "invalid_scope"},
		{name: "global with a repository key", rules: []rule{local}, ruleID: textField(local["id"]), scopeKind: "global", repoKey: repo, wantCode: "invalid_scope"},
		{name: "unknown scope kind", rules: []rule{local}, ruleID: textField(local["id"]), scopeKind: "task", wantCode: "invalid_scope"},
		{name: "same scope", rules: []rule{local}, ruleID: textField(local["id"]), scopeKind: "repository", repoKey: repo, wantCode: "already_in_scope"},
		{name: "duplicate at target", rules: []rule{local, globalTwin}, ruleID: textField(local["id"]), scopeKind: "global", wantCode: "duplicate_at_target", wantRuleID: textField(globalTwin["id"])},
		{name: "imported rule", rules: []rule{imported}, ruleID: textField(imported["id"]), scopeKind: "repository", repoKey: repo, wantCode: "imported_rule", wantRuleID: textField(imported["id"])},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := testStore(t)
			seedRules(t, s, tt.rules...)
			original := currentRule(t, s, tt.ruleID)
			result, err := s.RescopeRule(tt.ruleID, tt.scopeKind, tt.repoKey)
			if tt.wantCode != "" {
				var refusal *CurationError
				if !errors.As(err, &refusal) || refusal.Code != tt.wantCode || (tt.wantRuleID != "" && refusal.RuleID != tt.wantRuleID) {
					t.Fatalf("err = %#v, want %s naming %q", err, tt.wantCode, tt.wantRuleID)
				}
				return
			}
			if err != nil || result.Action != "rescoped" || result.RuleID != tt.ruleID {
				t.Fatalf("rescope: %+v %v", result, err)
			}
			moved := currentRule(t, s, tt.ruleID)
			if !sameValue(moved["scope"], tt.wantScope) {
				t.Fatalf("scope = %v, want %v", moved["scope"], tt.wantScope)
			}
			if moved["status"] != original["status"] || !sameValue(moved["evidence"], original["evidence"]) || !sameValue(moved["observations"], original["observations"]) {
				t.Fatalf("rescope changed status or evidence: %v", moved)
			}
			current, err := s.loadCurrent()
			if err != nil || len(current.Rules.rules) != len(tt.rules) {
				t.Fatalf("rule count changed: %v", err)
			}
		})
	}
}
