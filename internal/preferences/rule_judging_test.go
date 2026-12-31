package preferences

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

func storeRuleIDs(t *testing.T, s *Store) map[string]string {
	t.Helper()
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, r := range current.Rules.rules {
		ids[textField(r["directive"])] = textField(r["id"])
	}
	return ids
}

func judgeRunner(t *testing.T, seen *[]string) maintenanceRunner {
	return func(_ context.Context, argv, _ []string, _ string, stdin []byte) ([]byte, error) {
		text := string(stdin)
		var out strings.Builder
		if !strings.Contains(text, "\nRules:\n") {
			for i := 1; i <= strings.Count(text, "\n=== P"); i++ {
				fmt.Fprintf(&out, `{"id":"P%03d","intent":"operate"}`+"\n", i)
			}
			return []byte(out.String()), nil
		}
		*seen = append(*seen, argv[0]+"\x00"+text)
		for i, item := range strings.Split(text, "\n=== P")[1:] {
			relevant := []string{}
			for _, line := range strings.Split(item, "\n") {
				if number, rest, ok := strings.Cut(line, ". "); ok && strings.HasPrefix(number, "R") && strings.Contains(rest, "backup") {
					relevant = append(relevant, `"`+number+`"`)
				}
			}
			fmt.Fprintf(&out, `{"id":"P%03d","relevant":[%s]}`+"\n", i+1, strings.Join(relevant, ","))
		}
		return []byte(out.String()), nil
	}
}

func TestTheJudgeScoresEveryOfferedRuleWithoutItsSource(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude", "codex")
	s := testStore(t)
	captureRule(t, s, predicateRule, "naming")
	captureRule(t, s, backupRule, "devops")
	ids := storeRuleIDs(t, s)
	predicate, backup := ids[predicateRule], ids[backupRule]
	repo := "/work/ops"
	s.hostKind = "claude"
	promptsAt := time.Date(2026, 8, 19, 12, 1, 0, 0, time.UTC)
	s.config.Clock = func() time.Time { return promptsAt }
	keepPrompt(s, repo, "check the nightly backup", map[string][]string{sourceMatched: {predicate}, sourceNearestRules: {backup, predicate}, sourceRequestPattern: nil})
	keepPrompt(s, repo, "a prompt nobody picked a rule for", map[string][]string{sourceMatched: nil})
	keepPrompt(s, repo, "a prompt with none offered", nil)
	s.hostKind = "codex"
	keepPrompt(s, repo, "a codex prompt about the backup", map[string][]string{sourceMatched: {backup}})
	var seen []string
	global := learningConfig
	report := s.runLearningJob(context.Background(), global, true, judgeRunner(t, &seen))
	counts, _ := report["counts"].(learningCounts)
	if report["status"] != "success" || counts.Judged != 2 || counts.JudgeCalls != 2 {
		t.Fatalf("report = %v", report)
	}
	for _, call := range seen {
		host, text, _ := strings.Cut(call, "\x00")
		for _, leak := range []string{sourceMatched + ":", sourceNearestRules, sourceRequestPattern, "nobody picked", "none offered"} {
			if strings.Contains(text, leak) {
				t.Fatalf("judge prompt holds %q: %s", leak, text)
			}
		}
		if other := map[string]string{"claude": "codex prompt", "codex": "nightly backup"}[host]; strings.Contains(text, other) {
			t.Fatalf("%s judge saw another family's prompt: %s", host, text)
		}
	}
	judgements := readJSONLines[ruleJudgement](s.learningProjectPath(learningProjectKey(repo), "verdicts.jsonl"))
	want := map[string]ruleJudgement{}
	for _, prompt := range readJSONLines[loggedPrompt](s.learningProjectPath(learningProjectKey(repo), "prompts.jsonl")) {
		switch prompt.Prompt {
		case "check the nightly backup":
			want[prompt.ID] = ruleJudgement{ID: prompt.ID, Judged: sortedIDs(backup, predicate), Relevant: []string{backup}}
		case "a codex prompt about the backup":
			want[prompt.ID] = ruleJudgement{ID: prompt.ID, Judged: []string{backup}, Relevant: []string{backup}}
		}
	}
	if len(judgements) != len(want) {
		t.Fatalf("judgements %+v, want %+v", judgements, want)
	}
	for _, got := range judgements {
		if w := want[got.ID]; !slices.Equal(got.Judged, w.Judged) || !slices.Equal(got.Relevant, w.Relevant) {
			t.Fatalf("judgement %+v, want %+v", got, w)
		}
	}
	again := s.runLearningJob(context.Background(), global, true, judgeRunner(t, &seen))
	if counts, _ := again["counts"].(learningCounts); counts.JudgeCalls != 0 || len(seen) != 2 {
		t.Fatalf("a second run judged again: %v", again)
	}
}

