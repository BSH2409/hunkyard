package preferences

import (
	"fmt"
	"os"
	"slices"
)

// RuleMerge folds MergedIDs into RetainedID.
type RuleMerge struct {
	RetainedID string
	MergedIDs  []string
	Directive  string // empty: the retained rule's
	ScopeKind  string // empty: the retained rule's
	RepoKey    string
	Surfaces   []string     // nil: union of all members
	Example    *RuleExample // nil: the retained rule's; empty: none
}

func (s *Store) MergeRules(merge RuleMerge) (CurationResult, error) {
	return s.mergeRules(merge, nil)
}

// mergeRules is MergeRules; check, when not nil, runs first under the
// generation lock against the current rules and refuses the merge by
// returning an error.
func (s *Store) mergeRules(merge RuleMerge, check func(*catalog) error) (CurationResult, error) {
	result, err := s.curate("merged", func(c *catalog, _ *generation) (string, []string, error) {
		if check != nil {
			if err := check(c); err != nil {
				return "", nil, err
			}
		}
		retained, merged, err := c.mergeMembers(merge)
		if err != nil {
			return "", nil, err
		}
		if err := c.reshapeRetained(retained, merged, merge); err != nil {
			return "", nil, err
		}
		stamp := c.stamp()
		for _, r := range merged {
			if err := c.absorb(retained, r, stamp); err != nil {
				return "", nil, err
			}
		}
		retained["updated_at"] = stamp
		if merge.Example != nil && !merge.Example.IsRemoval() {
			if err := recomputeRule(retained, c.store.config.Clock()); err != nil {
				return "", nil, err
			}
			if isCoreRule(retained) {
				return "", nil, c.checkCoreBudget(retained, "This example")
			}
		}
		return merge.RetainedID, nil, nil
	})
	if err != nil {
		return CurationResult{}, err
	}
	// The merge is published; guards left on a merged rule are reported, not refused.
	if err := s.repointGuards(merge.MergedIDs, merge.RetainedID); err != nil {
		fmt.Fprintf(os.Stderr, "preferences: guards not re-pointed: %v\n", err)
		result.OrphanedGuards = s.guardIDsFor(merge.MergedIDs)
	}
	return result, nil
}

// mergeMembers finds the retained rule and the rules merged into it.
func (c *catalog) mergeMembers(merge RuleMerge) (rule, []rule, error) {
	if len(merge.MergedIDs) == 0 || slices.Contains(merge.MergedIDs, merge.RetainedID) {
		return nil, nil, &CurationError{Code: "needs_two_rules", Message: "A merge needs a retained rule and at least one other rule.", RuleID: merge.RetainedID}
	}
	retained, err := c.liveRule(merge.RetainedID)
	if err != nil {
		return nil, nil, err
	}
	merged := []rule{}
	for _, id := range merge.MergedIDs {
		r, err := c.liveRule(id)
		if err != nil {
			return nil, nil, err
		}
		merged = append(merged, r)
	}
	return retained, merged, nil
}

// reshapeRetained gives the retained rule the merge's directive, scope and
// surfaces, refusing a result that duplicates a rule outside the merge.
func (c *catalog) reshapeRetained(retained rule, merged []rule, merge RuleMerge) error {
	var err error
	if merge.Directive != "" {
		if retained["directive"], err = checkedDirective(merge.Directive, merge.RetainedID); err != nil {
			return err
		}
	}
	if merge.ScopeKind != "" {
		if retained["scope"], err = checkedScope(merge.ScopeKind, merge.RepoKey, merge.RetainedID); err != nil {
			return err
		}
	}
	if merge.Surfaces != nil {
		if retained["surfaces"], err = checkedSurfaces(merge.Surfaces, merge.RetainedID); err != nil {
			return err
		}
	} else {
		surfaces := stringValues(retained["surfaces"])
		for _, r := range merged {
			surfaces = append(surfaces, stringValues(r["surfaces"])...)
		}
		retained["surfaces"] = sortedUnique(surfaces)
	}
	example, err := checkedExampleChange(merge.Example, merge.RetainedID)
	if err != nil {
		return err
	}
	applyExampleChange(retained, example)
	return c.refuseDuplicateAtTarget(directiveKey(retained), record(retained["scope"]), append([]string{merge.RetainedID}, merge.MergedIDs...))
}

// absorb moves r's evidence, curation stamps and predecessors to retained
// and supersedes r.
func (c *catalog) absorb(retained, r rule, stamp string) error {
	observations, err := mapArray(r["observations"])
	if err != nil {
		return err
	}
	for _, o := range observations {
		if err := addObservation(retained, o, o["explicit"] == true, c.store.config.Clock()); err != nil {
			return err
		}
	}
	for _, field := range []string{"accepted_at", "pinned_at"} {
		if at := textField(r[field]); at != "" && (retained[field] == nil || at < textField(retained[field])) {
			retained[field] = at
		}
	}
	retained["supersedes"] = sortedUnique(slices.Concat(stringValues(retained["supersedes"]), stringValues(r["supersedes"]), []string{textField(r["id"])}))
	r["superseded_by"] = retained["id"]
	r["updated_at"] = stamp
	c.unlinkConflicts(r)
	return nil
}

func (s *Store) repointGuards(fromIDs []string, toID string) error {
	return withFileLock(s.dataPath("guards.json")+".lock", false, func() error {
		guards := s.loadGuards()
		repointed := false
		for i := range guards {
			if slices.Contains(fromIDs, guards[i].RuleID) {
				guards[i].RuleID = toID
				repointed = true
			}
		}
		if !repointed {
			return nil
		}
		return s.writeGuards(guards)
	})
}

// guardIDsFor returns the IDs of the guards that point at one of ruleIDs.
func (s *Store) guardIDsFor(ruleIDs []string) []string {
	var ids []string
	for _, g := range s.loadGuards() {
		if slices.Contains(ruleIDs, g.RuleID) {
			ids = append(ids, g.ID)
		}
	}
	return ids
}
