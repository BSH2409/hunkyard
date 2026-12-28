package preferences

import (
	"context"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/vectors"
)

// pastPromptsExample has two rules every arm offers alike, each relevant to
// one topic only, so nothing but the wording tells them apart.
func pastPromptsExample(backups, naming string, at time.Time) ([]loggedPrompt, []ruleJudgement) {
	topics := []struct{ text, relevant string }{
		{"why did the nightly database backup %d not finish on the server", backups},
		{"rename the boolean method %d so its name reads as a question", naming},
	}
	var prompts []loggedPrompt
	var judgements []ruleJudgement
	for i := range 40 {
		for n, topic := range topics {
			id := fmt.Sprintf("p%d-%d", i, n)
			prompts = append(prompts, loggedPrompt{ID: id, At: at.UTC().Format(time.RFC3339), Session: fmt.Sprintf("s%d", i), Kind: "question",
				Prompt: fmt.Sprintf(topic.text, i), Picks: map[string][]string{packPromptPush: {backups, naming}}})
			judgements = append(judgements, ruleJudgement{ID: id, Judged: []string{backups, naming}, Relevant: []string{topic.relevant}})
		}
	}
	return prompts, judgements
}

func TestPastPromptsPicksTheRuleEarlierPromptsLikeThisNeeded(t *testing.T) {
	prompts, verdicts := pastPromptsExample("backups", "naming", halfDayStart)
	judgements := map[string]ruleJudgement{}
	for _, j := range verdicts {
		judgements[j.ID] = j
	}
	known := map[string]bool{"backups": false, "naming": true}
	model := trainPastPrompts(prompts, judgements, known, halfDayStart)
	if model == nil || model.Pairs != 160 {
		t.Fatalf("model = %+v", model)
	}
	rules := []rule{{"id": "backups", "pack": "shared-ops"}, {"id": "naming"}}
	picks := map[string][]string{packPromptPush: {"backups", "naming"}, packShadowRerank: {"unvoted"}}
	for prompt, want := range map[string]string{
		"the database backup on the server failed last night": "backups",
		"give this boolean method a name that reads better":   "naming",
	} {
		if got, _ := model.pick(picks, "question", prompt, rules, nil); !slices.Equal(got, []string{want}) {
			t.Errorf("%q picked %v, want %s", prompt, got, want)
		}
	}
	if trainPastPrompts(prompts[:pastPromptsMinimum-1], judgements, known, halfDayStart) != nil {
		t.Error("trained on fewer prompts than the minimum")
	}
	if retired := trainPastPrompts(prompts, judgements, map[string]bool{"backups": false}, halfDayStart); retired == nil || retired.Pairs != 80 {
		t.Errorf("a retired rule was trained on: %+v", retired)
	}
}

func TestFitLogisticFindsTheSeparatingFeature(t *testing.T) {
	var examples [][]float64
	var positive []bool
	for i := range 200 {
		examples = append(examples, []float64{float64(i % 10), 7, float64(i % 3)})
		positive = append(positive, i%10 >= 5)
	}
	weights, intercept := fitLogistic(examples, positive, 1, 25)
	chance := func(x float64) float64 { return chanceOf(intercept + weights[0]*x + weights[1]*7 + weights[2]) }
	if chance(9) < 0.9 || chance(0) > 0.1 || math.Abs(weights[2]) > 0.3 || math.Abs(weights[1]) > 1e-9 {
		t.Fatalf("weights %v, intercept %v", weights, intercept)
	}
}

