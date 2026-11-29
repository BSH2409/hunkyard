package preferences

import (
	"reflect"
	"slices"
	"testing"
)

// pendingObservationStore has one rule and one unprocessed observation.
func pendingObservationStore(t *testing.T) (*Store, string) {
	t.Helper()
	s := testStore(t)
	seedRules(t, s, candidateRule("Prefer early returns.", "global", "", "ruby"))
	captured, err := s.Capture(captureInput())
	if err != nil || captured.ID == "" {
		t.Fatalf("capture: %+v %v", captured, err)
	}
	return s, captured.ID
}

func processed(t *testing.T, s *Store, id string) bool {
	t.Helper()
	current, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	return slices.Contains(current.ProcessedIDs, id)
}

func TestIgnoreObservation(t *testing.T) {
	s, id := pendingObservationStore(t)
	before, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.IgnoreObservation(id)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "success" || result.Action != "ignored" || result.RuleID != "" || result.GenerationID == "" {
		t.Fatalf("result = %+v", result)
	}
	if !processed(t, s, id) {
		t.Fatal("ignored observation is not processed")
	}
	batch, _, err := s.buildMaintenanceBatch(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.observations) != 0 {
		t.Fatalf("maintenance batch still has %v", batch.observations)
	}
	after, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after.Rules.rules, before.Rules.rules) {
		t.Fatalf("rules changed: %v", after.Rules.rules)
	}
	if audit := s.audit(false); audit.Status != "success" {
		t.Fatalf("audit = %+v", audit)
	}
	for _, unknown := range []string{id, "missing"} {
		if _, err := s.IgnoreObservation(unknown); curationCode(err) != "unknown_observation" {
			t.Fatalf("ignoring %s: %v", unknown, err)
		}
	}
}

func TestObservationCurationOnFreshStore(t *testing.T) {
	freshObservation := func(t *testing.T) (*Store, string) {
		t.Helper()
		s := testStore(t)
		captured, err := s.Capture(captureInput())
		if err != nil {
			t.Fatal(err)
		}
		if current, err := s.loadCurrent(); err != nil || current != nil {
			t.Fatalf("a generation exists before curation: %v %v", current, err)
		}
		return s, captured.ID
	}
	t.Run("create", func(t *testing.T) {
		s, id := freshObservation(t)
		result, err := s.CreateRuleFromObservation(ObservationRule{ObservationID: id, Directive: "Use early returns in Ruby.", ScopeKind: "global", Surfaces: []string{"ruby"}})
		if err != nil {
			t.Fatal(err)
		}
		created := currentRule(t, s, result.RuleID)
		observations, err := mapArray(created["observations"])
		if err != nil {
			t.Fatal(err)
		}
		if created["status"] != "active" || len(observations) != 1 || observations[0]["id"] != id {
			t.Fatalf("created rule = %v", created)
		}
		if !processed(t, s, id) {
			t.Fatal("observation is not processed")
		}
		if audit := s.audit(false); audit.Status != "success" {
			t.Fatalf("audit = %+v", audit)
		}
	})
	t.Run("ignore", func(t *testing.T) {
		s, id := freshObservation(t)
		if _, err := s.IgnoreObservation(id); err != nil {
			t.Fatal(err)
		}
		current, err := s.loadCurrent()
		if err != nil {
			t.Fatal(err)
		}
		if len(current.Rules.rules) != 0 || !slices.Contains(current.ProcessedIDs, id) {
			t.Fatalf("generation rules = %v, processed = %v", current.Rules.rules, current.ProcessedIDs)
		}
		if audit := s.audit(false); audit.Status != "success" {
			t.Fatalf("audit = %+v", audit)
		}
	})
}

func TestCreateRuleFromObservation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		input     ObservationRule
		wantScope map[string]any
	}{
		{"global", ObservationRule{Directive: "Use early returns in Ruby.", ScopeKind: "global", Surfaces: []string{"ruby"}}, map[string]any{"kind": "global", "repo_key": nil}},
		{"repository from the observation", ObservationRule{Directive: "Use early returns in Ruby.", ScopeKind: "repository", Surfaces: []string{"ruby"}}, map[string]any{"kind": "repository", "repo_key": "blogvault-a1b2c3d4e5f6"}},
		{"named repository", ObservationRule{Directive: "Use early returns in Ruby.", ScopeKind: "repository", RepoKey: "other-0123456789ab", Surfaces: []string{"ruby"}}, map[string]any{"kind": "repository", "repo_key": "other-0123456789ab"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, id := pendingObservationStore(t)
			tc.input.ObservationID = id
			result, err := s.CreateRuleFromObservation(tc.input)
			if err != nil {
				t.Fatal(err)
			}
			if result.Status != "success" || result.Action != "created" || result.RuleID == "" {
				t.Fatalf("result = %+v", result)
			}
			created := currentRule(t, s, result.RuleID)
			if created["status"] != "active" || created["directive"] != tc.input.Directive || !sameValue(created["scope"], tc.wantScope) {
				t.Fatalf("created rule = %v", created)
			}
			observations, err := mapArray(created["observations"])
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(observations, func(o map[string]any) bool { return o["id"] == id }) {
				t.Fatalf("observations = %v", observations)
			}
			if count, _ := integer(record(created["evidence"])["explicit_count"]); count != 1 {
				t.Fatalf("explicit_count = %d", count)
			}
			if !processed(t, s, id) {
				t.Fatal("observation is not processed")
			}
			if audit := s.audit(false); audit.Status != "success" {
				t.Fatalf("audit = %+v", audit)
			}
			if _, err := s.CreateRuleFromObservation(tc.input); curationCode(err) != "unknown_observation" {
				t.Fatalf("creating from a processed observation: %v", err)
			}
		})
	}
	for _, tc := range []struct {
		name, code string
		input      ObservationRule
	}{
		{"unknown surface", "invalid_surfaces", ObservationRule{Directive: "Use early returns.", ScopeKind: "global", Surfaces: []string{"cobol"}}},
		{"no surfaces", "invalid_surfaces", ObservationRule{Directive: "Use early returns.", ScopeKind: "global"}},
		{"empty directive", "invalid_directive", ObservationRule{Directive: " ", ScopeKind: "global", Surfaces: []string{"ruby"}}},
		{"unknown scope", "invalid_scope", ObservationRule{Directive: "Use early returns.", ScopeKind: "team", Surfaces: []string{"ruby"}}},
		{"unknown observation", "unknown_observation", ObservationRule{ObservationID: "missing", Directive: "Use early returns.", ScopeKind: "global", Surfaces: []string{"ruby"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, id := pendingObservationStore(t)
			if tc.input.ObservationID == "" {
				tc.input.ObservationID = id
			}
			if _, err := s.CreateRuleFromObservation(tc.input); curationCode(err) != tc.code {
				t.Fatalf("error = %v, want %s", err, tc.code)
			}
			if processed(t, s, id) {
				t.Fatal("a refused create processed the observation")
			}
		})
	}
}
