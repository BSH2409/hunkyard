package preferences

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

func TestAutoPolishTip(t *testing.T) {
	off, on := false, true
	maintained := config.PreferencesMaintenance{Host: "claude"}
	stamped := func(id, repoKey, at string) InventoryRule {
		r := polishRule(id, repoKey, "api")
		r.CreatedAt, r.UpdatedAt = at, at
		return r
	}
	const before, mark, after = "2026-08-19T08:00:00Z", "2026-08-20T09:00:00Z", "2026-08-20T10:00:00Z"
	rules := []InventoryRule{stamped("g1", "", before), stamped("m1", polishMilo, before)}
	polished := autoPolishRun{ChangedSince: mark}
	tests := []struct {
		name    string
		setting config.PreferencesMaintenance
		rules   []InventoryRule
		run     autoPolishRun
		want    bool
	}{
		{name: "off by default, never polished", setting: maintained, rules: rules, want: true},
		{name: "off by choice, never polished", setting: config.PreferencesMaintenance{Host: "claude", Polish: config.AutoPolish{Auto: &off}}, rules: rules, want: true},
		{name: "off, a rule changed since the last polish", setting: maintained, rules: append(rules, stamped("m2", polishMilo, after)), run: polished, want: true},
		{name: "off, a scope carried over", setting: maintained, rules: rules, run: autoPolishRun{ChangedSince: mark, CarriedScopes: []PolishScope{{ScopeKind: "global"}}}, want: true},
		{name: "off, nothing changed since the last polish", setting: maintained, rules: rules, run: polished},
		{name: "off, no rules", setting: maintained},
		{name: "on", setting: config.PreferencesMaintenance{Host: "claude", Polish: config.AutoPolish{Auto: &on}}, rules: rules},
		{name: "maintenance not configured", rules: rules},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := autoPolishHasWork(tc.rules, tc.run); got != (len(changedPolishScopes(Inventory{Rules: tc.rules}, tc.run)) > 0) {
				t.Fatalf("has work %v disagrees with the scheduler", got)
			}
			want := ""
			if tc.want {
				want = autoPolishTipText
			}
			if got := autoPolishTip(tc.setting, tc.rules, tc.run); got != want {
				t.Fatalf("tip = %q, want %q", got, want)
			}
		})
	}
}

func TestInboxCountsLine(t *testing.T) {
	const where = " waiting: /yard in Claude Code, or hunkyard preferences yard in a terminal."
	tests := []struct {
		counts inboxCounts
		want   string
	}{
		{counts: inboxCounts{}},
		{counts: inboxCounts{conflicts: 2, duplicates: 3}, want: "2 conflicts and 3 duplicates are" + where},
		{counts: inboxCounts{conflicts: 1}, want: "1 conflict is" + where},
		{counts: inboxCounts{observations: 1}, want: "1 observation is" + where},
		{counts: inboxCounts{duplicates: 4}, want: "4 duplicates are" + where},
		{counts: inboxCounts{conflicts: 1, duplicates: 1, observations: 1}, want: "1 conflict, 1 duplicate and 1 observation are" + where},
		{counts: inboxCounts{conflicts: 2, observations: 5}, want: "2 conflicts and 5 observations are" + where},
	}
	for _, tc := range tests {
		if got := tc.counts.line(); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.counts, got, tc.want)
		}
	}
}

// TestSessionInboxCountsWhatTheInboxShows counts with the inbox's own
// rules: every kind but stale candidates.
func TestSessionInboxCountsWhatTheInboxShows(t *testing.T) {
	s, _ := suggestionStore(t)
	kinds := map[string]int{}
	for _, suggestion := range inventoryOf(t, s).Suggestions {
		kinds[suggestion.Kind]++
	}
	if kinds["stale_candidate"] == 0 || kinds["conflict"] == 0 || kinds["duplicate"] == 0 || kinds["observation"] == 0 {
		t.Fatalf("the fixture lacks a kind: %v", kinds)
	}
	current := mustCurrent(t, s)
	got := s.sessionInbox(current, generationRules(current))
	if want := (inboxCounts{conflicts: kinds["conflict"], duplicates: kinds["duplicate"], observations: kinds["observation"]}); got != want {
		t.Fatalf("counts %+v, want %+v", got, want)
	}
	if _, err := s.SeparateRules(inventoryOf(t, s).Suggestions[kinds["conflict"]].RuleIDs); err != nil {
		t.Fatal(err)
	}
	if again := s.sessionInbox(current, generationRules(current)); again.duplicates != kinds["duplicate"]-1 {
		t.Fatalf("a separated pair still counts: %+v", again)
	}
}

func sessionContext(t *testing.T, s *Store) string {
	t.Helper()
	return textField(record(sessionStartResponse(t, s, t.TempDir())["hookSpecificOutput"])["additionalContext"])
}

