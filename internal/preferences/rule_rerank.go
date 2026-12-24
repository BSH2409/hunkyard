package preferences

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// packShadowRerank keeps the rules the other arms picked for a prompt
// whose learned chance of being relevant reaches rerankThreshold. It
// learns from the rule judge's verdicts: how often a rule was relevant
// given which arms offered it, how often each rule was relevant, and how
// often it was relevant to prompts of intent-model's request type.
const packShadowRerank = "rerank"

// rerankArms are the arms whose picks the re-ranker scores: live first, then
// the ones rerank delivery runs itself. Their order fixes the vote key. pull
// only picks rules that also matched for live, so it has no vote.
var rerankArms = []string{ruleJudgeLiveArm, packShadowIntent, packShadowIntentModel, packPromptPush, packShadowVectorPush, packShadowVectorKNN}

// packShadowIntentRerank is intent-model's pack rules, then the personal
// rules the re-ranker keeps. Like intent-personal it adds no candidates of
// its own, so rerankArms leaves it out.
const packShadowIntentRerank = "intent-rerank"

// rerankThreshold and rerankLimit were chosen by cross-validating over
// sessions on the judged prompts: the threshold gave the best F1.
const (
	rerankThreshold = 0.40
	rerankLimit     = 6
)

// Each rate is pulled towards the one before it by this many
// pseudo-observations: a vote pattern towards one half (one the model has
// not seen starts at the rate of every judged pick), a rule towards
// its vote pattern, a rule within a request type towards the rule.
const ratePrior = 2

type rerankModel struct {
	TrainedAt string            `json:"trained_at"`
	Prompts   int               `json:"prompts"`
	Pairs     int               `json:"pairs"`
	Votes     map[string][2]int `json:"votes"`
	Rules     map[string][2]int `json:"rules"`
	Kinds     map[string][2]int `json:"kinds"`
}

func rerankKindKey(id, kind string) string { return id + " " + kind }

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

// overallRate is the share of all judged picks that were relevant, or
// unjudged when there are none.
func (m *rerankModel) overallRate(unjudged float64) float64 {
	relevant, judged := 0, 0
	for _, counts := range m.Votes {
		relevant, judged = relevant+counts[0], judged+counts[1]
	}
	if judged == 0 {
		return unjudged
	}
	return float64(relevant) / float64(judged)
}

func shrunkRate(counts [2]int, prior float64) float64 {
	return (float64(counts[0]) + prior*ratePrior) / (float64(counts[1]) + ratePrior)
}

// rates estimates the chance that a rule is relevant from ever narrower
// evidence: its votes, then the rule itself, then the rule within the
// request type.
func (m *rerankModel) rates(picks map[string][]string, id, kind string) (byVotes, byRule, byKind float64) {
	votes, seen := m.Votes[rerankVotes(picks, id)]
	prior := 0.5
	if !seen {
		prior = m.overallRate(prior)
	}
	byVotes = shrunkRate(votes, prior)
	byRule = shrunkRate(m.Rules[id], byVotes)
	byKind = byRule
	if kind != "" {
		byKind = shrunkRate(m.Kinds[rerankKindKey(id, kind)], byRule)
	}
	return byVotes, byRule, byKind
}

func (m *rerankModel) score(picks map[string][]string, id, kind string) float64 {
	_, _, rate := m.rates(picks, id, kind)
	return rate
}

type scoredPick struct {
	id    string
	score float64
}

func bestPicks(scored []scoredPick, threshold float64, limit int) []string {
	kept := slices.DeleteFunc(scored, func(p scoredPick) bool { return p.score < threshold })
	slices.SortStableFunc(kept, func(a, b scoredPick) int { return cmp.Compare(b.score, a.score) })
	var ids []string
	for _, p := range kept[:min(len(kept), limit)] {
		ids = append(ids, p.id)
	}
	return ids
}

func (m *rerankModel) pick(picks map[string][]string, kind string) []string {
	var scored []scoredPick
	for _, id := range rerankCandidates(picks) {
		scored = append(scored, scoredPick{id, m.score(picks, id, kind)})
	}
	return bestPicks(scored, rerankThreshold, rerankLimit)
}

// judgedPicks lists the voted rules of a prompt that a verdict covers.
// Rules restored to the context were not chosen for the prompt.
func judgedPicks(prompt loggedPrompt, judgement ruleJudgement) []string {
	return slices.DeleteFunc(rerankCandidates(prompt.Picks), func(id string) bool {
		return !slices.Contains(judgement.Judged, id) || slices.Contains(prompt.Picks[ruleJudgeRestored], id)
	})
}

