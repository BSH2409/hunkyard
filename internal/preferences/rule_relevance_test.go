package preferences

import (
	"context"
	"math"
	"os"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

// Three judged prompts: rule a was relevant both times the request
// pattern and the pack match offered it to an investigation; the pack match alone offered b twice and c once,
// never relevant. The judge never saw x, whose pack was removed first.
func relevanceExample() ([]loggedPrompt, map[string]ruleJudgement) {
	prompts := []loggedPrompt{
		{ID: "p1", Kind: "investigate", Picks: map[string][]string{sourceRequestPattern: {"a"}, sourcePackMatch: {"a", "b", "x"}}},
		{ID: "p2", Kind: "investigate", Picks: map[string][]string{sourceRequestPattern: {"a"}, sourcePackMatch: {"a", "c"}}},
		{ID: "p3", Kind: "implement", Picks: map[string][]string{sourcePackMatch: {"b"}}},
		{ID: "unjudged", Picks: map[string][]string{sourcePackMatch: {"a"}}},
	}
	judgements := map[string]ruleJudgement{
		"p1": {ID: "p1", Judged: []string{"a", "b"}, Relevant: []string{"a"}},
		"p2": {ID: "p2", Judged: []string{"a", "c"}, Relevant: []string{"a"}},
		"p3": {ID: "p3", Judged: []string{"b"}, Relevant: []string{}},
	}
	return prompts, judgements
}

func TestRelevanceLeavesOutRulesRestoredToTheContext(t *testing.T) {
	prompts := []loggedPrompt{{ID: "p1", Picks: map[string][]string{sourceRequestPattern: {"a", "b"}, restoredRules: {"a"}}}}
	judgements := map[string]ruleJudgement{"p1": {ID: "p1", Judged: []string{"a", "b"}, Relevant: []string{"a", "b"}}}
	model := countRelevance(prompts, judgements, time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))
	if model.Pairs != 1 || model.Rules["a"] != [2]int{} || model.Rules["b"] != [2]int{1, 1} {
		t.Fatalf("model %+v", model)
	}
}

func TestRelevanceRatesFollowVerdictsAndSources(t *testing.T) {
	prompts, judgements := relevanceExample()
	model := countRelevance(prompts, judgements, time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))
	if model.Prompts != 3 || model.Pairs != 5 || model.Votes["request-pattern+pack-match"] != [2]int{2, 2} || model.Votes[sourcePackMatch] != [2]int{0, 3} || model.Rules["a"] != [2]int{2, 2} || model.Kinds["a investigate"] != [2]int{2, 2} || model.Kinds["b implement"] != [2]int{0, 1} || model.Rules["x"] != [2]int{} {
		t.Fatalf("model %+v", model)
	}
	picks := map[string][]string{sourceRequestPattern: {"a", "d"}, sourcePackMatch: {"a", "b", "d", "e"}}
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
		if _, _, got := model.rates(picks, tc.id, tc.kind); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("rate(%s, %q) = %v, want %v", tc.id, tc.kind, got, tc.want)
		}
	}
}

func TestLearningJobCountsRelevance(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t)
	s := testStore(t)
	key := learningProjectKey("/work/shop")
	prompts, judgements := relevanceExample()
	now := movableClock(s, halfDayStart)
	for i := range prompts {
		prompts[i].At = halfDayStart.UTC().Format(time.RFC3339)
	}
	if err := os.MkdirAll(s.learningProjectPath(key), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONLines(s.learningProjectPath(key, "prompts.jsonl"), prompts); err != nil {
		t.Fatal(err)
	}
	var labels []ruleJudgement
	for _, id := range []string{"p1", "p2", "p3"} {
		labels = append(labels, judgements[id])
	}
	if err := writeJSONLines(s.learningProjectPath(key, "verdicts.jsonl"), labels); err != nil {
		t.Fatal(err)
	}
	report := s.runLearningJob(context.Background(), learningConfig, true, nil)
	model := s.loadRelevanceRates()
	if model == nil || model.Pairs != 5 || model.Kinds[ruleTypeKey("a", requestInvestigate)] != [2]int{2, 2} || model.Kinds[ruleTypeKey("b", requestImplement)] != [2]int{0, 1} || s.lastLearningRun().Counts.JudgedPairs != 5 {
		t.Fatalf("report %v, model %+v", report, model)
	}
	*now = now.Add(promptRetention + time.Hour)
	s.runLearningJob(context.Background(), learningConfig, true, nil)
	if s.loadRelevanceRates() != nil {
		t.Fatal("a model trained on expired prompts is still used")
	}
}