func TestSessionStartSuggestions(t *testing.T) {
	previous := startDetached
	startDetached = func([]string, string) error { return nil }
	t.Cleanup(func() { startDetached = previous })
	inbox := "1 conflict, 2 duplicates and 1 observation are waiting: /yard in Claude Code, or hunkyard preferences yard in a terminal."
	tests := []struct {
		name, config string
		store        func(t *testing.T) *Store
		want, absent []string
	}{
		{
			name: "auto polish off with rules, and an inbox", config: `{"preferences_maintenance":{"host":"claude"}}`,
			store: func(t *testing.T) *Store { s, _ := suggestionStore(t); return s },
			want:  []string{inbox, autoPolishTipText},
		},
		{
			name: "auto polish on", config: `{"preferences_maintenance":{"host":"claude","polish":{"auto":true}}}`,
			store: func(t *testing.T) *Store { s, _ := suggestionStore(t); return s },
			want:  []string{inbox}, absent: []string{"Tip:"},
		},
		{
			name: "maintenance not configured", config: `{}`,
			store: func(t *testing.T) *Store { s, _ := suggestionStore(t); return s },
			want:  []string{inbox}, absent: []string{"Tip:"},
		},
		{
			name: "nothing waiting and nothing to polish", config: `{"preferences_maintenance":{"host":"claude"}}`,
			store:  func(t *testing.T) *Store { s := testStore(t); captureCoreRule(t, s); return polishedNow(t, s) },
			absent: []string{"waiting", "Tip:"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			writeGlobalConfig(t, tc.config)
			context := sessionContext(t, tc.store(t))
			for _, part := range tc.want {
				if strings.Count(context, part) != 1 {
					t.Errorf("context has %q %d times: %q", part, strings.Count(context, part), context)
				}
			}
			for _, part := range tc.absent {
				if strings.Contains(context, part) {
					t.Errorf("context has %q: %q", part, context)
				}
			}
		})
	}
}

// polishedNow marks s as polished after every rule it holds.
func polishedNow(t *testing.T, s *Store) *Store {
	t.Helper()
	if err := s.saveAutoPolish(autoPolishRun{ChangedSince: time.Now().UTC().Add(time.Hour).Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAutoPolishIsOffByDefault(t *testing.T) {
	s, _, _ := polishStore(t)
	writeGlobalConfig(t, `{"preferences_maintenance":{"host":"claude"},"preferences_adviser":{"host":"claude"}}`)
	fakeLookPath(t, "claude")
	t.Setenv("PATH", t.TempDir())
	fakeAdvice(t, noModelCall(t))
	run := func(args ...string) map[string]any {
		t.Helper()
		var out bytes.Buffer
		if exit := Run(append(args, "--root", s.config.Root), strings.NewReader(""), &out, &bytes.Buffer{}); exit != 0 {
			t.Fatalf("exit %d: %s", exit, out.String())
		}
		var result map[string]any
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return record(result["polish"])
	}
	if polish := run("maintain", "--auto", "--json"); polish["status"] != "skipped" || polish["reason"] != "off" {
		t.Fatalf("unset auto ran: %v", polish)
	}
	if s.autoPolishDue(config.PreferencesMaintenance{Host: "claude"}) {
		t.Error("session start would start a run for auto polish while it is off")
	}
	var line bytes.Buffer
	runStatusline([]string{"--root", s.config.Root}, strings.NewReader(""), &line)
	if strings.Contains(line.String(), "polish") {
		t.Errorf("statusline %q", line.String())
	}
	if summary := s.AutoPolishSummary(config.PreferencesMaintenance{Host: "claude"}); summary != "off" {
		t.Errorf("summary %q", summary)
	}
	// By hand it still runs.
	prompts := []string{}
	fakeAdvice(t, answering(t, &prompts, `PROPOSALS: {"proposals":[]}`))
	if polish := run("maintain", "--auto", "--json", "--polish-now"); polish["status"] != "ran" || len(prompts) != 1 {
		t.Fatalf("--polish-now while off: %v", polish)
	}
	if tip := s.AutoPolishTip(config.PreferencesMaintenance{Host: "claude"}, inventoryOf(t, s).Rules); tip != "" {
		t.Errorf("the tip stays after a polish with nothing changed since: %q", tip)
	}
}

func TestDoctorOverallIgnoresSuggestions(t *testing.T) {
	check := func(name, status string) map[string]any { return map[string]any{"name": name, "status": status} }
	for _, tc := range []struct {
		checks []map[string]any
		want   string
	}{
		{[]map[string]any{check("store", "ok"), check("auto_polish", "info")}, "ok"},
		{[]map[string]any{check("store", "ok"), check("codex_trust", "warn")}, "ok"},
		{[]map[string]any{check("auto_polish", "info"), check("cron", "warn")}, "attention"},
		{[]map[string]any{check("store", "fail")}, "attention"},
	} {
		if got := doctorOverall(tc.checks); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.checks, got, tc.want)
		}
	}
}
