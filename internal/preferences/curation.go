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
		if current == nil {
			return &CurationError{Code: "no_rules", Message: "There are no preference rules yet."}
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
		generationID, err := s.commitLocked(generation{Rules: c.ruleSet(), ProcessedIDs: append(slices.Clone(current.ProcessedIDs), processedIDs...), SourcePacks: current.SourcePacks, PersonaFiles: files, Manifest: manifest})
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

// editableRule finds a personal rule the user may curate.
func (c *catalog) editableRule(id string) (rule, error) {
	r, err := c.mutableRule(id)
	if err != nil {
		return nil, &CurationError{Code: "unknown_rule", Message: fmt.Sprintf("No rule has the ID %s.", id), RuleID: id}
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
	if r["status"] == "superseded" {
		return nil, &CurationError{Code: "not_live", Message: "This rule is retired or superseded; restore it first.", RuleID: id}
	}
	return r, nil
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
	return &CurationError{Code: "core_budget_exceeded", Message: fmt.Sprintf("Pinning this rule would overflow %s: its core rules need about %d estimated tokens and the budget is 600.", corePath, estimatedTokens(personaMarkdown(inScope))), RuleID: textField(pinned["id"])}
}

func (s *Store) UnpinRule(id string) (CurationResult, error) {
	return s.curate("unpinned", func(c *catalog, _ *generation) (string, []string, error) {
		r, err := c.liveRule(id)
		if err != nil {
			return "", nil, err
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
		scope := map[string]any{"kind": scopeKind, "repo_key": nil}
		switch {
		case scopeKind == "global" && repoKey == "":
		case scopeKind == "repository" && repositoryKeyPattern.MatchString(repoKey):
			scope["repo_key"] = repoKey
		default:
			return "", nil, &CurationError{Code: "invalid_scope", Message: "The scope must be global, or repository with a valid repository key.", RuleID: id}
		}
		if sameValue(r["scope"], scope) {
			return "", nil, &CurationError{Code: "already_in_scope", Message: "The rule already has this scope.", RuleID: id}
		}
		for _, other := range c.rules {
			if other["id"] != id && slices.Contains([]string{"active", "core", "candidate", "conflicted", "dormant"}, textField(other["status"])) && directiveKey(other) == directiveKey(r) && sameValue(other["scope"], scope) {
				otherID := textField(other["id"])
				return "", nil, &CurationError{Code: "duplicate_at_target", Message: fmt.Sprintf("Rule %s already has this directive at the target scope; merge the two instead.", otherID), RuleID: otherID}
			}
		}
		r["scope"] = scope
		r["updated_at"] = c.stamp()
		return id, nil, nil
	})
}

func (s *Store) EditRule(id string, edit RuleEdit) (CurationResult, error) {
	return s.curate("edited", func(c *catalog, _ *generation) (string, []string, error) {
		r, err := c.liveRule(id)
		if err != nil {
			return "", nil, err
		}
		changed := false
		if edit.Directive != "" {
			directive := normalize(edit.Directive)
			privacy := sanitize(directive)
			if length := utf8.RuneCountInString(directive); length == 0 || length > 240 || !privacy.Accepted || privacy.Excerpt != directive {
				return "", nil, &CurationError{Code: "invalid_directive", Message: "A directive must be 1 to 240 characters with no private details.", RuleID: id}
			}
			changed = directive != r["directive"]
			r["directive"] = directive
		}
		if edit.Surfaces != nil {
			if err := validateSurfaces(edit.Surfaces); err != nil {
				return "", nil, &CurationError{Code: "invalid_surfaces", Message: "Surfaces must be a nonempty list of distinct known surfaces.", RuleID: id}
			}
			surfaces := sortedUnique(edit.Surfaces)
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
