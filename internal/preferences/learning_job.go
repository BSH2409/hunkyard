package preferences

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

type learningRun struct {
	At         string `json:"at"`
	LocalDate  string `json:"local_date"`
	Slot       string `json:"slot"`
	Outcome    string `json:"outcome"`
	ErrorClass string `json:"error_class,omitempty"`
	RetryAt    string `json:"retry_at,omitempty"`
	// CallsToday counts the model calls of every run on LocalDate.
	CallsToday int            `json:"calls_today"`
	Counts     learningCounts `json:"counts"`
}

// retryPending is whether a run that went offline or slept is still
// waiting out its retry delay.
func (r learningRun) retryPending(now time.Time) bool {
	retry, err := time.Parse(time.RFC3339, r.RetryAt)
	return err == nil && now.Before(retry)
}

type learningCounts struct {
	Projects    int `json:"projects"`
	Pruned      int `json:"pruned"`
	Labelled    int `json:"labelled"`
	LabelCalls  int `json:"label_calls"`
	Waiting     int `json:"waiting"`
	Trained     int `json:"trained"`
	Adopted     int `json:"adopted"`
	Judged      int `json:"judged"`
	JudgeCalls  int `json:"judge_calls"`
	JudgedPairs int `json:"judged_pairs"`
}

func (s *Store) lastLearningRun() learningRun {
	var run learningRun
	data, err := regularFile(s.dataPath("rule-learning", "run.json"))
	if err != nil || json.Unmarshal(data, &run) != nil {
		return learningRun{}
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

func (s *Store) learningJobDue(global config.Config) bool {
	if !global.RuleLearningEnabled() {
		return s.promptDataExpired()
	}
	run, now := s.lastLearningRun(), s.config.Clock()
	return run.Slot != halfDaySlot(now) && !run.retryPending(now)
}

// promptDataExpired reports whether a log holds an entry past retention.
// Entries are in the order they were logged, so the first is the oldest.
func (s *Store) promptDataExpired() bool {
	cutoff := s.config.Clock().Add(-promptRetention)
	for _, key := range s.learningProjectKeys() {
		if at, ok := firstEntryAt(s.learningProjectPath(key, "prompts.jsonl")); ok && at.Before(cutoff) {
			return true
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

func (s *Store) learningTiming() jobTiming {
	now := s.config.Clock()
	run := s.lastLearningRun()
	timing := jobTiming{}
	if run.Outcome == "failed" {
		timing.Failed = run.ErrorClass
	}
	local := now.Local()
	switch {
	case s.jobRunning(JobRuleLearning):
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
// rule learning off or no network, a run only drops what is past retention and
// retrains on the rest, without asking a model.
func (s *Store) runLearningJob(ctx context.Context, global config.Config, force bool, runner maintenanceRunner) map[string]any {
	on := global.RuleLearningEnabled()
	if force && !on && !s.promptDataExpired() {
		return map[string]any{"status": "disabled"}
	}
	if !force && !s.learningJobDue(global) {
		if !on {
			return nil
		}
		return map[string]any{"status": "already_complete"}
	}
	offline := on && !IsNetworkUp()
	if offline && !s.promptDataExpired() {
		return map[string]any{"status": "skipped", "reason": errorOffline}
	}
	var report map[string]any
	err := s.withAutoLock(JobRuleLearning, func() error {
		report = s.runLearningJobLocked(ctx, runner, on && !offline)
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

type learningPass struct {
	store            *Store
	runner           maintenanceRunner
	globalLayer      *requestTypeLayer
	now              time.Time
	labellers        map[string]bool
	labelCallsLeft   int
	unlabellable     bool
	emptyDir         string
	run              learningRun
	judges           map[string]bool
	judgePromptsLeft int
	rules            map[string]rule
	// earlierCalls were made by the day's runs before this one.
	earlierCalls int
}

// modelCallsPerDay stops repeated or retried runs from spending more: the
// two scheduled runs of a day make about 130 at most.
const modelCallsPerDay = 200

func (pass *learningPass) callsToday() int {
	return pass.earlierCalls + pass.run.Counts.LabelCalls + pass.run.Counts.JudgeCalls
}

// mayAsk is asked before every model call: the user can turn judging off
// during a run.
func (pass *learningPass) mayAsk() bool {
	return pass.callsToday() < modelCallsPerDay && ruleLearningOn()
}

func (r learningRun) callsOn(day time.Time) int {
	if r.LocalDate != day.Local().Format("2006-01-02") {
		return 0
	}
	return r.CallsToday
}

// fail keeps the run's first failure unless a later one is likelier to be
// the machine going offline or asleep, so the run still retries.
func (pass *learningPass) fail(class string) {
	retryRank := func(class string) int {
		switch class {
		case errorOffline:
			return 2
		case "timeout", "command_failed":
			return 1
		}
		return 0
	}
	if pass.run.Outcome == "failed" && retryRank(class) <= retryRank(pass.run.ErrorClass) {
		return
	}
	pass.run.Outcome, pass.run.ErrorClass = "failed", class
}

func (pass *learningPass) askInstalledHosts() {
	for _, host := range installedLearningHosts() {
		pass.labellers[host], pass.judges[host] = true, true
	}
}

func (s *Store) runLearningJobLocked(ctx context.Context, runner maintenanceRunner, asksModels bool) map[string]any {
	start := time.Now()
	now := s.config.Clock()
	pass := &learningPass{store: s, runner: runner, globalLayer: loadGlobalLayer(), now: now, labellers: map[string]bool{}, labelCallsLeft: labelMaxBatches, judges: map[string]bool{}, judgePromptsLeft: ruleJudgeMaxPrompts,
		run: learningRun{At: now.UTC().Format(time.RFC3339), LocalDate: now.Local().Format("2006-01-02"), Slot: halfDaySlot(now), Outcome: "success"}}
	pass.earlierCalls = s.lastLearningRun().callsOn(now)
	if asksModels {
		pass.askInstalledHosts()
	}
	empty, err := os.MkdirTemp("", "hunkyard-rule-learning-")
	if err != nil {
		return map[string]any{"status": "failed", "error_class": "store_error"}
	}
	defer os.RemoveAll(empty)
	pass.emptyDir = empty
	for _, key := range s.learningProjectKeys() {
		pass.run.Counts.Projects++
		if err := pass.learnProject(ctx, key); err != nil {
			pass.fail("store_error")
		}
	}
	pass.trainRuleModels()
	if !asksModels {
		return map[string]any{"status": pass.run.Outcome, "counts": pass.run.Counts}
	}
	if pass.unlabellable && pass.run.Outcome == "success" && len(pass.labellers) == 0 {
		pass.run.Outcome, pass.run.ErrorClass = "skipped", "no_labeller"
	}
	run := pass.run
	run.CallsToday = pass.callsToday()
	if run.Outcome == "failed" {
		run.ErrorClass = machineFailure(run.ErrorClass, start)
	}
	if retryableFailure(run.ErrorClass) {
		run.Slot, run.RetryAt = "", s.config.Clock().Add(jobRetryDelay).UTC().Format(time.RFC3339)
	}
	if encoded, err := json.Marshal(run); err == nil && ensureDirectory(s.dataPath("rule-learning")) == nil {
		_ = atomicReplace(s.dataPath("rule-learning", "run.json"), append(encoded, '\n'))
	}
	s.recordMaintenance(JobRuleLearning, start, run.Outcome, run.ErrorClass, run.Counts)
	report := map[string]any{"status": run.Outcome, "counts": run.Counts}
	if run.ErrorClass != "" {
		report["error_class"] = run.ErrorClass
	}
	return report
}

// Only the prompt-log rewrite takes the lock the prompt hook appends under,
// so a slow labelling call never holds up a prompt.
func (pass *learningPass) learnProject(ctx context.Context, key string) error {
	s := pass.store
	var prompts []loggedPrompt
	var labels []promptLabel
	err := s.withLearningProjectLock(key, func() error {
		var pruned int
		prompts, labels, pruned = s.pruneLearningProject(key, pass.now)
		pass.run.Counts.Pruned += pruned
		return nil
	})
	if err != nil {
		return err
	}
	labels = append(labels, pass.labelPrompts(ctx, prompts, labels)...)
	if err := writeJSONLines(s.learningProjectPath(key, "labels.jsonl"), labels); err != nil {
		return err
	}
	s.rebuildLabelledPromptVectors(key, prompts, labels)
	pass.run.Counts.Waiting += len(prompts) - len(labels)
	if err := pass.judgeRules(ctx, key, prompts); err != nil {
		return err
	}
	return pass.retrainProjectLayer(key, prompts, labels)
}

func (s *Store) pruneLearningProject(key string, now time.Time) (prompts []loggedPrompt, labels []promptLabel, pruned int) {
	cutoff := now.Add(-promptRetention)
	all := readJSONLines[loggedPrompt](s.learningProjectPath(key, "prompts.jsonl"))
	kept := map[string]bool{}
	for _, prompt := range all {
		at, err := time.Parse(time.RFC3339, prompt.At)
		if err != nil || at.Before(cutoff) {
			continue
		}
		prompts = append(prompts, prompt)
		kept[prompt.ID] = true
	}
	for _, label := range readJSONLines[promptLabel](s.learningProjectPath(key, "labels.jsonl")) {
		if kept[label.ID] && slices.Contains(requestTypes, label.Kind) {
			labels = append(labels, label)
		}
	}
	if pruned = len(all) - len(prompts); pruned > 0 {
		_ = writeJSONLines(s.learningProjectPath(key, "prompts.jsonl"), prompts)
	}
	return prompts, labels, pruned
}

func modelCallFailure(timedOut bool, err error, output []byte) string {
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
