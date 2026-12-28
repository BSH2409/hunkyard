package preferences

import (
	"slices"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// What chose the rules sent with a prompt.
const (
	choiceMatched    = "matched"    // the delivery does not score
	choiceScored     = "scored"     // by the delivery's model
	choiceNoModel    = "no_model"   // the delivery scores, but has no model yet
	choiceUnscorable = "unscorable" // the model could not score this prompt
)

// promptDelivery counts what a delivery did with the rules that matched a
// prompt. HeldUnjudged are the held back rules the
// model has no verdict on.
type promptDelivery struct {
	Mode         string `json:"mode"`
	Choice       string `json:"choice"`
	Held         int    `json:"held"`
	HeldUnjudged int    `json:"held_unjudged"`
	// InContext are the rules any arm picked that the agent then had.
	InContext []string `json:"in_context,omitempty"`
}

// recordPromptChoice records how a prompt's rules were chosen, beside how
// many rules there were to choose from.
func recordPromptChoice(delivery promptDelivery, judgedPrompts int, rules []rule) {
	if !telemetry.Enabled() {
		return
	}
	own := 0
	for _, r := range rules {
		if textField(r["pack"]) == "" {
			own++
		}
	}
	telemetry.Record("prompt_choice", map[string]any{
		"delivery": delivery.Mode, "choice": delivery.Choice, "held_back": delivery.Held, "held_back_unjudged": delivery.HeldUnjudged,
		"judged_prompts": judgedPrompts, "own_rules": own, "pack_rules": len(rules) - own,
	})
}

// coverageGroup is what the judge's verdicts are counted by.
type coverageGroup struct{ delivery, choice, layer string }

// recordRuleCoverage records how many of the rules the judge has just found
// relevant were in the agent's context when it answered. It counts rules an arm
// offered, and does not see one the agent read with pack show.
func (g *intentModelGrowth) recordRuleCoverage(prompts []loggedPrompt, judgements []ruleJudgement) {
	if !telemetry.Enabled() {
		return
	}
	type count struct{ prompts, needed, inContext int }
	counts := map[coverageGroup]count{}
	for _, judgement := range judgements {
		index := slices.IndexFunc(prompts, func(p loggedPrompt) bool { return p.ID == judgement.ID })
		if index < 0 || prompts[index].Delivery == nil {
			continue
		}
		prompt := prompts[index]
		byLayer := map[string]count{}
		for _, id := range judgement.Relevant {
			if !slices.Contains(judgedPicks(prompt, judgement), id) {
				continue
			}
			layer := "own"
			if textField(g.ruleByID()[id]["pack"]) != "" {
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
			group := coverageGroup{prompt.Delivery.Mode, prompt.Delivery.Choice, layer}
			total := counts[group]
			counts[group] = count{total.prompts + 1, total.needed + c.needed, total.inContext + c.inContext}
		}
	}
	for group, c := range counts {
		telemetry.Record("rule_coverage", map[string]any{
			"delivery": group.delivery, "choice": group.choice, "layer": group.layer,
			"prompts": c.prompts, "needed": c.needed, "in_context": c.inContext,
		})
	}
}
