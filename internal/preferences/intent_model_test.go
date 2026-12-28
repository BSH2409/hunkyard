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

func TestIntentLayerEncodingRoundTripsAndRefusesDamage(t *testing.T) {
	weights := map[string][]float64{"w:deploy": {0, 0, 0, 0, 0, 2.5, 0, 0}, "kw:implement": {0, 0, 0, -1.25, 0, 0, 0, 0}}
	data, err := encodeIntentLayer(intentLayerHeader{Version: "test", Bias: make([]float64, len(intentClasses)), Vocabulary: []string{"deploy"}}, weights)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := decodeIntentLayer(data)
	if err != nil {
		t.Fatal(err)
	}
	logits := make([]float64, len(intentClasses))
	layer.logits(map[string]float64{"w:deploy": 1, "w:unknown": 1}, logits)
	if got := intentClasses[argmax(logits)]; got != requestOperate || !layer.allowed["deploy"] {
		t.Fatalf("decoded layer predicts %s with logits %v", got, logits)
	}
	for _, damaged := range [][]byte{nil, []byte("HYIM0"), data[:len(data)-1], append(slices.Clone(data), 0)} {
		if _, err := decodeIntentLayer(damaged); err == nil {
			t.Fatalf("decoded a damaged layer of %d bytes", len(damaged))
		}
	}
}

func TestEmbeddedGlobalIntentLayerUsesOnlyItsVocabulary(t *testing.T) {
	layer := loadGlobalIntentLayer()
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
	global := loadGlobalIntentLayer()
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
			if source != tc.wantSource || tc.wantSource == "keyword" && kind != want || !slices.Contains(intentClasses, kind) {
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

func TestIntentModelJobLabelsTrainsAndChecksBeforeReplacing(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	repo := "/work/shop"
	prompts := []string{"the totals on the invoice page look off", "deploy it to staging", "walk me through the refund flow", "tidy the checkout handler"}
	for i := range 60 {
		s.logIntentPrompt(repo, "", "session", fmt.Sprintf("%s (%d)", prompts[i%len(prompts)], i), "", "", nil, nil, nil)
	}
	s.logIntentPrompt(repo, "", "session", "use token: abcdefghijklmnopqrstuvwxyz0123456789 for the call", "", "", nil, nil, nil)
	s.hostKind = "codex"
	s.logIntentPrompt(repo, "", "session", "a codex prompt that claude must not label", "", "", nil, nil, nil)
	key := intentProjectKey(repo)
	logged := readJSONLines[loggedPrompt](s.intentProjectPath(key, "prompts.jsonl"))
	if len(logged) != 61 || strings.Contains(fmt.Sprint(logged), "abcdefghijklmnop") {
		t.Fatalf("logged %d prompts; a secret must not be logged", len(logged))
	}
	if info, err := os.Stat(s.intentProjectPath(key, "prompts.jsonl")); err != nil || info.Mode().Perm() != 0o600 {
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
	global := config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}
	report := s.runIntentModelJob(context.Background(), global, false, runner)
	counts, _ := report["counts"].(intentModelCounts)
	if report["status"] != "success" || counts.Labelled != 60 || counts.LabelCalls != 1 || counts.Waiting != 1 || counts.Trained != 1 || counts.Adopted != 1 {
		t.Fatalf("first run = %v", report)
	}
	if layer, err := s.loadIntentProjectLayer(key); err != nil || layer == nil {
		t.Fatalf("no project layer after the first run: %v", err)
	}
	if record := s.loadIntentProject(key); record.Repo != repo || record.Layer == nil || record.Check == nil || record.Check.Held != 12 {
		t.Fatalf("project record = %+v", record)
	}
	if again := s.runIntentModelJob(context.Background(), global, false, runner); again["status"] != "already_complete" || len(calls) != 1 {
		t.Fatalf("second run the same day = %v after %d calls", again, len(calls))
	}
	if s.intentModelJobDue(global) || s.intentModelTiming().State != timingScheduled {
		t.Fatalf("timing after today's run = %+v", s.intentModelTiming())
	}
	forced := s.runIntentModelJob(context.Background(), global, true, runner)
	if forced["status"] != "success" || len(calls) != 1 {
		t.Fatalf("a forced run relabelled labelled prompts: %v after %d calls", forced, len(calls))
	}
}

func TestIntentModelJobReportsLabellerFailures(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	global := config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}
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
			s.logIntentPrompt("/work/shop", "", "session", "the totals look off", "", "", nil, nil, nil)
			runner := func(context.Context, []string, []string, string, []byte) ([]byte, error) {
				return []byte(tc.output), tc.err
			}
			report := s.runIntentModelJob(context.Background(), global, false, runner)
			if report["error_class"] != tc.want || s.lastIntentModelRun().ErrorClass != tc.want {
				t.Fatalf("report = %v, want error class %s", report, tc.want)
			}
		})
	}
}

