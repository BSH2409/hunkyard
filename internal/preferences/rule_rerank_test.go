package preferences

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

// Three judged prompts: rule a was relevant both times intent and push
// offered it to an investigation; push alone offered b twice and c once,
// never relevant.
func rerankExample() ([]loggedPrompt, map[string]ruleJudgement) {
	prompts := []loggedPrompt{
		{ID: "p1", Kind: "investigate", Picks: map[string][]string{"intent": {"a"}, "push": {"a", "b"}}},
		{ID: "p2", Kind: "investigate", Picks: map[string][]string{"intent": {"a"}, "push": {"a", "c"}}},
		{ID: "p3", Kind: "implement", Picks: map[string][]string{"push": {"b"}}},
		{ID: "unjudged", Picks: map[string][]string{"push": {"a"}}},
	}
	judgements := map[string]ruleJudgement{
		"p1": {ID: "p1", Relevant: []string{"a"}},
		"p2": {ID: "p2", Relevant: []string{"a"}},
		"p3": {ID: "p3", Relevant: []string{}},
	}
	return prompts, judgements
}

func TestRerankModelScoresRulesByTheirVerdictsAndVotes(t *testing.T) {
	prompts, judgements := rerankExample()
	model := trainRerankModel(prompts, judgements, time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))
	if model.Prompts != 3 || model.Pairs != 5 || model.Votes["intent+push"] != [2]int{2, 2} || model.Votes["push"] != [2]int{0, 3} || model.Rules["a"] != [2]int{2, 2} || model.Kinds["a investigate"] != [2]int{2, 2} || model.Kinds["b implement"] != [2]int{0, 1} {
		t.Fatalf("model %+v", model)
	}
	picks := map[string][]string{"intent": {"a", "d"}, "push": {"a", "b", "d", "e"}}
	for _, tc := range []struct {
		id, kind string
		want     float64
	}{
		{"a", "", 0.875},             // (2 + 0.75*2) / (2 + 2)
		{"b", "", 0.1},               // (0 + 0.2*2) / (2 + 2)
		{"d", "", 0.75},              // unseen: its vote pattern's rate, (2 + 1) / (2 + 2)
		{"e", "", 0.2},               // unseen: push alone, (0 + 1) / (3 + 2)
		{"a", "investigate", 0.9375}, // (2 + 0.875*2) / (2 + 2)
		{"a", "plan", 0.875},         // unseen for this type: the rule's rate
		{"b", "implement", 0.2 / 3},  // (0 + 0.1*2) / (1 + 2)
	} {
		if got := model.score(picks, tc.id, tc.kind); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("score(%s, %q) = %v, want %v", tc.id, tc.kind, got, tc.want)
		}
	}
	if got := model.pick(picks, ""); !slices.Equal(got, []string{"a", "d"}) {
		t.Errorf("pick = %v, want [a d]", got)
	}
}

func TestIntentModelJobTrainsTheReranker(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t)
	s := testStore(t)
	key := intentProjectKey("/work/shop")
	prompts, judgements := rerankExample()
	movableClock(s, halfDayStart)
	for i := range prompts {
		prompts[i].At = halfDayStart.UTC().Format(time.RFC3339)
		prompts[i].Kind, prompts[i].Prompt = "", "why does the nightly import fail"
	}
	if err := os.MkdirAll(s.intentProjectPath(key), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONLines(s.intentProjectPath(key, "prompts.jsonl"), prompts); err != nil {
		t.Fatal(err)
	}
	var labels []ruleJudgement
	for _, id := range []string{"p1", "p2", "p3"} {
		labels = append(labels, judgements[id])
	}
	if err := writeJSONLines(s.intentProjectPath(key, "rule_labels.jsonl"), labels); err != nil {
		t.Fatal(err)
	}
	global := config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}
	report := s.runIntentModelJob(context.Background(), global, true, nil)
	model := s.loadRerankModel()
	if model == nil || model.Pairs != 5 || len(model.Kinds) == 0 || s.lastIntentModelRun().Counts.RerankPairs != 5 {
		t.Fatalf("report %v, model %+v", report, model)
	}
}

func TestRerankArmScoresTheOtherArmsPicksForAPrompt(t *testing.T) {
	read := telemetryOn(t)
	testutil.SetHome(t, t.TempDir())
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
	id := packRuleID("shared-investigation", "inspect-run-evidence")
	model := rerankModel{Pairs: 1, Votes: map[string][2]int{}, Rules: map[string][2]int{id: {1, 10}}, Kinds: map[string][2]int{}}
	for _, kind := range intentClasses {
		model.Kinds[rerankKindKey(id, kind)] = [2]int{10, 10}
	}
	encoded, _ := json.Marshal(model)
	if err := os.MkdirAll(s.dataPath("intent-model"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.dataPath("intent-model", "rerank.json"), encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":["intent-model","rerank"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "observed", "cwd": cwd, "prompt": "why is the nightly import failing since this morning"})
	events := eventsOf(read(), "pack_shadow")
	rerank := slices.IndexFunc(events, func(e map[string]any) bool { return e["shadow_mode"] == packShadowRerank })
	if rerank < 0 || events[rerank]["shadow_pack_rules"] != float64(1) || events[rerank]["request_type"] == "" {
		t.Fatalf("pack_shadow events = %v", events)
	}
	repo, _ := RepositoryKey(cwd)
	logged := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
	if len(logged) != 1 || logged[0].Kind != events[rerank]["request_type"] || !slices.Equal(logged[0].Picks[packShadowRerank], []string{id}) {
		t.Fatalf("logged picks = %+v", logged)
	}
}
