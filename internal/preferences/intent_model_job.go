package preferences

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// Each prompt is labelled by its own host's model family; prompts from other
// hosts wait. Two runs a day let the rule judge keep up with a busy day.
const (
	intentLabelBatch      = 60
	intentLabelMaxBatches = 10 // one budget for the whole run, every host and project
	intentLabelTimeout    = 10 * time.Minute
	intentMinExamples     = 40
	intentProjectL2       = 0.03
	intentEpochs          = 150
)

type intentProject struct {
	Repo  string             `json:"repo"`
	Layer *intentLayerRecord `json:"layer,omitempty"`
	Check *intentLayerCheck  `json:"check,omitempty"`
}

type intentLayerRecord struct {
	TrainedAt string `json:"trained_at"`
	Examples  int    `json:"examples"`
}

// A project keeps its layer only while, on held-out prompts neither layer
// saw, it scores at least as well as the global layer.
type intentLayerCheck struct {
	At        string  `json:"at"`
	Held      int     `json:"held"`
	GlobalF1  float64 `json:"global_f1"`
	ProjectF1 float64 `json:"project_f1"`
	Adopted   bool    `json:"adopted"`
}

type intentModelRun struct {
	At         string `json:"at"`
	LocalDate  string `json:"local_date"`
	Slot       string `json:"slot"`
	Outcome    string `json:"outcome"`
	ErrorClass string `json:"error_class,omitempty"`
	RetryAt    string `json:"retry_at,omitempty"`
	// CallsToday counts the model calls of every run on LocalDate.
	CallsToday int               `json:"calls_today"`
	Counts     intentModelCounts `json:"counts"`
}

// retryPending is whether a run that went offline or slept is still
// waiting out its retry delay.
func (r intentModelRun) retryPending(now time.Time) bool {
	retry, err := time.Parse(time.RFC3339, r.RetryAt)
	return err == nil && now.Before(retry)
}

type intentModelCounts struct {
	Projects      int `json:"projects"`
	Pruned        int `json:"pruned"`
	Labelled      int `json:"labelled"`
	LabelCalls    int `json:"label_calls"`
	Waiting       int `json:"waiting"`
	Trained       int `json:"trained"`
	Adopted       int `json:"adopted"`
	Judged        int `json:"judged"`
	JudgeCalls    int `json:"judge_calls"`
	RerankPairs   int `json:"rerank_pairs"`
	EditsJudged   int `json:"edits_judged"`
	TopicsSampled int `json:"topics_sampled"`
}

var intentLabelLine = regexp.MustCompile(`\{[^{}]*\}`)

const intentLabelInstructions = `You label developer requests to a coding agent. For each item you get the agent's previous reply (its end) and the developer's next prompt. Name the prompt's request type, one of:

steering (short go-ahead, acknowledgement, choice, continue, meta), question (asks for information or explanation, no change), investigate (debug, diagnose, analyse), implement (write or change code or config), review (review code or a PR), operate (run, deploy, delete, push, remote or data operations), plan (design or plan), write (docs, issues, PR text).

Judge what the developer asks for, not what the agent might do first. When the prompt is only a go-ahead to something the previous reply offered, name the type of the offered action. Output one JSON object per line and nothing else:
{"id":"P001","intent":"operate"}

# Items
`

func (s *Store) lastIntentModelRun() intentModelRun {
	var run intentModelRun
	data, err := regularFile(s.dataPath("intent-model", "run.json"))
	if err != nil || json.Unmarshal(data, &run) != nil {
		return intentModelRun{}
	}
	return run
}

func halfDaySlot(t time.Time) string {
	local := t.Local()
	if local.Hour() < 12 {
		return local.Format("2006-01-02") + " am"
	}
	return local.Format("2006-01-02") + " pm"
}

func (s *Store) intentModelJobDue(global config.Config) bool {
	if !intentModelOn(global) {
		return s.promptDataExpired()
	}
	run, now := s.lastIntentModelRun(), s.config.Clock()
	return run.Slot != halfDaySlot(now) && !run.retryPending(now)
}

// promptDataExpired reports whether a log holds an entry past retention.
// Entries are in the order they were logged, so the first is the oldest.
func (s *Store) promptDataExpired() bool {
	cutoff := s.config.Clock().Add(-intentPromptRetention)
	for _, key := range s.intentProjectKeys() {
		for _, name := range []string{"prompts.jsonl", "edits.jsonl"} {
			if at, ok := firstEntryAt(s.intentProjectPath(key, name)); ok && at.Before(cutoff) {
				return true
			}
		}
	}
	return false
}

