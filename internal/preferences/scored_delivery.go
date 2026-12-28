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

// A matching rule is held back once this many verdicts found it needed less
// than one time in heldBackOdds. Holding back every rule the model did not
// choose lost rules of the user's own that they needed.
const (
	heldBackVerdicts = 20
	heldBackOdds     = 20
)

func rarelyNeeded(verdicts [2]int) bool {
	needed, judged := verdicts[0], verdicts[1]
	return judged >= heldBackVerdicts && needed*heldBackOdds < judged
}

// scoredDelivery is what a scored delivery makes of one prompt.
type scoredDelivery struct {
	// chosen are the rules sent outside the other matches' token budget, so that
	// those cannot crowd them out.
	chosen []rule
	reason string
	// wanted reports the other matching rules to send within the budget; nil
	// sends them all, as intent-model delivery does.
	wanted func(rule) bool
	held   int
}

// scoreDelivery sends the chosen rules, and the matching ones whose verdicts
// do not show them rarely needed. When nothing scored the prompt, it chooses
// as intent-model delivery does. live's picks are the matching rules before
// the token budget: a rule held back takes no other rule's place in it.
func scoreDelivery(chosen []string, verdicts map[string][2]int, scored bool, picks map[string][]string, kind string, rules []rule) scoredDelivery {
	delivery := scoredDelivery{reason: "request type " + kind}
	if scored {
		delivery.reason = "scored relevant to your prompt"
		delivery.wanted = func(r rule) bool {
			id := textField(r["id"])
			return isCoreRule(r) || !slices.Contains(chosen, id) && !rarelyNeeded(verdicts[id])
		}
	} else {
		chosen = picks[packShadowIntentModel]
	}
	for _, r := range rules {
		id := textField(r["id"])
		matched := slices.Contains(picks[ruleJudgeLiveArm], id)
		switch {
		case slices.Contains(chosen, id) && (!matched || scored && !isCoreRule(r)):
			delivery.chosen = append(delivery.chosen, r)
		case scored && matched && !delivery.wanted(r):
			delivery.held++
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