func TestPastPromptsArmLogsItsPicksOnceTheJobHasTrainedIt(t *testing.T) {
	const renaming = "give this boolean method a name that reads better"
	for _, tc := range []struct {
		name, arms, prompt      string
		trained, recorded, kept bool
	}{
		{"like the prompts that needed the rule", `"push","intent-model","past-prompts"`, renaming, true, true, true},
		{"like the prompts that did not", `"push","intent-model","past-prompts"`, "the nightly database backup on the server did not finish", true, true, false},
		{"not trained yet", `"push","intent-model","past-prompts"`, renaming, false, false, false},
		{"switched off", `"push","intent-model","rerank"`, renaming, true, false, false},
		{"without intent-model", `"push","past-prompts","rerank"`, renaming, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			fakeLookPath(t)
			s, read := vectorArmStore(t, tc.arms)
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", packPromptPull)
			now := movableClock(s, halfDayStart)
			ids := storeRuleIDs(t, s)
			job := func() {
				s.runIntentModelJob(context.Background(), config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}, true, nil)
			}
			if tc.trained {
				logPastPrompts(t, s, ids, halfDayStart)
				job()
			}
			cwd := t.TempDir()
			sent := promptContextIn(t, s, "s1", cwd, tc.prompt)
			repo, _ := RepositoryKey(cwd)
			logged := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
			measured := slices.ContainsFunc(eventsOf(read(), "pack_shadow"), func(e map[string]any) bool {
				return e["shadow_mode"] == packShadowPastPrompts || e["shadow_mode"] == packShadowRerank && !strings.Contains(tc.arms, "intent-model")
			})
			if measured != tc.recorded {
				t.Fatalf("measured %v, want %v", measured, tc.recorded)
			}
			if !strings.Contains(tc.arms, "intent-model") {
				return
			}
			if len(logged) != 1 {
				t.Fatalf("logged %d prompts, want 1", len(logged))
			}
			picked, recorded := logged[0].Picks[packShadowPastPrompts]
			if !slices.Contains(logged[0].Picks[packPromptPush], ids[predicateRule]) || !strings.Contains(sent, predicateRule) {
				t.Fatalf("push or live did not offer the rule: %v, sent %q", logged[0].Picks, sent)
			}
			if recorded != tc.recorded || slices.Contains(picked, ids[predicateRule]) != tc.kept {
				t.Fatalf("past-prompts %v (recorded %v) from %v", picked, recorded, logged[0].Picks)
			}
			*now = now.Add(intentPromptRetention + time.Hour)
			job()
			if s.loadPastPrompts() != nil {
				t.Fatal("a model trained on expired prompts is still used")
			}
			if _, err := os.Stat(s.dataPath("intent-model", "past_prompts.bin")); !os.IsNotExist(err) {
				t.Fatalf("vectors of expired prompts are still stored (%v)", err)
			}
		})
	}
}

// logPastPrompts writes the example as a project's log and verdicts.
func logPastPrompts(t *testing.T, s *Store, ids map[string]string, at time.Time) (key string) {
	t.Helper()
	prompts, verdicts := pastPromptsExample(ids[backupRule], ids[predicateRule], at)
	key = intentProjectKey("/work/shop")
	if err := os.MkdirAll(s.intentProjectPath(key), 0o700); err != nil {
		t.Fatal(err)
	}
	var labels []promptLabel
	for _, prompt := range prompts {
		labels = append(labels, promptLabel{ID: prompt.ID, Intent: requestQuestion})
	}
	for _, err := range []error{
		writeJSONLines(s.intentProjectPath(key, "prompts.jsonl"), prompts),
		writeJSONLines(s.intentProjectPath(key, "rule_labels.jsonl"), verdicts),
		writeJSONLines(s.intentProjectPath(key, "labels.jsonl"), labels),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return key
}

func trainedPastPrompts(t *testing.T) (*Store, map[string]string, *time.Time) {
	t.Helper()
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t)
	s, _ := vectorArmStore(t, `"push","intent-model","past-prompts"`)
	now := movableClock(s, halfDayStart)
	ids := storeRuleIDs(t, s)
	logPastPrompts(t, s, ids, halfDayStart)
	s.runIntentModelJob(context.Background(), config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}, true, nil)
	if s.loadPastPrompts() == nil {
		t.Fatal("no model was trained")
	}
	return s, ids, now
}