func firstEntryAt(name string) (time.Time, bool) {
	file, err := os.Open(name)
	if err != nil {
		return time.Time{}, false
	}
	defer file.Close()
	var entry struct {
		At time.Time `json:"at"`
	}
	err = json.NewDecoder(file).Decode(&entry)
	return entry.At, err == nil
}

func (s *Store) intentModelTiming() jobTiming {
	now := s.config.Clock()
	run := s.lastIntentModelRun()
	timing := jobTiming{}
	if run.Outcome == "failed" {
		timing.Failed = run.ErrorClass
	}
	local := now.Local()
	switch {
	case s.jobRunning(JobIntentModel):
		timing.State, timing.Next = timingRunning, "running"
	case run.retryPending(now):
		retry, _ := time.Parse(time.RFC3339, run.RetryAt)
		timing.State, timing.Next, timing.At = timingScheduled, inHours(retry.Sub(now)), run.RetryAt
	case run.Slot != halfDaySlot(now):
		timing.State, timing.Next = timingDue, "due now"
	default:
		next := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, local.Location())
		if local.Hour() >= 12 {
			next = time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, local.Location())
		}
		timing.State, timing.Next, timing.At = timingScheduled, inHours(next.Sub(now)), next.Format(time.RFC3339)
	}
	return timing
}

// A failed labelling call ends labelling for the run, not retraining. With
// the arm off or no network, a run only drops what is past retention and
// retrains on the rest, without asking a model.
func (s *Store) runIntentModelJob(ctx context.Context, global config.Config, force bool, runner maintenanceRunner) map[string]any {
	on := intentModelOn(global) || force
	if !force && !s.intentModelJobDue(global) {
		if !on {
			return nil
		}
		return map[string]any{"status": "already_complete"}
	}
	offline := on && !networkUp()
	if offline && !s.promptDataExpired() {
		return map[string]any{"status": "skipped", "reason": errorOffline}
	}
	var report map[string]any
	err := s.withAutoLock(JobIntentModel, func() error {
		report = s.intentModelJobLocked(ctx, runner, on && !offline, global.PreferencesRuleLearning && !slices.Contains(global.PreferencesPackShadow, packShadowIntentModel))
		return nil
	})
	switch {
	case lockBusy(err):
		return map[string]any{"status": "skipped", "reason": "already_running"}
	case err != nil:
		return map[string]any{"status": "failed", "error_class": "store_error"}
	case offline:
		return map[string]any{"status": "skipped", "reason": errorOffline, "counts": report["counts"]}
	}
	return report
}

type intentModelGrowth struct {
	store        *Store
	runner       maintenanceRunner
	global       *intentLayer
	now          time.Time
	labellers    map[string]bool
	callsLeft    int
	unlabellable bool
	emptyDir     string
	run          intentModelRun
	judges       map[string]bool
	judgeLeft    int
	rules        map[string]rule
	demand       *packDemand
	// earlierCalls were made by the day's runs before this one.
	earlierCalls int
	// skipsTopics is on for rule learning alone, which does not use the
	// answers.
	skipsTopics bool
	// wasOn is whether the user's settings had judging on as the run began.
	wasOn bool
}

// modelCallsPerDay stops repeated or retried runs from spending more: the
// two scheduled runs of a day make about 130 at most.
const modelCallsPerDay = 200

func (g *intentModelGrowth) callsToday() int {
	return g.earlierCalls + g.run.Counts.LabelCalls + g.run.Counts.JudgeCalls
}

// mayAsk is asked before every model call: the user can turn judging off
// during a run.
func (g *intentModelGrowth) mayAsk() bool {
	return g.callsToday() < modelCallsPerDay && (!g.wasOn || judgingOn())
}

func judgingOn() bool {
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	return intentModelOn(global)
}

func (r intentModelRun) callsOn(day time.Time) int {
	if r.LocalDate != day.Local().Format("2006-01-02") {
		return 0
	}
	return r.CallsToday
}

var intentLabelHosts = []string{"claude", "codex"}

