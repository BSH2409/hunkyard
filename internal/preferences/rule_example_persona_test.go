package preferences

import (
	"strings"
	"testing"
)

func TestCurationCLIStoresTheExample(t *testing.T) {
	s, ids := curationCLIStore(t)
	root, id := s.config.Root, ids["$candidate"]
	if exit, payload := runCurationCommand(t, "edit", id, "--prefer", "has_billing_enabled?", "--avoid", "billing_enabled?", "--root", root); exit != 0 {
		t.Fatalf("edit: %v", payload)
	}
	if got := ruleExampleOf(currentRule(t, s, id)); got == nil || *got != goodExample {
		t.Fatalf("example = %+v", got)
	}
	if exit, payload := runCurationCommand(t, "edit", id, "--no-example", "--root", root); exit != 0 {
		t.Fatalf("edit --no-example: %v", payload)
	}
	if got := ruleExampleOf(currentRule(t, s, id)); got != nil {
		t.Fatalf("example not removed: %+v", got)
	}
}

func TestPersonaRendersTheExample(t *testing.T) {
	core := withExample(personalRule(t, "Start boolean method names with has.", "ruby"), goodExample)
	core["pinned_at"] = "2026-08-19T12:00:00Z"
	surface := withExample(personalRule(t, "Name predicates after the question they answer.", "ruby", "testing"), RuleExample{Prefer: "def empty?", Avoid: "def check_empty"})
	plain := personalRule(t, "Prefer early returns.", "ruby")
	rules, err := normalizeRules([]rule{core, surface, plain}, packNow)
	if err != nil {
		t.Fatal(err)
	}
	files, manifest := renderPersona(rules)
	tests := []struct {
		file, want string
	}{
		{"core.md", "- Start boolean method names with has.\n  prefer: has_billing_enabled?\n  avoid: billing_enabled?\n"},
		{"ruby.md", "- Name predicates after the question they answer.\n  prefer: def empty?\n  avoid: def check_empty\n- Prefer early returns.\n"},
		{"testing.md", "- Name predicates after the question they answer.\n  prefer: def empty?\n  avoid: def check_empty\n"},
	}
	for _, tt := range tests {
		if !strings.HasSuffix(files[tt.file], personaHeader+tt.want) {
			t.Errorf("%s =\n%s\nwant it to end with\n%s", tt.file, files[tt.file], tt.want)
		}
	}
	rendered := record(manifest["rules"])
	for _, r := range rules {
		want := estimatedTokens(personaBullet(r))
		if got, _ := integer(record(rendered[textField(r["id"])])["estimated_tokens"]); got != want {
			t.Errorf("rule %s estimated %d tokens, want %d", r["directive"], got, want)
		}
	}
	if estimatedTokens(personaBullet(core)) <= estimatedTokens("- Start boolean method names with has.\n") {
		t.Error("the token estimate leaves the example out")
	}
}

// coreFiller is pinned personal rules whose bullets take about tokens of
// the core budget.
func coreFiller(t *testing.T, tokens int) []rule {
	t.Helper()
	rules := []rule{}
	for i := 0; estimatedTokens(personaMarkdown(rules)) < tokens; i++ {
		r := personalRule(t, "Keep rule number "+strings.Repeat("x", 40)+string(rune('a'+i%26))+string(rune('a'+i/26))+" short.", "ruby")
		r["pinned_at"] = "2026-08-19T12:00:00Z"
		rules = append(rules, r)
	}
	return rules
}

