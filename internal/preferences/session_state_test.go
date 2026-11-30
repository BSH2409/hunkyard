package preferences

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestSessionStateRoundTrip(t *testing.T) {
	s := testStore(t)
	if err := s.updateSession("session-1", func(state *sessionState) {
		state.InjectedRuleIDs = append(state.InjectedRuleIDs, "rule_a")
		state.CommitRequested = true
	}); err != nil {
		t.Fatal(err)
	}
	got := s.loadSession("session-1")
	if len(got.InjectedRuleIDs) != 1 || got.InjectedRuleIDs[0] != "rule_a" || !got.CommitRequested || got.UpdatedAt == "" {
		t.Fatalf("round trip: %+v", got)
	}
	if other := s.loadSession("session-2"); other.CommitRequested || len(other.InjectedRuleIDs) != 0 {
		t.Fatalf("sessions leak: %+v", other)
	}
}

func TestSessionStateCorruptFileIsEmpty(t *testing.T) {
	s := testStore(t)
	if err := s.updateSession("session-1", func(state *sessionState) { state.CommitRequested = true }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.sessionPath("session-1"), []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := s.loadSession("session-1"); got.CommitRequested {
		t.Fatalf("corrupt state must read as empty: %+v", got)
	}
}

func TestPruneRetentionDropsOldSessions(t *testing.T) {
	s := testStore(t)
	for _, id := range []string{"old", "new"} {
		if err := s.updateSession(id, func(state *sessionState) { state.CommitRequested = true }); err != nil {
			t.Fatal(err)
		}
	}
	old := s.config.Clock().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(s.sessionPath("old"), old, old); err != nil {
		t.Fatal(err)
	}
	if err := s.pruneRetention(""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.sessionPath("old")); !os.IsNotExist(err) {
		t.Fatal("old session kept")
	}
	if _, err := os.Stat(s.sessionPath("new")); err != nil {
		t.Fatal("recent session pruned", err)
	}
	if filepath.Dir(s.sessionPath("x")) != s.dataPath("sessions") {
		t.Fatal("session files must live under hunkyard-preferences/sessions")
	}
}

func ledgerRule(id, directive string) rule {
	return rule{"id": id, "directive": directive}
}

func TestExposurePresence(t *testing.T) {
	shown := ledgerRule("rule_a", "Use info and error log levels.")
	tests := []struct {
		name   string
		mutate func(*sessionState) rule
		want   bool
	}{
		{name: "noted in the current epoch", mutate: func(*sessionState) rule { return shown }, want: true},
		{name: "after a new epoch", mutate: func(state *sessionState) rule { state.startEpoch("2026-08-19T12:00:00Z"); return shown }},
		{name: "directive changed", mutate: func(*sessionState) rule { return ledgerRule("rule_a", "Use only the error log level.") }},
		{name: "never noted", mutate: func(*sessionState) rule { return ledgerRule("rule_b", "Other.") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state := sessionState{}
			state.noteExposures([]rule{shown}, "prompt")
			if got := state.isPresent(tc.mutate(&state)); got != tc.want {
				t.Fatalf("isPresent = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStartEpochRecordsStart(t *testing.T) {
	state := sessionState{}
	state.startEpoch("2026-08-19T12:00:00Z")
	if state.Epoch != 1 || state.EpochStartedAt != "2026-08-19T12:00:00Z" {
		t.Fatalf("epoch = %d at %q", state.Epoch, state.EpochStartedAt)
	}
}

func TestNoteExposuresKeepsInjectedIDs(t *testing.T) {
	state := sessionState{Turn: 3}
	state.noteExposures([]rule{ledgerRule("rule_a", "A."), ledgerRule("rule_b", "B.")}, "edit")
	if !slices.Contains(state.InjectedRuleIDs, "rule_a") || !slices.Contains(state.InjectedRuleIDs, "rule_b") {
		t.Fatalf("injected ids = %v", state.InjectedRuleIDs)
	}
	if got := state.Exposures["rule_a"]; got.Turn != 3 || got.Via != "edit" || got.ContentHash == "" {
		t.Fatalf("exposure = %+v", got)
	}
}

func TestAbsentRulesKeepsOrder(t *testing.T) {
	a, b, c := ledgerRule("rule_a", "A."), ledgerRule("rule_b", "B."), ledgerRule("rule_c", "C.")
	state := sessionState{}
	state.noteExposures([]rule{b}, "prompt")
	got := absentRules([]rule{c, b, a}, state)
	if len(got) != 2 || got[0]["id"] != "rule_c" || got[1]["id"] != "rule_a" {
		t.Fatalf("absent = %v", got)
	}
}

func TestSessionFileWithoutLedger(t *testing.T) {
	s := testStore(t)
	if err := os.MkdirAll(s.dataPath("sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.sessionPath("old"), []byte(`{"injected_rule_ids":["rule_x"],"commit_requested":false,"updated_at":"2026-08-19T12:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	state := s.loadSession("old")
	if state.Epoch != 0 || state.Exposures != nil || len(state.InjectedRuleIDs) != 1 {
		t.Fatalf("state = %+v", state)
	}
	if state.isPresent(ledgerRule("rule_x", "X.")) {
		t.Fatal("a rule known only by id must not count as present")
	}
}

func TestSessionFileReadableByOldStruct(t *testing.T) {
	s := testStore(t)
	if err := s.updateSession("new", func(state *sessionState) {
		state.startEpoch("2026-08-19T12:00:00Z")
		state.noteExposures([]rule{ledgerRule("rule_b", "B."), ledgerRule("rule_a", "A.")}, "prompt")
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(s.sessionPath("new"))
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		InjectedRuleIDs []string `json:"injected_rule_ids"`
		CommitRequested bool     `json:"commit_requested"`
		UpdatedAt       string   `json:"updated_at"`
	}
	if err := json.Unmarshal(data, &old); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(old.InjectedRuleIDs, []string{"rule_a", "rule_b"}) || old.UpdatedAt == "" {
		t.Fatalf("old view = %+v", old)
	}
}
