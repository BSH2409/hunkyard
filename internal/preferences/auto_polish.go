package preferences

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

const (
	activityPolished     = "polished"
	activityPolishFailed = "polish_failed"
)

// autoPolishMaxCalls caps the model calls of one unattended run; the
// scopes it does not reach wait for the next run. Three calls review up to
// 3 × polishBatchRules rules.
var autoPolishMaxCalls = 3

// maintenanceAdviserLookPath finds the adviser's CLI; tests replace it.
var maintenanceAdviserLookPath = exec.LookPath

// autoPolishRequest is what maintain --auto asked of auto polish: run now
// whatever the interval (--polish-now), and review every scope rather than
// the changed ones (--polish-all, which implies now).
type autoPolishRequest struct{ now, all bool }

// runMaintenanceAndPolish is maintain --auto with a configured host:
// automatic maintenance, then auto polish unless maintenance failed or
// another run holds the lock. The result is maintenance's, with the
// polish report under "polish".
func (s *Store) runMaintenanceAndPolish(ctx context.Context, global config.Config, force bool, run maintenanceRunner, request autoPolishRequest) (map[string]any, error) {
	result, err := s.runAutomaticMaintenance(ctx, global.PreferencesMaintenance, force, run)
	if err != nil {
		return result, err
	}
	switch status := result["status"]; status {
	case "success", "no_work", "already_complete", "skipped":
		result["polish"] = s.runAutoPolish(ctx, global.PreferencesMaintenance.Polish, global.PreferencesAdviser, request)
		if grading := s.gradeWaitingSamples(ctx, global.PreferencesAdviser); grading != nil {
			result["grading"] = grading
		}
	default:
		result["polish"] = map[string]any{"status": "skipped", "reason": fmt.Sprint("maintenance_", status)}
	}
	return result, nil
}