func trainRerankModel(prompts []loggedPrompt, judgements map[string]ruleJudgement, now time.Time) rerankModel {
	model := rerankModel{TrainedAt: now.UTC().Format(time.RFC3339), Votes: map[string][2]int{}, Rules: map[string][2]int{}, Kinds: map[string][2]int{}}
	for _, prompt := range prompts {
		judgement, ok := judgements[prompt.ID]
		if !ok {
			continue
		}
		model.Prompts++
		for _, id := range judgedPicks(prompt, judgement) {
			relevant := 0
			if slices.Contains(judgement.Relevant, id) {
				relevant = 1
			}
			count := func(counts map[string][2]int, key string) {
				counts[key] = [2]int{counts[key][0] + relevant, counts[key][1] + 1}
			}
			count(model.Votes, rerankVotes(prompt.Picks, id))
			count(model.Rules, id)
			if prompt.Kind != "" {
				count(model.Kinds, rerankKindKey(id, prompt.Kind))
			}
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

func (s *Store) intentProjectKeys() []string {
	var keys []string
	entries, _ := os.ReadDir(s.dataPath("intent-model", "projects"))
	for _, entry := range entries {
		if entry.IsDir() {
			keys = append(keys, entry.Name())
		}
	}
	return keys
}

// judgedPrompts reads every project's logged prompts, with the request type
// intent-model gives one logged without it, and the verdicts on them.
func (g *intentModelGrowth) judgedPrompts() ([]loggedPrompt, map[string]ruleJudgement) {
	s := g.store
	var prompts []loggedPrompt
	judgements := map[string]ruleJudgement{}
	for _, key := range s.intentProjectKeys() {
		project, _ := s.loadIntentProjectLayer(key)
		for _, prompt := range readJSONLines[loggedPrompt](s.intentProjectPath(key, "prompts.jsonl")) {
			if prompt.Kind == "" {
				prompt.Kind, _ = predictRequestType(loadGlobalIntentLayer(), project, prompt.Prompt, prompt.Reply)
			}
			prompts = append(prompts, prompt)
		}
		for _, j := range readJSONLines[ruleJudgement](s.intentProjectPath(key, "rule_labels.jsonl")) {
			judgements[j.ID] = j
		}
	}
	return prompts, judgements
}

// saveModel writes a trained model under intent-model, or removes the last
// one when there was nothing to train on. A model it cannot save fails the
// run.
func (g *intentModelGrowth) saveModel(name string, model any, trained bool) {
	path := g.store.dataPath("intent-model", name)
	var err error
	if !trained {
		if err = os.Remove(path); errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	} else {
		var encoded []byte
		if encoded, err = json.Marshal(model); err == nil {
			err = atomicReplace(path, append(encoded, '\n'))
		}
	}
	if err != nil {
		g.fail("store_error")
	}
}

// trainScorers trains the models that choose among the arms' picks.
func (g *intentModelGrowth) trainScorers() {
	prompts, judgements := g.judgedPrompts()
	rates := trainRerankModel(prompts, judgements, g.now)
	g.run.Counts.RerankPairs = rates.Pairs
	g.saveModel("rerank.json", rates, rates.Pairs > 0)
	personal := map[string]bool{}
	for id, r := range g.ruleByID() {
		personal[id] = textField(r["pack"]) == ""
	}
	g.savePastPrompts(trainPastPrompts(prompts, judgements, personal, g.now))
	edits := g.trainEditRates()
	g.saveModel("edit_rates.json", edits, len(edits) > 0)
}

func (m *rerankModel) pickPersonal(picks map[string][]string, kind string, rules []rule) []string {
	picked := m.pick(picks, kind)
	var personal []string
	for _, r := range rules {
		if id := textField(r["id"]); textField(r["pack"]) == "" && slices.Contains(picked, id) {
			personal = append(personal, id)
		}
	}
	return personal
}

// recordScoredShadow times an arm that scores the others' picks from when
// its model began loading.
func (s *Store) recordScoredShadow(arm string, chosen []string, pairs int, loadStarted time.Time, turnID, kind string, state sessionState, options selectionOptions, rules []rule, live Selection, picks map[string][]string) []string {
	byID := map[string]rule{}
	for _, r := range rules {
		byID[textField(r["id"])] = r
	}
	var picked []rule
	for _, id := range chosen {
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
		"live_mode": options.packMode, "shadow_mode": arm, "control": false,
		"turn": state.Turn, "context_epoch": state.Epoch, "selection_evaluated": true,
		"candidates": len(rerankCandidates(picks)), "model_pairs": pairs, "request_type": kind,
		"duration_ms":      telemetry.Since(loadStarted),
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
