package preferences

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"
	"unicode/utf8"
)

// CurationResult reports a committed curation decision.
type CurationResult struct {
	Status         string   `json:"status"`
	Action         string   `json:"action"`
	RuleID         string   `json:"rule_id,omitempty"`
	GenerationID   string   `json:"generation_id,omitempty"`
	OrphanedGuards []string `json:"orphaned_guards,omitempty"`
}

// CurationError is a refusal a UI shows as-is.
type CurationError struct{ Code, Message, RuleID string }

func (e *CurationError) Error() string { return e.Message }

// RuleMerge folds MergedIDs into RetainedID.
type RuleMerge struct {
	RetainedID string
	MergedIDs  []string
	Directive  string // empty: the retained rule's
	ScopeKind  string // empty: the retained rule's
	RepoKey    string
	Surfaces   []string // nil: union of all members
}

// RuleEdit rewrites a rule in place.
type RuleEdit struct {
	Directive string   // empty: unchanged
	Surfaces  []string // nil: unchanged
}

const curationGenerationsKept = 20

func (s *Store) curate(action string, change func(c *catalog, current *generation) (ruleID string, processedIDs []string, err error)) (CurationResult, error) {
	var result CurationResult
	err := s.withGenerationLock(func() error {
		current, err := s.loadCurrent()
		if err != nil {
			return err
		}
		previous := generation{ProcessedIDs: []string{}, SourcePacks: map[string]any{}}
		if current != nil {
			previous = *current
		}
		c, err := s.catalogFromGeneration(current)
		if err != nil {
			return err
		}
		ruleID, processedIDs, err := change(c, current)
		if err != nil {
			return err
		}
		for _, r := range c.rules {
			if err := recomputeRule(r, s.config.Clock()); err != nil {
				return err
			}
		}
		if err := validateRuleGraph(c.rules); err != nil {
			return err
		}
		files, rendered := renderPersona(c.rules)
		manifest := baseManifest(current)
		for key, value := range rendered {
			manifest[key] = value
		}
		manifest["curation"] = map[string]any{"action": action, "rule_id": ruleID}
		generationID, err := s.commitLocked(generation{Rules: c.ruleSet(), ProcessedIDs: append(slices.Clone(previous.ProcessedIDs), processedIDs...), SourcePacks: previous.SourcePacks, PersonaFiles: files, Manifest: manifest})
		if err != nil {
			return err
		}
		result = CurationResult{Status: "success", Action: action, RuleID: ruleID, GenerationID: generationID}
		// The decision is published; a failed prune or activity line must not report it as refused.
		if err := s.pruneCurationGenerations(generationID); err != nil {
			fmt.Fprintf(os.Stderr, "preferences: old generations not pruned: %v\n", err)
		}
		if err := s.recordActivity(ActivityEvent{Kind: activityCurated, RuleID: ruleID, Detail: action}); err != nil {
			fmt.Fprintf(os.Stderr, "preferences: activity not recorded: %v\n", err)
		}
		return nil
	})
	if err != nil {
		return CurationResult{}, err
	}
	return result, nil
}

// pruneCurationGenerations keeps the newest curationGenerationsKept
// generation folders, with the safety checks of pruneRetention.
func (s *Store) pruneCurationGenerations(currentID string) error {
	root := s.dataPath("generations")
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	type folder struct {
		name     string
		modified time.Time
	}
	older := []folder{}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || entry.Name() == currentID || !generationIDPattern.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		older = append(older, folder{entry.Name(), info.ModTime()})
	}
	sort.Slice(older, func(i, j int) bool {
		if !older[i].modified.Equal(older[j].modified) {
			return older[i].modified.After(older[j].modified)
		}
		return older[i].name > older[j].name
	})
	for _, f := range older[min(len(older), curationGenerationsKept-1):] {
		if _, err := s.loadGeneration(filepath.Join(root, f.name), f.name); err != nil {
			return err
		}
		if err := os.RemoveAll(filepath.Join(root, f.name)); err != nil {
			return err
		}
	}
	return syncDirectory(root)
}

// knownRule finds any rule, imported ones included.
func (c *catalog) knownRule(id string) (rule, error) {
	if len(c.rules) == 0 {
		return nil, &CurationError{Code: "no_rules", Message: "There are no preference rules yet."}
	}
	r, err := c.mutableRule(id)
	if err != nil {
		return nil, &CurationError{Code: "unknown_rule", Message: fmt.Sprintf("No rule has the ID %s.", id), RuleID: id}
	}
	return r, nil
}

// editableRule finds a personal rule the user may curate.
func (c *catalog) editableRule(id string) (rule, error) {
	r, err := c.knownRule(id)
	if err != nil {
		return nil, err
	}
	if importedDefault(r) {
		return nil, &CurationError{Code: "imported_rule", Message: "This rule comes from an imported pack and cannot be changed here.", RuleID: id}
	}
	return r, nil
}

