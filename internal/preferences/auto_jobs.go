package preferences

import (
	"context"
	"fmt"
	"slices"

	"github.com/BSH2409/hunkyard/internal/config"
)

// autoJob is one unattended job that maintain --auto runs. Every trigger,
// whether the session-start hook, the hourly cron line, the Yard's run now
// or the command line, runs the jobs in autoJobs order through
// runAutoJobs, and each job checks for itself whether it has work.
type autoJob struct {
	name string
	// reportKey holds the job's report in maintain --auto --json; the
	// maintenance report is the top level, so its key is empty.
	reportKey string
	// prerequisite names a job that must finish cleanly earlier in the same
	// run, or this one is skipped.
	prerequisite string
	// isDue says whether the session-start hook should start a run for
	// this job; a job without it only runs beside another.
	isDue func(s *Store, global config.Config, current *generation) bool
	run   func(ctx context.Context, s *Store, request autoJobRequest) (map[string]any, error)
}

// autoJobRequest is what one maintain --auto run was asked to do.
type autoJobRequest struct {
	global config.Config
	force  bool // maintenance whatever its daily stamp
	polish autoPolishRequest
	only   string // run this job alone, whether due or not
	runner maintenanceRunner
}

var autoJobs = []autoJob{
	{
		name: JobMaintenance,
		isDue: func(s *Store, global config.Config, current *generation) bool {
			return global.PreferencesMaintenance.Host != "" && s.unprocessedCount(current) > 0 &&
				readJSONFile(s.dataPath("state.json"))["last_success_local_date"] != s.config.Clock().Local().Format("2006-01-02")
		},
		run: func(ctx context.Context, s *Store, request autoJobRequest) (map[string]any, error) {
			return s.runAutomaticMaintenance(ctx, request.global.PreferencesMaintenance, request.force || request.only == JobMaintenance, request.runner)
		},
	},
	{
		name:         JobPolish,
		reportKey:    "polish",
		prerequisite: JobMaintenance,
		isDue: func(s *Store, global config.Config, _ *generation) bool {
			return s.autoPolishDue(global.PreferencesMaintenance)
		},
		run: func(ctx context.Context, s *Store, request autoJobRequest) (map[string]any, error) {
			polish := request.polish
			polish.now = polish.now || request.only == JobPolish
			return s.runAutoPolish(ctx, request.global.PreferencesMaintenance.Polish, request.global.PreferencesAdviser, polish), nil
		},
	},
	{
		name:         jobGrading,
		reportKey:    "grading",
		prerequisite: JobMaintenance,
		run: func(ctx context.Context, s *Store, request autoJobRequest) (map[string]any, error) {
			return s.gradeWaitingSamples(ctx, request.global.PreferencesAdviser), nil
		},
	},
	{
		name:      JobIntentModel,
		reportKey: "intent_model",
		isDue: func(s *Store, global config.Config, _ *generation) bool {
			return s.intentModelJobDue(global)
		},
		run: func(ctx context.Context, s *Store, request autoJobRequest) (map[string]any, error) {
			return s.runIntentModelJob(ctx, request.global, request.only == JobIntentModel, request.runner), nil
		},
	},
}

// jobGrading grades queued rule samples beside maintenance; it has no
// schedule of its own.
const jobGrading = "grading"

// runAutoJobs runs the unattended jobs in order. A job whose prerequisite
// did not finish cleanly is reported as skipped with the prerequisite's
// status, except one without a schedule of its own, which leaves no key,
// as does a job with nothing to report. A run of one job alone returns
// that job's report as the top level.
func (s *Store) runAutoJobs(ctx context.Context, request autoJobRequest) (map[string]any, error) {
	result := map[string]any{}
	statuses := map[string]any{}
	for _, job := range autoJobs {
		if request.only != "" && job.name != request.only {
			continue
		}
		var report map[string]any
		if status, ran := statuses[job.prerequisite]; job.prerequisite != "" && ran && !finishedCleanly(status) {
			if job.isDue == nil {
				continue
			}
			report = map[string]any{"status": "skipped", "reason": fmt.Sprint(job.prerequisite, "_", status)}
		} else {
			var err error
			if report, err = job.run(ctx, s, request); err != nil {
				return result, err
			}
		}
		if report == nil {
			continue
		}
		statuses[job.name] = report["status"]
		if job.reportKey == "" || request.only != "" {
			for key, value := range report {
				result[key] = value
			}
			continue
		}
		result[job.reportKey] = report
	}
	return result, nil
}

// finishedCleanly is whether a job's status lets the jobs that depend on it run.
func finishedCleanly(status any) bool {
	return slices.Contains([]any{"success", "no_work", "already_complete"}, status)
}

// startAutoJobsIfDue starts maintain --auto in the background when any job
// is due.
func (s *Store) startAutoJobsIfDue(current *generation, global config.Config) {
	for _, job := range autoJobs {
		if job.isDue != nil && job.isDue(s, global, current) {
			_, _ = s.startAutoMaintenance("--trigger", "session_start")
			return
		}
	}
}

// autoJobNames are the jobs maintain --auto --job accepts.
func autoJobNames() []string {
	var names []string
	for _, job := range autoJobs {
		if job.isDue != nil {
			names = append(names, job.name)
		}
	}
	return names
}
