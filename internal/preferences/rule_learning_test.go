package preferences

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func runLearning(t *testing.T, s *Store, answer string, args ...string) (exit int, stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	exit = runLearningCLI(append(args, "--root", s.config.Root), strings.NewReader(answer), &out, &errs)
	return exit, out.String(), errs.String()
}

func TestLearningTurnsOnOnlyWhenTheUserAgrees(t *testing.T) {
	for _, tc := range []struct {
		name, answer string
		args, tools  []string
		on           bool
	}{
		{"agreed", "y\n", []string{"on"}, []string{"claude"}, true},
		{"declined", "n\n", []string{"on"}, []string{"claude"}, false},
		{"no answer", "", []string{"on"}, []string{"claude"}, false},
		{"agreed beforehand", "", []string{"on", "--yes"}, []string{"codex"}, true},
		{"nothing to judge with", "y\n", []string{"on"}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", "")
			fakeLookPath(t, tc.tools...)
			s := testStore(t)
			exit, _, terms := runLearning(t, s, tc.answer, tc.args...)
			global, _, err := config.LoadConfigFile(config.GlobalConfigPath())
			if err != nil || global.PreferencesRuleLearning != tc.on || (exit == 0) != tc.on {
				t.Fatalf("on %v, exit %d, %v; want on %v", global.PreferencesRuleLearning, exit, err, tc.on)
			}
			if len(tc.tools) > 0 && (!strings.Contains(terms, "30 days") || !strings.Contains(terms, "200 a day")) {
				t.Errorf("terms: %s", terms)
			}
			if !tc.on {
				return
			}
			if packPromptDelivery() != packShadowPastPrompts || global.StandingRules() != 25 {
				t.Errorf("delivery %s with %d standing rules", packPromptDelivery(), global.StandingRules())
			}
			if exit, line, _ := runLearning(t, s, "", "off"); exit != 0 || !strings.Contains(line, "off") || packPromptDelivery() != packPromptPull {
				t.Errorf("off: exit %d, %q, delivery %s", exit, line, packPromptDelivery())
			}
		})
	}
}

func TestLearningKeepsPromptsWithoutTelemetryAndWhateverTheDelivery(t *testing.T) {
	for _, tc := range []struct {
		settings, delivery string
		kept               int
	}{
		{`{}`, packPromptPull, 0},
		{`{"preferences_rule_learning":true}`, packShadowPastPrompts, 1},
		{`{"preferences_rule_learning":true,"preferences_pack_delivery":"pull"}`, packPromptPull, 1},
	} {
		t.Run(tc.settings, func(t *testing.T) {
			s, _ := scoredStore(t)
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", "")
			t.Setenv("HUNKYARD_TELEMETRY", "0")
			if err := os.WriteFile(config.GlobalConfigPath(), []byte(tc.settings), 0o600); err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			promptContextIn(t, s, "s1", cwd, "why is the database migration for this table failing since this morning")
			repo, _ := RepositoryKey(cwd)
			logged := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
			if len(logged) != tc.kept {
				t.Fatalf("kept %d prompts, want %d", len(logged), tc.kept)
			}
			if tc.kept == 0 {
				return
			}
			if logged[0].Delivery.Mode != tc.delivery {
				t.Errorf("logged delivery %s, want %s", logged[0].Delivery.Mode, tc.delivery)
			}
			for _, arm := range rerankArms {
				if _, ran := logged[0].Picks[arm]; !ran {
					t.Errorf("no picks from %s", arm)
				}
			}
		})
	}
}

func TestLearningStatusFollowsWhatWasJudged(t *testing.T) {
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		state     string
		isTrained bool
		loggedAgo time.Duration
		run       intentModelRun
	}{
		{learningCollecting, false, 5 * 24 * time.Hour, intentModelRun{Outcome: "success"}},
		{learningTooFew, false, 29 * 24 * time.Hour, intentModelRun{Outcome: "success"}},
		{learningActive, true, 5 * 24 * time.Hour, intentModelRun{Outcome: "success"}},
		{learningStopped, true, 5 * 24 * time.Hour, intentModelRun{Outcome: "failed", ErrorClass: "auth"}},
		{learningStopped, false, 5 * 24 * time.Hour, intentModelRun{Outcome: "skipped", ErrorClass: "no_labeller"}},
		{learningActive, true, 5 * 24 * time.Hour, intentModelRun{Outcome: "failed", ErrorClass: errorOffline}},
	} {
		t.Run(fmt.Sprint(tc.state, tc.run.ErrorClass), func(t *testing.T) {
			s, model := scoredStore(t)
			if tc.isTrained {
				writeScoringModels(t, s, model)
			}
			s.config.Clock = func() time.Time { return now.Add(-tc.loggedAgo) }
			s.logIntentPrompt("/work/shop", "", "session", "the totals look off", "", "", nil, nil, nil)
			s.config.Clock = func() time.Time { return now }
			encoded, _ := json.Marshal(tc.run)
			if err := os.WriteFile(s.dataPath("intent-model", "run.json"), encoded, 0o600); err != nil {
				t.Fatal(err)
			}
			if got := s.learningStatus(config.Config{PreferencesRuleLearning: true}); got.State != tc.state {
				t.Errorf("state %s, want %s", got.State, tc.state)
			}
		})
	}
}

