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
	learnedTyped   = "Read the run's logs before proposing a cause"
	learnedWorded  = "Backfill a database column in batches"
	learnedProven  = "Prefer domain names for database columns."
	learnedRare    = "Add an index for each foreign key column in a database migration."
	learnedUnknown = "Name a database migration after the table it changes."
	learnedCore    = "Apply naming-analyzer"

	investigation = "why is the database migration for this table failing since this morning"
)

// turnLearningOn is the user's home with rule learning on.
func turnLearningOn(t *testing.T) {
	t.Helper()
	testutil.SetHome(t, t.TempDir())
	setGlobalConfig(t, `{"preferences_rule_learning": true}`)
}

func setGlobalConfig(t *testing.T, settings string) {
	t.Helper()
	if err := os.WriteFile(config.GlobalConfigPath(), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
}

// learningStore has rule learning on, a pack rule sent for the request type, a
// pack rule only the prompt's words pick, a personal rule often judged
// relevant, one never, one not judged yet, and a core rule never judged
// relevant. The rates it returns are not saved.
func learningStore(t *testing.T) (*Store, *relevanceRates) {
	t.Helper()
	turnLearningOn(t)
	s := testStore(t)
	s.hostKind = "claude"
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "investigation", map[string]string{
		"evidence": "---\nsurface: reviews\ntier: prompt\n---\n- [inspect-run-evidence] " + learnedTyped + " when diagnosing a failure.\n",
		"backfill": "---\nsurface: database\ntier: prompt\n---\n- [batch-backfill] " + learnedWorded + " during a migration.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	for _, directive := range []string{learnedProven, learnedRare, learnedUnknown} {
		captureRule(t, s, directive, "database")
	}
	captureCoreRule(t, s)
	often, never := [2]int{30, 30}, [2]int{0, 40}
	votes := map[string][2]int{}
	for _, sources := range []string{"matched", "matched+pack-match", "matched+nearest-rules", "matched+pack-match+nearest-rules"} {
		votes[sources] = [2]int{10, 100}
	}
	return s, &relevanceRates{Pairs: 1, Votes: votes, Rules: map[string][2]int{
		packRuleID("shared-investigation", "inspect-run-evidence"): often,
		packRuleID("shared-investigation", "batch-backfill"):       often,
		textField(storedRule(t, s, learnedProven)["id"]):           often,
		textField(storedRule(t, s, learnedRare)["id"]):             never,
		textField(storedRule(t, s, learnedCore)["id"]):             never,
	}}
}

// saveLearned saves a model that scores a rule by its rate for the request
// type alone. Saving the rates beside it would make standing rules of them.
func saveLearned(t *testing.T, s *Store, rates *relevanceRates) {
	t.Helper()
	model := &learnedModel{Pairs: 1, Weights: make([]float64, learnedFeatureCount()), judgedEvidence: judgedEvidence{Rates: *rates}}
	model.Weights[2] = 1
	if err := ensureDirectory(s.dataPath("rule-learning")); err != nil {
		t.Fatal(err)
	}
	pass := &learningPass{store: s}
	if pass.saveLearnedModel(model); pass.run.Outcome == "failed" {
		t.Fatal("learned model not written")
	}
}

func saveRates(t *testing.T, s *Store, rates *relevanceRates) {
	t.Helper()
	if err := ensureDirectory(s.dataPath("rule-learning")); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(rates)
	if err := os.WriteFile(s.dataPath("rule-learning", "relevance.json"), encoded, 0o600); err != nil {
		t.Fatal(err)
	}
}

func promptContextIn(t *testing.T, s *Store, session, cwd, prompt string) string {
	t.Helper()
	response := hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": session, "cwd": cwd, "prompt": prompt})
	return textField(record(response["hookSpecificOutput"])["additionalContext"])
}

func loggedPromptsIn(t *testing.T, s *Store, cwd string) []loggedPrompt {
	t.Helper()
	repo, err := RepositoryKey(cwd)
	if err != nil {
		t.Fatal(err)
	}
	return readJSONLines[loggedPrompt](s.learningProjectPath(learningProjectKey(repo), "prompts.jsonl"))
}

func TestPromptsGetTheRulesLearningChooses(t *testing.T) {
	own := []string{learnedProven, learnedRare, learnedUnknown, learnedCore}
	withTyped := append([]string{learnedTyped}, own...)
	all := append([]string{learnedWorded}, withTyped...)
	for _, tc := range []struct {
		name, settings, prompt string
		isTrained              bool
		want                   []string
		choice                 string
	}{
		{"on", `{"preferences_rule_learning":true}`, investigation, true, all, choiceScored},
		{"on with no model yet", `{"preferences_rule_learning":true}`, investigation, false, withTyped, choiceNoModel},
		{"on, with a prompt that is not kept", `{"preferences_rule_learning":true}`, investigation + " with password=hunter2hunter2", true, withTyped, choiceUnscorable},
		{"off", `{"preferences_rule_learning":false}`, investigation, true, own, ""},
		{"not asked yet", `{}`, investigation, true, own, ""},
		{"settings of earlier builds", `{"preferences_pack_delivery":"push"}`, investigation, true, own, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, rates := learningStore(t)
			setGlobalConfig(t, tc.settings)
			read := telemetryOn(t)
			if tc.isTrained {
				saveLearned(t, s, rates)
			}
			cwd := t.TempDir()
			sent, state := promptContextIn(t, s, "s1", cwd, tc.prompt), s.loadSession("s1")
			for _, directive := range all {
				want := slices.Contains(tc.want, directive)
				if strings.Contains(sent, directive) != want || state.isPresent(storedRule(t, s, directive)) != want {
					t.Errorf("sent or recorded %q: %v, want %v", directive, !want, want)
				}
			}
			if repeated := promptContextIn(t, s, "s1", cwd, tc.prompt); repeated != "" {
				t.Errorf("sent more for the same prompt: %q", repeated)
			}
			if short := promptContextIn(t, s, "s1", cwd, "why migration failing"); tc.choice != choiceUnscorable && short != "" {
				t.Errorf("sent more for a short prompt: %q", short)
			}
			if tc.choice == "" {
				if _, err := os.Stat(s.dataPath("rule-learning", "projects")); !os.IsNotExist(err) || len(eventsOf(read(), "prompt_choice")) > 0 {
					t.Errorf("prompts were kept with rule learning off: %v", err)
				}
				return
			}
			event := eventsOf(read(), "prompt_choice")[0]
			if event["choice"] != tc.choice || event["own_rules"] != float64(4) || event["pack_rules"] != float64(2) {
				t.Errorf("recorded %v, want %s of 4 own and 2 pack rules", event, tc.choice)
			}
		})
	}
}

