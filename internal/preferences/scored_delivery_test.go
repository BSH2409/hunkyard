package preferences

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

const (
	scoredTyped   = "Read the run's logs before proposing a cause"
	scoredPushed  = "Backfill a database column in batches"
	scoredProven  = "Prefer domain names for database columns."
	scoredRare    = "Add an index for each foreign key column in a database migration."
	scoredUnknown = "Name a database migration after the table it changes."
	scoredCore    = "Apply naming-analyzer"
)

// scoredStore has a pack rule intent-model sends, one only keyword push
// picks, a personal rule often judged relevant, one never, one not judged
// yet, and a core rule never judged relevant.
func scoredStore(t *testing.T) (*Store, *rerankModel) {
	t.Helper()
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	s.hostKind = "claude"
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "investigation", map[string]string{
		"evidence": "---\nsurface: reviews\ntier: prompt\n---\n- [inspect-run-evidence] " + scoredTyped + " when diagnosing a failure.\n",
		"backfill": "---\nsurface: database\ntier: prompt\n---\n- [batch-backfill] " + scoredPushed + " during a migration.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	for _, directive := range []string{scoredProven, scoredRare, scoredUnknown} {
		captureRule(t, s, directive, "database")
	}
	captureCoreRule(t, s)
	often, never := [2]int{30, 30}, [2]int{0, 40}
	return s, &rerankModel{Pairs: 1, Votes: map[string][2]int{ruleJudgeLiveArm: {10, 100}, "live+push": {10, 100}, "live+vector-push": {10, 100}, "live+push+vector-push": {10, 100}}, Rules: map[string][2]int{
		packRuleID("shared-investigation", "inspect-run-evidence"): often,
		packRuleID("shared-investigation", "batch-backfill"):       often,
		textField(storedRule(t, s, scoredProven)["id"]):            often,
		textField(storedRule(t, s, scoredRare)["id"]):              never,
		textField(storedRule(t, s, scoredCore)["id"]):              never,
	}}
}

func writeRerankModel(t *testing.T, s *Store, model *rerankModel) {
	t.Helper()
	encoded, _ := json.Marshal(model)
	if err := os.MkdirAll(s.dataPath("intent-model"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.dataPath("intent-model", "rerank.json"), encoded, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestScoredDeliverySendsWhatItsArmScoresRelevant(t *testing.T) {
	const prompt = "why is the database migration for this table failing since this morning"
	all := []string{scoredTyped, scoredPushed, scoredProven, scoredRare, scoredUnknown, scoredCore}
	unscored := []string{scoredTyped, scoredProven, scoredRare, scoredUnknown, scoredCore}
	for _, tc := range []struct {
		name  string
		mode  string
		model func(*rerankModel) *rerankModel
		want  []string
	}{
		{"intent-personal", packShadowIntentPersonal, func(m *rerankModel) *rerankModel { return m }, []string{scoredTyped, scoredProven, scoredUnknown, scoredCore}},
		{"rerank", packShadowRerank, func(m *rerankModel) *rerankModel { return m }, []string{scoredTyped, scoredPushed, scoredProven, scoredCore}},
		{"intent-personal with no model", packShadowIntentPersonal, nil, unscored},
		{"rerank with no model", packShadowRerank, nil, unscored},
		{"intent-personal with no personal rule judged", packShadowIntentPersonal, func(m *rerankModel) *rerankModel {
			id := packRuleID("shared-investigation", "inspect-run-evidence")
			return &rerankModel{Pairs: 1, Rules: map[string][2]int{id: m.Rules[id]}}
		}, unscored},
		{"pull, the default", "", func(m *rerankModel) *rerankModel { return m }, []string{scoredProven, scoredRare, scoredUnknown, scoredCore}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", tc.mode)
			s, model := scoredStore(t)
			if tc.model != nil {
				writeRerankModel(t, s, tc.model(model))
			}
			cwd := t.TempDir()
			sent := promptContextIn(t, s, "s1", cwd, prompt)
			for _, directive := range all {
				if want := slices.Contains(tc.want, directive); strings.Contains(sent, directive) != want {
					t.Errorf("sent %q %v, want %v", directive, !want, want)
				}
			}
			state := s.loadSession("s1")
			for _, directive := range all {
				r := storedRule(t, s, directive)
				if state.isPresent(r) != slices.Contains(tc.want, directive) {
					t.Errorf("the session holds %q: %v", directive, state.isPresent(r))
				}
			}
			for _, again := range []string{prompt, "why migration failing"} {
				if repeated := promptContextIn(t, s, "s1", cwd, again); repeated != "" {
					t.Errorf("%q sent more: %q", again, repeated)
				}
			}
			if _, err := os.Stat(s.dataPath("intent-model", "projects")); !os.IsNotExist(err) {
				t.Errorf("prompts were logged with telemetry off: %v", err)
			}
		})
	}
}

func TestScoredDeliveryLogsTheRulesThatMatchedBeforeScoring(t *testing.T) {
	for _, mode := range []string{packPromptPull, packShadowIntentPersonal, packShadowRerank} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", mode)
			s, model := scoredStore(t)
			read := telemetryOn(t)
			writeRerankModel(t, s, model)
			if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":["push","intent-model","rerank","intent-personal"]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			promptContextIn(t, s, "s1", cwd, "why is the database migration for this table failing since this morning")
			repo, _ := RepositoryKey(cwd)
			logged := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
			if len(logged) != 1 {
				t.Fatalf("logged %d prompts, want 1", len(logged))
			}
			for _, directive := range []string{scoredProven, scoredRare, scoredUnknown, scoredCore} {
				if !slices.Contains(logged[0].Picks[ruleJudgeLiveArm], textField(storedRule(t, s, directive)["id"])) {
					t.Errorf("live's picks leave out %q", directive)
				}
			}
			if live := logged[0].Picks[ruleJudgeLiveArm]; len(live) != 4 {
				t.Errorf("live picked %d rules, want the 4 that matched", len(live))
			}
			if delivered := onlyEvent(t, read(), "delivery"); delivered["rules"] != float64(4) {
				t.Errorf("delivered %v rules, want 4", delivered["rules"])
			}
			seen := map[any]int{}
			for _, event := range eventsOf(read(), "pack_shadow") {
				seen[event["shadow_mode"]]++
			}
			for arm, n := range seen {
				if n != 1 {
					t.Errorf("%v ran %d times", arm, n)
				}
			}
		})
	}
}

