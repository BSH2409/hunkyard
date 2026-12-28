package preferences

import (
	"math"
	"slices"
)

// scoredDeliveryArms lists, for each delivery that chooses by score, the
// arms whose picks it chooses from besides the rules that match the prompt.
var scoredDeliveryArms = map[string][]string{
	packShadowRerank:      rerankArms[1:],
	packShadowPastPrompts: rerankArms[1:],
}

// scoredByModel lists the shadow arms that choose from what the judge said of
// earlier prompts, which intent-model logs.
var scoredByModel = []string{packShadowRerank, packShadowPastPrompts}

// scoredDelivery is what a scored delivery makes of one prompt.
type scoredDelivery struct {
	// wanted reports the matching rules to send; nil sends them all, as
	// intent-model delivery does.
	wanted func(rule) bool
	// added are the chosen rules that did not match the prompt.
	added  []rule
	reason string
}

// scoreDelivery sends the chosen rules. When nothing scored the prompt,
// it chooses as intent-model delivery does. live's picks are the matching
// rules before the token budget: a rule held back takes no other rule's place
// in it.
func scoreDelivery(chosen []string, scored bool, picks map[string][]string, kind string, rules []rule) scoredDelivery {
	delivery := scoredDelivery{reason: "request type " + kind}
	if scored {
		delivery.reason = "scored relevant to your prompt"
		delivery.wanted = func(r rule) bool { return isCoreRule(r) || slices.Contains(chosen, textField(r["id"])) }
	} else {
		chosen = picks[packShadowIntentModel]
	}
	for _, r := range rules {
		if id := textField(r["id"]); slices.Contains(chosen, id) && !slices.Contains(picks[ruleJudgeLiveArm], id) {
			delivery.added = append(delivery.added, r)
		}
	}
	return delivery
}

// everyMatch picks all the rules that match the prompt, whatever the token
// budget.
func everyMatch(rules []rule, query, repo string, options selectionOptions) Selection {
	options.budget = math.MaxInt
	return selectPersona(promptRules(rules, options.placed, options.packMode), query, repo, options)
}
