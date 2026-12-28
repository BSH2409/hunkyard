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

// writeScoringModels gives both scored deliveries the same rates; past-prompts
// scores by a rule's rate for the request type alone.
func writeScoringModels(t *testing.T, s *Store, model *rerankModel) {
	t.Helper()
	writeRerankModel(t, s, model)
	past := &pastPromptsModel{Pairs: 1, Weights: make([]float64, pastPromptsFeatures()), pastPromptsEvidence: pastPromptsEvidence{Rates: *model}}
	past.Weights[2] = 1
	growth := &intentModelGrowth{store: s}
	if growth.savePastPrompts(past); growth.run.Outcome == "failed" {
		t.Fatal("past-prompts model not written")
	}
}

func writeRerankModel(t *testing.T, s *Store, model *rerankModel) {
	t.Helper()
	writeTrainedModel(t, s, "rerank.json", model)
}

func writeTrainedModel(t *testing.T, s *Store, name string, model any) {
	t.Helper()
	encoded, err := json.Marshal(model)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.dataPath("intent-model"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.dataPath("intent-model", name), encoded, 0o600); err != nil {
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
		{"past-prompts", packShadowPastPrompts, func(m *rerankModel) *rerankModel { return m }, []string{scoredTyped, scoredPushed, scoredProven, scoredUnknown, scoredCore}},
		{"rerank", packShadowRerank, func(m *rerankModel) *rerankModel { return m }, []string{scoredTyped, scoredPushed, scoredProven, scoredUnknown, scoredCore}},
		{"past-prompts with no model", packShadowPastPrompts, nil, unscored},
		{"rerank with no model", packShadowRerank, nil, unscored},
		{"pull, the default", "", func(m *rerankModel) *rerankModel { return m }, []string{scoredProven, scoredRare, scoredUnknown, scoredCore}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", tc.mode)
			s, model := scoredStore(t)
			if tc.model != nil {
				writeScoringModels(t, s, tc.model(model))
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
	for _, tc := range []struct {
		mode      string
		delivered float64
	}{{packPromptPull, 4}, {packShadowPastPrompts, 5}, {packShadowRerank, 5}} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", tc.mode)
			s, model := scoredStore(t)
			read := telemetryOn(t)
			writeScoringModels(t, s, model)
			if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":["push","intent-model","rerank","past-prompts"]}`), 0o600); err != nil {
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
			if delivered := onlyEvent(t, read(), "delivery"); delivered["rules"] != tc.delivered {
				t.Errorf("delivered %v rules, want %v", delivered["rules"], tc.delivered)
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

func TestScoredDeliveryBudgetsOnlyTheRulesItSends(t *testing.T) {
	for _, mode := range []string{packShadowPastPrompts, packShadowRerank} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", mode)
			s, model := scoredStore(t)
			for i, id := range captureSteps(t, s) {
				model.Rules[id] = [2]int{0, 40}
				if i == 0 {
					model.Rules[id] = [2]int{40, 40}
				}
			}
			writeScoringModels(t, s, model)
			sent := promptContextIn(t, s, "s1", t.TempDir(), "why is the database migration for this table failing since this morning")
			if !strings.Contains(sent, "step 0,") || strings.Contains(sent, "step 1,") || strings.Contains(sent, "did not fit") {
				t.Fatalf("want the one relevant step and no notice: %q", sent)
			}
		})
	}
}

func TestScoredDeliveryLogsAndMeasuresTheRulesOnlyScoringBroughtIn(t *testing.T) {
	for _, mode := range []string{packShadowPastPrompts, packShadowRerank} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", mode)
			s, model := scoredStore(t)
			telemetryOn(t)
			steps := captureSteps(t, s)
			for _, id := range steps {
				model.Rules[id] = [2]int{0, 40}
			}
			model.Rules[steps[0]] = [2]int{40, 40}
			writeScoringModels(t, s, model)
			if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":["intent-model","rerank","past-prompts"]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			if sent := promptContextIn(t, s, "s1", cwd, "why is the database migration for this table failing since this morning"); !strings.Contains(sent, "step 0,") {
				t.Fatalf("the relevant step was not sent: %q", sent)
			}
			repo, _ := RepositoryKey(cwd)
			logged := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
			if len(logged) != 1 {
				t.Fatalf("logged %d prompts, want 1", len(logged))
			}
			for i, id := range steps {
				if !slices.Contains(logged[0].Picks[ruleJudgeLiveArm], id) {
					t.Errorf("live's picks leave out step %d, which matched", i)
				}
			}
			if !slices.Contains(logged[0].Picks[mode], steps[0]) {
				t.Errorf("the %s arm leaves out the step its delivery sent", mode)
			}
		})
	}
}