func TestCoreBudgetCountsTheExample(t *testing.T) {
	long := RuleExample{Prefer: strings.Repeat("p", MaxExampleRunes), Avoid: strings.Repeat("a", MaxExampleRunes)}
	t.Run("pin", func(t *testing.T) {
		s := testStore(t)
		filler := coreFiller(t, coreBudgetTokens-60)
		target := withExample(candidateRule("Start boolean method names with has.", "global", "", "ruby"), long)
		seedRules(t, s, append(filler, target)...)
		_, err := s.PinRule(textField(target["id"]))
		if curationCode(err) != "core_budget_exceeded" || !strings.HasPrefix(err.Error(), "Pinning this rule would overflow core.md") {
			t.Fatalf("pin = %v", err)
		}
		if _, err := s.EditRule(textField(target["id"]), RuleEdit{Example: &RuleExample{}}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.PinRule(textField(target["id"])); err != nil {
			t.Fatalf("pin without the example = %v", err)
		}
	})
	t.Run("edit of a core rule", func(t *testing.T) {
		s := testStore(t)
		filler := coreFiller(t, coreBudgetTokens-60)
		seedRules(t, s, filler...)
		_, err := s.EditRule(textField(filler[0]["id"]), RuleEdit{Example: &long})
		if curationCode(err) != "core_budget_exceeded" || !strings.HasPrefix(err.Error(), "This example would overflow core.md") {
			t.Fatalf("edit = %v", err)
		}
		if got := ruleExampleOf(currentRule(t, s, textField(filler[0]["id"]))); got != nil {
			t.Fatalf("a refused edit stored %+v", got)
		}
	})
}

func TestAuditAcceptsExamples(t *testing.T) {
	s := testStore(t)
	captureRule(t, s, "Start boolean method names with has.", "ruby")
	if _, err := s.EditRule(ruleIDFor(t, s, "boolean method"), RuleEdit{Example: &goodExample}); err != nil {
		t.Fatal(err)
	}
	if result := s.audit(false); result.Status != "success" {
		t.Fatalf("audit = %+v", result)
	}
}

func TestMaintenanceKeepsTheExample(t *testing.T) {
	proposed := func(r rule, directive string, example any, supersedes ...string) map[string]any {
		fields := map[string]any{"id": r["id"], "directive": directive, "scope": r["scope"], "surfaces": r["surfaces"], "load_tier": nil, "origin": r["origin"], "source_pack": nil, "source_ref": nil, "supersedes": append([]string{}, supersedes...), "conflicts_with": []string{}}
		if example != nil {
			fields["example"] = example
		}
		return fields
	}
	action := func(kind, reason string, id any, targets []string, rewritten map[string]any) map[string]any {
		return map[string]any{"type": kind, "reason_code": reason, "observation_ids": []string{}, "rule_id": id, "target_rule_ids": targets, "source_ref": nil, "proposed_rule": rewritten}
	}
	actions := []struct {
		name   string
		action func(kept, other rule, example any) map[string]any
	}{
		{"refine", func(kept, _ rule, example any) map[string]any {
			return action("refine_rule", "too_vague", kept["id"], []string{textField(kept["id"])}, proposed(kept, "Start boolean method names with has.", example))
		}},
		{"merge", func(kept, other rule, example any) map[string]any {
			return action("merge_rules", "duplicate", kept["id"], []string{textField(kept["id"]), textField(other["id"])}, proposed(kept, "Start boolean method names with has.", example, textField(other["id"])))
		}},
	}
	// A model shown each rule's example may copy it, or another, into the
	// rule it proposes; maintenance ignores it and keeps the stored one.
	examples := []struct {
		name    string
		example any
	}{
		{"without an example", nil},
		{"echoing the example", map[string]any{"prefer": goodExample.Prefer, "avoid": goodExample.Avoid}},
		{"with another example", map[string]any{"prefer": "def empty?", "avoid": "def check_empty"}},
		{"removing the example", map[string]any{}},
		{"with an example that is no example", "has_x?"},
	}
	for _, a := range actions {
		for _, e := range examples {
			t.Run(a.name+" "+e.name, func(t *testing.T) {
				s := testStore(t)
				kept := withExample(candidateRule("Start boolean method names with has.", "global", "", "ruby"), goodExample)
				other := candidateRule("Name predicates with has.", "global", "", "ruby")
				seedRules(t, s, kept, other)
				batch, _, err := s.buildMaintenanceBatch(false)
				if err != nil {
					t.Fatal(err)
				}
				validated, err := validateProposal(singleActionProposal(t, batch, a.action(kept, other, e.example)), batch)
				if err != nil {
					t.Fatal(err)
				}
				applied, err := applyProposal(validated, batch)
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range applied.rules.rules {
					if r["id"] == kept["id"] {
						if got := ruleExampleOf(r); got == nil || *got != goodExample {
							t.Fatalf("example = %+v", got)
						}
						return
					}
				}
				t.Fatal("the kept rule is gone")
			})
		}
	}
}

func TestMaintenanceProposalRefusesOtherUnknownRuleFields(t *testing.T) {
	s := testStore(t)
	kept := candidateRule("Start boolean method names with has.", "global", "", "ruby")
	seedRules(t, s, kept)
	batch, _, err := s.buildMaintenanceBatch(false)
	if err != nil {
		t.Fatal(err)
	}
	rewritten := map[string]any{"id": kept["id"], "directive": "Start boolean method names with has.", "scope": kept["scope"], "surfaces": kept["surfaces"], "load_tier": nil, "origin": kept["origin"], "source_pack": nil, "source_ref": nil, "supersedes": []string{}, "conflicts_with": []string{}, "pinned_at": "2026-08-19T12:00:00Z"}
	refine := map[string]any{"type": "refine_rule", "reason_code": "too_vague", "observation_ids": []string{}, "rule_id": kept["id"], "target_rule_ids": []string{textField(kept["id"])}, "source_ref": nil, "proposed_rule": rewritten}
	if _, err := validateProposal(singleActionProposal(t, batch, refine), batch); err == nil || !strings.Contains(err.Error(), "pinned_at") {
		t.Fatalf("validate = %v, want the unknown field refused", err)
	}
}
