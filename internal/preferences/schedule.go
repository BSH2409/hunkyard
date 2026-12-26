package preferences

import (
	"fmt"
	"os"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

// The unattended jobs maintain --auto runs, and the lock each holds while
// it runs so status can say it is running.
const (
	JobMaintenance = "maintenance"
	JobPolish      = "polish"
	JobIntentModel = "intent-model"
)

// The states of a jobTiming.
const (
	timingOff       = "off"       // no preferences_maintenance host, or auto polish off
	timingIdle      = "idle"      // maintenance only: no observation waits
	timingDue       = "due"       // the next session start or hourly job starts it
	timingScheduled = "scheduled" // it waits for At
	timingRunning   = "running"
)

// jobTiming is when one unattended job runs next.
type jobTiming struct {
	State  string `json:"state"`
	Next   string `json:"next"`             // as people read it: "off", "idle", "due now", "in 9h", "in 3d" or "running"
	At     string `json:"at,omitempty"`     // RFC3339, while scheduled
	Failed string `json:"failed,omitempty"` // the error class of the last run, when it failed
}

// runSchedule is the schedule object of status --json: the observations
// waiting for maintenance and when maintenance and auto polish run next.
type runSchedule struct {
	Pending     int        `json:"pending"`
	Maintenance jobTiming  `json:"maintenance"`
	Polish      jobTiming  `json:"polish"`
	IntentModel *jobTiming `json:"intent_model,omitempty"`
}

func (s *Store) runSchedule(current *generation, p config.PreferencesMaintenance) runSchedule {
	pending := s.unprocessedCount(current)
	schedule := runSchedule{Pending: pending, Maintenance: s.maintenanceTiming(pending, p), Polish: s.polishTiming(p)}
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	if intentModelOn(global) {
		timing := s.intentModelTiming()
		schedule.IntentModel = &timing
	}
	return schedule
}

// statuslineParts are the status line's maintenance word ("ok" while
// nothing waits) and its polish part, "" while auto polish is off.
func (r runSchedule) statuslineParts() (maintenance, polish string) {
	maintenance = r.Maintenance.Next
	switch {
	case retryableFailure(r.Maintenance.Failed):
		maintenance = "retrying"
	case r.Maintenance.Failed != "":
		maintenance = "failed"
	case r.Maintenance.State == timingIdle || r.Maintenance.State == timingOff && r.Pending == 0:
		maintenance = "ok"
	}
	switch {
	case retryableFailure(r.Polish.Failed):
		polish = " · polish retrying"
	case r.Polish.Failed != "":
		polish = " · polish failed"
	case r.Polish.State != timingOff:
		polish = " · polish " + r.Polish.Next
	}
	return maintenance, polish
}

// maintenanceTiming says when automatic maintenance runs next: at the
// next session start or hourly job while observations wait and today's
// run has not succeeded, after local midnight once it has.
func (s *Store) maintenanceTiming(pending int, p config.PreferencesMaintenance) jobTiming {
	now := s.config.Clock()
	timing := jobTiming{}
	if run := s.lastMaintenanceRun(); run.Outcome == "failed" {
		timing.Failed = run.ErrorClass
	}
	local := now.Local()
	switch {
	case s.jobRunning(JobMaintenance):
		timing.State, timing.Next = timingRunning, "running"
	case p.Host == "":
		timing.State, timing.Next = timingOff, "off"
	case pending == 0:
		timing.State, timing.Next = timingIdle, "idle"
	case readJSONFile(s.dataPath("state.json"))["last_success_local_date"] != local.Format("2006-01-02"):
		timing.State, timing.Next = timingDue, "due now"
	default:
		midnight := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, local.Location())
		timing.State, timing.Next, timing.At = timingScheduled, inHours(midnight.Sub(now)), midnight.Format(time.RFC3339)
	}
	return timing
}