func TestIntentModelShadowLogsThePromptAndMeasuresTheArm(t *testing.T) {
	read := telemetryOn(t)
	testutil.SetHome(t, t.TempDir())
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", packPromptPull)
	s := testStore(t)
	s.hostKind = "claude"
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "investigation", map[string]string{
		"evidence": "---\nsurface: reviews\ntier: prompt\n---\n- [inspect-run-evidence] When diagnosing a failure, read the run's logs before proposing a cause.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":["intent-model"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	prompt := "the totals on the invoice page look off since this morning"
	hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "observed", "cwd": cwd, "prompt": prompt})
	events := eventsOf(read(), "pack_shadow")
	if len(events) != 1 || events[0]["shadow_mode"] != packShadowIntentModel || events[0]["request_type_source"] != "model" || events[0]["project_layer"] != false {
		t.Fatalf("intent-model shadow events = %v", events)
	}
	raw, _ := json.Marshal(events[0])
	if strings.Contains(string(raw), "invoice") {
		t.Fatal("shadow telemetry contains the prompt")
	}
	repo, _ := RepositoryKey(cwd)
	logged := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
	if len(logged) != 1 || logged[0].Prompt != prompt || logged[0].Host != "claude" || logged[0].Session == "observed" {
		t.Fatalf("logged prompts = %+v", logged)
	}
}

