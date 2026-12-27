package preferences

import (
	"fmt"
	"slices"
	"strings"
)

// ObservationRule makes a rule from a pending observation.
type ObservationRule struct {
	ObservationID, Directive, ScopeKind, RepoKey string
	Surfaces                                     []string
	Example                                      *RuleExample // nil or empty: none
}

func (s *Store) IgnoreObservation(id string) (CurationResult, error) {
	return s.curate("ignored", func(_ *catalog, current *generation) (string, []string, error) {
		if _, err := s.unprocessedObservation(id, current); err != nil {
			return "", nil, err
		}
		return "", []string{id}, nil
	})
}

func (s *Store) CreateRuleFromObservation(input ObservationRule) (CurationResult, error) {
	return s.curate("created", func(c *catalog, current *generation) (string, []string, error) {
		fields, err := s.unprocessedObservation(input.ObservationID, current)
		if err != nil {
			return "", nil, err
		}
		directive, err := checkedDirective(input.Directive, "")
		if err != nil {
			return "", nil, err
		}
		repoKey := input.RepoKey
		if input.ScopeKind == "repository" && repoKey == "" {
			repoKey = textField(fields["repo_key"])
		}
		scope, err := checkedScope(input.ScopeKind, repoKey, "")
		if err != nil {
			return "", nil, err
		}
		surfaces, err := checkedSurfaces(input.Surfaces, "")
		if err != nil {
			return "", nil, err
		}
		example, err := checkedExampleChange(input.Example, "")
		if err != nil {
			return "", nil, err
		}
		created, err := c.upsertExplicit(fields, directive, scope, surfaces)
		if err != nil {
			return "", nil, err
		}
		if example != nil && !example.IsRemoval() {
			stored, err := c.mutableRule(textField(created["id"]))
			if err != nil {
				return "", nil, err
			}
			applyExampleChange(stored, example)
		}
		return textField(created["id"]), []string{input.ObservationID}, nil
	})
}

// CreateRuleByHand adds a rule no observation stands behind. The engine needs
// the words the rule came from, and they are the directive. A capture it
// ignores (private details, say) is a refusal.
func (s *Store) CreateRuleByHand(directive, scopeKind, repoKey string, surfaces []string) (CurationResult, error) {
	captured, err := s.Capture(CaptureInput{Feedback: directive, Directive: directive, Scope: scopeKind, RepoKey: repoKey, Surfaces: surfaces, Explicit: true, Source: "cli", SessionID: "yard", TurnID: randomID()})
	switch {
	case err != nil:
		return CurationResult{}, err
	case captured.Action == "ignored":
		return CurationResult{}, &CurationError{Code: captured.Reason, Message: "The rule was not created: " + strings.ReplaceAll(captured.Reason, "_", " ") + "."}
	}
	return CurationResult{Status: "success", Action: "created", RuleID: captured.RuleID}, nil
}

// unprocessedObservation returns the fields of the pending observation id,
// refusing one that is not pending or already processed.
func (s *Store) unprocessedObservation(id string, current *generation) (map[string]any, error) {
	var fields map[string]any
	err := withFileLock(s.dataPath("observations", ".pending.lock"), false, func() error {
		entries, err := s.pending(false)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if textField(entry["id"]) == id {
				fields = entry
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if fields == nil || current != nil && slices.Contains(current.ProcessedIDs, id) {
		return nil, &CurationError{Code: "unknown_observation", Message: fmt.Sprintf("No pending observation has the ID %s.", id)}
	}
	return fields, nil
}