func TestScoredDeliverySendsTheSameWhateverShadowsAreConfigured(t *testing.T) {
	const prompt = "why is the database migration for this table failing since this morning"
	for _, mode := range []string{packShadowPastPrompts, packShadowRerank} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", mode)
			s, _ := scoredStore(t)
			telemetryOn(t)
			writeScoringModels(t, s, &rerankModel{Pairs: 1, Votes: map[string][2]int{
				"live+push": {0, 100}, "live+push+vector-push": {0, 100},
				"live+push+pull": {100, 100}, "live+push+vector-push+pull": {100, 100},
			}})
			cwd := t.TempDir()
			unmeasured := promptContextIn(t, s, "s1", cwd, prompt)
			encoded, _ := json.Marshal(map[string]any{"preferences_pack_shadow": config.PreferencesPackShadowModes})
			if err := os.WriteFile(config.GlobalConfigPath(), encoded, 0o600); err != nil {
				t.Fatal(err)
			}
			if measured := promptContextIn(t, s, "s2", cwd, prompt); measured != unmeasured {
				t.Fatalf("with every shadow on: %q\nwith none: %q", measured, unmeasured)
			}
		})
	}
}

func TestClassicScoredDeliveryKeepsTheRulesASessionLoaded(t *testing.T) {
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", packShadowRerank)
	t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", "classic")
	s, model := scoredStore(t)
	id := textField(storedRule(t, s, scoredProven)["id"])
	model.Rules[id] = [2]int{1, 40}
	model.Kinds = map[string][2]int{rerankKindKey(id, requestInvestigate): {20, 20}, rerankKindKey(id, requestImplement): {0, 20}}
	writeScoringModels(t, s, model)
	const investigate, implement = "why is the database migration for this table failing since this morning", "add the missing column to the database table and update the model"
	cwd := t.TempDir()
	if sent := promptContextIn(t, s, "other", cwd, implement); strings.Contains(sent, scoredProven) {
		t.Fatalf("the rule is relevant to every kind of request: %q", sent)
	}
	for _, prompt := range []string{investigate, implement, investigate} {
		sent := promptContextIn(t, s, "s1", cwd, prompt)
		if strings.Count(sent, scoredProven) != 1 || strings.Contains(sent, scoredRare) {
			t.Errorf("%q: want the loaded rule once and no rule held back: %q", prompt, sent)
		}
	}
}

func TestPromptDeliveriesLeaveOutOverruledPackRules(t *testing.T) {
	for _, tc := range []struct{ mode, overruled, prompt string }{
		{packShadowRerank, scoredPushed, "Backfill a database column in batches during a migration."},
		{packShadowIntentModel, scoredTyped, "why is the database migration for this table failing since this morning"},
		{packShadowPastPrompts, scoredTyped, "why is the database migration for this table failing since this morning"},
	} {
		for _, settled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s settled %v", tc.mode, settled), func(t *testing.T) {
				t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", tc.mode)
				s, model := scoredStore(t)
				pack, mine := textField(storedRule(t, s, tc.overruled)["id"]), textField(storedRule(t, s, scoredProven)["id"])
				if settled {
					settleAgainstPack(t, s, mine, pack)
				}
				writeScoringModels(t, s, model)
				if sent := promptContextIn(t, s, "s1", t.TempDir(), tc.prompt); strings.Contains(sent, tc.overruled) == settled {
					t.Fatalf("overruled %v, sent %q", settled, sent)
				}
			})
		}
	}
}

func TestRerankDeliveryAddsNoUnjudgedRuleWhateverArmsTrainedIt(t *testing.T) {
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", packShadowRerank)
	s, _ := scoredStore(t)
	typed := packRuleID("shared-investigation", "inspect-run-evidence")
	model := &rerankModel{Pairs: 1, Votes: map[string][2]int{ruleJudgeLiveArm: {0, 200}, packShadowIntentModel: {100, 100}}, Rules: map[string][2]int{typed: {100, 100}}}
	writeScoringModels(t, s, model)
	sent := promptContextIn(t, s, "s1", t.TempDir(), "why is the database migration for this table failing since this morning")
	if !strings.Contains(sent, scoredTyped) {
		t.Errorf("the rule judged relevant was held back: %q", sent)
	}
	if strings.Contains(sent, scoredPushed) {
		t.Errorf("sent a rule that neither matched nor was ever judged: %q", sent)
	}
}

func TestScoredDeliveryMeasuresOnlyTheConfiguredShadows(t *testing.T) {
	for _, mode := range []string{packShadowPastPrompts, packShadowRerank} {
		for _, shadows := range [][]string{{}, {packShadowIntentModel}} {
			t.Run(fmt.Sprint(mode, shadows), func(t *testing.T) {
				t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", mode)
				s, model := scoredStore(t)
				read := telemetryOn(t)
				writeScoringModels(t, s, model)
				encoded, _ := json.Marshal(map[string]any{"preferences_pack_shadow": shadows})
				if err := os.WriteFile(config.GlobalConfigPath(), encoded, 0o600); err != nil {
					t.Fatal(err)
				}
				promptContextIn(t, s, "s1", t.TempDir(), "why is the database migration for this table failing since this morning")
				var measured []string
				for _, event := range eventsOf(read(), "pack_shadow") {
					measured = append(measured, textField(event["shadow_mode"]))
				}
				if !slices.Equal(measured, shadows) && len(measured)+len(shadows) > 0 {
					t.Fatalf("measured %v, want %v", measured, shadows)
				}
			})
		}
	}
}

