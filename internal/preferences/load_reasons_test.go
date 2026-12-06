package preferences

import (
	"strings"
	"testing"
)

func ruleIDFor(t *testing.T, s *Store, fragment string) string {
	t.Helper()
	for _, r := range inventoryRules(t, s) {
		if strings.Contains(r.Directive, fragment) {
			return r.ID
		}
	}
	t.Fatalf("no rule contains %q", fragment)
	return ""
}

func inventoryRules(t *testing.T, s *Store) []InventoryRule {
	t.Helper()
	inventory, err := s.Inventory("")
	if err != nil {
		t.Fatal(err)
	}
	return inventory.Rules
}

func TestLoadReasonsRecordedPerPath(t *testing.T) {
	s := testStore(t)
	captureCoreRule(t, s)
	captureRule(t, s, "Use only info and error log levels in Ruby services.", "ruby")
	captureRule(t, s, "Prefer domain names for database columns.", "database")
	captureRule(t, s, "Prefer CSS variables for colours.", "frontend")
	sessionStartResponse(t, s, t.TempDir())
	promptContext(t, s, "s1", "add logging to the ruby service for slow requests")
	promptContext(t, s, "s1", "now design the database migration for this table")
	editContext(t, s, "Edit", map[string]any{"file_path": "/repo/web/theme.css"})
	reasons := s.loadSession("s1").LoadReasons
	want := map[string]string{
		ruleIDFor(t, s, "naming-analyzer"):  "core (session start)",
		ruleIDFor(t, s, "log levels"):       `matched "ruby" in your prompt`,
		ruleIDFor(t, s, "database columns"): `matched "database" in your prompt`,
		ruleIDFor(t, s, "CSS variables"):    "editing /repo/web/theme.css",
	}
	for id, reason := range want {
		if reasons[id] != reason {
			t.Errorf("rule %s: got %q, want %q (all: %v)", id, reasons[id], reason, reasons)
		}
	}
}

func TestStickyRuleWithoutReasonIsKept(t *testing.T) {
	t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", "classic")
	s := testStore(t)
	captureRule(t, s, "Use only info and error log levels in Ruby services.", "ruby")
	id := ruleIDFor(t, s, "log levels")
	if err := s.updateSession("s1", func(state *sessionState) { state.InjectedRuleIDs = []string{id} }); err != nil {
		t.Fatal(err)
	}
	promptContext(t, s, "s1", "now design the database migration for this table")
	if got := s.loadSession("s1").LoadReasons[id]; got != "kept from earlier in this session" {
		t.Fatalf("sticky reason: %q", got)
	}
}
