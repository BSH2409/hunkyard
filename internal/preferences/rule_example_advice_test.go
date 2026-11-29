package preferences

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseAdviceExample(t *testing.T) {
	inventory, suggestions := adviceInventory()
	stored := RuleExample{Prefer: "git add src", Avoid: "git add -A"}
	inventory.Rules[2].Example = &stored // rule_tests_milo
	valid := map[string]any{"prefer": " git  add lib ", "avoid": "git add ."}
	invalid := map[string]any{"prefer": "git add lib"}
	tests := []struct {
		name, kind string
		decision   map[string]any
		want       Advice
	}{
		{name: "merge with an example", kind: "duplicate",
			decision: map[string]any{"action": "merge", "rule_id": "rule_tests_milo", "example": valid},
			want:     Advice{Action: "merge", RuleID: "rule_tests_milo", Example: &RuleExample{Prefer: "git add lib", Avoid: "git add ."}}},
		{name: "merge with an invalid example keeps the rest", kind: "duplicate",
			decision: map[string]any{"action": "merge", "rule_id": "rule_tests_milo", "directive": "Keep test files out of commits.", "example": invalid},
			want:     Advice{Action: "merge", RuleID: "rule_tests_milo", Directive: "Keep test files out of commits.", ExampleDropped: "example dropped: the avoid side of the example is empty: an example needs both sides."}},
		{name: "merge without an example", kind: "duplicate",
			decision: map[string]any{"action": "merge", "rule_id": "rule_tests_milo"},
			want:     Advice{Action: "merge", RuleID: "rule_tests_milo"}},
		{name: "merge that removes the kept rule's example", kind: "duplicate",
			decision: map[string]any{"action": "merge", "rule_id": "rule_tests_milo", "example": map[string]any{}},
			want:     Advice{Action: "merge", RuleID: "rule_tests_milo", Example: &RuleExample{}}},
		{name: "merge that removes an example the kept rule lacks", kind: "duplicate",
			decision: map[string]any{"action": "merge", "rule_id": "rule_tests_orion", "example": map[string]any{}},
			want:     Advice{Action: "merge", RuleID: "rule_tests_orion"}},
		{name: "merge that repeats the kept rule's example", kind: "duplicate",
			decision: map[string]any{"action": "merge", "rule_id": "rule_tests_milo", "example": map[string]any{"prefer": "git add src", "avoid": "git add -A"}},
			want:     Advice{Action: "merge", RuleID: "rule_tests_milo"}},
		{name: "create with an example", kind: "observation",
			decision: map[string]any{"action": "create", "directive": "Use tabs in Ruby files.", "scope_kind": "global", "surfaces": []string{"ruby"}, "example": map[string]any{"prefer": "\tdef x", "avoid": "  def x"}},
			want:     Advice{Action: "create", Directive: "Use tabs in Ruby files.", ScopeKind: "global", Surfaces: []string{"ruby"}, Example: &RuleExample{Prefer: "def x", Avoid: "def x"}}},
		{name: "create with an empty example has none", kind: "observation",
			decision: map[string]any{"action": "create", "directive": "Use tabs in Ruby files.", "scope_kind": "global", "surfaces": []string{"ruby"}, "example": map[string]any{}},
			want:     Advice{Action: "create", Directive: "Use tabs in Ruby files.", ScopeKind: "global", Surfaces: []string{"ruby"}}},
		{name: "create with a private example keeps the rule", kind: "observation",
			decision: map[string]any{"action": "create", "directive": "Use tabs in Ruby files.", "scope_kind": "global", "surfaces": []string{"ruby"}, "example": map[string]any{"prefer": "mail ops@example.com", "avoid": "x"}},
			want:     Advice{Action: "create", Directive: "Use tabs in Ruby files.", ScopeKind: "global", Surfaces: []string{"ruby"}, ExampleDropped: "example dropped: the prefer side of the example has private details such as a secret, a URL or an email address."}},
		{name: "an action without an example drops it", kind: "duplicate",
			decision: map[string]any{"action": "separate", "example": valid, "example_dropped": "forged"},
			want:     Advice{Action: "separate"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			advice, err := parseAdvice(decisionText(t, tt.decision), inventory, suggestions[tt.kind])
			if err != nil {
				t.Fatal(err)
			}
			tt.want.SuggestionKey = suggestions[tt.kind].Key
			if !reflect.DeepEqual(advice, tt.want) {
				t.Fatalf("advice = %+v (example %+v)\nwant     %+v (example %+v)", advice, advice.Example, tt.want, tt.want.Example)
			}
		})
	}
}

