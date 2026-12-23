package preferences

import (
	"maps"
	"math"
	"slices"
)

// scoredDeliveryArms lists, for each delivery that chooses with the
// re-ranker's model, the arms whose picks it chooses from besides the
// rules that match the prompt.
var scoredDeliveryArms = map[string][]string{
	packShadowIntentPersonal: {packShadowIntentModel},
	packShadowRerank:         {packShadowIntent, packShadowIntentModel, packPromptPush, packShadowVectorPush, packShadowVectorKNN},
}

// scoredDelivery is what a scored delivery makes of one prompt.
type scoredDelivery struct {
	// wanted reports the matching rules to send; nil sends them all, as
	// intent-model delivery does.
	wanted func(rule) bool
	// added are the chosen rules that did not match the prompt.
	added  []rule
	reason string
}

// scoreDelivery chooses among matched, every matching rule before the token
// budget: a rule held back then takes no other rule's place in it. A nil
// model, or one with no verdict to score with, chooses as intent-model
// delivery does.
func (m *rerankModel) scoreDelivery(mode string, picks map[string][]string, kind string, matched []string, rules []rule) scoredDelivery {
	candidates := maps.Clone(picks)
	candidates[ruleJudgeLiveArm] = matched
	delivery := scoredDelivery{reason: "request type " + kind}
	chosen := picks[packShadowIntentModel]
	if m != nil && mode == packShadowRerank {
		chosen = m.pick(candidates, kind)
		delivery.reason = "scored relevant to your prompt"
		delivery.wanted = func(r rule) bool { return isCoreRule(r) || slices.Contains(chosen, textField(r["id"])) }
	} else if m != nil {
		if personal := m.personalRatePicks(matched, rules); personal != nil {
			delivery.wanted = func(r rule) bool {
				return isCoreRule(r) || textField(r["pack"]) != "" || slices.Contains(personal, textField(r["id"]))
			}
		}
	}
	for _, r := range rules {
		if id := textField(r["id"]); slices.Contains(chosen, id) && !slices.Contains(matched, id) {
			delivery.added = append(delivery.added, r)
		}
	}
	return delivery
}

// everyMatch is the ids of the rules that match the prompt, whatever the
// token budget.
func everyMatch(rules []rule, query, repo string, options selectionOptions) []string {
	options.budget = math.MaxInt
	return selectPersona(promptRules(rules, options.placed, options.packMode), query, repo, options).RuleIDs
}
