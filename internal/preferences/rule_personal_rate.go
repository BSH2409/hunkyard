package preferences

// packShadowPersonalRate keeps the personal rules live sent whose rate of
// being judged relevant, within the prompt's request type, reaches
// personalRateThreshold. It reads the re-ranker's verdict counts. A rule
// with no verdicts starts at the rate of every personal rule.
const packShadowPersonalRate = "personal-rate"

// personalRateThreshold gave the best F1 for personal rules over the first
// four days of judged prompts, scoring each day on the days before it.
const personalRateThreshold = 0.10

func (m *rerankModel) personalRatePicks(live []string, rules []rule, kind string) []string {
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
		return []string{}
	}
	shrunk := func(counts [2]int, prior, weight float64) float64 {
		return (float64(counts[0]) + weight*prior) / (float64(counts[1]) + weight)
	}
	kept := []string{}
	for _, id := range live {
		if !personal[id] {
			continue
		}
		rate := shrunk(m.Rules[id], float64(all[0])/float64(all[1]), rerankRulePrior)
		if kind != "" {
			rate = shrunk(m.Kinds[rerankKindKey(id, kind)], rate, rerankKindPrior)
		}
		if rate >= personalRateThreshold {
			kept = append(kept, id)
		}
	}
	return kept
}