func TestPastPromptsScoresAPromptAsTheLogKeepsIt(t *testing.T) {
	s, ids, _ := trainedPastPrompts(t)
	model := s.loadPastPrompts()
	picks := map[string][]string{packPromptPush: {ids[backupRule], ids[predicateRule]}}
	const renaming = "give this boolean method a name that reads better "
	for name, prompt := range map[string]string{
		"a link":              renaming + "https://example.com/nightly/database/backup/server/finish",
		"text past the limit": strings.Repeat(renaming, 30) + strings.Repeat("the nightly database backup on the server did not finish ", 60),
	} {
		kept := loggedExcerpt(prompt)
		if kept == strings.TrimSpace(prompt) {
			t.Fatalf("%s: the log keeps the prompt whole", name)
		}
		got, _ := model.pick(picks, "question", prompt, nil, nil)
		want, _ := model.pick(picks, "question", kept, nil, nil)
		if !slices.Equal(got, want) || !slices.Equal(got, []string{ids[predicateRule]}) {
			t.Errorf("%s: picked %v, and %v for the logged text", name, got, want)
		}
	}
	if got, scorable := model.pick(picks, "question", "", nil, nil); scorable {
		t.Errorf("picked %v for a prompt the log leaves out", got)
	}
}

func TestPastPromptsReadsOnlyFilesWrittenTogether(t *testing.T) {
	s, _, _ := trainedPastPrompts(t)
	path := s.dataPath("intent-model", "past_prompts.bin")
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := decodeVectorFile(written)
	if err != nil {
		t.Fatal(err)
	}
	for name, vectorsFile := range map[string][]byte{
		"vectors of a later run": encodeVectorFile(entries[1:], vectors.Dimensions()),
		"a file cut short":       written[:len(written)-1],
	} {
		if err := os.WriteFile(path, vectorsFile, 0o600); err != nil {
			t.Fatal(err)
		}
		if s.loadPastPrompts() != nil {
			t.Errorf("%s was read with the model", name)
		}
	}
	if err := os.WriteFile(path, written, 0o600); err != nil {
		t.Fatal(err)
	}
	if s.loadPastPrompts() == nil {
		t.Error("the matching pair was not read")
	}
}

func TestPromptDataExpiresWithTheArmOffOrNoNetwork(t *testing.T) {
	on := config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}
	for _, tc := range []struct {
		name      string
		global    config.Config
		connected bool
	}{
		{"arm off", config.Config{}, true},
		{"no network", on, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, now := trainedPastPrompts(t)
			fakeLookPath(t, "claude")
			setNetwork(t, tc.connected)
			asked := func(context.Context, []string, []string, string, []byte) ([]byte, error) {
				t.Error("a model was asked")
				return nil, nil
			}
			key := intentProjectKey("/work/shop")
			if s.loadIntentProject(key).Layer == nil {
				t.Fatal("the project has no layer to expire")
			}
			lastRun := s.lastIntentModelRun()
			s.runIntentModelJob(context.Background(), tc.global, false, asked)
			if s.promptDataExpired() || s.loadPastPrompts() == nil {
				t.Fatal("prompts within retention were dropped")
			}

			*now = now.Add(intentPromptRetention + time.Hour)
			if !s.intentModelJobDue(tc.global) {
				t.Fatal("expired prompts do not make the job due")
			}
			s.runIntentModelJob(context.Background(), tc.global, false, asked)
			for _, name := range []string{"prompts.jsonl", "labels.jsonl", "rule_labels.jsonl"} {
				if left := readJSONLines[map[string]any](s.intentProjectPath(key, name)); len(left) != 0 {
					t.Errorf("%s keeps %d entries", name, len(left))
				}
			}
			for _, name := range []string{"past_prompts.json", "past_prompts.bin", "rerank.json", "projects/" + key + "/layer.bin"} {
				if _, err := os.Stat(s.dataPath("intent-model", name)); !os.IsNotExist(err) {
					t.Errorf("%s is still stored (%v)", name, err)
				}
			}
			if s.lastIntentModelRun() != lastRun {
				t.Error("dropping old prompts counted as the day's run")
			}
			if s.promptDataExpired() {
				t.Error("the job is still due")
			}
		})
	}
}
