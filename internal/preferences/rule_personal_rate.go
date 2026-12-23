package preferences

// packShadowPersonalRate keeps the personal rules live sent whose rate of
// being judged relevant reaches personalRateThreshold, read from the
// re-ranker's verdict counts. A rule with no verdicts starts at the rate
// of every personal rule.
const packShadowPersonalRate = "personal-rate"

// packShadowIntentPersonal is what a release of both arms would send:
// intent-model's pack rules, then personal-rate's personal rules. It adds
// no candidates of its own, so the re-ranker leaves it out of its votes.
const packShadowIntentPersonal = "intent-personal"

// personalRateThreshold gave the best F1 for personal rules over the first
// four days of judged prompts, scoring each day on the days before it. A
// rule's rate within the request type did no better.
const personalRateThreshold = 0.10

// personalRatePicks is nil when no personal rule has been judged yet.
func (m *rerankModel) personalRatePicks(live []string, rules []rule) []string {
	personal := map[string]bool{}
	for _, r := range rules {
		if textField(r["pack"]) == "" {
			personal[textField(r["id"])] = true
		}
	}
	var all [2]int
	for id, counts := range m.Rules {
		if personal[id] {
			all = [2]int{all[0] + counts[0], all[1] + counts[1]}
		}
	}
	if all[1] == 0 {
		return nil
	}
	kept := []string{}
	prior := float64(all[0]) / float64(all[1])
	for _, id := range live {
		counts := m.Rules[id]
		if personal[id] && (float64(counts[0])+rerankRulePrior*prior)/(float64(counts[1])+rerankRulePrior) >= personalRateThreshold {
			kept = append(kept, id)
		}
	}
	return kept
}
