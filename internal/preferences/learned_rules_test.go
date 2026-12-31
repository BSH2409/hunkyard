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
	"github.com/BSH2409/hunkyard/internal/vectors"
)

// learningExample has two rules offered alike, each relevant to
// one topic only, so nothing but the wording tells them apart.
func learningExample(backups, naming string, at time.Time) ([]loggedPrompt, []promptVerdict) {
	topics := []struct{ text, relevant string }{
		{"why did the nightly database backup %d not finish on the server", backups},
		{"rename the boolean method %d so its name reads as a question", naming},
	}
	var prompts []loggedPrompt
	var judgements []promptVerdict
	for i := range 40 {
		for n, topic := range topics {
			id := fmt.Sprintf("p%d-%d", i, n)
			prompts = append(prompts, loggedPrompt{ID: id, At: at.UTC().Format(time.RFC3339), Session: fmt.Sprintf("s%d", i), Kind: "question",
				Prompt: fmt.Sprintf(topic.text, i), Offered: map[string][]string{sourcePackMatch: {backups, naming}}})
			judgements = append(judgements, promptVerdict{ID: id, Judged: []string{backups, naming}, Relevant: []string{topic.relevant}})
		}
	}
	return prompts, judgements
}

func TestTheModelPicksTheRuleEarlierPromptsLikeThisNeeded(t *testing.T) {
	prompts, verdicts := learningExample("backups", "naming", halfDayStart)
	judgements := map[string]promptVerdict{}
	for _, j := range verdicts {
		judgements[j.ID] = j
	}
	known := map[string]bool{"backups": false, "naming": true}
	model := trainLearnedModel(prompts, judgements, known, halfDayStart)
	if model == nil || model.Pairs != 160 {
		t.Fatalf("model = %+v", model)
	}
	rules := []rule{{"id": "backups", "pack": "shared-ops"}, {"id": "naming"}}
	picks := map[string][]string{sourcePackMatch: {"backups", "naming"}}
	for prompt, want := range map[string]string{
		"the database backup on the server failed last night": "backups",
		"give this boolean method a name that reads better":   "naming",
	} {
		if got, _ := model.pick(picks, "question", prompt, rules, nil); !slices.Equal(got, []string{want}) {
			t.Errorf("%q picked %v, want %s", prompt, got, want)
		}
	}
	if trainLearnedModel(prompts[:learnedMinPrompts-1], judgements, known, halfDayStart) != nil {
		t.Error("trained on fewer prompts than the minimum")
	}
	if retired := trainLearnedModel(prompts, judgements, map[string]bool{"backups": false}, halfDayStart); retired == nil || retired.Pairs != 80 {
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

// keepLearningExample writes the example as a project's log and verdicts.
func keepLearningExample(t *testing.T, s *Store, ids map[string]string, at time.Time) (key string) {
	t.Helper()
	prompts, verdicts := learningExample(ids[backupRule], ids[predicateRule], at)
	key = learningProjectKey("/work/shop")
	if err := os.MkdirAll(s.learningProjectPath(key), 0o700); err != nil {
		t.Fatal(err)
	}
	var labels []promptLabel
	for _, prompt := range prompts {
		labels = append(labels, promptLabel{ID: prompt.ID, Kind: requestQuestion})
	}
	for _, err := range []error{
		writeJSONLines(s.learningProjectPath(key, "prompts.jsonl"), prompts),
		writeJSONLines(s.learningProjectPath(key, "verdicts.jsonl"), verdicts),
		writeJSONLines(s.learningProjectPath(key, "labels.jsonl"), labels),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return key
}

func trainedStore(t *testing.T) (*Store, map[string]string, *time.Time) {
	t.Helper()
	s := namingAndBackupStore(t)
	fakeLookPath(t)
	now := movableClock(s, halfDayStart)
	ids := storeRuleIDs(t, s)
	keepLearningExample(t, s, ids, halfDayStart)
	s.runLearningJob(context.Background(), learningConfig, true, nil)
	if s.loadLearnedModel() == nil {
		t.Fatal("no model was trained")
	}
	return s, ids, now
}

func TestTheModelScoresAPromptAsTheLogKeepsIt(t *testing.T) {
	s, ids, _ := trainedStore(t)
	model := s.loadLearnedModel()
	picks := map[string][]string{sourcePackMatch: {ids[backupRule], ids[predicateRule]}}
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

func TestTheModelReadsOnlyFilesWrittenTogether(t *testing.T) {
	s, _, _ := trainedStore(t)
	path := s.dataPath("rule-learning", "learned.bin")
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
		if s.loadLearnedModel() != nil {
			t.Errorf("%s was read with the model", name)
		}
	}
	if err := os.WriteFile(path, written, 0o600); err != nil {
		t.Fatal(err)
	}
	if s.loadLearnedModel() == nil {
		t.Error("the matching pair was not read")
	}
}

func TestPromptDataExpiresWithLearningOffOrNoNetwork(t *testing.T) {
	on := learningConfig
	for _, tc := range []struct {
		name      string
		global    config.Config
		connected bool
	}{
		{"off", config.Config{}, true},
		{"no network", on, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, now := trainedStore(t)
			fakeLookPath(t, "claude")
			setNetwork(t, tc.connected)
			asked := func(context.Context, []string, []string, string, []byte) ([]byte, error) {
				t.Error("a model was asked")
				return nil, nil
			}
			key := learningProjectKey("/work/shop")
			if layer, _ := s.loadProjectLayer(key); layer == nil {
				t.Fatal("the project has no layer to expire")
			}
			lastRun := s.lastLearningRun()
			s.runLearningJob(context.Background(), tc.global, false, asked)
			if s.promptDataExpired() || s.loadLearnedModel() == nil {
				t.Fatal("prompts within retention were dropped")
			}

			*now = now.Add(promptRetention + time.Hour)
			if !s.learningJobDue(tc.global) {
				t.Fatal("expired prompts do not make the job due")
			}
			s.runLearningJob(context.Background(), tc.global, false, asked)
			for _, name := range []string{"prompts.jsonl", "labels.jsonl", "verdicts.jsonl"} {
				if left := readJSONLines[map[string]any](s.learningProjectPath(key, name)); len(left) != 0 {
					t.Errorf("%s keeps %d entries", name, len(left))
				}
			}
			for _, name := range []string{"learned.json", "learned.bin", "relevance.json", "projects/" + key + "/layer.bin"} {
				if _, err := os.Stat(s.dataPath("rule-learning", name)); !os.IsNotExist(err) {
					t.Errorf("%s is still stored (%v)", name, err)
				}
			}
			if s.lastLearningRun() != lastRun {
				t.Error("dropping old prompts counted as the day's run")
			}
			if s.promptDataExpired() {
				t.Error("the job is still due")
			}
		})
	}
}
