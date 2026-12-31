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
			fakeLookPath(t, tc.tools...)
			s := testStore(t)
			exit, _, terms := runLearning(t, s, tc.answer, tc.args...)
			global, _, err := config.LoadConfigFile(config.GlobalConfigPath())
			if err != nil || global.RuleLearningEnabled() != tc.on || (exit == 0) != tc.on {
				t.Fatalf("on %v, exit %d, %v; want on %v", global.PreferencesRuleLearning, exit, err, tc.on)
			}
			if len(tc.tools) > 0 && (!strings.Contains(terms, "30 days") || !strings.Contains(terms, "200 a day")) {
				t.Errorf("terms: %s", terms)
			}
			if !tc.on {
				return
			}
			if exit, line, _ := runLearning(t, s, "", "off"); exit != 0 || !strings.Contains(line, "off") || ruleLearningOn() {
				t.Errorf("off: exit %d, %q", exit, line)
			}
			var asked bytes.Buffer
			if err := OfferLearning(strings.NewReader("y\n"), &asked); err != nil || asked.Len() > 0 || ruleLearningOn() {
				t.Errorf("setup asked again after off: %q, %v", asked.String(), err)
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
		run       learningRun
	}{
		{learningCollecting, false, 5 * 24 * time.Hour, learningRun{Outcome: "success"}},
		{learningTooFew, false, 29 * 24 * time.Hour, learningRun{Outcome: "success"}},
		{learningActive, true, 5 * 24 * time.Hour, learningRun{Outcome: "success"}},
		{learningStopped, true, 5 * 24 * time.Hour, learningRun{Outcome: "failed", ErrorClass: "auth"}},
		{learningStopped, false, 5 * 24 * time.Hour, learningRun{Outcome: "skipped", ErrorClass: "no_labeller"}},
		{learningActive, true, 5 * 24 * time.Hour, learningRun{Outcome: "failed", ErrorClass: errorOffline}},
	} {
		t.Run(fmt.Sprint(tc.state, tc.run.ErrorClass), func(t *testing.T) {
			s, model := learningStore(t)
			if tc.isTrained {
				saveLearned(t, s, model)
			}
			s.config.Clock = func() time.Time { return now.Add(-tc.loggedAgo) }
			keepPrompt(s, "/work/shop", "the totals look off", nil)
			s.config.Clock = func() time.Time { return now }
			encoded, _ := json.Marshal(tc.run)
			if err := os.WriteFile(s.dataPath("rule-learning", "run.json"), encoded, 0o600); err != nil {
				t.Fatal(err)
			}
			if got := s.learningStatus(learningConfig); got.State != tc.state {
				t.Errorf("state %s, want %s", got.State, tc.state)
			}
		})
	}
}

