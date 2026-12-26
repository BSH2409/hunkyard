package preferences

import (
	"cmp"
	"encoding/json"
	"math"
	"os"
	"time"
)

// Pack rules compete for a few places on each edit. A rule's score is the
// chance, learned from graded edits, that it matters for a kind of file.
// It starts from the author's order and moves with the evidence.

const (
	// scorePriorWeight is how many graded edits the author's order is
	// worth: evidence outweighs it after about that many.
	scorePriorWeight = 4.0
	// scoreFirst and scoreLast are the starting scores of a pack file's
	// first and last rule.
	scoreFirst, scoreLast = 0.8, 0.5
	// scoreOptimism favours rules with little evidence, so an untried rule
	// gets its turn before the ranking settles.
	scoreOptimism = 0.2
	// scoreFilePool is the most graded edits an untried rule borrows from
	// the other rules of its pack file, so a file that seldom applies to a
	// kind of code holds its untried rules back.
	scoreFilePool = 3.0
	// scoreHalfLife is how long evidence takes to count half.
	scoreHalfLife = 60 * 24 * time.Hour
	// anyBucket holds evidence that is not tied to one kind of file.
	anyBucket = "*"
)

// Outcomes of grading one delivered rule against one edit.
const (
	outcomeNeeded        = "needed"         // the edit broke the rule before it was delivered
	outcomeUnprompted    = "unprompted"     // the edit followed the rule before it was delivered
	outcomeNotApplicable = "not_applicable" // the edit had nothing the rule covers
	outcomeIgnored       = "ignored"        // the edit broke a rule the context already held
	outcomeFollowed      = "followed"       // the edit followed a rule the context already held
)

// ruleScore is the evidence for one rule in one bucket.
type ruleScore struct {
	Useful    float64 `json:"useful"`
	NotUseful float64 `json:"not_useful"`
	Ignored   float64 `json:"ignored,omitempty"`
	Followed  float64 `json:"followed,omitempty"`
	// LastIgnoredAt is empty in a score written before it was recorded, until
	// the next outcome.
	LastIgnoredAt string `json:"last_ignored_at,omitempty"`
	UpdatedAt     string `json:"updated_at"`
}

// ignoredAt is when the rule was last ignored, or "" when it never was.
func (score ruleScore) ignoredAt() string {
	if score.Ignored == 0 {
		return ""
	}
	return cmp.Or(score.LastIgnoredAt, score.UpdatedAt)
}

// ruleScores is the evidence per rule ID and bucket (a language, or
// anyBucket).
type ruleScores map[string]map[string]ruleScore

func (s *Store) loadRuleScores() ruleScores {
	scores := ruleScores{}
	if data, err := os.ReadFile(s.dataPath("rule-scores.json")); err == nil {
		_ = json.Unmarshal(data, &scores)
	}
	return scores
}

func (s *Store) saveRuleScores(scores ruleScores) error {
	data, err := json.MarshalIndent(scores, "", "  ")
	if err != nil {
		return err
	}
	if err := ensureDirectory(s.dataPath()); err != nil {
		return err
	}
	return atomicReplace(s.dataPath("rule-scores.json"), append(data, '\n'))
}

// faded is the score's counts as they weigh now.
func (score ruleScore) faded(now time.Time) (useful, notUseful float64) {
	fade := 1.0
	if at, err := time.Parse(time.RFC3339, score.UpdatedAt); err == nil && now.After(at) {
		fade = math.Pow(0.5, float64(now.Sub(at))/float64(scoreHalfLife))
	}
	return score.Useful * fade, score.NotUseful * fade
}

// evidence is the rule's counts for a bucket plus the untied ones.
func (scores ruleScores) evidence(id, bucket string, now time.Time) (useful, notUseful float64) {
	useful, notUseful = scores[id][anyBucket].faded(now)
	if bucket != anyBucket {
		u, n := scores[id][bucket].faded(now)
		useful, notUseful = useful+u, notUseful+n
	}
	return useful, notUseful
}

// rank is the rule's score for ordering: its expected usefulness, starting
// from its place in the author's order and from how the other rules of its
// file have fared, plus a bonus for uncertainty.
func (scores ruleScores) rank(id, bucket string, placement packPlacement, now time.Time) float64 {
	start := scoreFirst
	if last := len(placement.file.Rules) - 1; last > 0 {
		start -= (scoreFirst - scoreLast) * float64(placement.position) / float64(last)
	}
	useful, notUseful := scores.evidence(id, bucket, now)
	alpha, beta := scorePriorWeight*start+useful, scorePriorWeight*(1-start)+notUseful
	var fileUseful, fileNotUseful float64
	for _, sibling := range placement.file.Rules {
		if sibling != id {
			u, n := scores.evidence(sibling, bucket, now)
			fileUseful, fileNotUseful = fileUseful+u, fileNotUseful+n
		}
	}
	if graded := fileUseful + fileNotUseful; graded > 0 {
		// The more a rule has been graded itself, the less it borrows.
		borrowed := min(graded, scoreFilePool) * scoreFilePool / (scoreFilePool + useful + notUseful)
		alpha, beta = alpha+borrowed*fileUseful/graded, beta+borrowed*fileNotUseful/graded
	}
	mean := alpha / (alpha + beta)
	return mean + scoreOptimism*math.Sqrt(mean*(1-mean)/(alpha+beta+1))
}

// record adds graded outcomes for rules in a bucket.
func (scores ruleScores) record(bucket string, outcomes map[string]string, now time.Time) {
	for id, outcome := range outcomes {
		score := scores[id][bucket]
		score.Useful, score.NotUseful = score.faded(now)
		score.LastIgnoredAt = score.ignoredAt()
		score.UpdatedAt = now.UTC().Format(time.RFC3339)
		switch outcome {
		case outcomeNeeded:
			score.Useful++
		case outcomeUnprompted:
			score.NotUseful += 0.5
		case outcomeNotApplicable:
			score.NotUseful++
		case outcomeIgnored:
			score.Useful++
			score.Ignored++
			score.LastIgnoredAt = score.UpdatedAt
		case outcomeFollowed:
			score.Useful += 0.5
			score.Followed++
		default:
			continue
		}
		if scores[id] == nil {
			scores[id] = map[string]ruleScore{}
		}
		scores[id][bucket] = score
	}
}

// recordRuleOutcomes stores graded outcomes for a bucket.
func (s *Store) recordRuleOutcomes(bucket string, outcomes map[string]string) error {
	if len(outcomes) == 0 {
		return nil
	}
	return s.withScoresLock(func() error {
		scores := s.loadRuleScores()
		scores.record(cmp.Or(bucket, anyBucket), outcomes, s.config.Clock())
		return s.saveRuleScores(scores)
	})
}

// activityOutcomes are the outcomes existing signals stand for: a
// correction or a confirmed review finding means a rule in force was
// broken, and a dismissed finding means it did not apply.
var activityOutcomes = map[string]string{
	activityViolated:      outcomeIgnored,
	activityRuleConfirmed: outcomeIgnored,
	activityRuleDismissed: outcomeNotApplicable,
}
