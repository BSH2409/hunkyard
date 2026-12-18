package preferences

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func installTopicPacks(t *testing.T, s *Store) {
	t.Helper()
	for _, pack := range []struct {
		name, file, body string
		target           packTarget
	}{
		{"investigation", "evidence", "- [inspect-run-evidence] Read the run's logs before proposing a cause when diagnosing a failure.\n", packTarget{scope: "global"}},
		{"billing", "invoices", "- [round-once] Round an invoice total once, after summing its lines.\n", packTarget{scope: "repository", repoKey: "orion-0123456789ab"}},
	} {
		dir := t.TempDir()
		writeHeaderedPack(t, s, dir, pack.name, map[string]string{pack.file: "---\nsurface: reviews\ntier: prompt\n---\n" + pack.body})
		if _, err := s.importPack(dir, pack.target, false); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTopicDemandChoosesPromptsByIDAtLogTime(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	installTopicPacks(t, s)
	for _, repo := range []string{"orion-0123456789ab", "atlas-0123456789ab"} {
		for i := range 200 {
			s.logIntentPrompt(repo, "", "session", fmt.Sprintf("why did the nightly import fail %d", i), "", "", nil, map[string][]string{ruleJudgeLiveArm: nil})
		}
		chosen := 0
		for _, prompt := range readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl")) {
			if (prompt.TopicScope != nil) != topicDemandChosen(prompt.ID) {
				t.Fatalf("prompt %s chosen = %v", prompt.ID, prompt.TopicScope != nil)
			}
			if prompt.TopicScope == nil {
				continue
			}
			chosen++
			want := []string{"shared-investigation"}
			if repo == "orion-0123456789ab" {
				want = []string{"shared-billing", "shared-investigation"}
			}
			if !slices.Equal(prompt.TopicScope.Packs, want) {
				t.Fatalf("%s scope = %v, want %v", repo, prompt.TopicScope.Packs, want)
			}
		}
		if chosen < 200/topicDemandEvery/3 || chosen > 200/topicDemandEvery*3 {
			t.Fatalf("%s: %d of 200 prompts chosen", repo, chosen)
		}
	}
	if !topicDemandChosen("0008aa") || topicDemandChosen("0009aa") || topicDemandChosen("zz") {
		t.Fatal("choice does not follow the id")
	}
}

type topicJudge struct {
	calls   []string
	answers func(item int) string
}

func (j *topicJudge) run(_ context.Context, argv []string, _ []string, _ string, stdin []byte) ([]byte, error) {
	text := string(stdin)
	j.calls = append(j.calls, argv[0]+"\x00"+text)
	var out strings.Builder
	for i := 1; i <= strings.Count(text, "\n=== P"); i++ {
		fmt.Fprintf(&out, `{"id":"P%03d","topics":[%s]}`+"\n", i, j.answers(i))
	}
	return []byte(out.String()), nil
}

func topicGrowth(t *testing.T, s *Store, judge *topicJudge) *intentModelGrowth {
	t.Helper()
	return &intentModelGrowth{store: s, runner: judge.run, now: s.config.Clock(), judges: map[string]bool{"claude": true, "codex": true}, emptyDir: t.TempDir(), run: intentModelRun{Outcome: "success"}}
}

func writeChosenPrompts(t *testing.T, s *Store, repo string, prompts ...loggedPrompt) string {
	t.Helper()
	key := intentProjectKey(repo)
	if err := ensureDirectory(s.intentProjectPath(key)); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONLines(s.intentProjectPath(key, "prompts.jsonl"), prompts); err != nil {
		t.Fatal(err)
	}
	return key
}

func chosenPrompt(n int, host string, packs ...string) loggedPrompt {
	prompt := loggedPrompt{ID: fmt.Sprintf("%04x%012d", n*topicDemandEvery, n), At: halfDayStart.Add(time.Duration(n) * time.Minute).UTC().Format(time.RFC3339), Host: host, Prompt: fmt.Sprintf("why did import %d fail", n)}
	if packs != nil {
		prompt.TopicScope = &topicScope{Packs: packs}
	}
	return prompt
}

func TestTopicDemandJudgesChosenPromptsAgainstTheirScope(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	movableClock(s, halfDayStart)
	installTopicPacks(t, s)
	var prompts []loggedPrompt
	for n := range topicDemandRunLimit + 3 {
		prompts = append(prompts, chosenPrompt(n, "claude", "shared-investigation"))
	}
	prompts = append(prompts, loggedPrompt{ID: "0001aa", At: prompts[0].At, Host: "claude", Prompt: "not chosen"})
	key := writeChosenPrompts(t, s, "atlas-0123456789ab", prompts...)
	judge := &topicJudge{answers: func(item int) string {
		switch item {
		case 1:
			return `"shared-investigation/evidence"`
		case 2:
			return `"shared-billing/invoices"`
		}
		return ""
	}}
	g := topicGrowth(t, s, judge)
	g.sampleTopicDemand(context.Background())
	labels := readJSONLines[topicDemand](s.intentProjectPath(key, "topic_labels.jsonl"))
	if len(judge.calls) != 1 || strings.Count(judge.calls[0], "\n=== P") != topicDemandRunLimit || !strings.Contains(judge.calls[0], "- shared-investigation: evidence\n") || strings.Contains(judge.calls[0], "billing") {
		t.Fatalf("calls %q", judge.calls)
	}
	if len(labels) != topicDemandRunLimit-1 || g.run.Counts.TopicsSampled != topicDemandRunLimit-1 || !slices.Equal(labels[0].Topics, []string{"shared-investigation/evidence"}) {
		t.Fatalf("labels %+v, counts %+v", labels, g.run.Counts)
	}
	g = topicGrowth(t, s, judge)
	g.sampleTopicDemand(context.Background())
	labels = readJSONLines[topicDemand](s.intentProjectPath(key, "topic_labels.jsonl"))
	if len(labels) != topicDemandRunLimit+2 || g.run.Counts.TopicsSampled != 3 || !slices.ContainsFunc(labels, func(d topicDemand) bool { return d.ID == prompts[1].ID }) || slices.ContainsFunc(labels, func(d topicDemand) bool { return d.ID == "0001aa" }) {
		t.Fatalf("after a second run: %+v", labels)
	}
}

func TestTopicDemandKeepsAFailedHostsPromptsPending(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	installTopicPacks(t, s)
	key := writeChosenPrompts(t, s, "atlas-0123456789ab",
		chosenPrompt(1, "claude", "shared-investigation"),
		chosenPrompt(2, "codex", "shared-investigation"),
		chosenPrompt(3, "codex", "shared-retired"))
	judge := &topicJudge{answers: func(int) string { return "" }}
	g := topicGrowth(t, s, judge)
	g.judges["claude"] = false
	g.judgeLeft = 0
	g.sampleTopicDemand(context.Background())
	labels := readJSONLines[topicDemand](s.intentProjectPath(key, "topic_labels.jsonl"))
	if len(judge.calls) != 1 || !strings.HasPrefix(judge.calls[0], "codex\x00") || len(labels) != 2 {
		t.Fatalf("calls %d, labels %+v", len(judge.calls), labels)
	}
	if slices.ContainsFunc(labels, func(d topicDemand) bool { return d.ID == chosenPrompt(1, "", "").ID }) {
		t.Fatal("a prompt of a failed host was dropped as judged")
	}
}

func TestTopicDemandPrunesVerdictsOnlyWithTheirPrompts(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	key := writeChosenPrompts(t, s, "atlas-0123456789ab", chosenPrompt(1, "claude", "shared-investigation"))
	path := s.intentProjectPath(key, "topic_labels.jsonl")
	if err := writeJSONLines(path, []topicDemand{{ID: chosenPrompt(1, "", "").ID, Topics: []string{}}, {ID: "gone", Topics: []string{}}}); err != nil {
		t.Fatal(err)
	}
	topicGrowth(t, s, &topicJudge{}).sampleTopicDemand(context.Background())
	if labels := readJSONLines[topicDemand](path); len(labels) != 1 || labels[0].ID != chosenPrompt(1, "", "").ID {
		t.Fatalf("labels with no pack installed = %+v", labels)
	}
	promptLog := s.intentProjectPath(key, "prompts.jsonl")
	if err := os.Remove(promptLog); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(promptLog, 0o700); err != nil {
		t.Fatal(err)
	}
	topicGrowth(t, s, &topicJudge{}).sampleTopicDemand(context.Background())
	if labels := readJSONLines[topicDemand](path); len(labels) != 1 {
		t.Fatalf("an unreadable prompt log dropped the verdicts: %+v", labels)
	}
}

func TestJudgeItemNumberAcceptsOnlyABatchID(t *testing.T) {
	for id, want := range map[string]int{"P001": 1, "P012": 12, "P001garbage": 0, "P1": 0, "p001": 0, "P013": 0, "P000": 0} {
		if n, ok := judgeItemNumber(id, 12); n != want && ok || ok != (want > 0) {
			t.Errorf("judgeItemNumber(%q) = %d, %v", id, n, ok)
		}
	}
}

func TestIntentModelRunKeepsAFailureThatMayRetry(t *testing.T) {
	for _, tc := range []struct {
		classes []string
		want    string
	}{
		{[]string{errorOffline, "invalid_output"}, errorOffline},
		{[]string{"invalid_output", errorOffline}, errorOffline},
		{[]string{"timeout", "store_error"}, "timeout"},
		{[]string{"invalid_output", "store_error"}, "store_error"},
	} {
		g := &intentModelGrowth{run: intentModelRun{Outcome: "success"}}
		for _, class := range tc.classes {
			g.fail(class)
		}
		if g.run.Outcome != "failed" || g.run.ErrorClass != tc.want {
			t.Errorf("%v: %s %s, want %s", tc.classes, g.run.Outcome, g.run.ErrorClass, tc.want)
		}
	}
}

func TestIntentModelJobSamplesTopicDemand(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	movableClock(s, halfDayStart)
	installTopicPacks(t, s)
	writeChosenPrompts(t, s, "atlas-0123456789ab", chosenPrompt(1, "claude", "shared-investigation"))
	judge := &topicJudge{answers: func(int) string { return "" }}
	runner := func(ctx context.Context, argv []string, env []string, dir string, stdin []byte) ([]byte, error) {
		if !strings.Contains(string(stdin), "# Topics") {
			return []byte(`{"id":"P001","intent":"investigate"}`), nil
		}
		return judge.run(ctx, argv, env, dir, stdin)
	}
	s.runIntentModelJob(context.Background(), config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}, true, runner)
	if counts := s.lastIntentModelRun().Counts; counts.TopicsSampled != 1 || len(judge.calls) != 1 {
		t.Fatalf("counts %+v, topic calls %d", counts, len(judge.calls))
	}
}
