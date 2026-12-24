package preferences

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestPersonalRateKeepsLivePersonalRulesOftenJudgedRelevant(t *testing.T) {
	rules := []rule{{"id": "often"}, {"id": "edge"}, {"id": "rarely"}, {"id": "new"}, {"id": "pack-rule", "pack": "shared-ops"}}
	live := []string{"often", "edge", "rarely", "new", "pack-rule"}
	for _, tc := range []struct {
		name   string
		live   []string
		counts map[string][2]int
		want   []string
	}{
		{
			name:   "a rule clears the threshold only after its rate is pulled towards every personal rule's",
			counts: map[string][2]int{"often": {4, 10}, "edge": {1, 9}, "rarely": {0, 91}, "pack-rule": {30, 30}, "gone": {40, 40}},
			want:   []string{"often"},
		},
		{
			name:   "a rule with no verdicts starts at every personal rule's rate",
			live:   []string{"new", "pack-rule"},
			counts: map[string][2]int{"rarely": {4, 40}},
			want:   []string{"new"},
		},
		{
			name:   "no personal verdicts",
			counts: map[string][2]int{"pack-rule": {3, 3}},
			want:   nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.live == nil {
				tc.live = live
			}
			if got := (&rerankModel{Rules: tc.counts}).personalRatePicks(tc.live, rules); (got == nil) != (tc.want == nil) || !slices.Equal(got, tc.want) {
				t.Fatalf("picked %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIntentPersonalArmLogsIntentModelsPackRulesWithThePersonalRulesKept(t *testing.T) {
	for _, tc := range []struct {
		name    string
		modes   string
		trained bool
		logged  bool
	}{
		{name: "trained", modes: `"intent-model","intent-personal"`, trained: true, logged: true},
		{name: "switched off", modes: `"intent-model","rerank"`, trained: true},
		{name: "no model trained yet", modes: `"intent-model","intent-personal"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			telemetryOn(t)
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", packPromptPull)
			s := testStore(t)
			s.hostKind = "claude"
			dir := t.TempDir()
			writeHeaderedPack(t, s, dir, "investigation", map[string]string{
				"evidence": "---\nsurface: reviews\ntier: prompt\n---\n- [inspect-run-evidence] Read the run's logs before proposing a cause when diagnosing a failure.\n",
			})
			if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
				t.Fatal(err)
			}
			packID := packRuleID("shared-investigation", "inspect-run-evidence")
			captureRule(t, s, "Prefer domain names for database columns.", "database")
			captureRule(t, s, "Add an index for each foreign key column in a database migration.", "database")
			ids := storeRuleIDs(t, s)
			kept, dropped := ids["Prefer domain names for database columns."], ids["Add an index for each foreign key column in a database migration."]
			if tc.trained {
				if err := os.MkdirAll(s.dataPath("intent-model"), 0o700); err != nil {
					t.Fatal(err)
				}
				encoded, _ := json.Marshal(rerankModel{Pairs: 50, Rules: map[string][2]int{kept: {5, 10}, dropped: {0, 40}}})
				if err := os.WriteFile(s.dataPath("intent-model", "rerank.json"), encoded, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":[`+tc.modes+`]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			response := hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "observed", "cwd": cwd, "prompt": "why is the database migration for this table failing since this morning"})
			sent := textField(record(response["hookSpecificOutput"])["additionalContext"])
			if !strings.Contains(sent, "Prefer domain names for database columns.") || !strings.Contains(sent, "Add an index for each foreign key column") || strings.Contains(sent, "Read the run's logs") {
				t.Fatalf("the arm changed what live sent: %q", sent)
			}
			repo, _ := RepositoryKey(cwd)
			logged := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
			if len(logged) != 1 || !slices.Equal(logged[0].Picks[packShadowIntentModel], []string{packID}) || !slices.Contains(logged[0].Picks[ruleJudgeLiveArm], dropped) {
				t.Fatalf("intent-model or live did not pick the fixture's rules: %+v", logged)
			}
			picked, recorded := logged[0].Picks[packShadowIntentPersonal]
			if recorded != tc.logged || tc.logged && !slices.Equal(picked, []string{packID, kept}) {
				t.Fatalf("intent-personal %v (recorded %v), want %v", picked, recorded, []string{packID, kept})
			}
		})
	}
}
