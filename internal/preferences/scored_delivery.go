package preferences

import "slices"

// scoredDeliveryArms lists, for each delivery that sends what a shadow arm
// scored with the re-ranker's model picks, the arms it needs on a prompt.
var scoredDeliveryArms = map[string][]string{
	packShadowIntentPersonal: {packShadowIntentModel, packShadowIntentPersonal},
	packShadowRerank:         {packShadowIntent, packShadowIntentModel, packPromptPush, packShadowVectorPush, packShadowVectorKNN, packShadowRerank},
}

// scoredSelection is what the delivery sends of the rules that matched the
// prompt and the arm's picks, and whether the arm had a model to score with.
// Without one it sends what intent-model delivery does. A matched core rule
// is always sent.
func scoredSelection(mode string, picks map[string][]string, kind string, matched Selection, rules []rule) (Selection, bool) {
	chosen, scored := picks[mode]
	if !scored {
		chosen = slices.Concat(picks[packShadowIntentModel], matched.RuleIDs)
	}
	kept := Selection{RuleIDs: []string{}, OmittedCount: matched.OmittedCount, Reasons: map[string]string{}}
	for _, r := range matched.rules {
		id := textField(r["id"])
		unscored := isCoreRule(r) || mode == packShadowIntentPersonal && textField(r["pack"]) != ""
		if unscored || slices.Contains(chosen, id) {
			kept.rules, kept.RuleIDs = append(kept.rules, r), append(kept.RuleIDs, id)
			kept.Reasons[id] = matched.Reasons[id]
		}
	}
	var added []rule
	for _, r := range rules {
		if id := textField(r["id"]); slices.Contains(chosen, id) && !slices.Contains(matched.RuleIDs, id) {
			added = append(added, r)
		}
	}
	if len(added)+len(kept.rules) == 0 {
		return kept, scored
	}
	reason := "request type " + kind
	if scored && mode == packShadowRerank {
		reason = "scored relevant to your prompt"
	}
	return prependedSelection(added, reason, kept), scored
}