// captureSteps adds more long database rules than one prompt's budget holds.
func captureSteps(t *testing.T, s *Store) (ids []string) {
	t.Helper()
	for i := range 14 {
		captureRule(t, s, fmt.Sprintf("In database migration step %d, %s.", i, strings.Repeat("describe the table and its columns ", 9)), "database")
	}
	for i := range 14 {
		ids = append(ids, textField(storedRule(t, s, fmt.Sprintf("step %d,", i))["id"]))
	}
	return ids
}

func TestTheLogKeepsEveryMatchWhateverWasSent(t *testing.T) {
	s, rates := learningStore(t)
	steps := captureSteps(t, s)
	for _, id := range steps {
		rates.Rules[id] = [2]int{0, 40}
	}
	saveLearned(t, s, rates)
	cwd := t.TempDir()
	sent := promptContextIn(t, s, "s1", cwd, investigation)
	logged := loggedPromptsIn(t, s, cwd)
	if len(logged) != 1 || logged[0].Prompt != investigation || logged[0].Host != "claude" || logged[0].Session == "s1" {
		t.Fatalf("logged %+v", logged)
	}
	for _, source := range ruleSources {
		if _, asked := logged[0].Offered[source]; !asked {
			t.Errorf("%s offered nothing", source)
		}
	}
	missing := 0
	for i, id := range steps {
		if !slices.Contains(logged[0].Offered[sourceMatched], id) {
			t.Errorf("the matches leave out step %d", i)
		}
		wasSent := strings.Contains(sent, fmt.Sprintf("step %d,", i))
		if slices.Contains(logged[0].Delivery.InContext, id) != wasSent {
			t.Errorf("step %d: sent %v, but logged otherwise", i, wasSent)
		}
		if !wasSent {
			missing++
		}
	}
	if missing == 0 {
		t.Fatal("every step fitted the budget")
	}
}