func sortedIDs(ids ...string) []string {
	slices.Sort(ids)
	return ids
}

func TestRuleJudgeStopsAtTheRunLimit(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	captureRule(t, s, backupRule, "devops")
	backup := storeRuleIDs(t, s)[backupRule]
	for project := range 2 {
		for i := range ruleJudgeRunLimit/2 + 3 {
			keepPrompt(s, fmt.Sprintf("/work/project-%d", project), fmt.Sprintf("check the backup %d", i), map[string][]string{sourceMatched: {backup}})
		}
	}
	var seen []string
	report := s.runLearningJob(context.Background(), learningConfig, true, judgeRunner(t, &seen))
	counts, _ := report["counts"].(learningCounts)
	if counts.Judged != ruleJudgeRunLimit || counts.JudgeCalls > ruleJudgeRunLimit/ruleJudgeBatch+2 {
		t.Fatalf("judged %d prompts in %d calls", counts.Judged, counts.JudgeCalls)
	}
}

func TestParseRuleJudgements(t *testing.T) {
	batch := []ruleJudgeItem{
		{id: "a", rules: []rule{{"id": "r1"}, {"id": "r2"}}},
		{id: "b", rules: []rule{{"id": "r3"}}},
	}
	cases := []struct {
		name   string
		output string
		want   map[string][]string
	}{
		{name: "both answered", output: `{"id":"P001","relevant":["R2"]}` + "\n" + `{"id":"P002","relevant":[]}`, want: map[string][]string{"a": {"r2"}, "b": {}}},
		{name: "a rule out of range drops the answer", output: `{"id":"P001","relevant":["R3"]}`, want: map[string][]string{}},
		{name: "first answer wins", output: `{"id":"P002","relevant":["R1"]}{"id":"P002","relevant":[]}`, want: map[string][]string{"b": {"r3"}}},
		{name: "a missing list is no answer", output: `{"id":"P001"}`, want: map[string][]string{}},
		{name: "an unknown prompt is ignored", output: `{"id":"P009","relevant":["R1"]}`, want: map[string][]string{}},
		{name: "an id with trailing text is ignored", output: `{"id":"P001garbage","relevant":["R1"]}`, want: map[string][]string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := map[string][]string{}
			for _, j := range parseRuleJudgements([]byte(tc.output), batch) {
				got[j.ID] = j.Relevant
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRuleJudgementsFollowThePromptPrune(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	key := learningProjectKey("/work/ops")
	keepPrompt(s, "/work/ops", "check the backup", nil)
	if err := writeJSONLines(s.learningProjectPath(key, "verdicts.jsonl"), []ruleJudgement{{ID: "gone", Judged: []string{"r1"}, Relevant: []string{}}}); err != nil {
		t.Fatal(err)
	}
	var seen []string
	s.runLearningJob(context.Background(), learningConfig, true, judgeRunner(t, &seen))
	data, err := os.ReadFile(s.learningProjectPath(key, "verdicts.jsonl"))
	if err != nil || strings.Contains(string(data), "gone") {
		t.Fatalf("judgements after the prune: %q, %v", data, err)
	}
}

func TestLearningJobRunsOncePerHalfDay(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	t.Setenv("TZ", "Asia/Kolkata")
	zone, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Skip("no time zone data")
	}
	previous := time.Local
	time.Local = zone
	t.Cleanup(func() { time.Local = previous })
	global := learningConfig
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, zone) }
	cases := []struct {
		name     string
		ran, now time.Time
		due      bool
		next     time.Time
	}{
		{name: "morning run, still morning", ran: at(17, 9), now: at(17, 11), next: at(17, 12)},
		{name: "morning run, afternoon", ran: at(17, 9), now: at(17, 13), due: true},
		{name: "afternoon run, still evening", ran: at(17, 13), now: at(17, 23), next: at(18, 0)},
		{name: "afternoon run, next morning", ran: at(17, 13), now: at(18, 1), due: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			s.config.Clock = func() time.Time { return tc.ran }
			runner := func(context.Context, []string, []string, string, []byte) ([]byte, error) { return nil, nil }
			if report := s.runLearningJob(context.Background(), global, false, runner); report["status"] != "success" {
				t.Fatalf("first run = %v", report)
			}
			s.config.Clock = func() time.Time { return tc.now }
			timing := s.learningTiming()
			if s.learningJobDue(global) != tc.due || tc.due != (timing.State == timingDue) {
				t.Fatalf("due = %v, timing %+v; want due %v", s.learningJobDue(global), timing, tc.due)
			}
			if !tc.due && timing.At != tc.next.Format(time.RFC3339) {
				t.Fatalf("next run at %s, want %s", timing.At, tc.next.Format(time.RFC3339))
			}
		})
	}
}
