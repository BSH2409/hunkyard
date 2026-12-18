package preferences

import (
	"cmp"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// packShadowRerank keeps the rules the other arms picked for a prompt
// whose learned chance of being relevant reaches rerankThreshold. It
// learns from the rule judge's verdicts: how often each rule was relevant
// when an arm offered it, and how often a rule was relevant given which
// arms offered it.
const packShadowRerank = "rerank"

// rerankArms are the arms whose picks the re-ranker scores. Their order
// fixes the vote key.
var rerankArms = []string{ruleJudgeLiveArm, packShadowIntent, packShadowIntentModel, packPromptPush, packShadowVectorPush, packShadowVectorKNN}

// rerankThreshold and rerankLimit were chosen by cross-validating over
// sessions on the judged prompts: the threshold gave the best F1.
const (
	rerankThreshold = 0.40
	rerankLimit     = 6
)

// A rule seen fewer times is pulled towards the rate of its vote pattern
// by this many pseudo-observations, and a vote pattern towards one half.
const (
	rerankRulePrior = 2
	rerankVotePrior = 2
)

type rerankModel struct {
	TrainedAt string            `json:"trained_at"`
	Prompts   int               `json:"prompts"`
	Pairs     int               `json:"pairs"`
	Votes     map[string][2]int `json:"votes"`
	Rules     map[string][2]int `json:"rules"`
}

// rerankVotes is the vote key of id: the arms that picked it, in
// rerankArms order.
func rerankVotes(picks map[string][]string, id string) string {
	var voters []string
	for _, arm := range rerankArms {
		if slices.Contains(picks[arm], id) {
			voters = append(voters, arm)
		}
	}
	return strings.Join(voters, "+")
}

func rerankCandidates(picks map[string][]string) []string {
	var ids []string
	for _, arm := range rerankArms {
		ids = append(ids, picks[arm]...)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (m *rerankModel) score(picks map[string][]string, id string) float64 {
	votes := m.Votes[rerankVotes(picks, id)]
	voteRate := (float64(votes[0]) + 0.5*rerankVotePrior) / (float64(votes[1]) + rerankVotePrior)
	seen := m.Rules[id]
	return (float64(seen[0]) + voteRate*rerankRulePrior) / (float64(seen[1]) + rerankRulePrior)
}

// pick is the candidates scoring at least rerankThreshold, best first.
func (m *rerankModel) pick(picks map[string][]string) []string {
	type scored struct {
		id    string
		score float64
	}
	var kept []scored
	for _, id := range rerankCandidates(picks) {
		if score := m.score(picks, id); score >= rerankThreshold {
			kept = append(kept, scored{id, score})
		}
	}
	slices.SortStableFunc(kept, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
	var ids []string
	for _, k := range kept[:min(len(kept), rerankLimit)] {
		ids = append(ids, k.id)
	}
	return ids
}

// trainRerankModel counts, over every judged prompt, each candidate's
// verdict by rule and by vote pattern.
func trainRerankModel(prompts []loggedPrompt, judgements map[string]ruleJudgement, now time.Time) rerankModel {
	model := rerankModel{TrainedAt: now.UTC().Format(time.RFC3339), Votes: map[string][2]int{}, Rules: map[string][2]int{}}
	for _, prompt := range prompts {
		judgement, ok := judgements[prompt.ID]
		if !ok {
			continue
		}
		model.Prompts++
		for _, id := range rerankCandidates(prompt.Picks) {
			relevant := 0
			if slices.Contains(judgement.Relevant, id) {
				relevant = 1
			}
			votes, seen := model.Votes[rerankVotes(prompt.Picks, id)], model.Rules[id]
			model.Votes[rerankVotes(prompt.Picks, id)] = [2]int{votes[0] + relevant, votes[1] + 1}
			model.Rules[id] = [2]int{seen[0] + relevant, seen[1] + 1}
			model.Pairs++
		}
	}
	return model
}

func (s *Store) loadRerankModel() *rerankModel {
	data, err := regularFile(s.dataPath("intent-model", "rerank.json"))
	if err != nil {
		return nil
	}
	var model rerankModel
	if json.Unmarshal(data, &model) != nil || model.Pairs == 0 {
		return nil
	}
	return &model
}

// trainRerank retrains the re-ranker on every project's judged prompts.
// A model it cannot save fails the run.
func (g *intentModelGrowth) trainRerank() {
	s := g.store
	var prompts []loggedPrompt
	judgements := map[string]ruleJudgement{}
	entries, _ := os.ReadDir(s.dataPath("intent-model", "projects"))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		key := entry.Name()
		prompts = append(prompts, readJSONLines[loggedPrompt](s.intentProjectPath(key, "prompts.jsonl"))...)
		for _, j := range readJSONLines[ruleJudgement](s.intentProjectPath(key, "rule_labels.jsonl")) {
			judgements[j.ID] = j
		}
	}
	model := trainRerankModel(prompts, judgements, g.now)
	g.run.Counts.RerankPairs = model.Pairs
	if model.Pairs == 0 {
		return
	}
	encoded, err := json.Marshal(model)
	if err == nil {
		err = atomicReplace(s.dataPath("intent-model", "rerank.json"), append(encoded, '\n'))
	}
	if err != nil && g.run.Outcome == "success" {
		g.run.Outcome, g.run.ErrorClass = "failed", "store_error"
	}
}

// recordRerankShadow scores the other arms' picks for this prompt and
// records what the re-ranker would send.
func (s *Store) recordRerankShadow(turnID string, state sessionState, options selectionOptions, rules []rule, live Selection, picks map[string][]string) []string {
	start := time.Now()
	model := s.loadRerankModel()
	if model == nil {
		return nil
	}
	byID := map[string]rule{}
	for _, r := range rules {
		byID[textField(r["id"])] = r
	}
	var picked []rule
	for _, id := range model.pick(picks) {
		if r, ok := byID[id]; ok {
			picked = append(picked, r)
		}
	}
	shadow := explainedSelection(picked, 0, "", nil)
	livePack, liveRefs, _ := shadowRefs(live, options.placed)
	shadowPack, shadowPackRefs, personalRefs := shadowRefs(shadow, options.placed)
	shared := 0
	for _, id := range shadow.RuleIDs {
		if slices.Contains(live.RuleIDs, id) {
			shared++
		}
	}
	fields := map[string]any{
		"live_mode": options.packMode, "shadow_mode": packShadowRerank, "control": false,
		"turn": state.Turn, "context_epoch": state.Epoch, "selection_evaluated": true,
		"candidates": len(rerankCandidates(picks)), "model_pairs": model.Pairs,
		"duration_ms":      telemetry.Since(start),
		"live_rule_tokens": live.EstimatedTokens, "shadow_rule_tokens": shadow.EstimatedTokens,
		"live_pack_rules": livePack, "shadow_pack_rules": shadowPack,
		"live_rule_refs": liveRefs, "shadow_rule_refs": shadowPackRefs, "shadow_personal_refs": personalRefs,
		"shared_rules": shared, "added_rules": len(shadow.RuleIDs) - shared, "removed_rules": len(live.RuleIDs) - shared,
	}
	if turnID != "" {
		fields["turn_id"] = telemetry.HashSession(turnID)
	}
	telemetry.Record("pack_shadow", fields)
	return shadow.RuleIDs
}