func TestScoredDeliveryGivesItsPlacesToRulesTheContextLacks(t *testing.T) {
	const prompt = "why is the database migration for this table failing since this morning"
	for mode, limit := range map[string]int{packShadowRerank: rerankLimit, packShadowPastPrompts: pastPromptsLimit} {
		t.Run(mode, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", mode)
			if err := os.WriteFile(config.GlobalConfigPath(), []byte(fmt.Sprintf(`{"preferences_standing_rules":%d}`, limit)), 0o600); err != nil {
				t.Fatal(err)
			}
			s := testStore(t)
			counts := map[string][2]int{}
			for i := range limit {
				directive := fmt.Sprintf("Check database table %d first.", i)
				captureRule(t, s, directive, "database")
				counts[textField(storedRule(t, s, directive)["id"])] = [2]int{90, 90}
			}
			captureRule(t, s, scoredProven, "database")
			lacked := textField(storedRule(t, s, scoredProven)["id"])
			counts[lacked] = [2]int{1, 40}
			kinds := map[string][2]int{rerankKindKey(lacked, requestInvestigate): {20, 20}}
			writeScoringModels(t, s, &rerankModel{Pairs: 1, Rules: counts, Kinds: kinds})
			cwd := t.TempDir()
			sessionStartFrom(t, s, cwd, "startup")
			sent := promptContextIn(t, s, "s1", cwd, prompt)
			if !strings.Contains(sent, scoredProven) || strings.Contains(sent, "Check database table") {
				t.Fatalf("want only the rule the context lacks: %q", sent)
			}
		})
	}
}

func TestPastPromptsDeliverySendsTheMatchesOfAPromptItCannotScore(t *testing.T) {
	const prompt = "why is the database migration for this table failing since this morning with password=hunter2hunter2"
	if loggedExcerpt(prompt) != "" {
		t.Fatal("the prompt can be scored")
	}
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", packShadowPastPrompts)
	s, model := scoredStore(t)
	writeScoringModels(t, s, model)
	sent := promptContextIn(t, s, "s1", t.TempDir(), prompt)
	for _, directive := range []string{scoredProven, scoredRare, scoredUnknown, scoredCore} {
		if !strings.Contains(sent, directive) {
			t.Errorf("%q was held back: %q", directive, sent)
		}
	}
}

func TestScoredDeliveryHoldsBackAnOwnRuleOnlyOnceVerdictsShowItIsRarelyNeeded(t *testing.T) {
	const prompt = "why is the database migration for this table failing since this morning"
	for _, tc := range []struct {
		name    string
		verdict [2]int
		sent    bool
	}{
		{"never judged", [2]int{0, 0}, true},
		{"too few verdicts", [2]int{0, 19}, true},
		{"enough verdicts, never needed", [2]int{0, 20}, false},
		{"needed one time in twenty", [2]int{5, 100}, true},
		{"needed less often", [2]int{4, 100}, false},
	} {
		for _, mode := range []string{packShadowRerank, packShadowPastPrompts} {
			t.Run(tc.name+", "+mode, func(t *testing.T) {
				t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", mode)
				s, model := scoredStore(t)
				model.Rules[textField(storedRule(t, s, scoredRare)["id"])] = tc.verdict
				writeScoringModels(t, s, model)
				if sent := promptContextIn(t, s, "s1", t.TempDir(), prompt); strings.Contains(sent, scoredRare) != tc.sent {
					t.Errorf("sent %v, want %v: %q", !tc.sent, tc.sent, sent)
				}
			})
		}
	}
}

func TestScoredDeliverySendsTheRuleItChoseWhenOtherMatchesFillTheBudget(t *testing.T) {
	for _, mode := range []string{packShadowRerank, packShadowPastPrompts} {
		for _, step := range []int{0, 7, 13} {
			t.Run(fmt.Sprintf("%s, step %d", mode, step), func(t *testing.T) {
				t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", mode)
				s, model := scoredStore(t)
				model.Rules[captureSteps(t, s)[step]] = [2]int{40, 40}
				writeScoringModels(t, s, model)
				cwd := t.TempDir()
				const prompt = "why is the database migration for this table failing since this morning"
				first, second := promptContextIn(t, s, "s1", cwd, prompt), promptContextIn(t, s, "s1", cwd, prompt)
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
}
