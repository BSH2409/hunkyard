package preferences

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
)

// Each rate is pulled towards the one before it by this many
// pseudo-observations: a vote pattern towards one half (one the model has
// not seen starts at the rate of every judged offer), a rule towards
// its vote pattern, a rule within a request type towards the rule.
const ratePrior = 2

// relevanceRates counts, from the judge's verdicts, how often a rule was
// relevant given which sources offered it, how often each rule was, and how
// often it was to prompts of one request type.
type relevanceRates struct {
	TrainedAt string            `json:"trained_at"`
	Prompts   int               `json:"prompts"`
	Pairs     int               `json:"pairs"`
	Votes     map[string][2]int `json:"votes"`
	Rules     map[string][2]int `json:"rules"`
	Kinds     map[string][2]int `json:"kinds"`
}

func ruleRequestTypeKey(id, kind string) string { return id + " " + kind }

func voteKey(offered map[string][]string, id string) string {
	var sources []string
	for _, source := range ruleSources {
		if slices.Contains(offered[source], id) {
			sources = append(sources, source)
		}
	}
	return strings.Join(sources, "+")
}

func offeredRules(offered map[string][]string) []string {
	var ids []string
	for _, source := range ruleSources {
		ids = append(ids, offered[source]...)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// offeredOrRestored has the rules restored to the context too.
func offeredOrRestored(offered map[string][]string) []string {
	ids := slices.Concat(slices.Collect(maps.Values(offered))...)
	slices.Sort(ids)
	return slices.Compact(ids)
}

// overallRate is the share of all judged offers that were relevant, or
// unjudged when there are none.
func (r *relevanceRates) overallRate(unjudged float64) float64 {
	relevant, judged := 0, 0
	for _, counts := range r.Votes {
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
func (r *relevanceRates) rates(offered map[string][]string, id, kind string) (byVotes, byRule, byKind float64) {
	votes, seen := r.Votes[voteKey(offered, id)]
	prior := 0.5
	if !seen {
		prior = r.overallRate(prior)
	}
	byVotes = shrunkRate(votes, prior)
	byRule = shrunkRate(r.Rules[id], byVotes)
	byKind = byRule
	if kind != "" {
		byKind = shrunkRate(r.Kinds[ruleRequestTypeKey(id, kind)], byRule)
	}
	return byVotes, byRule, byKind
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

// judgedOffers lists the rules offered for a prompt that a verdict covers.
// Rules restored to the context were not chosen for the prompt.
func judgedOffers(prompt loggedPrompt, judgement promptVerdict) []string {
	return slices.DeleteFunc(offeredRules(prompt.Offered), func(id string) bool {
		return !slices.Contains(judgement.Judged, id) || slices.Contains(prompt.Offered[restoredRules], id)
	})
}

func countRelevance(prompts []loggedPrompt, judgements map[string]promptVerdict, now time.Time) relevanceRates {
	rates := relevanceRates{TrainedAt: now.UTC().Format(time.RFC3339), Votes: map[string][2]int{}, Rules: map[string][2]int{}, Kinds: map[string][2]int{}}
	for _, prompt := range prompts {
		judgement, ok := judgements[prompt.ID]
		if !ok {
			continue
		}
		rates.Prompts++
		for _, id := range judgedOffers(prompt, judgement) {
			relevant := 0
			if slices.Contains(judgement.Relevant, id) {
				relevant = 1
			}
			count := func(counts map[string][2]int, key string) {
				counts[key] = [2]int{counts[key][0] + relevant, counts[key][1] + 1}
			}
			count(rates.Votes, voteKey(prompt.Offered, id))
			count(rates.Rules, id)
			if prompt.Kind != "" {
				count(rates.Kinds, ruleRequestTypeKey(id, prompt.Kind))
			}
			rates.Pairs++
		}
	}
	return rates
}

func (s *Store) loadRelevanceRates() *relevanceRates {
	rates := loadJSON[relevanceRates](s.dataPath(learningDir, "relevance.json"))
	if rates.Pairs == 0 {
		return nil
	}
	return &rates
}

// judgedPrompts reads every project's logged prompts and the verdicts on them.
func (s *Store) judgedPrompts() ([]loggedPrompt, map[string]promptVerdict) {
	var prompts []loggedPrompt
	judgements := map[string]promptVerdict{}
	for _, key := range s.learningProjectKeys() {
		prompts = append(prompts, readJSONLines[loggedPrompt](s.learningProjectPath(key, promptsFile))...)
		for _, j := range readJSONLines[promptVerdict](s.learningProjectPath(key, verdictsFile)) {
			judgements[j.ID] = j
		}
	}
	return prompts, judgements
}
