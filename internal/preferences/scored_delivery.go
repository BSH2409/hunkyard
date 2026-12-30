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

// scoreDelivery returns the rules a scored delivery sends with a prompt
// besides the matching ones, outside their token budget so that those cannot
// crowd them out, and why. When nothing scored the prompt, it chooses as
// intent-model delivery does.
func scoreDelivery(chosen []string, scored bool, picks map[string][]string, kind string, rules []rule) ([]rule, string) {
	reason := "scored relevant to your prompt"
	if !scored {
		chosen, reason = picks[packShadowIntentModel], "request type "+kind
	}
	return slices.DeleteFunc(slices.Clone(rules), func(r rule) bool {
		id := textField(r["id"])
		return !slices.Contains(chosen, id) || slices.Contains(picks[ruleJudgeLiveArm], id) && (!scored || isCoreRule(r))
	}), reason
}

// everyMatch picks all the rules that match the prompt, whatever the token
// budget.
func everyMatch(rules []rule, query, repo string, options selectionOptions) Selection {
	options.budget = math.MaxInt
	return selectPersona(promptRules(rules, options.placed, options.packMode), query, repo, options)
}
