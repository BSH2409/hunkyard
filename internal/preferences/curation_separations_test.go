package preferences

import (
	"bytes"
	"errors"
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
	written, err := os.ReadFile(s.dataPath("yard-separations.json"))
	if err != nil {
		t.Fatal(err)
	}
	eventsBefore, err := s.readActivity()
	if err != nil {
		t.Fatal(err)
	}
	var refusal *CurationError
	if _, err := s.SeparateRules([]string{ids[1], ids[0]}); !errors.As(err, &refusal) || refusal.Code != "nothing_to_change" || refusal.Message != "These rules are already kept separate." {
		t.Fatalf("repeating a separation: %#v", err)
	}
	if rewritten, err := os.ReadFile(s.dataPath("yard-separations.json")); err != nil || !bytes.Equal(rewritten, written) {
		t.Fatalf("repeating a separation rewrote the file: %s %v", rewritten, err)
	}
	if eventsAfter, err := s.readActivity(); err != nil || len(eventsAfter) != len(eventsBefore) {
		t.Fatalf("repeating a separation recorded activity: %d events, had %d (%v)", len(eventsAfter), len(eventsBefore), err)
	}
	after, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	if after.ID != before.ID {
		t.Fatalf("separating committed generation %s", after.ID)
	}
	events, err := s.readActivity()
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
	t.Run("old and new pairs", func(t *testing.T) {
		s := testStore(t)
		ids := []string{}
		for _, directive := range []string{"Prefer early returns.", "Return early from handlers.", "Use guard clauses."} {
			captureRule(t, s, directive, "ruby")
			ids = append(ids, ruleIDFor(t, s, directive))
		}
		sort.Strings(ids)
		if _, err := s.SeparateRules(ids[:2]); err != nil {
			t.Fatal(err)
		}
		eventsBefore, err := s.readActivity()
		if err != nil {
			t.Fatal(err)
		}
		if result, err := s.SeparateRules(ids); err != nil || result.Action != "separated" {
			t.Fatalf("separating with one new rule: %+v %v", result, err)
		}
		if got, want := s.separatedPairs(), [][2]string{{ids[0], ids[1]}, {ids[0], ids[2]}, {ids[1], ids[2]}}; !slices.Equal(got, want) {
			t.Fatalf("pairs = %v, want %v", got, want)
		}
		if eventsAfter, err := s.readActivity(); err != nil || len(eventsAfter) != len(eventsBefore)+1 {
			t.Fatalf("%d events after, %d before (%v)", len(eventsAfter), len(eventsBefore), err)
		}
	})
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
