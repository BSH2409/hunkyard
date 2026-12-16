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

// The intent-model job runs twice a day, once before local noon and once
// after, so the rule judge keeps up with a busy day: it labels the new
// prompts and retrains each project's layer. Each prompt is labelled by its own host's model family,
// Claude prompts by Claude and Codex prompts by Codex, with the model
// auto resolve uses by default; prompts from any other host wait.
const (
	intentLabelBatch      = 60
	intentLabelMaxBatches = 10 // labelling calls per run, every host and project together
	intentLabelTimeout    = 10 * time.Minute
	// intentMinExamples is the fewest labelled prompts a project needs
	// before it gets a layer of its own.
	intentMinExamples = 40
	intentProjectL2   = 0.03
	intentEpochs      = 150
)

// intentProject is a project's record: its repository, and how its layer
// was last trained and checked.
type intentProject struct {
	Repo  string             `json:"repo"`
	Layer *intentLayerRecord `json:"layer,omitempty"`
	Check *intentLayerCheck  `json:"check,omitempty"`
}

// intentLayerRecord describes the project layer in use.
type intentLayerRecord struct {
	TrainedAt string `json:"trained_at"`
	Examples  int    `json:"examples"`
}

// intentLayerCheck is the last retraining's check: the newest labelled
// prompts were held out, and a project layer trained without them was
// scored on them against the global layer alone, neither having seen them.
// The project keeps a layer only while it scores at least as well.
type intentLayerCheck struct {
	At        string  `json:"at"`
	Held      int     `json:"held"`
	GlobalF1  float64 `json:"global_f1"`
	ProjectF1 float64 `json:"project_f1"`
	Adopted   bool    `json:"adopted"`
}

// intentModelRun is the outcome of the last intent-model job.
type intentModelRun struct {
	At         string            `json:"at"`
	LocalDate  string            `json:"local_date"`
	Slot       string            `json:"slot"`
	Outcome    string            `json:"outcome"`
	ErrorClass string            `json:"error_class,omitempty"`
	Counts     intentModelCounts `json:"counts"`
}