func TestAScoredRuleIsSentWhenOtherMatchesFillTheBudget(t *testing.T) {
	for _, step := range []int{0, 7, 13} {
		t.Run(fmt.Sprintf("step %d", step), func(t *testing.T) {
			s, rates := learningStore(t)
			rates.Rules[captureSteps(t, s)[step]] = [2]int{40, 40}
			saveLearned(t, s, rates)
			cwd := t.TempDir()
			first, second := promptContextIn(t, s, "s1", cwd, investigation), promptContextIn(t, s, "s1", cwd, investigation)
			if !strings.Contains(first, fmt.Sprintf("step %d,", step)) || !strings.Contains(first, "did not fit") {
				t.Fatalf("want the chosen step, and a notice for those left out: %q", first)
			}
			for i := range 14 {
				if strings.Count(first+second, fmt.Sprintf("step %d,", i)) != 1 {
					t.Errorf("step %d was not sent exactly once over two prompts", i)
				}
			}
		})
	}
}

func TestClassicDeliveryKeepsTheRulesLearningLoaded(t *testing.T) {
	t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", "classic")
	s, rates := learningStore(t)
	id := textField(storedRule(t, s, learnedWorded)["id"])
	rates.Rules[id] = [2]int{1, 40}
	rates.Kinds = map[string][2]int{ruleRequestTypeKey(id, requestInvestigate): {20, 20}, ruleRequestTypeKey(id, requestImplement): {0, 20}}
	saveLearned(t, s, rates)
	const implement = "add the missing column to the database table and update the model"
	cwd := t.TempDir()
	if sent := promptContextIn(t, s, "other", cwd, implement); strings.Contains(sent, learnedWorded) {
		t.Fatalf("the rule is relevant to every kind of request: %q", sent)
	}
	for _, prompt := range []string{investigation, implement, investigation} {
		if sent := promptContextIn(t, s, "s1", cwd, prompt); strings.Count(sent, learnedWorded) != 1 {
			t.Errorf("%q: want the loaded rule once: %q", prompt, sent)
		}
	}
}

func TestLearningLeavesOutOverruledPackRules(t *testing.T) {
	for _, isTrained := range []bool{true, false} {
		for _, isSettled := range []bool{false, true} {
			t.Run(fmt.Sprintf("trained %v settled %v", isTrained, isSettled), func(t *testing.T) {
				s, rates := learningStore(t)
				if isSettled {
					settleAgainstPack(t, s, textField(storedRule(t, s, learnedProven)["id"]), textField(storedRule(t, s, learnedTyped)["id"]))
				}
				if isTrained {
					saveLearned(t, s, rates)
				}
				if sent := promptContextIn(t, s, "s1", t.TempDir(), investigation); strings.Contains(sent, learnedTyped) == isSettled {
					t.Fatalf("overruled %v, sent %q", isSettled, sent)
				}
			})
		}
	}
}

func TestLearningGivesItsPlacesToRulesTheContextLacks(t *testing.T) {
	turnLearningOn(t)
	s := testStore(t)
	counts := map[string][2]int{}
	for i := range learnedLimit {
		directive := fmt.Sprintf("Check database table %d first.", i)
		captureRule(t, s, directive, "database")
		counts[textField(storedRule(t, s, directive)["id"])] = [2]int{90, 90}
	}
	captureRule(t, s, learnedProven, "database")
	kinds := map[string][2]int{ruleRequestTypeKey(textField(storedRule(t, s, learnedProven)["id"]), requestInvestigate): {20, 20}}
	rates := &relevanceRates{Pairs: 1, Rules: counts, Kinds: kinds}
	saveLearned(t, s, rates)
	saveRates(t, s, rates)
	cwd := t.TempDir()
	sessionStartFrom(t, s, cwd, "startup")
	if sent := promptContextIn(t, s, "s1", cwd, investigation); !strings.Contains(sent, learnedProven) || strings.Contains(sent, "Check database table") {
		t.Fatalf("want only the rule the context lacks: %q", sent)
	}
}
