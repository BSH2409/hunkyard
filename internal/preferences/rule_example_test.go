package preferences

import (
	"encoding/json"
	"strings"
	"testing"
)

var goodExample = RuleExample{Prefer: "has_billing_enabled?", Avoid: "billing_enabled?"}

func withExample(r rule, e RuleExample) rule {
	r["example"] = map[string]any{"prefer": e.Prefer, "avoid": e.Avoid}
	return r
}

func TestCheckExample(t *testing.T) {
	long := strings.Repeat("x", MaxExampleRunes+1)
	tests := []struct {
		name    string
		example RuleExample
		want    RuleExample
		problem string
	}{
		{"valid", goodExample, goodExample, ""},
		{"spaces are collapsed", RuleExample{Prefer: "  a  =  b ", Avoid: "a=b"}, RuleExample{Prefer: "a = b", Avoid: "a=b"}, ""},
		{"exactly the limit", RuleExample{Prefer: long[1:], Avoid: "é"}, RuleExample{Prefer: long[1:], Avoid: "é"}, ""},
		{"no prefer side", RuleExample{Avoid: "x"}, RuleExample{}, "The prefer side of the example is empty: an example needs both sides."},
		{"blank avoid side", RuleExample{Prefer: "x", Avoid: "  "}, RuleExample{}, "The avoid side of the example is empty: an example needs both sides."},
		{"two lines", RuleExample{Prefer: "a\nb", Avoid: "c"}, RuleExample{}, "The prefer side of the example must be one line."},
		{"too long", RuleExample{Prefer: "a", Avoid: long}, RuleExample{}, "The avoid side of the example is 161 characters; the most is 160."},
		{"a secret", RuleExample{Prefer: "password=hunter2xyz", Avoid: "b"}, RuleExample{}, "The prefer side of the example has private details such as a secret, a URL or an email address."},
		{"an email address", RuleExample{Prefer: "a", Avoid: "mail dev@example.com"}, RuleExample{}, "The avoid side of the example has private details such as a secret, a URL or an email address."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := checkExample(tt.example, "rule_x")
			if tt.problem == "" {
				if err != nil || got != tt.want {
					t.Fatalf("checkExample = %+v, %v; want %+v", got, err, tt.want)
				}
				return
			}
			if err == nil || err.Error() != tt.problem || curationCode(err) != "invalid_example" {
				t.Fatalf("error = %v (%s), want %q", err, curationCode(err), tt.problem)
			}
		})
	}
}

func TestRuleSchemaExample(t *testing.T) {
	tests := []struct {
		name  string
		value any
		ok    bool
	}{
		{"valid", map[string]any{"prefer": "has_x?", "avoid": "x?"}, true},
		{"not a hash", "prefer this", false},
		{"missing avoid", map[string]any{"prefer": "has_x?"}, false},
		{"extra field", map[string]any{"prefer": "a", "avoid": "b", "note": "c"}, false},
		{"not text", map[string]any{"prefer": 1, "avoid": "b"}, false},
		{"empty side", map[string]any{"prefer": "", "avoid": "b"}, false},
		{"two lines", map[string]any{"prefer": "a\nb", "avoid": "b"}, false},
		{"not normalized", map[string]any{"prefer": " a", "avoid": "b"}, false},
		{"too long", map[string]any{"prefer": strings.Repeat("a", 161), "avoid": "b"}, false},
		{"unsanitized", map[string]any{"prefer": "see https://example.com/x", "avoid": "b"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := ruleFixture("repository")
			r["example"] = tt.value
			if err := validateRule(r); (err == nil) != tt.ok {
				t.Fatalf("validateRule = %v, want ok %v", err, tt.ok)
			}
		})
	}
}

func TestStoreRoundTripsAnExample(t *testing.T) {
	s := testStore(t)
	with := withExample(candidateRule("Start boolean method names with has.", "global", "", "ruby"), goodExample)
	without := candidateRule("Prefer early returns.", "global", "", "ruby")
	seedRules(t, s, with, without)
	reopened, err := Open(s.config)
	if err != nil {
		t.Fatal(err)
	}
	if got := ruleExampleOf(currentRule(t, reopened, textField(with["id"]))); got == nil || *got != goodExample {
		t.Fatalf("stored example = %+v", got)
	}
	plain := currentRule(t, reopened, textField(without["id"]))
	if _, ok := plain["example"]; ok {
		t.Fatalf("a rule without an example gained one: %v", plain)
	}
	if !sameValue(plain, without) {
		t.Fatalf("a rule without an example changed:\n%v\n%v", plain, without)
	}
}

