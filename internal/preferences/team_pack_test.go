package preferences

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

var packNow = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func teamRule(t *testing.T, directive string, surfaces ...string) rule {
	t.Helper()
	r := newRule(directive, map[string]any{"kind": "global", "repo_key": nil}, surfaces, "team_pack", packNow)
	r["pack"] = "shared-backend"
	if err := recomputeRule(r, packNow); err != nil {
		t.Fatal(err)
	}
	return r
}

func personalRule(t *testing.T, directive string, surfaces ...string) rule {
	t.Helper()
	r := newRule(directive, map[string]any{"kind": "global", "repo_key": nil}, surfaces, "feedback", packNow)
	if err := addObservation(r, map[string]any{"id": "obs_" + digest(directive)[:8], "session_key": "s", "repo_key": nil, "explicit": true}, true, packNow); err != nil {
		t.Fatal(err)
	}
	if err := recomputeRule(r, packNow); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTeamPackRuleValidation(t *testing.T) {
	r := teamRule(t, "Return early from handlers.", "api")
	if err := validateRule(r); err != nil {
		t.Fatalf("team pack rule rejected: %v", err)
	}
	if r["status"] != "active" {
		t.Fatalf("team pack rule status = %v, want active without observations", r["status"])
	}
	missing := rule(cloneMap(r))
	delete(missing, "pack")
	if validateRule(missing) == nil {
		t.Fatal("team pack rule without its pack accepted")
	}
	misplaced := personalRule(t, "Name things well.", "naming")
	misplaced["pack"] = "shared-backend"
	if validateRule(misplaced) == nil {
		t.Fatal("pack field accepted on a personal rule")
	}
}

func TestSelectPersonaPlacesTeamPacksBetweenPersonalAndSource(t *testing.T) {
	personal := personalRule(t, "Prefer table tests in Go.", "testing")
	team := teamRule(t, "Return early from handlers.", "testing")
	shadowed := teamRule(t, "Prefer table tests in Go.", "testing")
	shadowed["id"] = "rule_shadowed"
	source := newRule("Keep functions small.", map[string]any{"kind": "global", "repo_key": nil}, []string{"testing", "naming"}, "source_pack", packNow)
	source["load_tier"], source["source_pack"], source["source_ref"] = "surface", "code-like-him", map[string]any{"file": "SKILL.md", "digest": strings.Repeat("a", 64)}
	_ = recomputeRule(source, packNow)
	got := selectPersona([]rule{source, team, shadowed, personal}, "write tests", "", selectionOptions{})
	text := got.Text
	p, tm, src := strings.Index(text, "Prefer table tests"), strings.Index(text, "Return early"), strings.Index(text, "Keep functions small")
	if p < 0 || tm < 0 || src < 0 || !(p < tm && tm < src) {
		t.Fatalf("order personal < team < source broken:\n%s", text)
	}
	if strings.Count(text, "Prefer table tests") != 1 {
		t.Fatalf("a team rule repeating a personal one was not blocked:\n%s", text)
	}
	if !strings.Contains(text, "Team pack defaults:") {
		t.Fatalf("missing team group title:\n%s", text)
	}
}

func TestTeamPackRuleCannotBeRetiredDirectly(t *testing.T) {
	s := testStore(t)
	c := &catalog{store: s, rules: []rule{teamRule(t, "Return early from handlers.", "api")}}
	if _, err := c.retire(textField(c.rules[0]["id"])); err == nil {
		t.Fatal("team pack rule retired one by one")
	}
}

func TestTeamPackKeyValidation(t *testing.T) {
	keyed := teamRule(t, "Return early from handlers.", "api")
	keyed["pack_key"] = "return-early"
	if err := validateRule(keyed); err != nil {
		t.Fatalf("keyed team pack rule rejected: %v", err)
	}
	keyed["pack_key"] = "Return Early"
	if validateRule(keyed) == nil {
		t.Fatal("malformed pack key accepted")
	}
	personal := personalRule(t, "Name things well.", "naming")
	personal["pack_key"] = "naming"
	if validateRule(personal) == nil {
		t.Fatal("pack key accepted on a personal rule")
	}
}

func TestRepositoryPackRanksAboveGlobalPersonalRules(t *testing.T) {
	repoKey := "app-a1b2c3d4e5f6"
	committed := teamRule(t, "Return early from handlers.", "testing")
	committed["pack"] = "repo-" + repoKey
	committed["scope"] = map[string]any{"kind": "repository", "repo_key": repoKey}
	shared := teamRule(t, "Keep fixtures small.", "testing")
	personal := personalRule(t, "Prefer table tests in Go.", "testing")
	got := selectPersona([]rule{shared, personal, committed}, "write tests", repoKey, selectionOptions{})
	standard, own, pack := strings.Index(got.Text, "Return early"), strings.Index(got.Text, "table tests"), strings.Index(got.Text, "fixtures small")
	if standard < 0 || own < standard || pack < own || !strings.Contains(got.Text, "Repository pack standards:") {
		t.Fatalf("order = repository pack %d, personal %d, shared pack %d in:\n%s", standard, own, pack, got.Text)
	}
}

func TestPromptBudgetCountsOnlyRulesTheContextLacks(t *testing.T) {
	var rules []rule
	held := map[string]bool{}
	for i := range 40 {
		r := personalRule(t, fmt.Sprintf("Personal testing rule number %02d with enough words to cost some tokens in the budget.", i), "testing")
		rules = append(rules, r)
		held[textField(r["id"])] = i < 38
	}
	options := selectionOptions{budget: rankedPromptBudgetTokens, held: func(r rule) bool { return held[textField(r["id"])] }}
	got := selectPersona(rules, "write tests", "", options)
	if len(got.RuleIDs) != 2 || got.OmittedCount != 0 {
		t.Fatalf("selected %d rules, omitted %d; want the 2 rules the context lacks", len(got.RuleIDs), got.OmittedCount)
	}
	if full := selectPersona(rules, "write tests", "", selectionOptions{budget: rankedPromptBudgetTokens}); full.OmittedCount == 0 {
		t.Fatal("test rules fit the budget, so the case proves nothing")
	}
}

func TestPromptTrimmingKeepsAShareForPacksInAuthorOrder(t *testing.T) {
	placed := map[string]packPlacement{}
	var rules, pack []rule
	for i := range 40 {
		rules = append(rules, personalRule(t, fmt.Sprintf("Personal testing rule number %02d with enough words to cost some tokens in the budget.", i), "testing"))
	}
	for i := range 30 {
		// Keys sort opposite to the author's order, so only the placement
		// can produce the expected sequence.
		key := fmt.Sprintf("key-%02d", 99-i)
		r := teamRule(t, fmt.Sprintf("Pack testing rule %s with enough words to cost some tokens in the budget.", key), "testing")
		r["pack_key"], r["id"] = key, packRuleID("shared-backend", key)
		placed[textField(r["id"])] = packPlacement{file: packFile{Name: "reference/tests.md", Tier: packTierPrompt}, position: i}
		pack = append(pack, r)
	}
	got := selectPersona(append(rules, pack...), "write tests", "", selectionOptions{budget: rankedPromptBudgetTokens, placed: placed})
	kept := 0
	for _, r := range got.rules {
		if r["origin"] == "team_pack" {
			if r["pack_key"] != pack[kept]["pack_key"] {
				t.Fatalf("pack rule %d kept = %v, want the author's order (%v)", kept, r["pack_key"], pack[kept]["pack_key"])
			}
			kept++
		}
	}
	if kept == 0 || kept == len(pack) {
		t.Fatalf("kept %d of %d pack rules; want some, trimmed from the end", kept, len(pack))
	}
	if got.EstimatedTokens > rankedPromptBudgetTokens {
		t.Fatalf("selection is %d tokens, over the %d budget", got.EstimatedTokens, rankedPromptBudgetTokens)
	}
}

func TestOverflowNoticeNamesWhatWasLeftOut(t *testing.T) {
	var rules []rule
	for i := range 40 {
		rules = append(rules, personalRule(t, fmt.Sprintf("Personal testing rule number %02d with enough words to cost some tokens in the budget.", i), "testing"))
	}
	got := selectPersona(rules, "write tests", "", selectionOptions{budget: rankedPromptBudgetTokens})
	notice := overflowNotice(got.OmittedCount, got.omittedSurfaces)
	if got.OmittedCount == 0 || !strings.Contains(notice, fmt.Sprintf("%d more matching preferences", got.OmittedCount)) || !strings.Contains(notice, "search --surface testing") {
		t.Fatalf("omitted %d, notice = %q", got.OmittedCount, notice)
	}
	if overflowNotice(0, nil) != "" {
		t.Fatal("notice without an overflow")
	}
}
