package preferences

import (
	"fmt"
	"slices"
)

func (s *Store) promptCandidates(cwd, repo string) ([]rule, map[string]packPlacement, error) {
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return nil, nil, err
	}
	return s.deliverableRules(current.Rules.rules, cwd, repo), s.loadPackRegistry().placements(), nil
}

func matchPrompt(request promptRequest) Selection {
	return selectPersona(promptRules(request.rules, request.options.placed), request.query, request.repo, request.options)
}

// promptRules leaves out the rules that load with an edit and those the agent
// reads with pack show.
func promptRules(rules []rule, placed map[string]packPlacement) []rule {
	return slices.DeleteFunc(withoutEditRules(rules, placed), func(r rule) bool {
		return r["origin"] == "team_pack" && placed[textField(r["id"])].file.Tier == packTierPrompt
	})
}

func withoutEditRules(rules []rule, placed map[string]packPlacement) []rule {
	return slices.DeleteFunc(slices.Clone(rules), func(r rule) bool { return placed[textField(r["id"])].file.Tier == packTierEdit })
}

// A rule injected earlier in the session is sent again, so it never drops out
// mid-task. Core rules were loaded at SessionStart and stay in the
// conversation.
func stickySelection(rules []rule, picked Selection, injected []string, query string) Selection {
	chosen := map[string]bool{}
	for _, id := range picked.RuleIDs {
		chosen[id] = true
	}
	sticky := map[string]bool{}
	for _, id := range injected {
		sticky[id] = true
	}
	var selected []rule
	for _, r := range rules {
		id := textField(r["id"])
		if isCoreRule(r) && sticky[id] {
			continue
		}
		if chosen[id] || sticky[id] && isActiveRule(r) {
			selected = append(selected, r)
		}
	}
	return explainedSelection(selected, picked.OmittedCount, query, chosen)
}

func deltaSelection(picked Selection, state sessionState, query string) Selection {
	return explainedSelection(absentRules(picked.rules, state), picked.OmittedCount, query, nil)
}

func explainedSelection(selected []rule, omitted int, query string, chosen map[string]bool) Selection {
	ids := []string{}
	reasons := map[string]string{}
	surfaces := routedSurfaces(query)
	for _, r := range selected {
		id := textField(r["id"])
		ids = append(ids, id)
		reasons[id] = promptLoadReason(r, chosen == nil || chosen[id], surfaces)
	}
	if len(selected) == 0 {
		return Selection{RuleIDs: ids, OmittedCount: omitted}
	}
	text := selectionText(selected)
	return Selection{Text: text, RuleIDs: ids, OmittedCount: omitted, EstimatedTokens: estimatedTokens(text), Reasons: reasons, rules: selected}
}

func promptLoadReason(r rule, chosen bool, promptSurfaces []string) string {
	if !chosen {
		return "kept from earlier in this session"
	}
	for _, surface := range stringValues(r["surfaces"]) {
		if slices.Contains(promptSurfaces, surface) {
			return fmt.Sprintf("matched %q in your prompt", surface)
		}
	}
	if isCoreRule(r) {
		return "core (session start)"
	}
	return "matched your prompt"
}

func restoredSelection(restored []rule, selected Selection) Selection {
	combined := prependedSelection(restored, "restored after a compaction", selected)
	combined.rules, combined.restored = selected.rules, restored
	return combined
}

// prependedSelection puts rules, with one reason for all of them, in front
// of what the prompt selected.
func prependedSelection(front []rule, reason string, selected Selection) Selection {
	rules := append(slices.Clone(front), selected.rules...)
	ids := []string{}
	reasons := map[string]string{}
	for _, r := range front {
		id := textField(r["id"])
		ids = append(ids, id)
		reasons[id] = reason
	}
	for id, reason := range selected.Reasons {
		reasons[id] = reason
	}
	text := selectionText(rules)
	return Selection{Text: text, RuleIDs: append(ids, selected.RuleIDs...), OmittedCount: selected.OmittedCount, EstimatedTokens: estimatedTokens(text), Reasons: reasons, rules: rules}
}
