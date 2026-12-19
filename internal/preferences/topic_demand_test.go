package preferences

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func installTopicPacks(t *testing.T, s *Store, work string) {
	t.Helper()
	for _, pack := range []struct {
		name, file, body string
		target           packTarget
	}{
		{"investigation", "evidence", "- [inspect-run-evidence] Read the run's logs before proposing a cause when diagnosing a failure.\n", packTarget{scope: "global"}},
		{"billing", "invoices", "- [round-once] Round an invoice total once, after summing its lines.\n", packTarget{scope: "repository", repoKey: "orion-0123456789ab"}},
		{"ops", "backups", "- [keep-backups] Keep fourteen days of database backups.\n", packTarget{scope: "global"}},
	} {
		dir := t.TempDir()
		writeHeaderedPack(t, s, dir, pack.name, map[string]string{pack.file: "---\nsurface: reviews\ntier: prompt\n---\n" + pack.body})
		if _, err := s.importPack(dir, pack.target, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.setPackReach("shared-ops", []packReach{{PathPrefix: work}}); err != nil {
		t.Fatal(err)
	}
}

func TestTopicDemandChoosesPromptsByIDAtLogTime(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	work := t.TempDir()
	installTopicPacks(t, s, work)
	for _, tc := range []struct {
		repo, cwd string
		want      []string
	}{
		{"atlas-0123456789ab", t.TempDir(), []string{"shared-investigation/evidence"}},
		{"orion-0123456789ab", t.TempDir(), []string{"shared-billing/invoices", "shared-investigation/evidence"}},
		{"vega-0123456789ab", work, []string{"shared-investigation/evidence", "shared-ops/backups"}},
	} {
		for i := range 200 {
			s.logIntentPrompt(tc.repo, tc.cwd, "session", fmt.Sprintf("why did the nightly import fail %d", i), "", "", nil, map[string][]string{ruleJudgeLiveArm: nil})
		}
		chosen := 0
		for _, prompt := range readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(tc.repo), "prompts.jsonl")) {
			if (prompt.TopicScope != nil) != topicDemandChosen(prompt.ID) {
				t.Fatalf("prompt %s chosen = %v", prompt.ID, prompt.TopicScope != nil)
			}
			if prompt.TopicScope == nil {
				continue
			}
			chosen++
			if !slices.Equal(prompt.TopicScope.Topics, tc.want) {
				t.Fatalf("%s scope = %v, want %v", tc.repo, prompt.TopicScope.Topics, tc.want)
			}
		}
		if chosen < 200/topicDemandEvery/3 || chosen > 200/topicDemandEvery*3 {
			t.Fatalf("%s: %d of 200 prompts chosen", tc.repo, chosen)
		}
	}
	if !topicDemandChosen("0008aa") || topicDemandChosen("0009aa") || topicDemandChosen("zz") {
		t.Fatal("choice does not follow the id")
	}
}

type topicJudge struct {
	calls    []string
	answers  func(item int) string
	fail     error
	failHost string
}