// fail keeps the run's first failure unless a later one is likelier to be
// the machine going offline or asleep, so the run still retries.
func (g *intentModelGrowth) fail(class string) {
	retryRank := func(class string) int {
		switch class {
		case errorOffline:
			return 2
		case "timeout", "command_failed":
			return 1
		}
		return 0
	}
	if g.run.Outcome == "failed" && retryRank(class) <= retryRank(g.run.ErrorClass) {
		return
	}
	g.run.Outcome, g.run.ErrorClass = "failed", class
}

// Claude keeps user settings loaded, as maintenance does: a profile that
// signs in with a token set there cannot authenticate without them.
func intentLabellerArgv(host string) []string {
	model := config.AdviserDefault(config.AdviserResolve, host)
	if host == "codex" {
		argv := maintenanceArgv(config.PreferencesMaintenance{Host: host, Model: model.Model, Effort: model.Effort})
		return slices.Insert(argv, len(argv)-1, "--ephemeral")
	}
	return []string{"claude", "-p", "--model", model.Model, "--effort", model.Effort, "--output-format", "text", "--tools", "", "--no-session-persistence"}
}

func (g *intentModelGrowth) askInstalledHosts() {
	for _, host := range intentLabelHosts {
		if _, err := maintenanceAdviserLookPath(host); err == nil {
			g.labellers[host], g.judges[host] = true, true
		}
	}
}

func (s *Store) intentModelJobLocked(ctx context.Context, runner maintenanceRunner, asksModels, skipsTopics bool) map[string]any {
	start := time.Now()
	now := s.config.Clock()
	growth := &intentModelGrowth{store: s, runner: runner, global: loadGlobalIntentLayer(), now: now, labellers: map[string]bool{}, callsLeft: intentLabelMaxBatches, judges: map[string]bool{}, judgeLeft: ruleJudgeRunLimit,
		run: intentModelRun{At: now.UTC().Format(time.RFC3339), LocalDate: now.Local().Format("2006-01-02"), Slot: halfDaySlot(now), Outcome: "success"}}
	growth.skipsTopics, growth.wasOn = skipsTopics, judgingOn()
	growth.earlierCalls = s.lastIntentModelRun().callsOn(now)
	if asksModels {
		growth.askInstalledHosts()
	}
	empty, err := os.MkdirTemp("", "hunkyard-intent-label-")
	if err != nil {
		return map[string]any{"status": "failed", "error_class": "store_error"}
	}
	defer os.RemoveAll(empty)
	growth.emptyDir = empty
	keys, _ := os.ReadDir(s.dataPath("intent-model", "projects"))
	projects := []map[string]any{}
	for _, entry := range keys {
		if !entry.IsDir() {
			continue
		}
		growth.run.Counts.Projects++
		project := map[string]any{"project": entry.Name()}
		if err := growth.growProject(ctx, entry.Name(), project); err != nil {
			growth.fail("store_error")
			project["error_class"] = "store_error"
		}
		projects = append(projects, project)
		s.recordIntentProject(project)
	}
	growth.sampleTopicDemand(ctx)
	growth.trainScorers()
	if !asksModels {
		return map[string]any{"status": growth.run.Outcome, "counts": growth.run.Counts, "projects": projects}
	}
	if growth.unlabellable && growth.run.Outcome == "success" && len(growth.labellers) == 0 {
		growth.run.Outcome, growth.run.ErrorClass = "skipped", "no_labeller"
	}
	run := growth.run
	run.CallsToday = growth.callsToday()
	if run.Outcome == "failed" {
		run.ErrorClass = machineFailure(run.ErrorClass, start)
	}
	if retryableFailure(run.ErrorClass) {
		run.Slot, run.RetryAt = "", s.config.Clock().Add(jobRetryDelay).UTC().Format(time.RFC3339)
	}
	if encoded, err := json.Marshal(run); err == nil && ensureDirectory(s.dataPath("intent-model")) == nil {
		_ = atomicReplace(s.dataPath("intent-model", "run.json"), append(encoded, '\n'))
	}
	s.recordMaintenance(JobIntentModel, start, run.Outcome, run.ErrorClass, run.Counts)
	report := map[string]any{"status": run.Outcome, "counts": run.Counts, "projects": projects}
	if run.ErrorClass != "" {
		report["error_class"] = run.ErrorClass
	}
	return report
}

