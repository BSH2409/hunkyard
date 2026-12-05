package preferences

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setGlobalDelivery(t *testing.T, value string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if value != "" {
		if err := os.WriteFile(filepath.Join(home, ".hunkyard.config.json"), []byte(`{"preferences_delivery": "`+value+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDeliveryMode(t *testing.T) {
	tests := []struct {
		name, env, global, want string
	}{
		{name: "default", want: "ranked"},
		{name: "config ranked", global: "ranked", want: "ranked"},
		{name: "env ranked over config classic", env: "ranked", global: "classic", want: "ranked"},
		{name: "env classic over config ranked", env: "classic", global: "ranked", want: "classic"},
		{name: "config classic", global: "classic", want: "classic"},
		{name: "bogus env falls through", env: "bogus", global: "classic", want: "classic"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setGlobalDelivery(t, tc.global)
			t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", tc.env)
			if got := testStore(t).deliveryMode(); got != tc.want {
				t.Fatalf("deliveryMode = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWorkingSet(t *testing.T) {
	global := map[string]any{"kind": "global", "repo_key": nil}
	active := func(directive string) rule {
		r := newRule(directive, global, []string{"ruby"}, "feedback", fixedNow)
		r["status"] = "active"
		return r
	}
	first, second, third := active("First rule."), active("Second rule."), active("Third rule.")
	retired := active("Retired rule.")
	core := active("Core rule.")
	elsewhere := newRule("Other repository rule.", map[string]any{"kind": "repository", "repo_key": "orion-a1b2c3d4e5f6"}, []string{"ruby"}, "feedback", fixedNow)
	elsewhere["status"] = "active"
	state := sessionState{}
	for turn, r := range []rule{first, second, third, retired, core, elsewhere} {
		state.Turn = turn + 1
		state.noteExposures([]rule{r}, "prompt")
	}
	retired["status"] = "superseded"
	core["status"] = "core"
	never := active("Never shown.")
	state.startEpoch("2026-08-19T12:00:00Z")
	rules := []rule{first, second, third, retired, core, elsewhere, never}

	got := workingSet(rules, state, "blogvault-a1b2c3d4e5f6")
	if len(got) != 3 || got[0]["id"] != third["id"] || got[1]["id"] != second["id"] || got[2]["id"] != first["id"] {
		t.Fatalf("working set = %v", got)
	}

	long := []rule{}
	wide := sessionState{}
	for i := range 40 {
		r := active(strings.Repeat("word ", 30) + string(rune('a'+i%26)) + string(rune('a'+i/26)))
		wide.Turn = i + 1
		wide.noteExposures([]rule{r}, "prompt")
		long = append(long, r)
	}
	wide.startEpoch("2026-08-19T12:00:00Z")
	cut := workingSet(long, wide, "blogvault-a1b2c3d4e5f6")
	if len(cut) == 0 || len(cut) == len(long) || estimatedTokens(selectionText(cut)) > workingSetBudgetTokens {
		t.Fatalf("budget cut kept %d rules, %d tokens", len(cut), estimatedTokens(selectionText(cut)))
	}
	if cut[0]["id"] != long[39]["id"] {
		t.Fatal("the most recent rule must survive the cut")
	}
}

func TestCompactionStartsEpoch(t *testing.T) {
	const started = "2026-08-19T12:00:00Z"
	tests := []struct {
		name, compactedAt, epochStartedAt string
		want                              bool
	}{
		{name: "no compaction", epochStartedAt: started},
		{name: "garbage compaction time", compactedAt: "yesterday", epochStartedAt: started},
		{name: "first compaction of an untracked session", compactedAt: "2026-08-19T11:00:00Z", want: true},
		{name: "garbage epoch start", compactedAt: "2026-08-19T11:00:00Z", epochStartedAt: "soon", want: true},
		{name: "summary written before the epoch started", compactedAt: "2026-08-19T11:59:58Z", epochStartedAt: started},
		{name: "summary written just after SessionStart", compactedAt: "2026-08-19T12:00:30.250Z", epochStartedAt: started},
		{name: "exactly at the grace limit", compactedAt: "2026-08-19T12:01:00Z", epochStartedAt: started},
		{name: "a later compaction", compactedAt: "2026-08-19T12:01:00.001Z", epochStartedAt: started, want: true},
		{name: "a later compaction in another offset", compactedAt: "2026-08-19T14:30:00+02:00", epochStartedAt: started, want: true},
		{name: "an earlier time in another offset", compactedAt: "2026-08-19T13:30:00+02:00", epochStartedAt: started},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := compactionStartsEpoch(tc.compactedAt, tc.epochStartedAt); got != tc.want {
				t.Fatalf("compactionStartsEpoch(%q, %q) = %v, want %v", tc.compactedAt, tc.epochStartedAt, got, tc.want)
			}
		})
	}
}

func TestSelectionsDeriveFromOnePick(t *testing.T) {
	global := map[string]any{"kind": "global", "repo_key": nil}
	active := func(directive, surface string) rule {
		r := newRule(directive, global, []string{surface}, "feedback", fixedNow)
		r["status"] = "active"
		return r
	}
	ruby, database := active("Use only info and error log levels.", "ruby"), active("Prefer domain names for database columns.", "database")
	rules := []rule{ruby, database}
	query := "now design the database migration for this table"
	picked := selectPersona(rules, query, "blogvault-a1b2c3d4e5f6", selectionOptions{})

	sticky := stickySelection(rules, picked, []string{textField(ruby["id"])}, query)
	if !strings.Contains(sticky.Text, "log levels") || !strings.Contains(sticky.Text, "database columns") || len(sticky.rules) != 2 {
		t.Fatalf("sticky selection = %q", sticky.Text)
	}
	if sticky.Reasons[textField(ruby["id"])] != "kept from earlier in this session" {
		t.Fatalf("sticky reasons = %v", sticky.Reasons)
	}

	state := sessionState{}
	state.noteExposures([]rule{database}, "prompt")
	if delta := deltaSelection(picked, state, query); delta.Text != "" || len(delta.RuleIDs) != 0 {
		t.Fatalf("delta must be empty when the pick is present: %q", delta.Text)
	}
	if delta := deltaSelection(picked, sessionState{}, query); !strings.Contains(delta.Text, "database columns") || strings.Contains(delta.Text, "log levels") {
		t.Fatalf("delta = %q", delta.Text)
	}
}
