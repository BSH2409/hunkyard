package preferences

import (
	"slices"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// coverageGroup is what the judge's verdicts are counted by.
type coverageGroup struct{ choice, layer string }

// recordRuleCoverage records how many of the rules the judge has just found
// relevant were in the agent's context when it answered. It counts offered
// rules, and does not see one the agent read with pack show.
func (pass *learningPass) recordRuleCoverage(prompts []loggedPrompt, judgements []promptVerdict) {
	if !telemetry.Enabled() {
		return
	}
	type count struct{ prompts, needed, inContext int }
	counts := map[coverageGroup]count{}
	for _, judgement := range judgements {
		index := slices.IndexFunc(prompts, func(p loggedPrompt) bool { return p.ID == judgement.ID })
		if index < 0 {
			continue
		}
		prompt := prompts[index]
		byLayer := map[string]count{}
		judged := judgedOffers(prompt, judgement)
		for _, id := range judgement.Relevant {
			if !slices.Contains(judged, id) {
				continue
			}
			layer := "own"
			if importedDefault(pass.rulesByID()[id]) {
				layer = "pack"
			}
			c := byLayer[layer]
			c.needed++
			if slices.Contains(prompt.Delivery.InContext, id) {
				c.inContext++
			}
			byLayer[layer] = c
		}
		for layer, c := range byLayer {
			group := coverageGroup{prompt.Delivery.Choice, layer}
			total := counts[group]
			counts[group] = count{total.prompts + 1, total.needed + c.needed, total.inContext + c.inContext}
		}
	}
	for group, c := range counts {
		telemetry.Record("rule_coverage", map[string]any{
			"choice": group.choice, "layer": group.layer,
			"prompts": c.prompts, "needed": c.needed, "in_context": c.inContext,
		})
	}
}
