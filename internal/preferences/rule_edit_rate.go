package preferences

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// packShadowEditRate drops the rules live sent with an edit that the judge
// keeps finding irrelevant to edits: those whose rate of being judged
// relevant falls below editRateThreshold.
const packShadowEditRate = "edit-rate"

// editRateThreshold gave the best F1 over the first 56 edits judged after
// the earliest day, scoring each day on the days before it.
const editRateThreshold = 0.05

// editRates counts, for each rule, the edits it was judged relevant to and
// the edits it was judged on.
type editRates map[string][2]int

func (g *intentModelGrowth) trainEditRates() editRates {
	rates := editRates{}
	for _, key := range g.store.intentProjectKeys() {
		restored, ofFileTouch := map[string][]string{}, map[string]bool{}
		for _, edit := range readJSONLines[loggedEdit](g.store.intentProjectPath(key, "edits.jsonl")) {
			restored[edit.ID] = edit.Picks[ruleJudgeRestored]
			_, ofFileTouch[edit.ID] = edit.Picks[packShadowFileTouch]
		}
		for _, judgement := range readJSONLines[ruleJudgement](g.store.intentProjectPath(key, "edit_rule_labels.jsonl")) {
			if ofFileTouch[judgement.ID] {
				continue
			}
			for _, id := range judgement.Judged {
				if slices.Contains(restored[judgement.ID], id) {
					continue
				}
				counts := rates[id]
				if slices.Contains(judgement.Relevant, id) {
					counts[0]++
				}
				counts[1]++
				rates[id] = counts
			}
		}
	}
	return rates
}

// keep leaves a rule not judged yet at the rate of every judged rule.
func (rates editRates) keep(live []string) []string {
	var all [2]int
	for _, counts := range rates {
		all = [2]int{all[0] + counts[0], all[1] + counts[1]}
	}
	prior := float64(all[0]) / float64(all[1])
	kept := []string{}
	for _, id := range live {
		if shrunkRate(rates[id], prior) >= editRateThreshold {
			kept = append(kept, id)
		}
	}
	return kept
}

func (s *Store) loadEditRates() editRates {
	data, err := regularFile(s.dataPath("intent-model", "edit_rates.json"))
	if err != nil {
		return nil
	}
	var rates editRates
	if json.Unmarshal(data, &rates) != nil {
		return nil
	}
	return rates
}

// editRateShadow returns live's picks alone until there are verdicts to
// score with, so the judge has edits to start from.
func (s *Store) editRateShadow(selected []rule) map[string][]string {
	start := time.Now()
	live := idsOf(selected)
	picks := map[string][]string{ruleJudgeLiveArm: live}
	if rates := s.loadEditRates(); len(rates) > 0 {
		picks[packShadowEditRate] = rates.keep(live)
		telemetry.Record("edit_shadow", map[string]any{
			"shadow_mode": packShadowEditRate, "live_rules": len(live), "shadow_rules": len(picks[packShadowEditRate]),
			"rules_judged": len(rates), "duration_ms": telemetry.Since(start),
		})
	}
	return picks
}