// liveRule is editableRule limited to rules that are not retired or superseded.
func (c *catalog) liveRule(id string) (rule, error) {
	r, err := c.editableRule(id)
	if err != nil {
		return nil, err
	}
	if err := refuseNotLive(r); err != nil {
		return nil, err
	}
	return r, nil
}

func refuseNotLive(r rule) error {
	if r["status"] == "superseded" {
		return &CurationError{Code: "not_live", Message: "This rule is retired or superseded; restore it first.", RuleID: textField(r["id"])}
	}
	return nil
}

func (c *catalog) stamp() string { return c.store.config.Clock().UTC().Format(time.RFC3339) }

func (s *Store) AcceptRule(id string) (CurationResult, error) {
	return s.curate("accepted", func(c *catalog, _ *generation) (string, []string, error) {
		r, err := c.liveRule(id)
		if err != nil {
			return "", nil, err
		}
		if r["status"] != "candidate" && r["status"] != "dormant" {
			return "", nil, &CurationError{Code: "not_candidate", Message: fmt.Sprintf("Only candidate or dormant rules can be accepted; this rule is %s.", r["status"]), RuleID: id}
		}
		r["accepted_at"] = c.stamp()
		return id, nil, nil
	})
}

func (s *Store) PinRule(id string) (CurationResult, error) {
	return s.curate("pinned", func(c *catalog, _ *generation) (string, []string, error) {
		r, err := c.liveRule(id)
		if err != nil {
			return "", nil, err
		}
		if r["pinned_at"] != nil {
			return "", nil, &CurationError{Code: "nothing_to_change", Message: "This rule is already pinned.", RuleID: id}
		}
		r["pinned_at"] = c.stamp()
		if err := recomputeRule(r, c.store.config.Clock()); err != nil {
			return "", nil, err
		}
		return id, nil, c.checkCoreBudget(r)
	})
}

// checkCoreBudget refuses when the core.md of pinned's scope drops one of
// that scope's personal core rules.
func (c *catalog) checkCoreBudget(pinned rule) error {
	corePath := "core.md"
	if scope := record(pinned["scope"]); scope["kind"] == "repository" {
		corePath = "repositories/" + textField(scope["repo_key"]) + "/core.md"
	}
	_, manifest := renderPersona(c.rules)
	rendered := record(manifest["rules"])
	inScope := []rule{}
	overflow := false
	for _, r := range c.rules {
		if (r["status"] != "active" && r["status"] != "core") || !isCoreRule(r) || !sameValue(r["scope"], pinned["scope"]) {
			continue
		}
		inScope = append(inScope, r)
		if !importedDefault(r) && !slices.Contains(stringValues(record(rendered[textField(r["id"])])["paths"]), corePath) {
			overflow = true
		}
	}
	if !overflow {
		return nil
	}
	return &CurationError{Code: "core_budget_exceeded", Message: fmt.Sprintf("Pinning this rule would overflow %s: its core rules need about %d estimated tokens and the budget is %d.", corePath, estimatedTokens(personaMarkdown(inScope)), coreBudgetTokens), RuleID: textField(pinned["id"])}
}

func (s *Store) UnpinRule(id string) (CurationResult, error) {
	return s.curate("unpinned", func(c *catalog, _ *generation) (string, []string, error) {
		r, err := c.liveRule(id)
		if err != nil {
			return "", nil, err
		}
		if r["pinned_at"] == nil {
			return "", nil, &CurationError{Code: "nothing_to_change", Message: "This rule is not pinned.", RuleID: id}
		}
		delete(r, "pinned_at")
		return id, nil, nil
	})
}

func (s *Store) RestoreRule(id string) (CurationResult, error) {
	return s.curate("restored", func(c *catalog, _ *generation) (string, []string, error) {
		r, err := c.editableRule(id)
		if err != nil {
			return "", nil, err
		}
		_, retired := r["retired_at"]
		_, superseded := r["superseded_by"]
		if !retired || superseded {
			return "", nil, &CurationError{Code: "not_retired", Message: "Only a rule you retired can be restored.", RuleID: id}
		}
		delete(r, "retired_at")
		return id, nil, nil
	})
}

func (s *Store) RescopeRule(id, scopeKind, repoKey string) (CurationResult, error) {
	return s.curate("rescoped", func(c *catalog, _ *generation) (string, []string, error) {
		r, err := c.liveRule(id)
		if err != nil {
			return "", nil, err
		}
		scope, err := checkedScope(scopeKind, repoKey, id)
		if err != nil {
			return "", nil, err
		}
		if sameValue(r["scope"], scope) {
			return "", nil, &CurationError{Code: "already_in_scope", Message: "The rule already has this scope.", RuleID: id}
		}
		if err := c.refuseDuplicateAtTarget(directiveKey(r), scope, []string{id}); err != nil {
			return "", nil, err
		}
		r["scope"] = scope
		r["updated_at"] = c.stamp()
		return id, nil, nil
	})
}

