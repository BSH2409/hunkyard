package preferences

import (
	"slices"
	"strings"
	"testing"
)

func maintenanceAction(kind, reason string, id any, targets []string, proposed map[string]any) map[string]any {
	return map[string]any{"type": kind, "reason_code": reason, "observation_ids": []string{}, "rule_id": id, "target_rule_ids": targets, "proposed_rule": proposed}
}

func acceptedRule(directive string) rule {
	r := candidateRule(directive, "global", "", "devops")
	r["accepted_at"] = r["updated_at"]
	return r
}

func TestGuardsKeepBlockingAfterMaintenance(t *testing.T) {
	commitsAPlan := func(t *testing.T, s *Store) bool {
		t.Helper()
		repo := guardRepo(t)
		stage(t, repo, "release-plan.md")
		response := hookResponse(t, s, "PreToolUse", map[string]any{"session_id": "s1", "cwd": repo, "tool_name": "Bash", "tool_input": map[string]any{"command": "git commit -m plan"}})
		return record(response["hookSpecificOutput"])["permissionDecision"] == "deny"
	}
	setup := func(t *testing.T) (s *Store, guarded, other string, batch maintenanceBatch) {
		t.Helper()
		s = testStore(t)
		first := acceptedRule("Do not commit plan files.")
		second := acceptedRule("Never commit planning documents.")
		seedRules(t, s, first, second)
		guarded, other = textField(first["id"]), textField(second["id"])
		if _, err := s.addGuard("staged_paths", guarded, []string{"*-plan.md"}, nil, nil); err != nil {
			t.Fatal(err)
		}
		if !commitsAPlan(t, s) {
			t.Fatal("the guard does not block before maintenance")
		}
		batch, _, err := s.buildMaintenanceBatch(false)
		if err != nil {
			t.Fatal(err)
		}
		return s, guarded, other, batch
	}

	t.Run("merged into another rule", func(t *testing.T) {
		s, guarded, other, batch := setup(t)
		kept := storedRule(t, s, "Never commit planning documents.")
		proposed := map[string]any{"id": other, "directive": kept["directive"], "scope": kept["scope"], "surfaces": kept["surfaces"], "origin": kept["origin"], "supersedes": []string{guarded}, "conflicts_with": []string{}}
		result, err := s.maintain("force", singleActionProposal(t, batch, maintenanceAction("merge_rules", "duplicate", other, []string{guarded, other}, proposed)))
		if err != nil || result["status"] != "success" {
			t.Fatalf("maintenance = %v, %v", result, err)
		}
		if s.loadGuards()[0].RuleID != other || !commitsAPlan(t, s) {
			t.Fatalf("the guard stopped blocking: %+v", s.loadGuards())
		}
	})
	for _, refused := range []struct {
		name   string
		action func(guarded, other string) map[string]any
	}{
		{"quarantined", func(guarded, other string) map[string]any {
			return maintenanceAction("quarantine_conflict", "conflict_detected", nil, []string{guarded, other}, nil)
		}},
		{"superseded", func(guarded, other string) map[string]any {
			return maintenanceAction("supersede_rule", "explicit_supersession", other, []string{guarded}, nil)
		}},
	} {
		t.Run(refused.name, func(t *testing.T) {
			s, guarded, other, batch := setup(t)
			if !slices.Equal(stringValues(batch.document()["guarded_rules"]), []string{guarded}) {
				t.Fatalf("the batch does not name the guarded rule: %v", batch.document()["guarded_rules"])
			}
			_, err := s.maintain("force", singleActionProposal(t, batch, refused.action(guarded, other)))
			if err == nil || !strings.Contains(err.Error(), "carries a guard") {
				t.Fatalf("maintenance = %v, want a refusal", err)
			}
		})
	}
}

func TestAGuardWithoutAnActiveRuleIsReported(t *testing.T) {
	reported := func(s *Store) (doctor string, test any) {
		for _, check := range s.doctor() {
			if check.Name == "guards" {
				doctor = check.Detail
			}
		}
		return doctor, s.testGuards()[0]["status"]
	}
	s := testStore(t)
	first, second := acceptedRule("Do not commit plan files."), acceptedRule("Commit plan files.")
	seedRules(t, s, first, second)
	added, err := s.addGuard("staged_paths", textField(first["id"]), []string{"*-plan.md"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if doctor, test := reported(s); doctor != "" || test != "pass" {
		t.Fatalf("a working guard is reported: %q, %v", doctor, test)
	}
	first["superseded_by"] = second["id"]
	second["supersedes"] = []string{textField(first["id"])}
	seedRules(t, s, first, second)
	if doctor, test := reported(s); !strings.Contains(doctor, added.ID) || test != "fail" {
		t.Fatalf("a guard that is off is not reported: %q, %v", doctor, test)
	}
}
