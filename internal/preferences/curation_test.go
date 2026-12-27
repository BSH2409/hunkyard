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
	if _, err := s.commitGeneration(generation{Rules: validatedRuleSet{issuer: s, rules: normalized}, ProcessedIDs: []string{}, PersonaFiles: files, Manifest: manifest}); err != nil {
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
	for _, tc := range []struct {
		name      string
		operation func(*Store, string) (CurationResult, error)
		pinned    bool
		wantError string
	}{
		{name: "pin a pinned rule", operation: (*Store).PinRule, pinned: true, wantError: "This rule is already pinned."},
		{name: "unpin an unpinned rule", operation: (*Store).UnpinRule, wantError: "This rule is not pinned."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			seeded := candidateRule("Prefer early returns.", "global", "", "ruby")
			if tc.pinned {
				seeded["pinned_at"] = "2026-08-19T12:00:00Z"
			}
			seedRules(t, s, seeded)
			id := textField(seeded["id"])
			before, err := s.loadCurrent()
			if err != nil {
				t.Fatal(err)
			}
			_, err = tc.operation(s, id)
			var refusal *CurationError
			if !errors.As(err, &refusal) || refusal.Code != "nothing_to_change" || refusal.Message != tc.wantError || refusal.RuleID != id {
				t.Fatalf("err = %#v, want nothing_to_change %q", err, tc.wantError)
			}
			if after, err := s.loadCurrent(); err != nil || after.ID != before.ID {
				t.Fatalf("a refused curation committed a generation: %v", err)
			}
		})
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
	events, err := s.readActivity()
	if err != nil || len(events) == 0 {
		t.Fatalf("activity = %+v %v", events, err)
	}
	if last := events[len(events)-1]; last.Kind != activityCurated || last.Detail != "unpinned" || last.RuleID != id {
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

func observedRule(t *testing.T, directive, repoKey, observationID string, surfaces ...string) rule {
	t.Helper()
	r := candidateRule(directive, "repository", repoKey, surfaces...)
	if err := addObservation(r, map[string]any{"id": observationID, "session_key": "s_" + observationID, "repo_key": repoKey}, true, time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if err := recomputeRule(r, time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	return r
}

func conflicted(rules ...rule) {
	for _, r := range rules {
		others := []string{}
		for _, other := range rules {
			if other["id"] != r["id"] {
				others = append(others, textField(other["id"]))
			}
		}
		r["conflicts_with"] = others
	}
}

func TestMergeRules(t *testing.T) {
	orion := observedRule(t, "Prefer early returns.", "orion-a1b2c3d4e5f6", "obs_orion", "ruby")
	milo := observedRule(t, "Prefer early returns.", "milo-a1b2c3d4e5f6", "obs_milo", "api")
	milo["pinned_at"] = "2026-08-01T09:00:00Z"
	s := testStore(t)
	seedRules(t, s, orion, milo)
	retainedID, mergedID := textField(orion["id"]), textField(milo["id"])
	result, err := s.MergeRules(RuleMerge{RetainedID: retainedID, MergedIDs: []string{mergedID}, Directive: "Prefer early returns in handlers.", ScopeKind: "global"})
	if err != nil || result.Action != "merged" || result.RuleID != retainedID {
		t.Fatalf("merge: %+v %v", result, err)
	}
	retained := currentRule(t, s, retainedID)
	evidence := record(retained["evidence"])
	if count, _ := integer(evidence["observation_count"]); count != 2 {
		t.Fatalf("observation_count = %v", evidence["observation_count"])
	}
	if count, _ := integer(evidence["repository_count"]); count != 2 {
		t.Fatalf("repository_count = %v", evidence["repository_count"])
	}
	if count, _ := integer(evidence["explicit_count"]); count != 2 {
		t.Fatalf("explicit_count = %v", evidence["explicit_count"])
	}
	if !sameValue(retained["scope"], map[string]any{"kind": "global", "repo_key": nil}) || retained["directive"] != "Prefer early returns in handlers." || !slices.Equal(stringValues(retained["surfaces"]), []string{"api", "ruby"}) {
		t.Fatalf("retained rule = %v", retained)
	}
	if retained["pinned_at"] != "2026-08-01T09:00:00Z" || retained["status"] != "core" {
		t.Fatalf("retained pin = %v status %v", retained["pinned_at"], retained["status"])
	}
	if !slices.Equal(stringValues(retained["supersedes"]), []string{mergedID}) {
		t.Fatalf("supersedes = %v", retained["supersedes"])
	}
	if merged := currentRule(t, s, mergedID); merged["status"] != "superseded" || merged["superseded_by"] != retainedID {
		t.Fatalf("merged rule = %v", merged)
	}
}

func TestMergeUnlinksConflicts(t *testing.T) {
	first := candidateRule("Prefer early returns.", "global", "", "ruby")
	second := candidateRule("Prefer guard clauses.", "global", "", "ruby")
	conflicted(first, second)
	s := testStore(t)
	seedRules(t, s, first, second)
	retainedID := textField(first["id"])
	if _, err := s.MergeRules(RuleMerge{RetainedID: retainedID, MergedIDs: []string{textField(second["id"])}}); err != nil {
		t.Fatal(err)
	}
	if retained := currentRule(t, s, retainedID); retained["status"] == "conflicted" || len(stringValues(retained["conflicts_with"])) != 0 {
		t.Fatalf("retained rule = %v", retained)
	}
	if merged := currentRule(t, s, textField(second["id"])); len(stringValues(merged["conflicts_with"])) != 0 {
		t.Fatalf("merged rule = %v", merged)
	}
}

func TestMergeRepointsGuards(t *testing.T) {
	retained := observedRule(t, "Never stage plan files.", "orion-a1b2c3d4e5f6", "obs_orion", "devops")
	merged := observedRule(t, "Do not commit plan files.", "orion-a1b2c3d4e5f6", "obs_plan", "devops")
	s := testStore(t)
	seedRules(t, s, retained, merged)
	added, err := s.addGuard("staged_paths", textField(merged["id"]), []string{"*-plan.md"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MergeRules(RuleMerge{RetainedID: textField(retained["id"]), MergedIDs: []string{textField(merged["id"])}}); err != nil {
		t.Fatal(err)
	}
	guards := s.loadGuards()
	if len(guards) != 1 || guards[0].ID != added.ID || guards[0].RuleID != retained["id"] {
		t.Fatalf("guards = %+v", guards)
	}
}

func TestMergeReportsGuardsItCouldNotRepoint(t *testing.T) {
	retained := observedRule(t, "Never stage plan files.", "orion-a1b2c3d4e5f6", "obs_orion", "devops")
	merged := observedRule(t, "Do not commit plan files.", "orion-a1b2c3d4e5f6", "obs_plan", "devops")
	s := testStore(t)
	seedRules(t, s, retained, merged)
	mergedID := textField(merged["id"])
	added, err := s.addGuard("staged_paths", mergedID, []string{"*-plan.md"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A directory where the guards lock belongs makes re-pointing fail.
	if err := os.Remove(s.dataPath("guards.json.lock")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.dataPath("guards.json.lock"), 0700); err != nil {
		t.Fatal(err)
	}
	result, err := s.MergeRules(RuleMerge{RetainedID: textField(retained["id"]), MergedIDs: []string{mergedID}})
	if err != nil || result.Status != "success" || result.GenerationID == "" {
		t.Fatalf("merge: %+v %v", result, err)
	}
	if !slices.Equal(result.OrphanedGuards, []string{added.ID}) {
		t.Fatalf("orphaned guards = %v", result.OrphanedGuards)
	}
	if superseded := currentRule(t, s, mergedID); superseded["status"] != "superseded" || superseded["superseded_by"] != retained["id"] {
		t.Fatalf("merged rule = %v", superseded)
	}
}

func TestMergeRefusals(t *testing.T) {
	const repo = "orion-a1b2c3d4e5f6"
	retained := candidateRule("Prefer early returns.", "repository", repo, "ruby")
	member := candidateRule("Prefer guard clauses.", "repository", repo, "ruby")
	superseded := candidateRule("Prefer short functions.", "repository", repo, "ruby")
	superseded["retired_at"] = "2026-08-19T12:00:00Z"
	imported := teamRule(t, "Return early from handlers.", "api")
	globalTwin := candidateRule("Prefer early returns.", "global", "", "api")
	retainedID, memberID := textField(retained["id"]), textField(member["id"])
	tests := []struct {
		name       string
		merge      RuleMerge
		wantCode   string
		wantRuleID string
	}{
		{name: "no merged rules", merge: RuleMerge{RetainedID: retainedID}, wantCode: "needs_two_rules"},
		{name: "retained listed as merged", merge: RuleMerge{RetainedID: retainedID, MergedIDs: []string{memberID, retainedID}}, wantCode: "needs_two_rules"},
		{name: "imported member", merge: RuleMerge{RetainedID: retainedID, MergedIDs: []string{textField(imported["id"])}}, wantCode: "imported_rule", wantRuleID: textField(imported["id"])},
		{name: "superseded member", merge: RuleMerge{RetainedID: retainedID, MergedIDs: []string{textField(superseded["id"])}}, wantCode: "not_live", wantRuleID: textField(superseded["id"])},
		{name: "unknown member", merge: RuleMerge{RetainedID: retainedID, MergedIDs: []string{"rule_missing"}}, wantCode: "unknown_rule"},
		{name: "invalid directive", merge: RuleMerge{RetainedID: retainedID, MergedIDs: []string{memberID}, Directive: strings.Repeat("a", 241)}, wantCode: "invalid_directive"},
		{name: "invalid surfaces", merge: RuleMerge{RetainedID: retainedID, MergedIDs: []string{memberID}, Surfaces: []string{"cobol"}}, wantCode: "invalid_surfaces"},
		{name: "invalid scope", merge: RuleMerge{RetainedID: retainedID, MergedIDs: []string{memberID}, ScopeKind: "repository", RepoKey: "Orion"}, wantCode: "invalid_scope"},
		{name: "duplicate at target", merge: RuleMerge{RetainedID: retainedID, MergedIDs: []string{memberID}, ScopeKind: "global"}, wantCode: "duplicate_at_target", wantRuleID: textField(globalTwin["id"])},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := testStore(t)
			seedRules(t, s, retained, member, superseded, imported, globalTwin)
			before, err := s.loadCurrent()
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.MergeRules(tt.merge)
			var refusal *CurationError
			if !errors.As(err, &refusal) || refusal.Code != tt.wantCode || (tt.wantRuleID != "" && refusal.RuleID != tt.wantRuleID) {
				t.Fatalf("err = %#v, want %s naming %q", err, tt.wantCode, tt.wantRuleID)
			}
			if after, err := s.loadCurrent(); err != nil || after.ID != before.ID {
				t.Fatalf("a refused merge committed a generation: %v", err)
			}
		})
	}
}

func TestResolveConflict(t *testing.T) {
	t.Run("personal pair", func(t *testing.T) {
		kept := personalRule(t, "Prefer early returns.", "ruby")
		loser := personalRule(t, "Prefer single exits.", "ruby")
		conflicted(kept, loser)
		s := testStore(t)
		seedRules(t, s, kept, loser)
		keptID, loserID := textField(kept["id"]), textField(loser["id"])
		if err := s.writeGuards([]guard{{ID: "g_loser", Kind: "staged_paths", RuleID: loserID, Patterns: []string{"*-plan.md"}}, {ID: "g_kept", Kind: "staged_paths", RuleID: keptID, Patterns: []string{"*.tmp"}}}); err != nil {
			t.Fatal(err)
		}
		result, err := s.ResolveConflict(keptID)
		if err != nil || result.Action != "resolved" || result.RuleID != keptID {
			t.Fatalf("resolve: %+v %v", result, err)
		}
		if !slices.Equal(result.OrphanedGuards, []string{"g_loser"}) {
			t.Fatalf("orphaned guards = %v", result.OrphanedGuards)
		}
		if resolved := currentRule(t, s, keptID); resolved["status"] != "active" || len(stringValues(resolved["conflicts_with"])) != 0 {
			t.Fatalf("kept rule = %v", resolved)
		}
		if retired := currentRule(t, s, loserID); retired["status"] != "superseded" || retired["retired_at"] == nil || len(stringValues(retired["conflicts_with"])) != 0 {
			t.Fatalf("losing rule = %v", retired)
		}
		if _, err := s.ResolveConflict(keptID); curationCode(err) != "not_conflicted" {
			t.Fatalf("resolving a rule without conflicts: %v", err)
		}
	})
	t.Run("imported loser", func(t *testing.T) {
		kept := personalRule(t, "Prefer table tests in Go.", "testing")
		imported := teamRule(t, "Prefer one test per case.", "testing")
		conflicted(kept, imported)
		s := testStore(t)
		seedRules(t, s, kept, imported)
		keptID, importedID := textField(kept["id"]), textField(imported["id"])
		if _, err := s.ResolveConflict(keptID); err != nil {
			t.Fatal(err)
		}
		resolved := currentRule(t, s, keptID)
		if !slices.Equal(stringValues(resolved["supersedes"]), []string{importedID}) || len(stringValues(resolved["conflicts_with"])) != 0 {
			t.Fatalf("kept rule = %v", resolved)
		}
		if loser := currentRule(t, s, importedID); loser["origin"] != "team_pack" || loser["retired_at"] != nil {
			t.Fatalf("imported rule = %v", loser)
		}
		current, err := s.loadCurrent()
		if err != nil {
			t.Fatal(err)
		}
		selection := selectPersona(current.Rules.rules, "write tests", "", selectionOptions{})
		if !slices.Contains(selection.RuleIDs, keptID) || slices.Contains(selection.RuleIDs, importedID) {
			t.Fatalf("selected %v", selection.RuleIDs)
		}
	})
	t.Run("imported pair", func(t *testing.T) {
		kept := teamRule(t, "Prefer table tests in Go.", "testing")
		loser := teamRule(t, "Prefer one test per case.", "testing")
		conflicted(kept, loser)
		s := testStore(t)
		seedRules(t, s, kept, loser)
		if _, err := s.ResolveConflict(textField(kept["id"])); curationCode(err) != "imported_conflict" {
			t.Fatalf("resolving between imported rules: %v", err)
		}
	})
	t.Run("retired kept rule", func(t *testing.T) {
		kept := personalRule(t, "Prefer early returns.", "ruby")
		kept["retired_at"] = "2026-08-19T12:00:00Z"
		opponent := personalRule(t, "Prefer single exits.", "ruby")
		conflicted(kept, opponent)
		s := testStore(t)
		seedRules(t, s, kept, opponent)
		if _, err := s.ResolveConflict(textField(kept["id"])); curationCode(err) != "not_live" {
			t.Fatalf("resolving in favour of a retired rule: %v", err)
		}
		if unchanged := currentRule(t, s, textField(opponent["id"])); unchanged["retired_at"] != nil || unchanged["status"] != "conflicted" {
			t.Fatalf("opponent = %v", unchanged)
		}
	})
}