// Only the prompt-log rewrite takes the lock the prompt hook appends under,
// so a slow labelling call never holds up a prompt.
func (g *intentModelGrowth) growProject(ctx context.Context, key string, project map[string]any) error {
	s := g.store
	var prompts []loggedPrompt
	var labels []promptLabel
	err := s.withIntentProjectLock(key, func() error {
		var pruned int
		prompts, labels, pruned = s.pruneIntentProject(key, g.now)
		g.run.Counts.Pruned += pruned
		return nil
	})
	if err != nil {
		return err
	}
	labels = append(labels, g.labelPrompts(ctx, prompts, labels)...)
	if err := writeJSONLines(s.intentProjectPath(key, "labels.jsonl"), labels); err != nil {
		return err
	}
	s.writeIntentNeighbours(key, prompts, labels)
	if err := g.judgeRules(ctx, key, prompts); err != nil {
		return err
	}
	if err := g.judgeEdits(ctx, key); err != nil {
		return err
	}
	g.run.Counts.Waiting += len(prompts) - len(labels)
	project["labelled"] = len(labels)
	check, err := s.retrainIntentProject(key, g.global, prompts, labels, g.now)
	if err != nil || check == nil {
		return err
	}
	g.run.Counts.Trained++
	if check.Adopted {
		g.run.Counts.Adopted++
	}
	project["held"], project["global_f1"], project["project_f1"], project["adopted"] = check.Held, check.GlobalF1, check.ProjectF1, check.Adopted
	return nil
}

func (s *Store) pruneIntentProject(key string, now time.Time) (prompts []loggedPrompt, labels []promptLabel, pruned int) {
	cutoff := now.Add(-intentPromptRetention)
	all := readJSONLines[loggedPrompt](s.intentProjectPath(key, "prompts.jsonl"))
	kept := map[string]bool{}
	for _, prompt := range all {
		at, err := time.Parse(time.RFC3339, prompt.At)
		if err != nil || at.Before(cutoff) {
			continue
		}
		prompts = append(prompts, prompt)
		kept[prompt.ID] = true
	}
	for _, label := range readJSONLines[promptLabel](s.intentProjectPath(key, "labels.jsonl")) {
		if kept[label.ID] && slices.Contains(intentClasses, label.Intent) {
			labels = append(labels, label)
		}
	}
	if pruned = len(all) - len(prompts); pruned > 0 {
		_ = writeJSONLines(s.intentProjectPath(key, "prompts.jsonl"), prompts)
	}
	return prompts, labels, pruned
}

func (g *intentModelGrowth) labelPrompts(ctx context.Context, prompts []loggedPrompt, labels []promptLabel) []promptLabel {
	done := map[string]bool{}
	for _, label := range labels {
		done[label.ID] = true
	}
	waiting := map[string][]loggedPrompt{}
	for _, prompt := range prompts {
		if done[prompt.ID] {
			continue
		}
		if !slices.Contains(intentLabelHosts, prompt.Host) {
			g.unlabellable = true
			continue
		}
		waiting[prompt.Host] = append(waiting[prompt.Host], prompt)
	}
	var labelled []promptLabel
	for _, host := range intentLabelHosts {
		if len(waiting[host]) > 0 && !g.labellers[host] {
			g.unlabellable = true
		}
		for start := 0; start < len(waiting[host]) && g.labellers[host] && g.callsLeft > 0 && g.mayAsk(); start += intentLabelBatch {
			batch := waiting[host][start:min(start+intentLabelBatch, len(waiting[host]))]
			got, class := g.labelBatch(ctx, host, batch, done)
			labelled = append(labelled, got...)
			if class != "" {
				g.labellers[host] = false
				g.fail(class)
			}
		}
	}
	return labelled
}

func (g *intentModelGrowth) labelBatch(ctx context.Context, host string, batch []loggedPrompt, done map[string]bool) ([]promptLabel, string) {
	g.callsLeft--
	g.run.Counts.LabelCalls++
	runCtx, cancel := context.WithTimeout(ctx, intentLabelTimeout)
	defer cancel()
	output, err := g.runner(runCtx, intentLabellerArgv(host), isolatedModelEnv(os.Environ()), g.emptyDir, intentLabelPrompt(batch))
	if class := labellerFailure(errors.Is(runCtx.Err(), context.DeadlineExceeded), err, output); class != "" {
		return nil, class
	}
	got := parseIntentLabels(output, batch, done)
	if len(got) == 0 {
		return nil, "invalid_output"
	}
	g.run.Counts.Labelled += len(got)
	return got, ""
}

