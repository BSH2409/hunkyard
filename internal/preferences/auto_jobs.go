package preferences

import (
	"context"
	"fmt"
	"slices"

	"github.com/BSH2409/hunkyard/internal/config"
)

// Every trigger runs the jobs through runAutoJobs in autoJobs order, and
// each job decides for itself whether it has work.
type autoJob struct {
	name string
	// Empty for maintenance, whose report is the top level.
	reportKey    string
	prerequisite string
	// A job without isDue only runs beside another.
	isDue func(s *Store, global config.Config, current *generation) bool
	run   func(ctx context.Context, s *Store, request autoJobRequest) (map[string]any, error)
}

type autoJobRequest struct {
	global config.Config
	force  bool
	polish autoPolishRequest
	only   string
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
		isDue: func(s *Store, _ config.Config, _ *generation) bool {
			return s.gradingDue()
		},
		run: func(ctx context.Context, s *Store, request autoJobRequest) (map[string]any, error) {
			return s.gradeWaitingSamples(ctx, request.global.PreferencesAdviser, request.only == jobGrading), nil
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

const jobGrading = "grading"

// A run of one job alone returns that job's report as the top level.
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

func finishedCleanly(status any) bool {
	return slices.Contains([]any{"success", "no_work", "already_complete", "skipped"}, status)
}

func (s *Store) startAutoJobsIfDue(current *generation, global config.Config) {
	for _, job := range autoJobs {
		if job.isDue != nil && job.isDue(s, global, current) {
			_, _ = s.startAutoMaintenance("--trigger", "session_start")
			return
		}
	}
}

func autoJobNames() []string {
	var names []string
	for _, job := range autoJobs {
		if job.isDue != nil {
			names = append(names, job.name)
		}
	}
	return names
}
