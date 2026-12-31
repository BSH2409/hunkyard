package preferences

import (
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

var learningIsOn = true

// learningConfig is the settings of a user who agreed to rule learning.
var learningConfig = config.Config{PreferencesRuleLearning: &learningIsOn}

// keepPrompt logs a prompt with the rules offered for it, none of which the
// agent had.
func keepPrompt(s *Store, repo, prompt string, offered map[string][]string) {
	s.logPrompt(promptRequest{repo: repo, authored: prompt}, "session", learnedChoice{how: choiceNoModel, offered: offered}, Selection{})
}

func TestRequestTypeLayerEncodingRoundTripsAndRefusesDamage(t *testing.T) {
	weights := map[string][]float64{"w:deploy": {0, 0, 0, 0, 0, 2.5, 0, 0}, "kw:implement": {0, 0, 0, -1.25, 0, 0, 0, 0}}
	data, err := encodeRequestTypeLayer(requestTypeLayerHeader{Version: "test", Bias: make([]float64, len(requestTypes)), Vocabulary: []string{"deploy"}}, weights)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := decodeRequestTypeLayer(data)
	if err != nil {
		t.Fatal(err)
	}
	logits := make([]float64, len(requestTypes))
	layer.logits(map[string]float64{"w:deploy": 1, "w:unknown": 1}, logits)
	if got := requestTypes[argmax(logits)]; got != requestOperate || !layer.allowed["deploy"] {
		t.Fatalf("decoded layer predicts %s with logits %v", got, logits)
	}
	for _, damaged := range [][]byte{nil, []byte("HYIM0"), data[:len(data)-1], append(slices.Clone(data), 0)} {
		if _, err := decodeRequestTypeLayer(damaged); err == nil {
			t.Fatalf("decoded a damaged layer of %d bytes", len(damaged))
		}
	}
}

func TestEmbeddedGlobalRequestTypeLayerUsesOnlyItsVocabulary(t *testing.T) {
	layer := loadGlobalLayer()
	if layer == nil || len(layer.Vocabulary) == 0 || len(layer.names) == 0 {
		t.Fatal("the embedded global layer does not decode")
	}
	for _, name := range layer.names {
		kind, body, _ := strings.Cut(name, ":")
		var words []string
		switch kind {
		case "w", "f", "o":
			words = []string{body}
		case "b", "f2":
			words = strings.Split(body, "_")
		}
		for _, word := range words {
			if !layer.allowed[word] {
				t.Fatalf("feature %q uses a word outside the reviewed vocabulary", name)
			}
		}
	}
}

func TestPredictRequestTypeKeepsKeywordMatchesAndModelsTheRest(t *testing.T) {
	global := loadGlobalLayer()
	cases := []struct {
		name       string
		prompt     string
		wantSource string
	}{
		{name: "pattern match", prompt: "deploy the worker to staging", wantSource: "keyword"},
		{name: "no pattern", prompt: "the totals on the invoice page look off since this morning", wantSource: "model"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kind, source := predictRequestType(global, nil, tc.prompt, "")
			want, _ := classifyRequest(tc.prompt, "")
			if source != tc.wantSource || tc.wantSource == "keyword" && kind != want || !slices.Contains(requestTypes, kind) {
				t.Fatalf("predictRequestType = %s from %s", kind, source)
			}
		})
	}
}