// polishTiming says when auto polish runs next, as autoPolishNext does,
// or that it is running.
func (s *Store) polishTiming(p config.PreferencesMaintenance) jobTiming {
	now := s.config.Clock()
	run := s.lastAutoPolish()
	timing := jobTiming{Next: autoPolishNext(p, run, now)}
	if autoPolishOn(p) && run.failed() {
		timing.Failed = run.ErrorClass
	}
	switch {
	case s.jobRunning(JobPolish):
		timing.State, timing.Next = timingRunning, "running"
	case !autoPolishOn(p):
		timing.State = timingOff
	case run.due(now):
		timing.State = timingDue
	default:
		timing.State, timing.At = timingScheduled, run.NextPolishAt
	}
	return timing
}

// inHours is a wait as "in 9h", rounded up to the hour.
func inHours(wait time.Duration) string {
	return fmt.Sprintf("in %dh", (wait+time.Hour-1)/time.Hour)
}

// withAutoLock runs fn under the lock every unattended run takes, refused
// while another holds it, and marks job running meanwhile.
func (s *Store) withAutoLock(job string, fn func() error) error {
	return withFileLock(s.dataPath(".auto-maintenance.lock"), true, func() error {
		// Waits rather than fails: jobRunning holds this lock only for a
		// moment, and must never make a run give up.
		return withFileLock(s.runningLockPath(job), false, fn)
	})
}

func (s *Store) runningLockPath(job string) string { return s.dataPath(".running-" + job + ".lock") }

// jobRunning is whether a run of job holds its running lock.
func (s *Store) jobRunning(job string) bool {
	name := s.runningLockPath(job)
	if _, err := os.Lstat(name); err != nil {
		return false
	}
	return lockBusy(withFileLock(name, true, func() error { return nil }))
}

// MaintenanceSummary is the Yard's help line value for automatic
// maintenance: "off", "idle", "running", or "next" and when, with the last
// run's failure when it failed. pending is how many observations wait.
func (s *Store) MaintenanceSummary(p config.PreferencesMaintenance, pending int) string {
	timing := s.maintenanceTiming(pending, p)
	return timingSummary(timing, "last run failed: "+timing.Failed)
}

// timingSummary is "next" and when, the state itself when the job does
// not wait for a time, and failure in brackets when the last run failed.
func timingSummary(timing jobTiming, failure string) string {
	text := timing.Next
	if timing.State == timingDue || timing.State == timingScheduled {
		text = "next " + text
	}
	if timing.Failed != "" && timing.State != timingOff {
		text += " (" + failure + ")"
	}
	return text
}

// Run-now outcomes of StartAutoRun.
const (
	RunStarted        = "started"
	RunDisabled       = "disabled"
	RunAlreadyRunning = "already_running"
)

// StartAutoRun starts maintain --auto in the background for job and
// returns at once: maintenance runs whatever the daily stamp, polish
// whatever its interval (after any maintenance that is due, as the
// automatic run does). It refuses without a preferences_maintenance host
// and while a run is going.
func (s *Store) StartAutoRun(p config.PreferencesMaintenance, job string) map[string]any {
	result := map[string]any{"job": job}
	switch {
	case p.Host == "" && job != JobIntentModel:
		result["status"], result["reason"] = RunDisabled, "no_maintenance_host"
		return result
	case s.jobRunning(JobMaintenance) || s.jobRunning(JobPolish) || s.jobRunning(JobIntentModel):
		result["status"] = RunAlreadyRunning
		return result
	}
	flags := []string{"--force"}
	switch job {
	case JobPolish:
		flags = []string{"--polish-now"}
	case JobIntentModel:
		flags = []string{"--job", JobIntentModel}
	}
	log, err := s.startAutoMaintenance(append(flags, "--trigger", "background")...)
	if err != nil {
		result["status"], result["error_class"] = "failed", "start_failed"
		return result
	}
	result["status"], result["log"] = RunStarted, log
	return result
}

// startAutoMaintenance starts maintain --auto with extra flags as a
// detached process logging to logs/auto-maintenance.log, which it returns.
func (s *Store) startAutoMaintenance(extra ...string) (string, error) {
	binary, err := os.Executable()
	if err != nil {
		return "", err
	}
	if err := ensureDirectory(s.dataPath("logs")); err != nil {
		return "", err
	}
	log := s.dataPath("logs", "auto-maintenance.log")
	argv := append([]string{binary, "preferences", "maintain", "--auto", "--json", "--root", s.config.Root}, extra...)
	return log, startDetached(argv, log)
}