// runAutoPolish polishes the changed scopes when auto polish is on and due,
// under the maintenance lock so it never interleaves with a maintenance
// run. It applies what it may unattended and leaves the rest for P in the
// Yard. The report is the "polish" object of maintain --auto --json.
func (s *Store) runAutoPolish(ctx context.Context, setting config.AutoPolish, adviserSetting config.PreferencesAdviser, request autoPolishRequest) map[string]any {
	request.now = request.now || request.all
	if !setting.Enabled() && !request.now {
		return map[string]any{"status": "skipped", "reason": "off"}
	}
	var report map[string]any
	err := s.withAutoLock(JobPolish, func() error {
		report = s.autoPolishLocked(ctx, setting, adviserSetting, request)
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

func (s *Store) autoPolishLocked(ctx context.Context, setting config.AutoPolish, adviserSetting config.PreferencesAdviser, request autoPolishRequest) map[string]any {
	start := time.Now()
	now := s.config.Clock().UTC()
	previous := s.lastAutoPolish()
	if !request.now && !previous.due(now) {
		return map[string]any{"status": "skipped", "reason": "not_due", "next_polish_at": previous.NextPolishAt}
	}
	if !networkUp() {
		return map[string]any{"status": "skipped", "reason": errorOffline, "next_polish_at": previous.NextPolishAt}
	}
	// Whatever happens, the next run is an interval away: a broken CLI is
	// tried again tomorrow, not every hour. A run that went offline or
	// slept is tried again soon instead.
	run := previous
	run.LastPolishAt, run.NextPolishAt = now.Format(time.RFC3339), now.Add(setting.Every()).Format(time.RFC3339)
	run.Outcome, run.ErrorClass, run.Adviser, run.Counts = "", "", "", autoPolishCounts{}
	adviser, err := ResolveAdviser(adviserSetting, config.AdviserPolish, maintenanceAdviserLookPath)
	if err != nil {
		return s.finishAutoPolish(run, start, "skipped", "no_adviser")
	}
	run.Adviser = adviser.Label()
	inventory, err := s.Inventory("")
	if err != nil {
		return s.finishAutoPolish(run, start, "failed", "store_error")
	}
	scopes := changedPolishScopes(inventory, previous)
	if request.all {
		scopes = changedPolishScopes(inventory, autoPolishRun{})
	}
	selected := rulesOfScopes(inventory, scopes)
	batches := autoPolishBatches(selected)
	result, failure := PolishResult{}, ""
	reviewed := 0
	for _, batch := range batches {
		run.Counts.Calls++
		if err := s.polishBatch(ctx, adviser, batch, nil, &result); err != nil {
			failure = autoPolishErrorClass(ctx, err)
			break
		}
		reviewed++
	}
	done := polishedScopes(selected, batches[:reviewed])
	touched := s.applyAutoPolishProposals(result.Proposals, &run.Counts)
	run.Counts.Scopes, run.Counts.Dropped = len(scopes), result.Dropped
	run.CarriedScopes = slices.DeleteFunc(slices.Clone(scopes), func(scope PolishScope) bool { return slices.Contains(done, scope) })
	run.Counts.Carried = len(run.CarriedScopes)
	// Rules changed from now on are the next run's, except the ones this
	// run changed itself.
	run.ChangedSince, run.OwnChanges = now.Format(time.RFC3339), s.updateStamps(touched)
	failure = machineFailure(failure, start)
	if retryableFailure(failure) {
		run.NextPolishAt = s.config.Clock().UTC().Add(jobRetryDelay).Format(time.RFC3339)
	}
	if failure != "" {
		if len(touched) > 0 || run.Counts.Left > 0 {
			s.recordAutoPolishActivity(activityPolished, run.detail())
		}
		return s.finishAutoPolish(run, start, "failed", failure)
	}
	return s.finishAutoPolish(run, start, "success", "")
}

// applyAutoPolishProposals applies proposals one by one, counting each
// outcome in counts, and returns the rules it changed.
func (s *Store) applyAutoPolishProposals(proposals []Advice, counts *autoPolishCounts) []string {
	touched := []string{}
	for _, proposal := range proposals {
		switch s.applyAutoPolish(proposal) {
		case "reword":
			counts.Reworded++
		case "merge":
			counts.Merged++
		case "example":
			counts.Examples++
		case "left":
			counts.Left++
			continue
		default:
			counts.Skipped++
			continue
		}
		touched = append(touched, proposal.RuleID)
	}
	return touched
}

// updateStamps is the updated_at of each of ids as the rules are now.
func (s *Store) updateStamps(ids []string) map[string]string {
	stamps := map[string]string{}
	if inventory, err := s.Inventory(""); err == nil {
		for _, r := range inventory.Rules {
			if slices.Contains(ids, r.ID) {
				stamps[r.ID] = cmp.Or(r.UpdatedAt, r.CreatedAt)
			}
		}
	}
	return stamps
}

// finishAutoPolish saves run with its outcome, records it in the activity
// log and returns the report.
func (s *Store) finishAutoPolish(run autoPolishRun, start time.Time, outcome, errorClass string) map[string]any {
	run.Outcome, run.ErrorClass = outcome, errorClass
	if run.OwnChanges == nil {
		run.OwnChanges = map[string]string{}
	}
	if err := s.saveAutoPolish(run); err != nil {
		fmt.Fprintf(os.Stderr, "preferences: auto polish schedule not saved: %v\n", err)
	}
	report := map[string]any{"status": "ran", "counts": run.Counts, "next_polish_at": run.NextPolishAt}
	switch outcome {
	case "success":
		s.recordAutoPolishActivity(activityPolished, run.detail())
	case "skipped":
		report["status"], report["reason"] = "skipped", errorClass
		s.recordAutoPolishActivity(activityPolishFailed, errorClass)
	default:
		report["status"], report["error_class"] = "failed", errorClass
		s.recordAutoPolishActivity(activityPolishFailed, errorClass)
	}
	s.recordMaintenance(JobPolish, start, outcome, errorClass, run.Counts)
	return report
}

func (s *Store) recordAutoPolishActivity(kind, detail string) {
	if err := s.recordActivity(ActivityEvent{Kind: kind, Detail: detail}); err != nil {
		fmt.Fprintf(os.Stderr, "preferences: activity not recorded: %v\n", err)
	}
}

// autoPolishErrorClass names a failed polish call as maintenance names
// its failures.
func autoPolishErrorClass(ctx context.Context, err error) string {
	if ctx.Err() != nil {
		return "cancelled"
	}
	var refusal *CurationError
	if !errors.As(err, &refusal) {
		return "command_failed"
	}
	switch refusal.Code {
	case "adviser_timeout":
		return "timeout"
	case "adviser_offline":
		return errorOffline
	case "not_logged_in":
		return "auth_failed"
	case "no_decision":
		return "invalid_output"
	case "no_adviser":
		return "no_adviser"
	}
	return "command_failed"
}

// changedPolishScopes is the scopes, in the order Polish reviews them,
// whose live personal rules changed since previous: one created or
// updated at or after its ChangedSince other than by previous itself, or
// one previous carried over. Before any run, every scope is changed.
func changedPolishScopes(inventory Inventory, previous autoPolishRun) []PolishScope {
	since, err := time.Parse(time.RFC3339, previous.ChangedSince)
	everything := previous.ChangedSince == "" || err != nil
	scopes := []PolishScope{}
	for _, r := range inventory.Rules {
		scope := PolishScope{r.ScopeKind, r.RepoKey}
		if !isPolishable(r) || slices.Contains(scopes, scope) {
			continue
		}
		stamp := cmp.Or(r.UpdatedAt, r.CreatedAt)
		at, err := time.Parse(time.RFC3339Nano, stamp)
		changed := err != nil || !at.Before(since) && previous.OwnChanges[r.ID] != stamp
		if everything || changed || slices.Contains(previous.CarriedScopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	slices.SortFunc(scopes, func(a, b PolishScope) int {
		return cmp.Or(strings.Compare(a.RepoKey, b.RepoKey), strings.Compare(a.ScopeKind, b.ScopeKind))
	})
	return scopes
}

// rulesOfScopes is inventory with only the rules of scopes.
func rulesOfScopes(inventory Inventory, scopes []PolishScope) Inventory {
	selected := Inventory{Rules: []InventoryRule{}}
	for _, r := range inventory.Rules {
		if slices.Contains(scopes, PolishScope{r.ScopeKind, r.RepoKey}) {
			selected.Rules = append(selected.Rules, r)
		}
	}
	return selected
}

// autoPolishBatches is Polish's calls for the rules of selected, at most
// autoPolishMaxCalls of them, or as many as finish the first scope when it
// alone needs more, so that every run finishes at least one scope.
func autoPolishBatches(selected Inventory) []PolishBatch {
	batches := PolishBatches(selected, PolishScope{})
	calls := min(autoPolishMaxCalls, len(batches))
	for calls < len(batches) && len(polishedScopes(selected, batches[:calls])) == 0 {
		calls++
	}
	return batches[:calls]
}

// polishedScopes is the scopes of selected whose polishable rules the
// batches all reviewed.
func polishedScopes(selected Inventory, batches []PolishBatch) []PolishScope {
	remaining := map[PolishScope]int{}
	for _, r := range selected.Rules {
		if isPolishable(r) {
			remaining[PolishScope{r.ScopeKind, r.RepoKey}]++
		}
	}
	done := []PolishScope{}
	for _, batch := range batches {
		for _, r := range batch.Rules {
			scope := PolishScope{r.ScopeKind, r.RepoKey}
			if remaining[scope]--; remaining[scope] == 0 {
				done = append(done, scope)
			}
		}
	}
	return done
}

// autoPolishHold says why auto polish leaves proposal for the user to apply
// with P in the Yard, or "" when it may apply it unattended: it touches a
// pinned rule, merges rules the user kept separate, or changes a rule's
// scope.
func autoPolishHold(proposal Advice, pinned func(id string) bool, separated [][2]string) string {
	members := append([]string{proposal.RuleID}, proposal.MergedIDs...)
	switch {
	case slices.ContainsFunc(members, pinned):
		return "pinned"
	case proposal.Action == "merge" && joinsSeparatedPair(members, separated):
		return "separated"
	case proposal.Action == "merge" && proposal.ScopeKind != "":
		return "scope_change"
	}
	return ""
}

// applyAutoPolish applies proposal with the curation operation the Yard's
// y runs, checking autoPolishHold against the current rules under the
// generation lock. It returns the action applied, "left" when the proposal
// is held for the user, or "skipped" when the engine refused it, for
// instance because a rule it names has gone.
func (s *Store) applyAutoPolish(proposal Advice) string {
	check := func(c *catalog) error {
		pinned := func(id string) bool {
			r, err := c.mutableRule(id)
			return err == nil && r["pinned_at"] != nil
		}
		if reason := autoPolishHold(proposal, pinned, s.separatedPairs()); reason != "" {
			return &CurationError{Code: "held_for_review", Message: "left for review: " + reason, RuleID: proposal.RuleID}
		}
		return nil
	}
	var err error
	if proposal.Action == "merge" {
		_, err = s.mergeRules(RuleMerge{RetainedID: proposal.RuleID, MergedIDs: proposal.MergedIDs, Directive: proposal.Directive, Example: proposal.Example}, check)
	} else {
		_, err = s.editRule(proposal.RuleID, RuleEdit{Directive: proposal.Directive, Example: proposal.Example}, check)
	}
	var refusal *CurationError
	switch {
	case errors.As(err, &refusal) && refusal.Code == "held_for_review":
		return "left"
	case err != nil:
		return "skipped"
	}
	return proposal.Action
}

// autoPolishDue is whether a session start should start maintain --auto
// for auto polish alone.
func (s *Store) autoPolishDue(p config.PreferencesMaintenance) bool {
	return autoPolishOn(p) && s.lastAutoPolish().due(s.config.Clock())
}