func TestRunAutoJobsRunsInOrderAndHonoursPrerequisites(t *testing.T) {
	s := testStore(t)
	var ran []string
	job := func(name, key, prerequisite string, scheduled bool, status string) autoJob {
		j := autoJob{name: name, reportKey: key, prerequisite: prerequisite, run: func(context.Context, *Store, autoJobRequest) (map[string]any, error) {
			ran = append(ran, name)
			return map[string]any{"status": status}, nil
		}}
		if scheduled {
			j.isDue = func(*Store, config.Config, *generation) bool { return false }
		}
		return j
	}
	previous := autoJobs
	t.Cleanup(func() { autoJobs = previous })
	cases := []struct {
		name      string
		base      string
		only      string
		wantRan   []string
		wantMerge map[string]any
	}{
		{
			name:      "base succeeds",
			base:      "success",
			wantRan:   []string{"base", "after", "rider", "independent"},
			wantMerge: map[string]any{"status": "success", "after": map[string]any{"status": "success"}, "rider": map[string]any{"status": "success"}, "independent": map[string]any{"status": "failed"}},
		},
		{
			name:      "base fails",
			base:      "failed",
			wantRan:   []string{"base", "independent"},
			wantMerge: map[string]any{"status": "failed", "after": map[string]any{"status": "skipped", "reason": "base_failed"}, "independent": map[string]any{"status": "failed"}},
		},
		{
			name:      "one job alone",
			base:      "success",
			only:      "independent",
			wantRan:   []string{"independent"},
			wantMerge: map[string]any{"status": "failed"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ran = nil
			autoJobs = []autoJob{
				job("base", "", "", true, tc.base),
				job("after", "after", "base", true, "success"),
				job("rider", "rider", "base", false, "success"),
				job("independent", "independent", "", true, "failed"),
			}
			result, err := s.runAutoJobs(context.Background(), autoJobRequest{only: tc.only})
			got, _ := json.Marshal(result)
			want, _ := json.Marshal(tc.wantMerge)
			if err != nil || !slices.Equal(ran, tc.wantRan) || string(got) != string(want) {
				t.Fatalf("ran %v, result %s, error %v; want %v and %s", ran, got, err, tc.wantRan, want)
			}
		})
	}
}

func TestLearningJobLabelsAndTrains(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	repo := "/work/shop"
	prompts := []string{"the totals on the invoice page look off", "deploy it to staging", "walk me through the refund flow", "tidy the checkout handler"}
	for i := range 60 {
		keepPrompt(s, repo, fmt.Sprintf("%s (%d)", prompts[i%len(prompts)], i), nil)
	}
	keepPrompt(s, repo, "use token: abcdefghijklmnopqrstuvwxyz0123456789 for the call", nil)
	s.hostKind = "codex"
	keepPrompt(s, repo, "a codex prompt that claude must not label", nil)
	key := learningProjectKey(repo)
	logged := readJSONLines[loggedPrompt](s.learningProjectPath(key, "prompts.jsonl"))
	if len(logged) != 61 || strings.Contains(fmt.Sprint(logged), "abcdefghijklmnop") {
		t.Fatalf("logged %d prompts; a secret must not be logged", len(logged))
	}
	if info, err := os.Stat(s.learningProjectPath(key, "prompts.jsonl")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("prompt log mode = %v, %v", info, err)
	}
	var calls [][]string
	runner := func(_ context.Context, argv, env []string, dir string, stdin []byte) ([]byte, error) {
		calls = append(calls, argv)
		entries, _ := os.ReadDir(dir)
		if len(entries) != 0 || !slices.Contains(env, "LEARN_PREFERENCES_MAINTENANCE=1") || !slices.Contains(argv, "--tools") || slices.Contains(argv, "--setting-sources") || strings.Contains(string(stdin), "codex prompt") {
			t.Fatalf("labeller ran in %s with %d files, argv %v", dir, len(entries), argv)
		}
		var out strings.Builder
		for i := 1; i <= strings.Count(string(stdin), "\n=== P"); i++ {
			intent := []string{requestInvestigate, requestOperate, requestQuestion, requestImplement}[(i-1)%4]
			fmt.Fprintf(&out, `{"id":"P%03d","intent":"%s"}`+"\n", i, intent)
		}
		return []byte(out.String()), nil
	}
	global := learningConfig
	report := s.runLearningJob(context.Background(), global, false, runner)
	counts, _ := report["counts"].(learningCounts)
	if report["status"] != "success" || counts.Labelled != 60 || counts.LabelCalls != 1 || counts.Waiting != 1 || counts.Trained != 1 || counts.Adopted != 1 {
		t.Fatalf("first run = %v", report)
	}
	if layer, err := s.loadProjectLayer(key); err != nil || layer == nil {
		t.Fatalf("no project layer after the first run: %v", err)
	}
	if again := s.runLearningJob(context.Background(), global, false, runner); again["status"] != "already_complete" || len(calls) != 1 {
		t.Fatalf("second run the same day = %v after %d calls", again, len(calls))
	}
	if s.learningJobDue(global) || s.learningTiming().State != timingScheduled {
		t.Fatalf("timing after today's run = %+v", s.learningTiming())
	}
	forced := s.runLearningJob(context.Background(), global, true, runner)
	if forced["status"] != "success" || len(calls) != 1 {
		t.Fatalf("a forced run relabelled labelled prompts: %v after %d calls", forced, len(calls))
	}
}

