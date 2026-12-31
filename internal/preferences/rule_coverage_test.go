package preferences

import (
	"context"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestJudgeRunRecordsHowManyNeededRulesWereInContext(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	captureRule(t, s, predicateRule, "naming")
	captureRule(t, s, backupRule, "devops")
	backup := storeRuleIDs(t, s)[backupRule]
	read := telemetryOn(t)
	picks := map[string][]string{sourceMatched: {backup}}
	request := promptRequest{repo: "/work/ops", authored: "check the nightly backup", rules: []rule{storedRule(t, s, backupRule)}}
	choice := learnedChoice{how: choiceScored, offered: picks}
	s.logPrompt(request, "session", choice, Selection{RuleIDs: []string{backup}})
	s.logPrompt(request, "session", choice, Selection{})
	var seen []string
	for range 2 {
		s.runLearningJob(context.Background(), learningConfig, true, judgeRunner(t, &seen))
	}
	event := onlyEvent(t, read(), "rule_coverage")
	if event["choice"] != choiceScored || event["layer"] != "own" || event["prompts"] != float64(2) || event["needed"] != float64(2) || event["in_context"] != float64(1) {
		t.Errorf("recorded %v", event)
	}
}