// intentModelCounts is what one run did, in numbers only.
type intentModelCounts struct {
	Projects   int `json:"projects"`
	Pruned     int `json:"pruned"`
	Labelled   int `json:"labelled"`
	LabelCalls int `json:"label_calls"`
	Waiting    int `json:"waiting"` // prompts still unlabelled, other hosts' included
	Trained    int `json:"trained"`
	Adopted    int `json:"adopted"`
	Judged     int `json:"judged"`
	JudgeCalls int `json:"judge_calls"`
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

// intentModelSlot names the half day t falls in, local time: the date and
// am or pm.
func intentModelSlot(t time.Time) string {
	local := t.Local()
	if local.Hour() < 12 {
		return local.Format("2006-01-02") + " am"
	}
	return local.Format("2006-01-02") + " pm"
}

// intentModelJobDue is whether the arm is on and this half day's job has
// not run.
func (s *Store) intentModelJobDue(global config.Config) bool {
	return intentModelOn(global) && s.lastIntentModelRun().Slot != intentModelSlot(s.config.Clock())
}

// intentModelTiming says when the job runs next: now when this half day's
// run is missing, at the next local noon or midnight once it ran.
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
	case run.Slot != intentModelSlot(now):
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

// runIntentModelJob labels and retrains every project twice a day, or now
// when forced. A failed labelling call ends labelling for the run but
// still lets every project retrain on the labels it has.
func (s *Store) runIntentModelJob(ctx context.Context, global config.Config, force bool, runner maintenanceRunner) map[string]any {
	if !intentModelOn(global) && !force {
		return nil
	}
	if !force && !s.intentModelJobDue(global) {
		return map[string]any{"status": "already_complete"}
	}
	var report map[string]any
	err := s.withAutoLock(JobIntentModel, func() error {
		report = s.intentModelJobLocked(ctx, runner)
		return nil
	})
	switch {
	case lockBusy(err):
		return map[string]any{"status": "skipped", "reason": "already_running"}
	case err != nil:
		return map[string]any{"status": "failed", "error_class": "store_error"}
	}
	return report
}

// intentModelGrowth is one run of the intent-model job: what it uses and
// what it has done so far.
type intentModelGrowth struct {
	store  *Store
	runner maintenanceRunner
	global *intentLayer
	now    time.Time
	// labellers holds the hosts whose prompts can be labelled: the CLI is
	// installed and no call to it has failed this run.
	labellers map[string]bool
	callsLeft int
	// unlabellable is set when a prompt waits for a host without a
	// labeller; with no labeller installed at all, the run is skipped.
	unlabellable bool
	emptyDir     string
	run          intentModelRun
	// judges holds the hosts whose prompts the rule judge can take this
	// run, and judgeLeft the prompts it may still judge.
	judges    map[string]bool
	judgeLeft int
	rules     map[string]rule
}

// intentLabelHosts are the hosts with a labeller, in the order they label.
var intentLabelHosts = []string{"claude", "codex"}

// intentLabellerArgv runs host's CLI with no tools, or read-only, on the
// prompt from stdin. Claude keeps user settings loaded, as maintenance
// does: a profile that signs in with a token set there cannot
// authenticate without them.
func intentLabellerArgv(host string) []string {
	model := config.AdviserDefault(config.AdviserResolve, host)
	if host == "codex" {
		return maintenanceArgv(config.PreferencesMaintenance{Host: host, Model: model.Model, Effort: model.Effort})
	}
	return []string{"claude", "-p", "--model", model.Model, "--effort", model.Effort, "--output-format", "text", "--tools", ""}
}

func (s *Store) intentModelJobLocked(ctx context.Context, runner maintenanceRunner) map[string]any {
	start := time.Now()
	now := s.config.Clock()
	growth := &intentModelGrowth{store: s, runner: runner, global: loadGlobalIntentLayer(), now: now, labellers: map[string]bool{}, callsLeft: intentLabelMaxBatches, judges: map[string]bool{}, judgeLeft: ruleJudgeRunLimit,
		run: intentModelRun{At: now.UTC().Format(time.RFC3339), LocalDate: now.Local().Format("2006-01-02"), Slot: intentModelSlot(now), Outcome: "success"}}
	installed := false
	for _, host := range intentLabelHosts {
		if _, err := maintenanceAdviserLookPath(host); err == nil {
			growth.labellers[host], growth.judges[host], installed = true, true, true
		}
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
			growth.run.Outcome, growth.run.ErrorClass = "failed", "store_error"
			project["error_class"] = "store_error"
		}
		projects = append(projects, project)
		s.recordIntentProject(project)
	}
	if growth.unlabellable && growth.run.Outcome == "success" && !installed {
		growth.run.Outcome, growth.run.ErrorClass = "skipped", "no_labeller"
	}
	run := growth.run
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

// growProject prunes, labels and retrains one project, adding what it did
// to project. Only the prune's rewrite of the prompt log takes the project
// lock the prompt hook appends under, so a slow labelling call never holds
// up a prompt.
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

// pruneIntentProject drops prompts past retention, labels whose prompt is
// gone, and returns what is left with how many prompts it dropped.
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

// labelPrompts labels a project's unlabelled prompts, each host's with its
// own labeller, while the run's calls last. A host whose call fails labels
// nothing more this run, and the run records the failure.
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
		for start := 0; start < len(waiting[host]) && g.labellers[host] && g.callsLeft > 0; start += intentLabelBatch {
			batch := waiting[host][start:min(start+intentLabelBatch, len(waiting[host]))]
			got, class := g.labelBatch(ctx, host, batch, done)
			labelled = append(labelled, got...)
			if class != "" {
				g.labellers[host], g.run.Outcome, g.run.ErrorClass = false, "failed", class
			}
		}
	}
	return labelled
}