func TestScoredDeliveryDoesNotOfferTheRulesItLeftOut(t *testing.T) {
	for mode, offered := range map[string]bool{packPromptPull: true, packShadowRerank: false} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", mode)
			s, model := scoredStore(t)
			writeRerankModel(t, s, model)
			for i := range 12 {
				captureRule(t, s, fmt.Sprintf("In database migration step %d, %s.", i, strings.Repeat("describe the table and its columns ", 9)), "database")
			}
			sent := promptContextIn(t, s, "s1", t.TempDir(), "why is the database migration for this table failing since this morning")
			if sent == "" || strings.Contains(sent, "did not fit") != offered {
				t.Fatalf("offered the rules left out: %v, want %v: %q", !offered, offered, sent)
			}
		})
	}
}

func TestIntentRerankArmLogsIntentModelsPackRulesWithTheRerankedPersonalRules(t *testing.T) {
	for _, tc := range []struct {
		name, modes     string
		trained, logged bool
	}{
		{"beside rerank", `"push","intent-model","rerank","intent-rerank"`, true, true},
		{"without rerank", `"push","intent-model","intent-rerank"`, true, true},
		{"switched off", `"push","intent-model","rerank"`, true, false},
		{"no model trained yet", `"push","intent-model","intent-rerank"`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", packPromptPull)
			s, model := scoredStore(t)
			read := telemetryOn(t)
			if tc.trained {
				writeRerankModel(t, s, model)
			}
			if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":[`+tc.modes+`]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			sent := promptContextIn(t, s, "s1", cwd, "why is the database migration for this table failing since this morning")
			if !strings.Contains(sent, scoredRare) || strings.Contains(sent, scoredTyped) {
				t.Errorf("the arm changed what live sent: %q", sent)
			}
			repo, _ := RepositoryKey(cwd)
			logged := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
			if len(logged) != 1 {
				t.Fatalf("logged %d prompts, want 1", len(logged))
			}
			typed, pushed := packRuleID("shared-investigation", "inspect-run-evidence"), packRuleID("shared-investigation", "batch-backfill")
			if !slices.Contains(logged[0].Picks[packPromptPush], pushed) {
				t.Fatalf("push did not pick the pack rule intent-model leaves out: %v", logged[0].Picks)
			}
			picked, recorded := logged[0].Picks[packShadowIntentRerank]
			want := []string{typed, textField(storedRule(t, s, scoredProven)["id"])}
			if recorded != tc.logged || tc.logged && !slices.Equal(picked, want) {
				t.Errorf("intent-rerank %v (recorded %v), want %v", picked, recorded, want)
			}
			ranRerank := slices.ContainsFunc(eventsOf(read(), "pack_shadow"), func(e map[string]any) bool { return e["shadow_mode"] == packShadowRerank })
			if _, recorded := logged[0].Picks[packShadowRerank]; tc.name == "without rerank" && (recorded || ranRerank) {
				t.Error("rerank was recorded while switched off")
			}
		})
	}
}