func TestEditRuleExample(t *testing.T) {
	replacement := RuleExample{Prefer: "can_publish?", Avoid: "publishable?"}
	tests := []struct {
		name      string
		stored    *RuleExample
		edit      RuleEdit
		want      *RuleExample
		directive string
		code      string
	}{
		{name: "set", edit: RuleEdit{Example: &goodExample}, want: &goodExample},
		{name: "set normalizes", edit: RuleEdit{Example: &RuleExample{Prefer: " has_billing_enabled? ", Avoid: "billing_enabled?"}}, want: &goodExample},
		{name: "replace", stored: &goodExample, edit: RuleEdit{Example: &replacement}, want: &replacement},
		{name: "remove", stored: &goodExample, edit: RuleEdit{Example: &RuleExample{}}},
		{name: "unchanged by a reword", stored: &goodExample, edit: RuleEdit{Directive: "Start boolean method names with can or has."}, want: &goodExample, directive: "Start boolean method names with can or has."},
		{name: "the same example", stored: &goodExample, edit: RuleEdit{Example: &goodExample}, want: &goodExample, code: "nothing_to_change"},
		{name: "remove when there is none", edit: RuleEdit{Example: &RuleExample{}}, code: "nothing_to_change"},
		{name: "invalid", stored: &goodExample, edit: RuleEdit{Example: &RuleExample{Prefer: "only one side"}}, want: &goodExample, code: "invalid_example"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := testStore(t)
			seeded := personalRule(t, "Start boolean method names with has.", "ruby")
			if tt.stored != nil {
				seeded = withExample(seeded, *tt.stored)
			}
			seedRules(t, s, seeded)
			id := textField(seeded["id"])
			before := currentRule(t, s, id)
			_, err := s.EditRule(id, tt.edit)
			if curationCode(err) != tt.code || tt.code == "" && err != nil {
				t.Fatalf("EditRule error = %v, want code %q", err, tt.code)
			}
			after := currentRule(t, s, id)
			if got := ruleExampleOf(after); (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
				t.Fatalf("example = %+v, want %+v", got, tt.want)
			}
			if !sameValue(after["evidence"], before["evidence"]) || !sameValue(after["examples"], before["examples"]) {
				t.Fatalf("evidence changed: %v -> %v", before["evidence"], after["evidence"])
			}
			if tt.directive != "" && after["directive"] != tt.directive {
				t.Fatalf("directive = %v", after["directive"])
			}
		})
	}
	t.Run("imported rules stay read-only", func(t *testing.T) {
		s := testStore(t)
		imported := teamRule(t, "Return early from handlers.", "api")
		seedRules(t, s, imported)
		if _, err := s.EditRule(textField(imported["id"]), RuleEdit{Example: &goodExample}); curationCode(err) != "imported_rule" {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestMergeRulesExample(t *testing.T) {
	merged := RuleExample{Prefer: "can_x?", Avoid: "x?"}
	tests := []struct {
		name             string
		retained, folded *RuleExample
		change           *RuleExample
		want             *RuleExample
		code             string
	}{
		{name: "keeps the retained rule's", retained: &goodExample, folded: &merged, want: &goodExample},
		{name: "does not take the merged rule's", folded: &merged},
		{name: "replaces it", retained: &goodExample, change: &merged, want: &merged},
		{name: "gives one", change: &merged, want: &merged},
		{name: "removes it", retained: &goodExample, change: &RuleExample{}},
		{name: "refuses an invalid one", retained: &goodExample, change: &RuleExample{Prefer: "a", Avoid: "b\nc"}, want: &goodExample, code: "invalid_example"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := testStore(t)
			kept := personalRule(t, "Start boolean method names with has.", "ruby")
			other := personalRule(t, "Name predicates with has.", "ruby")
			if tt.retained != nil {
				kept = withExample(kept, *tt.retained)
			}
			if tt.folded != nil {
				other = withExample(other, *tt.folded)
			}
			seedRules(t, s, kept, other)
			_, err := s.MergeRules(RuleMerge{RetainedID: textField(kept["id"]), MergedIDs: []string{textField(other["id"])}, Example: tt.change})
			if curationCode(err) != tt.code || tt.code == "" && err != nil {
				t.Fatalf("MergeRules error = %v, want code %q", err, tt.code)
			}
			if got := ruleExampleOf(currentRule(t, s, textField(kept["id"]))); (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
				t.Fatalf("example = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCreateRuleFromObservationExample(t *testing.T) {
	tests := []struct {
		name    string
		example *RuleExample
		want    *RuleExample
		code    string
	}{
		{name: "with one", example: &goodExample, want: &goodExample},
		{name: "without one"},
		{name: "an empty one is none", example: &RuleExample{}},
		{name: "an invalid one", example: &RuleExample{Prefer: strings.Repeat("a", 200), Avoid: "b"}, code: "invalid_example"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := testStore(t)
			captured, err := s.Capture(captureInput())
			if err != nil {
				t.Fatal(err)
			}
			result, err := s.CreateRuleFromObservation(ObservationRule{ObservationID: captured.ID, Directive: "Use early returns in Ruby.", ScopeKind: "global", Surfaces: []string{"ruby"}, Example: tt.example})
			if curationCode(err) != tt.code || tt.code == "" && err != nil {
				t.Fatalf("error = %v, want code %q", err, tt.code)
			}
			if tt.code != "" {
				return
			}
			if got := ruleExampleOf(currentRule(t, s, result.RuleID)); (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
				t.Fatalf("example = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestInventoryCarriesTheExample(t *testing.T) {
	s := testStore(t)
	with := withExample(personalRule(t, "Start boolean method names with has.", "ruby"), goodExample)
	without := personalRule(t, "Prefer early returns.", "ruby")
	seedRules(t, s, with, without)
	inventory, err := s.Inventory("")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Rules []map[string]any `json:"rules"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, r := range decoded.Rules {
		example, has := r["example"]
		if _, derived := r["examples"]; !derived {
			t.Fatalf("rule %v lost the derived examples", r["id"])
		}
		switch r["id"] {
		case with["id"]:
			if !sameValue(example, map[string]any{"prefer": goodExample.Prefer, "avoid": goodExample.Avoid}) {
				t.Fatalf("example = %v", example)
			}
		case without["id"]:
			if has {
				t.Fatalf("a rule without an example lists %v", example)
			}
		}
	}
}