func TestLearningJobReportsLabellerFailures(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	global := learningConfig
	cases := []struct {
		name      string
		installed []string
		output    string
		err       error
		want      string
	}{
		{name: "no claude", want: "no_labeller"},
		{name: "logged out", installed: []string{"claude"}, err: fmt.Errorf("exit 1: please log in"), want: "auth_failed"},
		{name: "prose", installed: []string{"claude"}, output: "I cannot label these.", want: "invalid_output"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fakeLookPath(t, tc.installed...)
			s := testStore(t)
			s.hostKind = "claude"
			keepPrompt(s, "/work/shop", "the totals look off", nil)
			runner := func(context.Context, []string, []string, string, []byte) ([]byte, error) {
				return []byte(tc.output), tc.err
			}
			report := s.runLearningJob(context.Background(), global, false, runner)
			if report["error_class"] != tc.want || s.lastLearningRun().ErrorClass != tc.want {
				t.Fatalf("report = %v, want error class %s", report, tc.want)
			}
		})
	}
}

func TestSessionStartStartsTheLearningJobWithoutAMaintenanceHost(t *testing.T) {
	cases := []struct {
		name        string
		config      string
		wantStarted bool
	}{
		{name: "on", config: `{"preferences_rule_learning":true}`, wantStarted: true},
		{name: "off", config: `{}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			s := testStore(t)
			if err := os.WriteFile(config.GlobalConfigPath(), []byte(tc.config), 0o600); err != nil {
				t.Fatal(err)
			}
			var started []string
			previous := startDetached
			startDetached = func(argv []string, _ string) error { started = argv; return nil }
			t.Cleanup(func() { startDetached = previous })
			hookResponse(t, s, "SessionStart", map[string]any{"session_id": "s", "cwd": t.TempDir(), "source": "startup"})
			if got := slices.Contains(started, "--auto"); got != tc.wantStarted {
				t.Fatalf("started %v, want started %v", started, tc.wantStarted)
			}
		})
	}
}

func TestTrainRequestTypeLayerIsDeterministic(t *testing.T) {
	var examples []requestTypeExample
	for i, prompt := range []string{"the totals look off", "deploy it now", "walk me through refunds", "tidy the handler", "why does the job hang", "draft the release notes"} {
		for j := range 5 {
			examples = append(examples, requestTypeExample{prompt: fmt.Sprintf("%s please %d", prompt, j), keyword: requestImplement, class: i % len(requestTypes)})
		}
	}
	global := loadGlobalLayer()
	for name, base := range map[string]func(requestTypeExample) []float64{
		"alone":                   nil,
		"on top of another layer": func(e requestTypeExample) []float64 { return requestTypeLogits(global, nil, e) },
	} {
		t.Run(name, func(t *testing.T) {
			train := func() []byte {
				data, err := trainRequestTypeLayer(requestTypeLayerHeader{Version: "test"}, examples, func(e requestTypeExample) map[string]float64 { return requestTypeFeatures(e, nil, true) }, base, 0.03, 30)
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			first := train()
			for range 3 {
				if !slices.Equal(train(), first) {
					t.Fatal("training twice on the same prompts gave different layers")
				}
			}
		})
	}
}

func TestLearningJobNeverHoldsUpThePromptHook(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	keepPrompt(s, "/work/shop", "the totals look off", nil)
	runner := func(context.Context, []string, []string, string, []byte) ([]byte, error) {
		logged := make(chan struct{})
		go func() {
			keepPrompt(s, "/work/shop", "a prompt typed while labelling runs", nil)
			close(logged)
		}()
		select {
		case <-logged:
		case <-time.After(5 * time.Second):
			t.Error("the prompt hook waited on the labelling call")
		}
		return []byte(`{"id":"P001","intent":"investigate"}`), nil
	}
	report := s.runLearningJob(context.Background(), learningConfig, true, runner)
	if report["status"] != "success" {
		t.Fatalf("report = %v", report)
	}
	if got := len(readJSONLines[loggedPrompt](s.learningProjectPath(learningProjectKey("/work/shop"), "prompts.jsonl"))); got != 2 {
		t.Fatalf("logged %d prompts, want 2", got)
	}
}

func TestLearningJobLabelsEachHostWithItsOwnFamily(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude", "codex")
	s := testStore(t)
	for _, host := range []string{"claude", "codex", "other"} {
		s.hostKind = host
		for i := range 3 {
			keepPrompt(s, "/work/shop", fmt.Sprintf("a %s prompt about the totals %d", host, i), nil)
		}
	}
	seen := map[string]string{}
	runner := func(_ context.Context, argv, _ []string, _ string, stdin []byte) ([]byte, error) {
		seen[argv[0]] = string(stdin)
		var out strings.Builder
		for i := 1; i <= strings.Count(string(stdin), "\n=== P"); i++ {
			fmt.Fprintf(&out, `{"id":"P%03d","intent":"investigate"}`+"\n", i)
		}
		if argv[0] == "codex" && !slices.Contains(argv, "read-only") {
			t.Fatalf("codex labeller argv %v is not read-only", argv)
		}
		return []byte(out.String()), nil
	}
	report := s.runLearningJob(context.Background(), learningConfig, true, runner)
	counts, _ := report["counts"].(learningCounts)
	if report["status"] != "success" || counts.Labelled != 6 || counts.LabelCalls != 2 || counts.Waiting != 3 {
		t.Fatalf("report = %v", report)
	}
	for host, other := range map[string]string{"claude": "codex prompt", "codex": "claude prompt"} {
		if !strings.Contains(seen[host], "a "+host+" prompt") || strings.Contains(seen[host], other) || strings.Contains(seen[host], "other prompt") {
			t.Fatalf("%s labeller saw %q", host, seen[host])
		}
	}
}

func TestLearningJobKeepsOneCallBudgetForTheWholeRun(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	for project := range 3 {
		for i := range 4 * labelBatchSize {
			keepPrompt(s, fmt.Sprintf("/work/project-%d", project), fmt.Sprintf("the totals look off %d", i), nil)
		}
	}
	runner := func(_ context.Context, _, _ []string, _ string, stdin []byte) ([]byte, error) {
		return []byte(`{"id":"P001","intent":"investigate"}`), nil
	}
	report := s.runLearningJob(context.Background(), learningConfig, true, runner)
	if counts, _ := report["counts"].(learningCounts); counts.LabelCalls != labelMaxBatches {
		t.Fatalf("made %d labelling calls across projects, want %d", counts.LabelCalls, labelMaxBatches)
	}
}

func TestAProjectLayerThatLosesToTheGlobalLayerIsDropped(t *testing.T) {
	s := testStore(t)
	weights := map[string][]float64{"w:zebra": make([]float64, len(requestTypes))}
	weights["w:zebra"][slices.Index(requestTypes, requestQuestion)] = 5
	encoded, err := encodeRequestTypeLayer(requestTypeLayerHeader{Version: "test", Bias: make([]float64, len(requestTypes)), Vocabulary: []string{"zebra"}}, weights)
	if err != nil {
		t.Fatal(err)
	}
	global, err := decodeRequestTypeLayer(encoded)
	if err != nil {
		t.Fatal(err)
	}
	key := learningProjectKey("/work/shop")
	if err := ensureDirectory(s.learningProjectPath(key)); err != nil {
		t.Fatal(err)
	}
	if err := atomicReplace(s.learningProjectPath(key, "layer.bin"), encoded); err != nil {
		t.Fatal(err)
	}
	// The project's older prompts read as operate and its newest fifth,
	// held out, as question: a layer trained on the older ones loses there.
	var prompts []loggedPrompt
	var labels []promptLabel
	for i := range 50 {
		prompt := loggedPrompt{ID: fmt.Sprint("p", i), At: fmt.Sprintf("2026-08-19T10:%02d:00Z", i), Host: "claude", Prompt: fmt.Sprintf("zebra stripes and spots on page %d today", i)}
		kind := requestOperate
		if i >= 40 {
			kind = requestQuestion
		}
		prompts = append(prompts, prompt)
		labels = append(labels, promptLabel{ID: prompt.ID, Kind: kind})
	}
	pass := &learningPass{store: s, global: global, now: s.config.Clock()}
	if err := pass.retrainProjectLayer(key, prompts, labels); err != nil || pass.run.Counts.Trained != 1 || pass.run.Counts.Adopted != 0 {
		t.Fatalf("counts %+v, %v; want the project layer to lose", pass.run.Counts, err)
	}
	if _, err := os.Stat(s.learningProjectPath(key, "layer.bin")); !os.IsNotExist(err) {
		t.Fatalf("the losing project kept its layer: %v", err)
	}
}
