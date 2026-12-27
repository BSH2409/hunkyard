package yardtui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

func (f *fakeCurator) ProposeCheck(_ context.Context, ruleID string, _ func(preferences.AdviceEvent)) (preferences.Advice, error) {
	_, err := f.record("ProposeCheck", ruleID)
	return preferences.Advice{Action: "leave", RuleID: ruleID, Reason: "It needs judgement."}, err
}

func (f *fakeCurator) AddCheck(ruleID string, check preferences.CheckProposal) (string, error) {
	_, err := f.record("AddCheck", ruleID, " ", check.Name)
	return "g_1", err
}

func proposedCheck(ruleID string) preferences.Advice {
	return preferences.Advice{Action: "check", RuleID: ruleID, Reason: "Covers direct calls.", Check: &preferences.CheckProposal{
		DiffCheck: preferences.DiffCheck{Name: "no_self_class", Files: []string{"*.rb"}, Pattern: `\bself\.class\b`, Message: "self.class used"},
		Match:     []string{"a.rb:self.class"},
		NotMatch:  []string{"a.rb:Invoice"},
		Preview:   &preferences.CheckPreview{Commits: 200, Lines: 1204, Findings: 3, Samples: []preferences.CheckSample{{Path: "app/a.rb", Line: 9, Text: "x = self.class"}}},
	}}
}

// onRuleCheck is the Yard on Rules with an active rule selected.
func onRuleCheck(t *testing.T) (Model, string) {
	t.Helper()
	m, _ := press(advisedModel(fixtureInventory()), keys("2"))
	for i, rule := range m.visibleRules() {
		if rule.Status == "active" {
			m.ruleCursor = i
			return m, rule.ID
		}
	}
	t.Fatal("no rule is active")
	return m, ""
}

func TestWritingACheckWaitsForYes(t *testing.T) {
	m, id := onRuleCheck(t)
	m, effects := played(m, pressing("C"), deciding(proposedCheck(id), nil))
	if len(effects) != 1 || effects[0].Kind != effectProposeCheck || effects[0].RuleID != id {
		t.Fatalf("effects = %+v", effects)
	}
	screen := strings.Join(m.View(200, 40), "\n")
	for _, want := range []string{"Writing a check with " + testAdviser, "PROPOSAL", "no_self_class", `\bself\.class\b`, "flags 3 of 1204 lines added in the last 200 commits", "app/a.rb:9", "Covers direct calls."} {
		if !strings.Contains(screen, want) {
			t.Errorf("the proposal does not show %q", want)
		}
	}
	m, effect := press(m, keys("y"))
	if effect == nil || effect.Kind != effectAddCheck || effect.RuleID != id || effect.Check.Name != "no_self_class" {
		t.Fatalf("y asked for %+v", effect)
	}
	curator := &fakeCurator{}
	status, err := Execute(curator, *effect)
	if err != nil || len(curator.calls) != 1 || curator.calls[0] != "AddCheck "+id+" no_self_class" {
		t.Fatalf("calls = %v, err = %v", curator.calls, err)
	}
	if m, _ = m.Loaded(fixtureInventory(), status, nil); m.resolve.phase != resolveOff || m.message != status {
		t.Fatalf("after adding: phase %v, message %q", m.resolve.phase, m.message)
	}
}

func TestWritingACheckCanEndWithoutOne(t *testing.T) {
	start, id := onRuleCheck(t)
	leave := preferences.Advice{Action: "leave", RuleID: id, Reason: "It needs judgement."}
	tests := []struct {
		name  string
		steps []step
		want  string
	}{
		{"discarded", []step{pressing("C"), deciding(proposedCheck(id), nil), pressing("n")}, "Proposal discarded."},
		{"stopped", []step{pressing("C"), pressing("esc")}, checkStoppedMessage},
		{"no check fits", []step{pressing("C"), deciding(leave, nil), pressing("space")}, ""},
		{"failed", []step{pressing("C"), deciding(preferences.Advice{}, errors.New("codex failed")), pressing("space")}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, effects := played(start, tt.steps...)
			for _, effect := range effects {
				if effect.Kind == effectAddCheck {
					t.Fatal("a check was added")
				}
			}
			if m.resolve.phase != resolveOff || m.message != tt.want {
				t.Fatalf("phase %v, message %q", m.resolve.phase, m.message)
			}
		})
	}
}

func TestCheckRefusals(t *testing.T) {
	m, id := onRuleCheck(t)
	refusal := func(change func(*preferences.InventoryRule)) string {
		inventory := fixtureInventory()
		for i := range inventory.Rules {
			if inventory.Rules[i].ID == id {
				change(&inventory.Rules[i])
			}
		}
		changed := m
		changed.inventory = inventory
		changed, effect := press(changed, keys("C"))
		if effect != nil {
			t.Fatalf("C asked for %+v", effect)
		}
		return changed.message
	}
	if got := refusal(func(r *preferences.InventoryRule) { r.GuardIDs = []string{"g_1"} }); !strings.Contains(got, "already has a guard") {
		t.Errorf("guarded: %q", got)
	}
	if got := refusal(func(r *preferences.InventoryRule) { r.Status = "candidate" }); !strings.Contains(got, "in use") {
		t.Errorf("candidate: %q", got)
	}
	m.adviserProblem = "no adviser"
	if got := refusal(func(*preferences.InventoryRule) {}); got != "no adviser" {
		t.Errorf("no adviser: %q", got)
	}
}