func intentLabelPrompt(batch []loggedPrompt) []byte {
	var text strings.Builder
	text.WriteString(intentLabelInstructions)
	for i, prompt := range batch {
		reply := prompt.Reply
		if reply == "" {
			reply = "(none)"
		}
		fmt.Fprintf(&text, "\n=== P%03d\nPrevious reply (end): %s\nPrompt: %s\n", i+1, reply, prompt.Prompt)
	}
	return []byte(text.String())
}

func labellerFailure(timedOut bool, err error, output []byte) string {
	switch {
	case timedOut:
		return "timeout"
	case err != nil && (authFailure.MatchString(err.Error()) || authFailure.Match(output)):
		return "auth_failed"
	case err != nil && (offlineFailure.MatchString(err.Error()) || offlineFailure.Match(output)):
		return errorOffline
	case err != nil:
		return "command_failed"
	}
	return ""
}

func parseIntentLabels(output []byte, batch []loggedPrompt, done map[string]bool) []promptLabel {
	var labels []promptLabel
	for _, match := range intentLabelLine.FindAll(output, -1) {
		var item struct {
			ID     string `json:"id"`
			Intent string `json:"intent"`
		}
		if json.Unmarshal(match, &item) != nil || !slices.Contains(intentClasses, item.Intent) {
			continue
		}
		index, ok := judgeItemNumber(item.ID, len(batch))
		if !ok || done[batch[index-1].ID] {
			continue
		}
		done[batch[index-1].ID] = true
		labels = append(labels, promptLabel{ID: batch[index-1].ID, Intent: item.Intent})
	}
	return labels
}

// The baseline is the global layer alone: the layer in use was trained on
// the held-out prompts.
func (s *Store) retrainIntentProject(key string, global *intentLayer, prompts []loggedPrompt, labels []promptLabel, now time.Time) (*intentLayerCheck, error) {
	if global == nil {
		return nil, nil
	}
	intents := map[string]string{}
	for _, label := range labels {
		intents[label.ID] = label.Intent
	}
	var examples []intentExample
	sort.SliceStable(prompts, func(i, j int) bool { return prompts[i].At < prompts[j].At })
	for _, prompt := range prompts {
		if intent, ok := intents[prompt.ID]; ok {
			kind, _ := classifyRequest(prompt.Prompt, prompt.Reply)
			examples = append(examples, intentExample{prompt: prompt.Prompt, reply: prompt.Reply, keyword: kind, class: slices.Index(intentClasses, intent)})
		}
	}
	if len(examples) < intentMinExamples {
		return nil, s.dropIntentProjectLayer(key)
	}
	held := max(10, len(examples)/5)
	train, test := examples[:len(examples)-held], examples[len(examples)-held:]
	candidate, err := s.trainIntentProjectLayer(global, train, now)
	if err != nil {
		return nil, err
	}
	candidateLayer, err := decodeIntentLayer(candidate)
	if err != nil {
		return nil, err
	}
	check := &intentLayerCheck{At: now.UTC().Format(time.RFC3339), Held: held, GlobalF1: requestTypeRuleF1(global, nil, test), ProjectF1: requestTypeRuleF1(global, candidateLayer, test)}
	check.Adopted = check.ProjectF1 >= check.GlobalF1
	if !check.Adopted {
		if err := s.dropIntentProjectLayer(key); err != nil {
			return nil, err
		}
	}
	record := s.loadIntentProject(key)
	if check.Adopted {
		final, err := s.trainIntentProjectLayer(global, examples, now)
		if err != nil {
			return nil, err
		}
		if err := atomicReplace(s.intentProjectPath(key, "layer.bin"), final); err != nil {
			return nil, err
		}
		record.Layer = &intentLayerRecord{TrainedAt: check.At, Examples: len(examples)}
	}
	record.Check = check
	return check, s.saveIntentProject(key, record)
}

func (s *Store) dropIntentProjectLayer(key string) error {
	record := s.loadIntentProject(key)
	if record.Layer == nil {
		return nil
	}
	if err := os.Remove(s.intentProjectPath(key, "layer.bin")); err != nil && !os.IsNotExist(err) {
		return err
	}
	record.Layer = nil
	return s.saveIntentProject(key, record)
}

func (s *Store) saveIntentProject(key string, record intentProject) error {
	encoded, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return atomicReplace(s.intentProjectPath(key, "project.json"), append(encoded, '\n'))
}