func checkedScope(scopeKind, repoKey, id string) (map[string]any, error) {
	switch {
	case scopeKind == "global" && repoKey == "":
		return map[string]any{"kind": scopeKind, "repo_key": nil}, nil
	case scopeKind == "repository" && repositoryKeyPattern.MatchString(repoKey):
		return map[string]any{"kind": scopeKind, "repo_key": repoKey}, nil
	}
	return nil, &CurationError{Code: "invalid_scope", Message: "The scope must be global, or repository with a valid repository key.", RuleID: id}
}

// refuseDuplicateAtTarget refuses when a live rule outside members already
// has the directive key at the scope.
func (c *catalog) refuseDuplicateAtTarget(key string, scope map[string]any, members []string) error {
	for _, other := range c.rules {
		otherID := textField(other["id"])
		if !slices.Contains(members, otherID) && slices.Contains([]string{"active", "core", "candidate", "conflicted", "dormant"}, textField(other["status"])) && directiveKey(other) == key && sameValue(other["scope"], scope) {
			return &CurationError{Code: "duplicate_at_target", Message: fmt.Sprintf("Rule %s already has this directive at the target scope; merge the two instead.", otherID), RuleID: otherID}
		}
	}
	return nil
}

func (s *Store) EditRule(id string, edit RuleEdit) (CurationResult, error) {
	return s.curate("edited", func(c *catalog, _ *generation) (string, []string, error) {
		r, err := c.liveRule(id)
		if err != nil {
			return "", nil, err
		}
		changed := false
		if edit.Directive != "" {
			directive, err := checkedDirective(edit.Directive, id)
			if err != nil {
				return "", nil, err
			}
			changed = directive != r["directive"]
			r["directive"] = directive
		}
		if edit.Surfaces != nil {
			surfaces, err := checkedSurfaces(edit.Surfaces, id)
			if err != nil {
				return "", nil, err
			}
			if !slices.Equal(surfaces, sortedUnique(stringValues(r["surfaces"]))) {
				changed = true
			}
			r["surfaces"] = surfaces
		}
		if !changed {
			return "", nil, &CurationError{Code: "nothing_to_change", Message: "The edit changes nothing.", RuleID: id}
		}
		r["updated_at"] = c.stamp()
		return id, nil, nil
	})
}

func checkedDirective(text, id string) (string, error) {
	directive := normalize(text)
	privacy := sanitize(directive)
	if length := utf8.RuneCountInString(directive); length == 0 || length > 240 || !privacy.Accepted || privacy.Excerpt != directive {
		return "", &CurationError{Code: "invalid_directive", Message: "A directive must be 1 to 240 characters with no private details.", RuleID: id}
	}
	return directive, nil
}

func checkedSurfaces(surfaces []string, id string) ([]string, error) {
	if err := validateSurfaces(surfaces); err != nil {
		return nil, &CurationError{Code: "invalid_surfaces", Message: "Surfaces must be a nonempty list of distinct known surfaces.", RuleID: id}
	}
	return sortedUnique(surfaces), nil
}

func (s *Store) MergeRules(merge RuleMerge) (CurationResult, error) {
	result, err := s.curate("merged", func(c *catalog, _ *generation) (string, []string, error) {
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

func (s *Store) ResolveConflict(keptID string) (CurationResult, error) {
	retired := []string{}
	result, err := s.curate("resolved", func(c *catalog, _ *generation) (string, []string, error) {
		kept, err := c.knownRule(keptID)
		if err != nil {
			return "", nil, err
		}
		if err := refuseNotLive(kept); err != nil {
			return "", nil, err
		}
		losers := stringValues(kept["conflicts_with"])
		if len(losers) == 0 {
			return "", nil, &CurationError{Code: "not_conflicted", Message: "This rule has no conflicts to resolve.", RuleID: keptID}
		}
		stamp := c.stamp()
		for _, id := range losers {
			loser, err := c.knownRule(id)
			if err != nil {
				return "", nil, err
			}
			switch {
			case !importedDefault(loser):
				loser["retired_at"] = stamp
				loser["updated_at"] = stamp
				c.unlinkConflicts(loser)
				retired = append(retired, id)
			case importedDefault(kept):
				return "", nil, &CurationError{Code: "imported_conflict", Message: fmt.Sprintf("Both this rule and %s come from imported packs; neither can be retired here.", id), RuleID: id}
			default:
				// An imported rule cannot be retired; superseding it stops it loading.
				kept["supersedes"] = sortedUnique(append(stringValues(kept["supersedes"]), id))
			}
		}
		c.unlinkConflicts(kept)
		kept["updated_at"] = stamp
		return keptID, nil, nil
	})
	if err != nil {
		return CurationResult{}, err
	}
	result.OrphanedGuards = s.guardIDsFor(retired)
	return result, nil
}