func TestLearningOffForgetsOnlyWhenAsked(t *testing.T) {
	s, model := learningStore(t)
	saveLearned(t, s, model)
	if exit, _, _ := runLearning(t, s, "", "off"); exit != 0 || s.loadLearnedModel() == nil {
		t.Fatalf("exit %d; off alone must keep what was learned", exit)
	}
	exit, _, _ := runLearning(t, s, "", "off", "--forget")
	if _, err := os.Stat(s.dataPath("rule-learning")); exit != 0 || !os.IsNotExist(err) {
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
			turnLearningOn(t)
			fakeLookPath(t, "claude")
			s := testStore(t)
			s.hostKind = "claude"
			s.config.Clock = func() time.Time { return now }
			captureRule(t, s, backupRule, "devops")
			keepPrompt(s, "/work/ops", "check the nightly backup", map[string][]string{sourceMatched: {storeRuleIDs(t, s)[backupRule]}})
			encoded, _ := json.Marshal(learningRun{LocalDate: tc.day, CallsToday: tc.made})
			if err := os.WriteFile(s.dataPath("rule-learning", "run.json"), encoded, 0o600); err != nil {
				t.Fatal(err)
			}
			var seen []string
			calls := 0
			judge := judgeRunner(t, &seen)
			counting := func(ctx context.Context, argv, env []string, dir string, input []byte) ([]byte, error) {
				calls++
				return judge(ctx, argv, env, dir, input)
			}
			s.runLearningJob(context.Background(), learningConfig, true, counting)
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
	for i := range 3 * ruleJudgeBatchSize {
		keepPrompt(s, "/work/ops", fmt.Sprintf("check nightly backup number %d", i), map[string][]string{sourceMatched: {storeRuleIDs(t, s)[backupRule]}})
	}
	if err := config.SaveSetting(ruleLearningSetting, "on"); err != nil {
		t.Fatal(err)
	}
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	calls, forgot := 0, make(chan int)
	var seen []string
	judge := judgeRunner(t, &seen)
	s.runLearningJob(context.Background(), global, false, func(ctx context.Context, argv, env []string, dir string, input []byte) ([]byte, error) {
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
	if _, err := os.Stat(s.dataPath("rule-learning")); calls != 1 || !os.IsNotExist(err) {
		t.Errorf("%d calls after turning off, %v; want 1 call and nothing kept", calls, err)
	}
}

func TestPromptsExpireAfterLearningIsTurnedOff(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	s.config.Clock = func() time.Time { return time.Now().Add(-promptRetention - time.Hour) }
	keepPrompt(s, "/work/ops", "check the nightly backup", nil)
	var out, errs bytes.Buffer
	if exit := Run([]string{"maintain", "--auto", "--root", s.config.Root}, strings.NewReader(""), &out, &errs); exit != 0 {
		t.Fatalf("exit %d: %s%s", exit, out.String(), errs.String())
	}
	if left := readJSONLines[loggedPrompt](s.learningProjectPath(learningProjectKey("/work/ops"), "prompts.jsonl")); len(left) != 0 {
		t.Errorf("%d expired prompts kept", len(left))
	}
}

func TestTheJudgeKeepsNoSessionOfThePrompts(t *testing.T) {
	for host, flag := range map[string]string{"claude": "--no-session-persistence", "codex": "--ephemeral"} {
		if argv := learningArgv(host); !slices.Contains(argv, flag) {
			t.Errorf("%s runs without %s: %v", host, flag, argv)
		}
	}
}

func TestTheJudgeRunsOnTheChosenModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"agent_models": {"rule_learning": {"claude": "claude-opus-5-6"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for host, model := range map[string]string{"claude": "claude-opus-5-6", "codex": "gpt-6.2-sol"} {
		if argv := learningArgv(host); !slices.Contains(argv, model) {
			t.Errorf("%s does not run %s: %v", host, model, argv)
		}
	}
}

func TestSetupAsksOnceWhetherToLearn(t *testing.T) {
	for _, tc := range []struct {
		name, answer string
		tools        []string
		asks, saves  bool
		on           bool
	}{
		{"yes", "yes\n", []string{"claude"}, true, true, true},
		{"enter", "\n", []string{"codex"}, true, true, false},
		{"no answer", "", []string{"claude"}, true, false, false},
		{"nothing to judge with", "y\n", nil, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			fakeLookPath(t, tc.tools...)
			var said bytes.Buffer
			if err := OfferLearning(strings.NewReader(tc.answer), &said); err != nil {
				t.Fatal(err)
			}
			global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
			if asked := strings.Contains(said.String(), "30 days"); asked != tc.asks || (global.PreferencesRuleLearning != nil) != tc.saves || global.RuleLearningEnabled() != tc.on {
				t.Fatalf("said %q, saved %v", said.String(), global.PreferencesRuleLearning)
			}
			said.Reset()
			if err := OfferLearning(strings.NewReader("n\n"), &said); err != nil || tc.saves && said.Len() > 0 {
				t.Errorf("asked again: %q, %v", said.String(), err)
			}
		})
	}
}

func TestOnlyTheUserSwitchesLearning(t *testing.T) {
	for command, want := range map[string]bool{
		"hunkyard preferences learning on --yes": true,
		"hunkyard preferences learning off":      true,
		"hunkyard preferences learning status":   false,
		"hunkyard preferences list --json":       false,
	} {
		if got := runsUserOnlyCommand(command); got != want {
			t.Errorf("%s: refused = %v", command, got)
		}
	}
}

func TestNoPromptIsJudgedOnceLearningIsOff(t *testing.T) {
	turnLearningOn(t)
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	keepPrompt(s, "/work/ops", "check the nightly backup", nil)
	setLearning(t, `{"preferences_rule_learning": false}`)
	asked := func(context.Context, []string, []string, string, []byte) ([]byte, error) {
		t.Error("a model was asked")
		return nil, nil
	}
	off, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	if report := s.runLearningJob(context.Background(), off, true, asked); report["status"] != "disabled" {
		t.Errorf("run by name: %v", report)
	}
	s.runLearningJob(context.Background(), learningConfig, false, asked) // read before the user turned it off
}

func TestCronPreparesAProposalAndLearnsWithoutAMaintenanceHost(t *testing.T) {
	s := storeWithPending(t)
	turnLearningOn(t)
	fakeLookPath(t)
	setNetwork(t, true)
	var out, errs bytes.Buffer
	if exit := Run([]string{"maintain", "--auto", "--root", s.config.Root, "--json"}, strings.NewReader(""), &out, &errs); exit != 0 {
		t.Fatalf("exit %d: %s%s", exit, out.String(), errs.String())
	}
	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result["status"] == "disabled" || result["proposal_request"] == nil || record(result["rule_learning"])["status"] != "success" {
		t.Fatalf("result %v, %v", result, err)
	}
}