func (j *topicJudge) run(_ context.Context, argv []string, _ []string, _ string, stdin []byte) ([]byte, error) {
	text := string(stdin)
	j.calls = append(j.calls, argv[0]+"\x00"+text)
	if j.fail != nil || j.failHost == argv[0] {
		return nil, cmp.Or(j.fail, errors.New("exit status 1"))
	}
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

var evidenceScope = []string{"shared-investigation/evidence"}

func chosenPrompt(n int, host string, topics []string) loggedPrompt {
	prompt := loggedPrompt{ID: fmt.Sprintf("%04x%012d", n*topicDemandEvery, n), At: halfDayStart.Add(time.Duration(n) * time.Minute).UTC().Format(time.RFC3339), Host: host, Prompt: fmt.Sprintf("why did import %d fail", n)}
	if topics != nil {
		prompt.TopicScope = &topicScope{Topics: topics}
	}
	return prompt
}

func topicLabels(s *Store, key string) []topicDemand {
	return readJSONLines[topicDemand](s.intentProjectPath(key, "topic_labels.jsonl"))
}

func finalLabel(labels []topicDemand, id string) (topicDemand, bool) {
	at := slices.IndexFunc(labels, func(d topicDemand) bool { return d.ID == id && d.final() })
	if at < 0 {
		return topicDemand{}, false
	}
	return labels[at], true
}

func TestTopicDemandJudgesTheOldestChosenPromptsAgainstTheirScope(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	var prompts []loggedPrompt
	for n := topicDemandRunLimit + 2; n >= 0; n-- {
		prompts = append(prompts, chosenPrompt(n, "claude", evidenceScope))
	}
	prompts = append(prompts, loggedPrompt{ID: "0001aa", At: prompts[0].At, Host: "claude", Prompt: "not chosen"})
	key := writeChosenPrompts(t, s, "atlas-0123456789ab", prompts...)
	judge := &topicJudge{answers: func(item int) string {
		if item == 1 {
			return `"shared-investigation/evidence"`
		}
		return ""
	}}
	g := topicGrowth(t, s, judge)
	g.sampleTopicDemand(context.Background())
	labels := topicLabels(s, key)
	if len(judge.calls) != 1 || strings.Count(judge.calls[0], "\n=== P") != topicDemandRunLimit || !strings.Contains(judge.calls[0], "- shared-investigation: evidence\n") {
		t.Fatalf("calls %q", judge.calls)
	}
	for n := range topicDemandRunLimit {
		if _, ok := finalLabel(labels, chosenPrompt(n, "", nil).ID); !ok {
			t.Fatalf("oldest prompt %d not judged: %+v", n, labels)
		}
	}
	if first, _ := finalLabel(labels, chosenPrompt(0, "", nil).ID); !slices.Equal(first.Topics, evidenceScope) || g.run.Counts.TopicsSampled != topicDemandRunLimit {
		t.Fatalf("labels %+v, counts %+v", labels, g.run.Counts)
	}
	g = topicGrowth(t, s, judge)
	g.sampleTopicDemand(context.Background())
	if labels = topicLabels(s, key); len(labels) != topicDemandRunLimit+3 || g.run.Counts.TopicsSampled != 3 || slices.ContainsFunc(labels, func(d topicDemand) bool { return d.ID == "0001aa" }) {
		t.Fatalf("after a second run: %+v, counts %+v", labels, g.run.Counts)
	}
}

func TestTopicDemandGroupsPromptsByScope(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	key := writeChosenPrompts(t, s, "atlas-0123456789ab",
		chosenPrompt(1, "claude", evidenceScope),
		chosenPrompt(2, "claude", []string{"shared-billing/invoices", "shared-investigation/evidence"}),
		chosenPrompt(3, "claude", []string{}))
	judge := &topicJudge{answers: func(int) string { return `"shared-investigation/evidence"` }}
	topicGrowth(t, s, judge).sampleTopicDemand(context.Background())
	if len(judge.calls) != 2 || strings.Contains(judge.calls[0], "billing") || !strings.Contains(judge.calls[1], "- shared-billing: invoices\n- shared-investigation: evidence\n") {
		t.Fatalf("calls %q", judge.calls)
	}
	if empty, ok := finalLabel(topicLabels(s, key), chosenPrompt(3, "", nil).ID); !ok || empty.Topics == nil || len(empty.Topics) != 0 || empty.Unanswered {
		t.Fatalf("a prompt with nothing in scope: %+v", topicLabels(s, key))
	}
}

func TestTopicDemandRecordsAPromptUnansweredAfterItsAttempts(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	key := writeChosenPrompts(t, s, "atlas-0123456789ab", chosenPrompt(1, "claude", evidenceScope), chosenPrompt(2, "claude", evidenceScope))
	judge := &topicJudge{answers: func(item int) string {
		if item == 1 {
			return `"shared-made-up/topic"`
		}
		return ""
	}}
	var sampled []int
	for range topicDemandAttempts {
		g := topicGrowth(t, s, judge)
		g.sampleTopicDemand(context.Background())
		sampled = append(sampled, g.run.Counts.TopicsSampled)
	}
	if !slices.Equal(sampled, []int{1, 0, 0}) {
		t.Fatalf("sampled per run %v", sampled)
	}
	labels := topicLabels(s, key)
	if stuck, ok := finalLabel(labels, chosenPrompt(1, "", nil).ID); !ok || !stuck.Unanswered || stuck.Attempts != topicDemandAttempts || stuck.Topics != nil {
		t.Fatalf("labels %+v", labels)
	}
	if len(judge.calls) != topicDemandAttempts || strings.Count(judge.calls[1], "\n=== P") != 1 {
		t.Fatalf("calls %d: %q", len(judge.calls), judge.calls)
	}
	topicGrowth(t, s, judge).sampleTopicDemand(context.Background())
	if again, _ := finalLabel(topicLabels(s, key), chosenPrompt(1, "", nil).ID); len(judge.calls) != topicDemandAttempts || !again.Unanswered {
		t.Fatalf("an unanswered prompt was judged again: %d calls, %+v", len(judge.calls), again)
	}
	invalid := &topicJudge{answers: func(int) string { return `"shared-made-up/topic"` }}
	other := writeChosenPrompts(t, s, "orion-0123456789ab", chosenPrompt(3, "codex", evidenceScope))
	g := topicGrowth(t, s, invalid)
	g.sampleTopicDemand(context.Background())
	if labels := topicLabels(s, other); len(labels) != 1 || labels[0].Attempts != 1 || g.run.Counts.TopicsSampled != 0 {
		t.Fatalf("an answer with no valid verdict did not count an attempt: %+v, %d sampled", labels, g.run.Counts.TopicsSampled)
	}
}

func TestTopicDemandCountsARetriedPromptOnceItIsAnswered(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	key := writeChosenPrompts(t, s, "atlas-0123456789ab", chosenPrompt(1, "claude", evidenceScope))
	answer := `"shared-made-up/topic"`
	var sampled []int
	for range 2 {
		g := topicGrowth(t, s, &topicJudge{answers: func(int) string { return answer }})
		g.sampleTopicDemand(context.Background())
		sampled = append(sampled, g.run.Counts.TopicsSampled)
		answer = `"shared-investigation/evidence"`
	}
	if label, ok := finalLabel(topicLabels(s, key), chosenPrompt(1, "", nil).ID); !ok || label.Attempts != 0 || !slices.Equal(sampled, []int{0, 1}) {
		t.Fatalf("label %+v, sampled per run %v", label, sampled)
	}
}

func TestTopicDemandLeavesADownHostsPromptsForAHealthyHost(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	var prompts []loggedPrompt
	for n := range topicDemandRunLimit {
		prompts = append(prompts, chosenPrompt(n, "claude", evidenceScope))
	}
	key := writeChosenPrompts(t, s, "atlas-0123456789ab", append(prompts, chosenPrompt(topicDemandRunLimit, "codex", evidenceScope))...)
	judge := &topicJudge{answers: func(int) string { return "" }}
	g := topicGrowth(t, s, judge)
	g.judges["claude"] = false
	g.judgeLeft = 0
	g.sampleTopicDemand(context.Background())
	labels := topicLabels(s, key)
	if len(judge.calls) != 1 || !strings.HasPrefix(judge.calls[0], "codex\x00") || len(labels) != 1 {
		t.Fatalf("calls %d, labels %+v", len(judge.calls), labels)
	}
	failing := &topicJudge{fail: errors.New("boom")}
	g = topicGrowth(t, s, failing)
	g.sampleTopicDemand(context.Background())
	if labels := topicLabels(s, key); len(labels) != 1 || g.judges["claude"] {
		t.Fatalf("a failed call counted attempts: %+v", labels)
	}
}

func TestTopicDemandPrunesVerdictsOnlyWithTheirPrompts(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	kept := chosenPrompt(1, "claude", evidenceScope)
	key := writeChosenPrompts(t, s, "atlas-0123456789ab", kept)
	path := s.intentProjectPath(key, "topic_labels.jsonl")
	if err := writeJSONLines(path, []topicDemand{{ID: kept.ID, Topics: []string{}}, {ID: "gone", Topics: []string{}}}); err != nil {
		t.Fatal(err)
	}
	topicGrowth(t, s, &topicJudge{}).sampleTopicDemand(context.Background())
	if labels := topicLabels(s, key); len(labels) != 1 || labels[0].ID != kept.ID {
		t.Fatalf("labels = %+v", labels)
	}
	for _, unreadable := range []string{"prompts.jsonl", "topic_labels.jsonl"} {
		t.Run(unreadable, func(t *testing.T) {
			s := testStore(t)
			key := writeChosenPrompts(t, s, "orion-0123456789ab", chosenPrompt(2, "claude", evidenceScope))
			if err := writeJSONLines(s.intentProjectPath(key, "topic_labels.jsonl"), []topicDemand{{ID: "kept", Topics: []string{}}}); err != nil {
				t.Fatal(err)
			}
			moved := s.intentProjectPath(key, unreadable)
			if err := os.Rename(moved, moved+".bak"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(moved, 0o700); err != nil {
				t.Fatal(err)
			}
			judge := &topicJudge{answers: func(int) string { return "" }}
			topicGrowth(t, s, judge).sampleTopicDemand(context.Background())
			if len(judge.calls) != 0 {
				t.Fatalf("judged a project with an unreadable %s", unreadable)
			}
			if err := os.Remove(moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(moved+".bak", moved); err != nil {
				t.Fatal(err)
			}
			if labels := topicLabels(s, key); len(labels) != 1 || labels[0].ID != "kept" {
				t.Fatalf("verdicts after an unreadable %s: %+v", unreadable, labels)
			}
		})
	}
}

func TestReadJSONLinesSkipsOnlyTheLinesItCannotRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prompts.jsonl")
	body := `{"id":"a"}` + "\nnot json\n" + `{"id":"` + strings.Repeat("x", 2<<20) + `","prompt":` + "\n" + `{"id":"b"}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, prompt := range readJSONLines[loggedPrompt](path) {
		ids = append(ids, prompt.ID)
	}
	if !slices.Equal(ids, []string{"a", "b"}) {
		t.Fatalf("ids = %v", ids)
	}
}

func TestJudgeItemNumberAcceptsOnlyABatchID(t *testing.T) {
	for id, want := range map[string]int{"P001": 1, "P012": 12, "P001garbage": 0, "P0001": 0, "P1": 0, "p001": 0, "P013": 0, "P000": 0} {
		if n, ok := judgeItemNumber(id, 12); ok != (want > 0) || ok && n != want {
			t.Errorf("judgeItemNumber(%q) = %d, %v", id, n, ok)
		}
	}
}

func TestIntentModelRunKeepsTheFailureLikeliestToRetry(t *testing.T) {
	for _, tc := range []struct {
		classes []string
		want    string
	}{
		{[]string{errorOffline, "invalid_output"}, errorOffline},
		{[]string{"invalid_output", errorOffline}, errorOffline},
		{[]string{errorOffline, "command_failed"}, errorOffline},
		{[]string{"command_failed", errorOffline}, errorOffline},
		{[]string{"timeout", "store_error"}, "timeout"},
		{[]string{"auth_failed", "store_error"}, "auth_failed"},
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
	writeChosenPrompts(t, s, "atlas-0123456789ab", chosenPrompt(1, "claude", evidenceScope))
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

func TestParseIntentLabelsAcceptsOnlyABatchID(t *testing.T) {
	batch := []loggedPrompt{{ID: "a"}, {ID: "b"}}
	output := `{"id":"P001garbage","intent":"implement"}` + "\n" + `{"id":"P002","intent":"implement"}`
	labels := parseIntentLabels([]byte(output), batch, map[string]bool{})
	if len(labels) != 1 || labels[0].ID != "b" {
		t.Fatalf("labels = %+v", labels)
	}
}

func TestIntentModelJobRetriesAfterAnOfflineLabeller(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	movableClock(s, halfDayStart)
	captureRule(t, s, backupRule, "devops")
	backup := storeRuleIDs(t, s)[backupRule]
	s.logIntentPrompt("/work/shop", "", "session", "check the nightly backup", "", "", nil, map[string][]string{ruleJudgeLiveArm: {backup}})
	judgeFailed := false
	runner := func(_ context.Context, _ []string, _ []string, _ string, stdin []byte) ([]byte, error) {
		if strings.Contains(string(stdin), "\nRules:\n") {
			judgeFailed = true
			return []byte("unexpected failure"), errors.New("exit status 1")
		}
		return []byte("getaddrinfo ENOTFOUND api.anthropic.com"), errors.New("exit status 1")
	}
	s.runIntentModelJob(context.Background(), config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}, true, runner)
	if run := s.lastIntentModelRun(); !judgeFailed || run.ErrorClass != errorOffline || run.RetryAt == "" {
		t.Fatalf("run %+v", run)
	}
}

func TestTopicDemandJudgesFreshPromptsBeforeRetriedOnes(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	retried := chosenPrompt(0, "claude", evidenceScope)
	prompts := []loggedPrompt{retried}
	for n := 1; n <= topicDemandRunLimit; n++ {
		prompts = append(prompts, chosenPrompt(n, "claude", evidenceScope))
	}
	key := writeChosenPrompts(t, s, "atlas-0123456789ab", prompts...)
	if err := writeJSONLines(s.intentProjectPath(key, "topic_labels.jsonl"), []topicDemand{{ID: retried.ID, Attempts: 1}}); err != nil {
		t.Fatal(err)
	}
	topicGrowth(t, s, &topicJudge{answers: func(int) string { return "" }}).sampleTopicDemand(context.Background())
	labels := topicLabels(s, key)
	if _, ok := finalLabel(labels, retried.ID); ok {
		t.Fatal("a retried prompt took a fresh prompt's place")
	}
	for n := 1; n <= topicDemandRunLimit; n++ {
		if _, ok := finalLabel(labels, chosenPrompt(n, "", nil).ID); !ok {
			t.Fatalf("fresh prompt %d not judged: %+v", n, labels)
		}
	}
}

func TestWorkingPlaceIsLookedUpOncePerHookCall(t *testing.T) {
	telemetryOn(t)
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q", repo)
	git("-C", repo, "remote", "add", "origin", "git@github.com:acme/shop.git")
	s.workingPlaces = &sync.Map{}
	first := s.workingPlace(repo)
	git("-C", repo, "remote", "set-url", "origin", "git@github.com:acme/other.git")
	if again := s.workingPlace(repo); again != first || first.remote != "github.com/acme/shop" {
		t.Fatalf("within a hook call: first %+v, again %+v", first, again)
	}
	hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "s1", "cwd": repo, "prompt": "hello there"})
	if s.workingPlaces != nil {
		t.Fatal("the hook call left its lookups behind")
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, calls := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	wrapper := "#!/bin/sh\necho \"$*\" >> " + calls + "\nexec " + real + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	installTopicPacks(t, s, repo)
	if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":["push","intent-model","vector-knn","vector-pull","rerank"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "s2", "cwd": repo, "prompt": "why did the nightly import fail this morning"})
	logged, _ := os.ReadFile(calls)
	if lookups := strings.Count(string(logged), "remote get-url origin"); lookups != 1 {
		t.Fatalf("a hook call looked the remote up %d times", lookups)
	}
	if later := s.workingPlace(repo); later.remote != "github.com/acme/other" {
		t.Fatalf("outside a hook call: %+v", later)
	}
	git("-C", repo, "remote", "set-url", "origin", "git@github.com:acme/shop.git")
	if latest := s.workingPlace(repo); latest.remote != "github.com/acme/shop" {
		t.Fatalf("a second lookup outside a hook call: %+v", latest)
	}
}

func TestTopicDemandGivesAFailedHostsPlacesToTheNextPrompts(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	var prompts, codex []loggedPrompt
	for n := range topicDemandRunLimit / 2 {
		scope := evidenceScope
		if n == topicDemandRunLimit/2-1 {
			scope = []string{"shared-billing/invoices"}
		}
		prompts = append(prompts, chosenPrompt(n, "claude", scope))
	}
	for n := range topicDemandRunLimit {
		codex = append(codex, chosenPrompt(topicDemandRunLimit/2+n, "codex", evidenceScope))
	}
	key := writeChosenPrompts(t, s, "atlas-0123456789ab", append(prompts, codex...)...)
	judge := &topicJudge{answers: func(int) string { return "" }, failHost: "claude"}
	g := topicGrowth(t, s, judge)
	g.sampleTopicDemand(context.Background())
	labels := topicLabels(s, key)
	for _, prompt := range codex {
		if _, ok := finalLabel(labels, prompt.ID); !ok {
			t.Fatalf("codex prompt %s not judged: %d labels", prompt.ID, len(labels))
		}
	}
	claudeCalls := 0
	for _, call := range judge.calls {
		if strings.HasPrefix(call, "claude\x00") {
			claudeCalls++
		}
	}
	if len(labels) != len(codex) || claudeCalls != 1 || g.judges["claude"] {
		t.Fatalf("%d labels, %d claude calls", len(labels), claudeCalls)
	}
}

func TestTopicDemandCountsEverySettledPromptTowardItsLimit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		scope  []string
		answer string
	}{
		{"nothing in scope", []string{}, ""},
		{"no valid answer", evidenceScope, `"shared-made-up/topic"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			s := testStore(t)
			var prompts []loggedPrompt
			for n := range topicDemandRunLimit + 5 {
				host := "claude"
				if n >= topicDemandRunLimit {
					host = "codex"
				}
				prompts = append(prompts, chosenPrompt(n, host, tc.scope))
			}
			key := writeChosenPrompts(t, s, "atlas-0123456789ab", prompts...)
			topicGrowth(t, s, &topicJudge{answers: func(int) string { return tc.answer }}).sampleTopicDemand(context.Background())
			if labels := topicLabels(s, key); len(labels) != topicDemandRunLimit {
				t.Fatalf("settled %d prompts in one run", len(labels))
			}
		})
	}
}

func TestTopicDemandSkipsPromptsChosenBeforeScopesListedTopics(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	key := writeChosenPrompts(t, s, "atlas-0123456789ab", chosenPrompt(1, "claude", evidenceScope))
	old := `{"id":"0010aa","at":"2026-12-18T09:00:00Z","host":"claude","prompt":"an earlier prompt","topic_scope":{"packs":["shared-investigation"]}}` + "\n"
	file, err := os.OpenFile(s.intentProjectPath(key, "prompts.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(old); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	judge := &topicJudge{answers: func(int) string { return "" }}
	topicGrowth(t, s, judge).sampleTopicDemand(context.Background())
	if labels := topicLabels(s, key); len(labels) != 1 || labels[0].ID == "0010aa" || len(judge.calls) != 1 {
		t.Fatalf("labels %+v, calls %d", labels, len(judge.calls))
	}
}
