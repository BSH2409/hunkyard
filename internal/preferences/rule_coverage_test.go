package preferences

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestPromptChoiceSaysWhatChoseTheRulesAndCountsThoseHeldBack(t *testing.T) {
	const prompt = "why is the database migration for this table failing since this morning"
	for _, tc := range []struct {
		name, mode, prompt, choice string
		trained                    bool
		held, unjudged             float64
	}{
		{"pull", packPromptPull, prompt, choiceMatched, true, 0, 0},
		{"no model yet", packShadowPastPrompts, prompt, choiceNoModel, false, 0, 0},
		{"scored", packShadowPastPrompts, prompt, choiceScored, true, 2, 1},
		{"unscorable", packShadowPastPrompts, prompt + " with password=hunter2hunter2", choiceUnscorable, true, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", tc.mode)
			s, model := scoredStore(t)
			read := telemetryOn(t)
			if tc.trained {
				writeScoringModels(t, s, model)
			}
			if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":["intent-model"]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			promptContextIn(t, s, "s1", cwd, tc.prompt)
			event := onlyEvent(t, read(), "prompt_choice")
			if event["delivery"] != tc.mode || event["choice"] != tc.choice || event["held_back"] != tc.held || event["held_back_unjudged"] != tc.unjudged {
				t.Errorf("recorded %v", event)
			}
			if event["own_rules"] != float64(4) || event["pack_rules"] != float64(2) {
				t.Errorf("counted %v own and %v pack rules, want 4 and 2", event["own_rules"], event["pack_rules"])
			}
			if tc.choice != choiceScored {
				return
			}
			repo, _ := RepositoryKey(cwd)
			logged := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
			inContext := logged[0].Delivery.InContext
			for directive, want := range map[string]bool{scoredProven: true, scoredTyped: true, scoredRare: false, scoredUnknown: false} {
				if slices.Contains(inContext, textField(storedRule(t, s, directive)["id"])) != want {
					t.Errorf("%q logged as in context: %v, want %v", directive, !want, want)
				}
			}
		})
	}
}

func TestJudgeRunRecordsHowManyNeededRulesWereInContext(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	captureRule(t, s, predicateRule, "naming")
	captureRule(t, s, backupRule, "devops")
	backup := storeRuleIDs(t, s)[backupRule]
	read := telemetryOn(t)
	picks := map[string][]string{ruleJudgeLiveArm: {backup}}
	log := func(delivery *promptDelivery) {
		s.logIntentPrompt("/work/ops", "", "session", "check the nightly backup", "", "", nil, picks, delivery)
	}
	log(&promptDelivery{Mode: packShadowPastPrompts, Choice: choiceScored, InContext: []string{backup}})
	log(&promptDelivery{Mode: packShadowPastPrompts, Choice: choiceScored})
	log(nil)
	var seen []string
	global := config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}
	for range 2 {
		s.runIntentModelJob(context.Background(), global, true, judgeRunner(t, &seen))
	}
	event := onlyEvent(t, read(), "rule_coverage")
	if event["delivery"] != packShadowPastPrompts || event["choice"] != choiceScored || event["layer"] != "own" || event["prompts"] != float64(2) || event["needed"] != float64(2) || event["in_context"] != float64(1) {
		t.Errorf("recorded %v", event)
	}
}