func TestParsePolishExample(t *testing.T) {
	rules := numberedRules("g", "", 3)
	rules[0].Example = &RuleExample{Prefer: "has_x?", Avoid: "x?"}
	batch := PolishBatch{rules}
	newExample := map[string]any{"prefer": "can_x?", "avoid": "x_allowed?"}
	tests := []struct {
		name        string
		proposal    map[string]any
		want        []Advice
		wantDropped int
	}{
		{name: "reword with an example",
			proposal: map[string]any{"action": "reword", "rule_id": "g2", "directive": "Say it briefly.", "example": newExample},
			want:     []Advice{{Action: "reword", RuleID: "g2", Directive: "Say it briefly.", Example: &RuleExample{Prefer: "can_x?", Avoid: "x_allowed?"}}}},
		{name: "reword with an invalid example keeps the wording",
			proposal: map[string]any{"action": "reword", "rule_id": "g2", "directive": "Say it briefly.", "example": map[string]any{"prefer": "a\nb", "avoid": "c"}},
			want:     []Advice{{Action: "reword", RuleID: "g2", Directive: "Say it briefly.", ExampleDropped: "example dropped: the prefer side of the example must be one line."}}},
		{name: "reword without an example keeps the rule's",
			proposal: map[string]any{"action": "reword", "rule_id": "g1", "directive": "Say it briefly."},
			want:     []Advice{{Action: "reword", RuleID: "g1", Directive: "Say it briefly."}}},
		{name: "example by itself",
			proposal: map[string]any{"action": "example", "rule_id": "g2", "directive": "ignored", "example": newExample},
			want:     []Advice{{Action: "example", RuleID: "g2", Example: &RuleExample{Prefer: "can_x?", Avoid: "x_allowed?"}}}},
		{name: "a reword that keeps the wording is an example",
			proposal: map[string]any{"action": "reword", "rule_id": "g1", "directive": "Directive of g1.", "example": newExample},
			want:     []Advice{{Action: "example", RuleID: "g1", Example: &RuleExample{Prefer: "can_x?", Avoid: "x_allowed?"}}}},
		{name: "removing an example",
			proposal: map[string]any{"action": "example", "rule_id": "g1", "example": map[string]any{}},
			want:     []Advice{{Action: "example", RuleID: "g1", Example: &RuleExample{}}}},
		{name: "merge with an example",
			proposal: map[string]any{"action": "merge", "rule_id": "g2", "merged_ids": []string{"g3"}, "example": newExample},
			want:     []Advice{{Action: "merge", RuleID: "g2", MergedIDs: []string{"g3"}, Example: &RuleExample{Prefer: "can_x?", Avoid: "x_allowed?"}}}},
		{name: "an invalid example by itself", proposal: map[string]any{"action": "example", "rule_id": "g2", "example": map[string]any{"prefer": strings.Repeat("x", 161), "avoid": "y"}}, wantDropped: 1},
		{name: "an example with no example", proposal: map[string]any{"action": "example", "rule_id": "g2"}, wantDropped: 1},
		{name: "removing an example the rule lacks", proposal: map[string]any{"action": "example", "rule_id": "g2", "example": map[string]any{}}, wantDropped: 1},
		{name: "the rule's own example", proposal: map[string]any{"action": "example", "rule_id": "g1", "example": map[string]any{"prefer": "has_x?", "avoid": "x?"}}, wantDropped: 1},
		{name: "an example naming rules to merge", proposal: map[string]any{"action": "example", "rule_id": "g1", "merged_ids": []string{"g2"}, "example": newExample}, wantDropped: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, dropped, err := parsePolish(polishText(t, tt.proposal), batch)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) || dropped != tt.wantDropped {
				t.Fatalf("proposals = %+v, dropped %d; want %+v, dropped %d", got, dropped, tt.want, tt.wantDropped)
			}
		})
	}
}

func TestPromptsShowExamplesAndWhenToGiveOne(t *testing.T) {
	inventory, suggestions := adviceInventory()
	inventory.Rules[2].Example = &RuleExample{Prefer: "git add src", Avoid: "git add -A"}
	withExample, without := inventory.Rules[2], inventory.Rules[3]
	prompts := map[string]string{
		"auto resolve": advicePrompt(inventory, suggestions["duplicate"]),
		"polish":       polishPrompt(PolishBatch{[]InventoryRule{withExample, without}}),
	}
	for name, prompt := range prompts {
		for _, want := range []string{
			exampleGuidance,
			"Propose one only when the pattern is easier to show than to say",
			"ID: rule_tests_milo\nDirective: Keep test files out of commits.\n",
			"Example prefer: git add src\nExample avoid: git add -A\n",
			"Example: none\n",
			"`example`",
		} {
			if !strings.Contains(prompt, want) {
				t.Errorf("the %s prompt lacks %q", name, want)
			}
		}
		if strings.Contains(prompt, "do not store") || strings.Contains(prompt, "not stored") || strings.Contains(prompt, "write directives only") {
			t.Errorf("the %s prompt still says examples are not stored", name)
		}
	}
	for _, want := range []string{"`{}` removes the kept rule's example", "optionally an `example`"} {
		if !strings.Contains(prompts["auto resolve"]+advicePrompt(inventory, suggestions["observation"]), want) {
			t.Errorf("the auto resolve prompts lack %q", want)
		}
	}
	if !strings.Contains(prompts["polish"], "`merge`, `reword`, or `example`") {
		t.Error("the polish prompt does not offer the example action")
	}
	if !(Advice{Action: "example"}).NeedsConfirmation() {
		t.Error("an example proposal applies without the developer")
	}
}