// labelBatch makes one labelling call, returning its labels or the error
// class of its failure.
func (g *intentModelGrowth) labelBatch(ctx context.Context, host string, batch []loggedPrompt, done map[string]bool) ([]promptLabel, string) {
	g.callsLeft--
	g.run.Counts.LabelCalls++
	runCtx, cancel := context.WithTimeout(ctx, intentLabelTimeout)
	defer cancel()
	output, err := g.runner(runCtx, intentLabellerArgv(host), maintenanceChildEnv(os.Environ()), g.emptyDir, intentLabelPrompt(batch))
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

// intentLabelPrompt is the labeller's instructions and the batch, each
// prompt numbered P001 on.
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

// labellerFailure is the error class of a failed labelling call, or "".
func labellerFailure(timedOut bool, err error, output []byte) string {
	switch {
	case timedOut:
		return "timeout"
	case err != nil && (authFailure.MatchString(err.Error()) || authFailure.Match(output)):
		return "auth_failed"
	case err != nil:
		return "command_failed"
	}
	return ""
}

// parseIntentLabels reads the labeller's JSON lines, keeping one valid
// label per numbered prompt of the batch that has none yet, and marks
// each labelled prompt done.
func parseIntentLabels(output []byte, batch []loggedPrompt, done map[string]bool) []promptLabel {
	var labels []promptLabel
	for _, match := range intentLabelLine.FindAll(output, -1) {
		var item struct {
			ID     string `json:"id"`
			Intent string `json:"intent"`
		}
		var index int
		if json.Unmarshal(match, &item) != nil || !slices.Contains(intentClasses, item.Intent) {
			continue
		}
		if _, err := fmt.Sscanf(item.ID, "P%d", &index); err != nil || index < 1 || index > len(batch) || done[batch[index-1].ID] {
			continue
		}
		done[batch[index-1].ID] = true
		labels = append(labels, promptLabel{ID: batch[index-1].ID, Intent: item.Intent})
	}
	return labels
}

// retrainIntentProject trains a project layer without the newest fifth of
// the labelled prompts and checks it on them against the global layer
// alone. The layer in use is never the baseline: it was trained on those
// prompts. When the project layer scores at least as well, one trained on
// every labelled prompt becomes the layer in use; otherwise the project
// drops its layer and reads the global one. It returns nil when the
// project has too few labels to train.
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
		return nil, nil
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
	record := s.loadIntentProject(key)
	switch {
	case check.Adopted:
		final, err := s.trainIntentProjectLayer(global, examples, now)
		if err != nil {
			return nil, err
		}
		if err := atomicReplace(s.intentProjectPath(key, "layer.bin"), final); err != nil {
			return nil, err
		}
		record.Layer = &intentLayerRecord{TrainedAt: check.At, Examples: len(examples)}

	case record.Layer != nil:
		if err := os.Remove(s.intentProjectPath(key, "layer.bin")); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		record.Layer = nil
	}
	record.Check = check
	encoded, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}
	return check, atomicReplace(s.intentProjectPath(key, "project.json"), append(encoded, '\n'))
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

// loadIntentProjectLayer decodes a project's layer; a project without one
// has a nil layer.
func (s *Store) loadIntentProjectLayer(key string) (*intentLayer, error) {
	data, err := regularFile(s.intentProjectPath(key, "layer.bin"))
	if err != nil {
		return nil, err
	}
	return decodeIntentLayer(data)
}

// requestTypeRuleF1 scores the arm's predictions by the rules they would
// send: each request type's rules, against the rules of the labelled type.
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

// recordIntentProject reports one project's retraining by its hashed key
// and numbers only.
func (s *Store) recordIntentProject(project map[string]any) {
	if telemetry.Enabled() {
		telemetry.Record("intent_model_project", project)
	}
}

// intentModelStatus is the intent-model command's status: the arm, the
// last run, the next one, and each project's logged and labelled prompts
// and layer.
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

// runIntentModelCLI is preferences intent-model status|grow: the job's
// state, or a run of the job now, in the foreground.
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
