package preferences

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

// autoPolishStateFile holds the auto polish schedule beside
// maintenance-run.json, written the same way.
const autoPolishStateFile = "polish-run.json"

// autoPolishCounts is what one auto polish run did.
type autoPolishCounts struct {
	Scopes   int `json:"scopes"`   // scopes it chose to review
	Calls    int `json:"calls"`    // model calls it made
	Reworded int `json:"reworded"` // rewordings applied
	Merged   int `json:"merged"`   // merges applied
	Examples int `json:"examples"` // example changes applied
	Left     int `json:"left"`     // proposals left for the user to apply with P in the Yard
	Skipped  int `json:"skipped"`  // proposals the engine refused or whose rules had gone
	Dropped  int `json:"dropped"`  // proposals the model made that Polish cannot apply
	Carried  int `json:"carried"`  // scopes left for the next run
}

// autoPolishRun is the auto polish schedule and the outcome of the last
// run. A scope is changed when one of its live personal rules was created
// or updated at or after ChangedSince, other than by the last run itself
// (OwnChanges), or when the last run carried it over.
type autoPolishRun struct {
	NextPolishAt  string            `json:"next_polish_at,omitempty"`
	LastPolishAt  string            `json:"last_polish_at,omitempty"`
	ChangedSince  string            `json:"changed_since,omitempty"`
	OwnChanges    map[string]string `json:"own_changes,omitempty"` // rule ID: the updated_at the last run gave it
	CarriedScopes []PolishScope     `json:"carried_scopes,omitempty"`
	Outcome       string            `json:"outcome,omitempty"` // success | failed | skipped
	ErrorClass    string            `json:"error_class,omitempty"`
	Adviser       string            `json:"adviser,omitempty"`
	Counts        autoPolishCounts  `json:"counts"`
}

func (s *Store) lastAutoPolish() autoPolishRun {
	var run autoPolishRun
	data, err := regularFile(s.dataPath(autoPolishStateFile))
	if err != nil || json.Unmarshal(data, &run) != nil {
		return autoPolishRun{}
	}
	return run
}

func (s *Store) saveAutoPolish(run autoPolishRun) error {
	encoded, err := json.Marshal(run)
	if err != nil {
		return err
	}
	if err := ensureDirectory(s.dataPath()); err != nil {
		return err
	}
	return atomicReplace(s.dataPath(autoPolishStateFile), append(encoded, '\n'))
}

// due is whether a run is due at now: never run, or next_polish_at reached.
func (r autoPolishRun) due(now time.Time) bool {
	next, err := time.Parse(time.RFC3339, r.NextPolishAt)
	return err != nil || !now.Before(next)
}

// failed is whether the last run failed or was skipped for a fault the
// user can fix, such as a missing adviser CLI.
func (r autoPolishRun) failed() bool { return r.Outcome == "failed" || r.Outcome == "skipped" }

// detail is the activity line for a run, such as "3 reworded, 1 merged, 2
// left for review".
func (r autoPolishRun) detail() string {
	parts := []string{}
	for _, part := range []struct {
		count int
		label string
	}{{r.Counts.Reworded, "reworded"}, {r.Counts.Merged, "merged"}, {r.Counts.Examples, "example changed"}, {r.Counts.Left, "left for review"}, {r.Counts.Skipped, "skipped"}} {
		if part.count > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", part.count, part.label))
		}
	}
	switch {
	case len(parts) > 0:
		return strings.Join(parts, ", ")
	case r.Counts.Scopes == 0:
		return "no changed rules"
	}
	return "nothing to change"
}

// autoPolishOn is whether auto polish runs by itself: automatic
// maintenance is configured and polish.auto is true.
func autoPolishOn(p config.PreferencesMaintenance) bool {
	return p.Host != "" && p.Polish.Enabled()
}

// autoPolishNext says when auto polish runs next: "off", "due now", "in 5h"
// within two days, or "in 3d" after that.
func autoPolishNext(p config.PreferencesMaintenance, run autoPolishRun, now time.Time) string {
	if !autoPolishOn(p) {
		return "off"
	}
	next, err := time.Parse(time.RFC3339, run.NextPolishAt)
	wait := next.Sub(now)
	switch {
	case err != nil || wait <= 0:
		return "due now"
	case wait < 48*time.Hour:
		return inHours(wait)
	}
	return fmt.Sprintf("in %dd", (wait+24*time.Hour-1)/(24*time.Hour))
}

// AutoPolishSummary is the Yard's help line value: "off", "running", or
// "next" and when, with the last run's failure when it failed.
func (s *Store) AutoPolishSummary(p config.PreferencesMaintenance) string {
	timing := s.polishTiming(p)
	if timing.State == timingOff {
		return timing.Next
	}
	run := s.lastAutoPolish()
	return timingSummary(timing, "last run "+run.Outcome+": "+run.ErrorClass)
}

// autoPolishStatus is the auto_polish object of status --json.
func (s *Store) autoPolishStatus(p config.PreferencesMaintenance) map[string]any {
	run := s.lastAutoPolish()
	status := map[string]any{"enabled": autoPolishOn(p), "interval": autoPolishInterval(p), "next": autoPolishNext(p, run, s.config.Clock()), "next_polish_at": nil, "last_polish_at": nil, "outcome": nil}
	if run.LastPolishAt != "" {
		status["next_polish_at"], status["last_polish_at"], status["outcome"] = run.NextPolishAt, run.LastPolishAt, run.Outcome
		status["error_class"], status["counts"] = run.ErrorClass, run.Counts
	}
	return status
}

// autoPolishInterval is the interval as set, or the default.
func autoPolishInterval(p config.PreferencesMaintenance) string {
	if _, ok := config.ParseAutoPolishInterval(p.Polish.Interval); ok {
		return p.Polish.Interval
	}
	return "1d"
}

// autoPolishCheck is doctor's auto_polish check for a configured
// maintenance host.
func (s *Store) autoPolishCheck(p config.PreferencesMaintenance) (status, detail string) {
	run := s.lastAutoPolish()
	next := autoPolishNext(p, run, s.config.Clock())
	switch {
	case !p.Polish.Enabled():
		if current, err := s.loadCurrent(); err == nil {
			if tip := s.AutoPolishTip(p, generationRules(current)); tip != "" {
				return "info", tip
			}
		}
		return "ok", "auto polish is off"
	case run.failed():
		return "warn", fmt.Sprintf("last auto polish %s: %s at %s; next %s", run.Outcome, run.ErrorClass, run.LastPolishAt, next)
	case run.LastPolishAt == "":
		return "ok", fmt.Sprintf("every %s, not run yet, next %s", autoPolishInterval(p), next)
	}
	return "ok", fmt.Sprintf("every %s, next %s; last run %s: %s", autoPolishInterval(p), next, run.LastPolishAt, run.detail())
}
