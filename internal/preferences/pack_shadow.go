package preferences

import (
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

const maxShadowRuleRefs = 20

// recordPackShadow measures a pack delivery arm and returns the rule IDs
// it would have sent.
func (s *Store) recordPackShadow(authored, repo, cwd, turnID string, state sessionState, options selectionOptions, rules []rule, query string, live Selection, liveHints packHintDecision, mode string) []string {
	start := time.Now()
	shadow := live
	hints := liveHints
	if mode != options.packMode {
		if query != "" {
			picked := selectPersona(promptRules(rules, options.placed, mode), query, repo, options)
			if options.held != nil {
				shadow = deltaSelection(picked, state, query)
			} else {
				shadow = stickySelection(rules, picked, state.InjectedRuleIDs, query)
			}
		}
		hints = s.evaluatePackHints(authored, repo, cwd, mode, true)
	}
	shared := 0
	for _, id := range shadow.RuleIDs {
		if slices.Contains(live.RuleIDs, id) {
			shared++
		}
	}
	promptPackRules := func(selection Selection) (int, []string) {
		var refs []string
		count := 0
		for _, r := range selection.rules {
			id := textField(r["id"])
			if r["origin"] != "team_pack" || options.placed[id].file.Tier != packTierPrompt {
				continue
			}
			count++
			if len(refs) < maxShadowRuleRefs {
				refs = append(refs, digest(id)[:12])
			}
		}
		return count, refs
	}
	livePackRules, liveRuleRefs := promptPackRules(live)
	shadowPackRules, shadowRuleRefs := promptPackRules(shadow)
	fields := map[string]any{
		"live_mode": options.packMode, "shadow_mode": mode, "control": mode == options.packMode,
		"turn": state.Turn, "context_epoch": state.Epoch, "hint_outcome": hints.outcome,
		"live_hint_outcome": liveHints.outcome, "selection_evaluated": query != "",
		"duration_ms": telemetry.Since(start), "blocked_candidates": hints.reasons,
		"hypothetical_hint_packs": hints.packs, "hint_tokens": estimatedTokens(hints.text),
		"live_hint_tokens": estimatedTokens(liveHints.text),
		"live_rule_tokens": live.EstimatedTokens, "shadow_rule_tokens": shadow.EstimatedTokens,
		"live_pack_rules": livePackRules, "shadow_pack_rules": shadowPackRules,
		"live_rule_refs": liveRuleRefs, "shadow_rule_refs": shadowRuleRefs,
		"shared_rules": shared,
		"added_rules":  len(shadow.RuleIDs) - shared, "removed_rules": len(live.RuleIDs) - shared,
		"live_omitted_rules": live.OmittedCount, "shadow_omitted_rules": shadow.OmittedCount,
	}
	if turnID != "" {
		fields["turn_id"] = telemetry.HashSession(turnID)
	}
	telemetry.Record("pack_shadow", fields)
	return shadow.RuleIDs
}
