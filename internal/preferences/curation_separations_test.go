package preferences

import (
	"os"
	"slices"
	"sort"
	"testing"
)

func TestSeparateRules(t *testing.T) {
	s := testStore(t)
	ids := []string{}
	for _, directive := range []string{"Prefer early returns.", "Return early from handlers.", "Use guard clauses."} {
		captureRule(t, s, directive, "ruby")
		ids = append(ids, ruleIDFor(t, s, directive))
	}
	before, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.SeparateRules([]string{ids[2], ids[0], ids[1]})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "success" || result.Action != "separated" || result.GenerationID != "" {
		t.Fatalf("result = %+v", result)
	}
	sort.Strings(ids)
	want := [][2]string{{ids[0], ids[1]}, {ids[0], ids[2]}, {ids[1], ids[2]}}
	if got := s.separatedPairs(); !slices.Equal(got, want) {
		t.Fatalf("pairs = %v, want %v", got, want)
	}
	if _, err := s.SeparateRules([]string{ids[1], ids[0]}); err != nil {
		t.Fatal(err)
	}
	if got := s.separatedPairs(); !slices.Equal(got, want) {
		t.Fatalf("pairs after repeating a separation = %v, want %v", got, want)
	}
	after, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	if after.ID != before.ID {
		t.Fatalf("separating committed generation %s", after.ID)
	}
	events, err := s.Activity(10)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(events, func(e ActivityEvent) bool { return e.Kind == activityCurated && e.Detail == "separated" }) {
		t.Fatalf("activity = %+v", events)
	}
	if audit := s.audit(false); audit.Status != "success" {
		t.Fatalf("audit = %+v", audit)
	}
	for _, tc := range []struct {
		name, code string
		ids        []string
	}{
		{"one rule", "needs_two_rules", []string{ids[0]}},
		{"the same rule twice", "needs_two_rules", []string{ids[0], ids[0]}},
		{"unknown rule", "unknown_rule", []string{ids[0], "missing"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.SeparateRules(tc.ids); curationCode(err) != tc.code {
				t.Fatalf("error = %v, want %s", err, tc.code)
			}
		})
	}
	t.Run("empty store", func(t *testing.T) {
		if _, err := testStore(t).SeparateRules(ids[:2]); curationCode(err) != "no_rules" {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestSeparatedPairsIgnoresAMissingOrInvalidFile(t *testing.T) {
	for _, tc := range []struct{ name, content string }{
		{"missing", ""},
		{"not JSON", "{"},
		{"unknown schema", `{"schema_version":2,"pairs":[["a","b"]]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			if tc.content != "" {
				if err := ensureDirectory(s.dataPath()); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(s.dataPath("yard-separations.json"), []byte(tc.content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if got := s.separatedPairs(); got == nil || len(got) != 0 {
				t.Fatalf("pairs = %#v", got)
			}
		})
	}
}
