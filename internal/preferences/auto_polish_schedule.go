package preferences

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

const autoPolishStateFile = "polish-run.json"

type autoPolishCounts struct {
	Scopes   int `json:"scopes"`
	Calls    int `json:"calls"`
	Reworded int `json:"reworded"`
	Merged   int `json:"merged"`
	Examples int `json:"examples"`
	Left     int `json:"left"`
	Skipped  int `json:"skipped"`
	Dropped  int `json:"dropped"`
	Carried  int `json:"carried"`
}

type autoPolishRun struct {
	NextPolishAt  string            `json:"next_polish_at,omitempty"`
	LastPolishAt  string            `json:"last_polish_at,omitempty"`
	ChangedSince  string            `json:"changed_since,omitempty"`
	OwnChanges    map[string]string `json:"own_changes,omitempty"`
	CarriedScopes []PolishScope     `json:"carried_scopes,omitempty"`
	Outcome       string            `json:"outcome,omitempty"`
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

func (r autoPolishRun) due(now time.Time) bool {
	next, err := time.Parse(time.RFC3339, r.NextPolishAt)
	return err != nil || !now.Before(next)
}

func (r autoPolishRun) failed() bool { return r.Outcome == "failed" || r.Outcome == "skipped" }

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

func autoPolishOn(p config.PreferencesMaintenance) bool {
	return p.Host != "" && p.Polish.Enabled()
}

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

func (s *Store) AutoPolishSummary(p config.PreferencesMaintenance) string {
	timing := s.polishTiming(p)
	if timing.State == timingOff {
		return timing.Next
	}
	run := s.lastAutoPolish()
	return timingSummary(timing, "last run "+run.Outcome+": "+run.ErrorClass)
}

func (s *Store) autoPolishStatus(p config.PreferencesMaintenance) map[string]any {
	run := s.lastAutoPolish()
	status := map[string]any{"enabled": autoPolishOn(p), "interval": autoPolishInterval(p), "next": autoPolishNext(p, run, s.config.Clock()), "next_polish_at": nil, "last_polish_at": nil, "outcome": nil}
	if run.LastPolishAt != "" {
		status["next_polish_at"], status["last_polish_at"], status["outcome"] = run.NextPolishAt, run.LastPolishAt, run.Outcome
		status["error_class"], status["counts"] = run.ErrorClass, run.Counts
	}
	return status
}

func autoPolishInterval(p config.PreferencesMaintenance) string {
	if _, ok := config.ParseAutoPolishInterval(p.Polish.Interval); ok {
		return p.Polish.Interval
	}
	return "1d"
}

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