func TestSessionStartStartsTheIntentModelJobWithoutAMaintenanceHost(t *testing.T) {
	cases := []struct {
		name        string
		config      string
		wantStarted bool
	}{
		{name: "arm on", config: `{"preferences_pack_shadow":["intent-model"]}`, wantStarted: true},
		{name: "arm off", config: `{}`},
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

func TestTrainIntentLayerIsDeterministic(t *testing.T) {
	var examples []intentExample
	for i, prompt := range []string{"the totals look off", "deploy it now", "walk me through refunds", "tidy the handler", "why does the job hang", "draft the release notes"} {
		for j := range 5 {
			examples = append(examples, intentExample{prompt: fmt.Sprintf("%s please %d", prompt, j), keyword: requestImplement, class: i % len(intentClasses)})
		}
	}
	global := loadGlobalIntentLayer()
	for name, base := range map[string]func(intentExample) []float64{
		"alone":                   nil,
		"on top of another layer": func(e intentExample) []float64 { return intentLogits(global, nil, e) },
	} {
		t.Run(name, func(t *testing.T) {
			train := func() []byte {
				data, err := trainIntentLayer(intentLayerHeader{Version: "test"}, examples, func(e intentExample) map[string]float64 { return intentFeatures(e, nil, true) }, base, 0.03, 30)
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

func TestIntentModelJobNeverHoldsUpThePromptHook(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	s.logIntentPrompt("/work/shop", "", "session", "the totals look off", "", "", nil, nil, nil)
	runner := func(context.Context, []string, []string, string, []byte) ([]byte, error) {
		logged := make(chan struct{})
		go func() {
			s.logIntentPrompt("/work/shop", "", "session", "a prompt typed while labelling runs", "", "", nil, nil, nil)
			close(logged)
		}()
		select {
		case <-logged:
		case <-time.After(5 * time.Second):
			t.Error("the prompt hook waited on the labelling call")
		}
		return []byte(`{"id":"P001","intent":"investigate"}`), nil
	}
	report := s.runIntentModelJob(context.Background(), config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}, true, runner)
	if report["status"] != "success" {
		t.Fatalf("report = %v", report)
	}
	if got := len(readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey("/work/shop"), "prompts.jsonl"))); got != 2 {
		t.Fatalf("logged %d prompts, want 2", got)
	}
}

func TestIntentModelJobLabelsEachHostWithItsOwnFamily(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude", "codex")
	s := testStore(t)
	for _, host := range []string{"claude", "codex", "other"} {
		s.hostKind = host
		for i := range 3 {
			s.logIntentPrompt("/work/shop", "", "session", fmt.Sprintf("a %s prompt about the totals %d", host, i), "", "", nil, nil, nil)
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
	report := s.runIntentModelJob(context.Background(), config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}, true, runner)
	counts, _ := report["counts"].(intentModelCounts)
	if report["status"] != "success" || counts.Labelled != 6 || counts.LabelCalls != 2 || counts.Waiting != 3 {
		t.Fatalf("report = %v", report)
	}
	for host, other := range map[string]string{"claude": "codex prompt", "codex": "claude prompt"} {
		if !strings.Contains(seen[host], "a "+host+" prompt") || strings.Contains(seen[host], other) || strings.Contains(seen[host], "other prompt") {
			t.Fatalf("%s labeller saw %q", host, seen[host])
		}
	}
}

func TestIntentModelJobKeepsOneCallBudgetForTheWholeRun(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	for project := range 3 {
		for i := range 4 * intentLabelBatch {
			s.logIntentPrompt(fmt.Sprintf("/work/project-%d", project), "", "session", fmt.Sprintf("the totals look off %d", i), "", "", nil, nil, nil)
		}
	}
	runner := func(_ context.Context, _, _ []string, _ string, stdin []byte) ([]byte, error) {
		return []byte(`{"id":"P001","intent":"investigate"}`), nil
	}
	report := s.runIntentModelJob(context.Background(), config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}, true, runner)
	if counts, _ := report["counts"].(intentModelCounts); counts.LabelCalls != intentLabelMaxBatches {
		t.Fatalf("made %d labelling calls across projects, want %d", counts.LabelCalls, intentLabelMaxBatches)
	}
}

func TestIntentModelCheckComparesAgainstTheGlobalLayerOutOfSample(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	repo := "/work/shop"
	prompts := []string{"the totals on the invoice page look off", "push the build to staging", "walk me through the refund flow", "tidy the checkout handler", "the importer hangs on large files"}
	for i := range 80 {
		s.logIntentPrompt(repo, "", "session", fmt.Sprintf("%s (%d)", prompts[i%len(prompts)], i), "", "", nil, nil, nil)
	}
	runner := func(_ context.Context, _, _ []string, _ string, stdin []byte) ([]byte, error) {
		var out strings.Builder
		for i := 1; i <= strings.Count(string(stdin), "\n=== P"); i++ {
			fmt.Fprintf(&out, `{"id":"P%03d","intent":"%s"}`+"\n", i, []string{requestInvestigate, requestOperate, requestQuestion, requestImplement, requestInvestigate}[(i-1)%5])
		}
		return []byte(out.String()), nil
	}
	global := config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}
	key := intentProjectKey(repo)
	var baselines []float64
	for range 2 {
		s.runIntentModelJob(context.Background(), global, true, runner)
		baselines = append(baselines, s.loadIntentProject(key).Check.GlobalF1)
	}
	if baselines[0] != baselines[1] {
		t.Fatalf("the check's baseline moved from %.3f to %.3f with no new prompts: a layer trained on the held-out prompts was scored on them", baselines[0], baselines[1])
	}
}

func TestIntentModelDropsAProjectLayerThatLosesToTheGlobalLayer(t *testing.T) {
	s := testStore(t)
	weights := map[string][]float64{"w:zebra": make([]float64, len(intentClasses))}
	weights["w:zebra"][slices.Index(intentClasses, requestQuestion)] = 5
	encoded, err := encodeIntentLayer(intentLayerHeader{Version: "test", Bias: make([]float64, len(intentClasses)), Vocabulary: []string{"zebra"}}, weights)
	if err != nil {
		t.Fatal(err)
	}
	global, err := decodeIntentLayer(encoded)
	if err != nil {
		t.Fatal(err)
	}
	key := intentProjectKey("/work/shop")
	if err := ensureDirectory(s.intentProjectPath(key)); err != nil {
		t.Fatal(err)
	}
	if err := atomicReplace(s.intentProjectPath(key, "layer.bin"), encoded); err != nil {
		t.Fatal(err)
	}
	record, _ := json.Marshal(intentProject{Repo: "/work/shop", Layer: &intentLayerRecord{TrainedAt: "2026-08-18T12:00:00Z", Examples: 50}})
	if err := atomicReplace(s.intentProjectPath(key, "project.json"), record); err != nil {
		t.Fatal(err)
	}
	// The project's older prompts read as operate and its newest fifth,
	// held out, as question: a layer trained on the older ones loses there.
	var prompts []loggedPrompt
	var labels []promptLabel
	for i := range 50 {
		prompt := loggedPrompt{ID: fmt.Sprint("p", i), At: fmt.Sprintf("2026-08-19T10:%02d:00Z", i), Host: "claude", Prompt: fmt.Sprintf("zebra stripes and spots on page %d today", i)}
		intent := requestOperate
		if i >= 40 {
			intent = requestQuestion
		}
		prompts = append(prompts, prompt)
		labels = append(labels, promptLabel{ID: prompt.ID, Intent: intent})
	}
	check, err := s.retrainIntentProject(key, global, prompts, labels, s.config.Clock())
	if err != nil {
		t.Fatal(err)
	}
	if check == nil || check.Adopted || check.GlobalF1 != 1 || check.ProjectF1 >= check.GlobalF1 {
		t.Fatalf("check = %+v, want the project layer to lose", check)
	}
	if _, err := os.Stat(s.intentProjectPath(key, "layer.bin")); !os.IsNotExist(err) {
		t.Fatalf("the losing project kept its layer: %v", err)
	}
	if kept := s.loadIntentProject(key); kept.Layer != nil || kept.Check == nil || kept.Check.Adopted {
		t.Fatalf("project record = %+v", kept)
	}
	if layer, _ := s.loadIntentProjectLayer(key); layer != nil {
		t.Fatal("the shadow arm would still read the dropped layer")
	}
}