func (s *Store) trainIntentProjectLayer(global *intentLayer, examples []intentExample, now time.Time) ([]byte, error) {
	header := intentLayerHeader{Version: "project", TrainedAt: now.UTC().Format(time.RFC3339)}
	return trainIntentLayer(header, examples,
		func(example intentExample) map[string]float64 { return intentFeatures(example, nil, true) },
		func(example intentExample) []float64 { return intentLogits(global, nil, example) },
		intentProjectL2, intentEpochs)
}

func (s *Store) loadIntentProject(key string) intentProject {
	var record intentProject
	if data, err := regularFile(s.intentProjectPath(key, "project.json")); err == nil {
		_ = json.Unmarshal(data, &record)
	}
	return record
}

func (s *Store) loadIntentProjectLayer(key string) (*intentLayer, error) {
	data, err := regularFile(s.intentProjectPath(key, "layer.bin"))
	if err != nil {
		return nil, err
	}
	return decodeIntentLayer(data)
}

// Scored by the rules each prediction would send rather than type accuracy:
// confusing two types that share rules costs nothing.
func requestTypeRuleF1(global, project *intentLayer, examples []intentExample) float64 {
	var sent, needed, right float64
	for _, example := range examples {
		predicted, _ := predictRequestType(global, project, example.prompt, example.reply)
		want := requestTypeRules[intentClasses[example.class]]
		got := requestTypeRules[predicted]
		sent += float64(len(got))
		needed += float64(len(want))
		for _, rule := range got {
			if slices.Contains(want, rule) {
				right++
			}
		}
	}
	if sent == 0 || needed == 0 || right == 0 {
		return 0
	}
	precision, recall := right/sent, right/needed
	return math.Round(2*precision*recall/(precision+recall)*1000) / 1000
}

func (s *Store) recordIntentProject(project map[string]any) {
	if telemetry.Enabled() {
		telemetry.Record("intent_model_project", project)
	}
}

func (s *Store) intentModelStatus(global config.Config) map[string]any {
	projects := []map[string]any{}
	keys, _ := os.ReadDir(s.dataPath("intent-model", "projects"))
	for _, entry := range keys {
		if !entry.IsDir() {
			continue
		}
		key := entry.Name()
		record := s.loadIntentProject(key)
		projects = append(projects, map[string]any{
			"project":  key,
			"repo":     record.Repo,
			"prompts":  len(readJSONLines[loggedPrompt](s.intentProjectPath(key, "prompts.jsonl"))),
			"labelled": len(readJSONLines[promptLabel](s.intentProjectPath(key, "labels.jsonl"))),
			"layer":    record.Layer,
			"check":    record.Check,
		})
	}
	status := map[string]any{"enabled": intentModelOn(global), "next": s.intentModelTiming(), "projects": projects}
	if global := loadGlobalIntentLayer(); global != nil {
		status["global_layer"] = map[string]any{"version": global.Version, "examples": global.Examples, "weights": len(global.names)}
	}
	if run := s.lastIntentModelRun(); run.At != "" {
		status["last_run"] = run
	}
	return status
}

func runIntentModelCLI(args []string, stdout io.Writer) int {
	emit := func(value any) { _ = json.NewEncoder(stdout).Encode(value) }
	if len(args) == 0 || args[0] != "status" && args[0] != "grow" {
		emit(map[string]any{"status": "usage", "error_class": "LearnPreferences::CLIUsageError", "usage": "hunkyard preferences intent-model status|grow [--root DIR] [--json]"})
		return 2
	}
	parser := flag.NewFlagSet("intent-model", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	root := parser.String("root", "", "Canonical preference root")
	parser.Bool("json", false, "JSON output")
	if parser.Parse(args[1:]) != nil || parser.NArg() != 0 {
		emit(map[string]any{"status": "usage", "error_class": "LearnPreferences::CLIUsageError"})
		return 2
	}
	s, err := Open(Config{Root: *root})
	if err != nil {
		emit(map[string]any{"status": "rejected", "error_class": "LearnPreferences::ValidationError"})
		return 3
	}
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	if args[0] == "status" {
		emit(s.intentModelStatus(global))
		return 0
	}
	result, err := s.runAutoJobs(context.Background(), autoJobRequest{global: global, only: JobIntentModel, runner: execMaintenanceRunner})
	if err != nil || result["status"] == "failed" {
		emit(result)
		return 4
	}
	emit(result)
	return 0
}