func TestLearningOffForgetsOnlyWhenAsked(t *testing.T) {
	s, model := scoredStore(t)
	writeScoringModels(t, s, model)
	if exit, _, _ := runLearning(t, s, "", "off"); exit != 0 || s.loadPastPrompts() == nil {
		t.Fatalf("exit %d; off alone must keep what was learned", exit)
	}
	exit, _, _ := runLearning(t, s, "", "off", "--forget")
	if _, err := os.Stat(s.dataPath("intent-model")); exit != 0 || !os.IsNotExist(err) {
		t.Fatalf("exit %d, %v; want everything learned deleted", exit, err)
	}
}

func TestJudgingStopsAtTheDaysModelCalls(t *testing.T) {
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		day  string
		made int
		want int
	}{
		{"nothing left today", now.Local().Format("2006-01-02"), modelCallsPerDay, 0},
		{"one left today", now.Local().Format("2006-01-02"), modelCallsPerDay - 1, 1},
		{"spent yesterday", "2026-08-17", modelCallsPerDay, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			fakeLookPath(t, "claude")
			s := testStore(t)
			s.hostKind = "claude"
			s.config.Clock = func() time.Time { return now }
			captureRule(t, s, backupRule, "devops")
			s.logIntentPrompt("/work/ops", "", "session", "check the nightly backup", "", "", nil, map[string][]string{ruleJudgeLiveArm: {storeRuleIDs(t, s)[backupRule]}}, nil)
			encoded, _ := json.Marshal(intentModelRun{LocalDate: tc.day, CallsToday: tc.made})
			if err := os.WriteFile(s.dataPath("intent-model", "run.json"), encoded, 0o600); err != nil {
				t.Fatal(err)
			}
			var seen []string
			calls := 0
			judge := judgeRunner(t, &seen)
			counting := func(ctx context.Context, argv, env []string, dir string, input []byte) ([]byte, error) {
				calls++
				return judge(ctx, argv, env, dir, input)
			}
			s.runIntentModelJob(context.Background(), config.Config{PreferencesRuleLearning: true}, true, counting)
			if calls != tc.want {
				t.Errorf("made %d calls, want %d", calls, tc.want)
			}
		})
	}
}

func TestTurningLearningOffStopsTheRunAndForgetWaitsForIt(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	captureRule(t, s, backupRule, "devops")
	for i := range 3 * ruleJudgeBatch {
		s.logIntentPrompt("/work/ops", "", "session", fmt.Sprintf("check nightly backup number %d", i), "", "", nil, map[string][]string{ruleJudgeLiveArm: {storeRuleIDs(t, s)[backupRule]}}, nil)
	}
	if err := config.SaveSetting(ruleLearningSetting, "on"); err != nil {
		t.Fatal(err)
	}
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	calls, forgot := 0, make(chan int)
	var seen []string
	judge := judgeRunner(t, &seen)
	s.runIntentModelJob(context.Background(), global, false, func(ctx context.Context, argv, env []string, dir string, input []byte) ([]byte, error) {
		if calls++; calls == 1 {
			go func() {
				exit, _, _ := runLearning(t, s, "", "off", "--forget")
				forgot <- exit
			}()
			for ruleLearningOn() {
				time.Sleep(time.Millisecond)
			}
		}
		return judge(ctx, argv, env, dir, input)
	})
	if exit := <-forgot; exit != 0 {
		t.Errorf("off --forget during a run: exit %d", exit)
	}
	if _, err := os.Stat(s.dataPath("intent-model")); calls != 1 || !os.IsNotExist(err) {
		t.Errorf("%d calls after turning off, %v; want 1 call and nothing kept", calls, err)
	}
}

func TestPromptsExpireAfterLearningIsTurnedOff(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	s.config.Clock = func() time.Time { return time.Now().Add(-intentPromptRetention - time.Hour) }
	s.logIntentPrompt("/work/ops", "", "session", "check the nightly backup", "", "", nil, nil, nil)
	var out, errs bytes.Buffer
	if exit := Run([]string{"maintain", "--auto", "--root", s.config.Root}, strings.NewReader(""), &out, &errs); exit != 0 {
		t.Fatalf("exit %d: %s%s", exit, out.String(), errs.String())
	}
	if left := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey("/work/ops"), "prompts.jsonl")); len(left) != 0 {
		t.Errorf("%d expired prompts kept", len(left))
	}
}

func TestTheJudgeKeepsNoSessionOfThePrompts(t *testing.T) {
	for host, flag := range map[string]string{"claude": "--no-session-persistence", "codex": "--ephemeral"} {
		if argv := intentLabellerArgv(host); !slices.Contains(argv, flag) {
			t.Errorf("%s runs without %s: %v", host, flag, argv)
		}
	}
}
