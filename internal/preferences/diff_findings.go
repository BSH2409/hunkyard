package preferences

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// DiffFinding is one added line that an active diff_check guard flags.
type DiffFinding struct {
	RuleID    string `json:"rule_id"`
	Directive string `json:"directive"`
	Check     string `json:"check"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Message   string `json:"message"`
}

const (
	activityRuleConfirmed = "rule_confirmed"
	activityRuleDismissed = "rule_dismissed"
)

type boundCheck struct {
	ruleID, directive string
	check             DiffCheck
}

// diffChecksFor returns the diff_check guards whose rule is active and
// applies to repoKey (global rules always do).
func (s *Store) diffChecksFor(repoKey string) []boundCheck {
	guards := slices.DeleteFunc(s.loadGuards(), func(g guard) bool {
		_, known := g.diffCheck()
		return !known
	})
	if len(guards) == 0 {
		return nil
	}
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return nil
	}
	var checks []boundCheck
	for _, g := range guards {
		r := current.findActiveRule(g.RuleID)
		if r == nil || !appliesTo(r, repoKey) {
			continue
		}
		check, _ := g.diffCheck()
		checks = append(checks, boundCheck{ruleID: g.RuleID, directive: textField(r["directive"]), check: check})
	}
	return checks
}

func appliesTo(r rule, repoKey string) bool {
	scope := record(r["scope"])
	return scope["kind"] != "repository" || textField(scope["repo_key"]) == repoKey
}

// DiffFindings runs every applicable diff_check guard over the lines files add.
func (s *Store) DiffFindings(repoKey string, files []ChangedFile) []DiffFinding {
	findings, failures := s.diffFindings(s.diffChecksFor(repoKey), files)
	for _, failure := range failures {
		fmt.Fprintf(os.Stderr, "preferences: %v\n", failure)
	}
	return findings
}

// diffFindings also returns why checks failed to run; the others still count.
func (s *Store) diffFindings(checks []boundCheck, files []ChangedFile) (findings []DiffFinding, failures []error) {
	files = slices.SortedStableFunc(slices.Values(files), func(a, b ChangedFile) int { return strings.Compare(a.Path, b.Path) })
	for _, c := range checks {
		found, err := s.runCheck(c.check, files)
		if err != nil {
			failures = append(failures, err)
		}
		for _, finding := range found {
			findings = append(findings, DiffFinding{RuleID: c.ruleID, Directive: c.directive, Check: c.check.Name, Path: finding.line.Path, Line: finding.line.Number, Message: finding.message})
		}
	}
	return findings, failures
}

// RecordRuleVerdict records a reviewer's verdict on a rule finding: a
// confirmation counts as a violation of the rule, a dismissal as evidence
// against the check.
func (s *Store) RecordRuleVerdict(ruleID, repoKey, verdict string) error {
	kind := map[string]string{"confirmed": activityRuleConfirmed, "dismissed": activityRuleDismissed}[verdict]
	if kind == "" {
		return fmt.Errorf("unknown verdict %q", verdict)
	}
	if s.loadActiveRule(ruleID) == nil {
		return fmt.Errorf("unknown or inactive rule")
	}
	return s.recordActivity(ActivityEvent{Kind: kind, RuleID: ruleID, RepoKey: repoKey, Detail: "review " + verdict + " a rule finding"})
}

// RuleRef names a rule for reports.
type RuleRef struct {
	ID        string `json:"id"`
	Directive string `json:"directive"`
}

// VerdictCount is how often reviewers confirmed or dismissed a rule finding.
type VerdictCount struct {
	Confirmed int `json:"confirmed"`
	Dismissed int `json:"dismissed"`
}

// RulesForObservations maps observation IDs (as `feedback learn` reports
// them) to the current rule that holds each one.
func (s *Store) RulesForObservations(ids []string) map[string]RuleRef {
	out := map[string]RuleRef{}
	current, err := s.loadCurrent()
	if err != nil || current == nil || len(ids) == 0 {
		return out
	}
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	for _, r := range current.Rules.rules {
		observations, _ := r["observations"].([]any)
		for _, o := range observations {
			id := textField(record(o)["id"])
			if wanted[id] {
				out[id] = RuleRef{ID: textField(r["id"]), Directive: textField(r["directive"])}
			}
		}
	}
	return out
}

// RuleVerdictCounts counts reviewer verdicts per rule from the activity log
// (the log keeps 30 days).
func (s *Store) RuleVerdictCounts() map[string]VerdictCount {
	out := map[string]VerdictCount{}
	events, _ := s.readActivity()
	for _, e := range events {
		c := out[e.RuleID]
		switch e.Kind {
		case activityRuleConfirmed:
			c.Confirmed++
		case activityRuleDismissed:
			c.Dismissed++
		default:
			continue
		}
		out[e.RuleID] = c
	}
	return out
}
