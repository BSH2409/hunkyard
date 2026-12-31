package preferences

import (
	"encoding/json"
	"hash/crc32"
	"maps"
	"math"
	"os"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/vectors"
)

// On the prompts judged before 2026-12-23, scoring each day on the days
// before it, a lower threshold gained about 0.02 F1 and lost precision, and
// a lower limit lost F1.
const (
	learnedThreshold  = 0.40
	learnedLimit      = 8
	learnedNearest    = 3
	learnedMinPrompts = 60
)

// Weights are fitted on rates and similarities taken from the other folds'
// sessions, as they are for a prompt the model has not seen.
const (
	learnedFolds = 4
	learnedRidge = 20
	learnedSteps = 12
)

// learnedModel scores the rules the sources offer for a prompt by how much it
// reads like earlier prompts the rule was judged relevant to, and like those
// it was judged irrelevant to, beside the rule's relevance rates.
type learnedModel struct {
	TrainedAt string    `json:"trained_at"`
	Pairs     int       `json:"pairs"`
	Weights   []float64 `json:"weights"`
	Intercept float64   `json:"intercept"`
	// VectorsChecksum ties the model to the vectors file written with it.
	VectorsChecksum uint32 `json:"vectors_checksum"`
	judgedEvidence
}

type judgedEvidence struct {
	Rates    relevanceRates          `json:"rates"`
	Verdicts map[string]ruleVerdicts `json:"verdicts"` // by rule
	vectors  map[string][]float32    // by prompt
}

// ruleVerdicts holds the prompts a rule was judged on.
type ruleVerdicts struct {
	Relevant   []string `json:"relevant,omitempty"`
	Irrelevant []string `json:"irrelevant,omitempty"`
}

func gatherEvidence(prompts []loggedPrompt, judgements map[string]promptVerdict, encoded map[string][]float32, now time.Time) judgedEvidence {
	evidence := judgedEvidence{Rates: countRelevance(prompts, judgements, now), Verdicts: map[string]ruleVerdicts{}, vectors: encoded}
	for _, prompt := range prompts {
		judgement := judgements[prompt.ID]
		for _, id := range judgedOffers(prompt, judgement) {
			verdicts := evidence.Verdicts[id]
			if slices.Contains(judgement.Relevant, id) {
				verdicts.Relevant = append(verdicts.Relevant, prompt.ID)
			} else {
				verdicts.Irrelevant = append(verdicts.Irrelevant, prompt.ID)
			}
			evidence.Verdicts[id] = verdicts
		}
	}
	return evidence
}

// nearness is the mean similarity of the closest of the prompts.
func (e *judgedEvidence) nearness(query []float32, prompts []string) float64 {
	var cosines []float64
	for _, id := range prompts {
		if vector, ok := e.vectors[id]; ok {
			cosines = append(cosines, vectors.Cosine(vector, query))
		}
	}
	if len(cosines) == 0 {
		return 0
	}
	slices.Sort(cosines)
	nearest := cosines[max(0, len(cosines)-learnedNearest):]
	sum := 0.0
	for _, cosine := range nearest {
		sum += cosine
	}
	return sum / float64(len(nearest))
}

func (e *judgedEvidence) features(offered map[string][]string, id, kind string, personal bool, query []float32) []float64 {
	byVotes, byRule, byKind := e.Rates.rates(offered, id, kind)
	verdicts := e.Verdicts[id]
	features := []float64{
		logOdds(byVotes), logOdds(byRule), logOdds(byKind),
		math.Log1p(float64(e.Rates.Rules[id][1])),
		math.Log1p(float64(len(offeredRules(offered)))),
		e.nearness(query, verdicts.Relevant), e.nearness(query, verdicts.Irrelevant),
		indicator(personal),
	}
	for _, source := range ruleSources {
		features = append(features, indicator(slices.Contains(offered[source], id)))
	}
	return features
}

func logOdds(rate float64) float64 {
	rate = min(max(rate, 1e-4), 1-1e-4)
	return math.Log(rate / (1 - rate))
}

func indicator(set bool) float64 {
	if set {
		return 1
	}
	return 0
}

func chanceOf(logOdds float64) float64 { return 1 / (1 + math.Exp(-logOdds)) }

// pick reports whether it could score the prompt: one the log leaves out has
// no text to compare.
func (m *learnedModel) pick(offered map[string][]string, kind, prompt string, rules []rule, held []string) (chosen []string, scorable bool) {
	excerpt := loggedExcerpt(prompt)
	query := vectors.Encode(excerpt)
	if excerpt == "" || query == nil {
		return nil, false
	}
	personal := map[string]bool{}
	for _, r := range rules {
		personal[textField(r["id"])] = textField(r["pack"]) == ""
	}
	var scored []scoredPick
	for _, id := range offeredRules(offered) {
		if slices.Contains(held, id) {
			continue
		}
		sum := m.Intercept
		for i, x := range m.features(offered, id, kind, personal[id], query) {
			sum += m.Weights[i] * x
		}
		scored = append(scored, scoredPick{id, chanceOf(sum)})
	}
	return bestPicks(scored, learnedThreshold, learnedLimit), true
}

// trainLearnedModel returns nil until there are enough judged prompts.
// personal holds the current rules; one retired since is left out.
func trainLearnedModel(prompts []loggedPrompt, judgements map[string]promptVerdict, personal map[string]bool, now time.Time) *learnedModel {
	prompts = slices.DeleteFunc(slices.Clone(prompts), func(prompt loggedPrompt) bool {
		_, judged := judgements[prompt.ID]
		return !judged
	})
	if len(prompts) < learnedMinPrompts {
		return nil
	}
	encoded := map[string][]float32{}
	folds := make([][]loggedPrompt, learnedFolds)
	for _, prompt := range prompts {
		vector := vectors.Encode(prompt.Prompt)
		if vector == nil {
			return nil
		}
		encoded[prompt.ID] = vector
		fold := crc32.ChecksumIEEE([]byte(prompt.Session)) % learnedFolds
		folds[fold] = append(folds[fold], prompt)
	}
	var examples [][]float64
	var relevant []bool
	for held := range folds {
		others := slices.Concat(slices.Delete(slices.Clone(folds), held, held+1)...)
		evidence := gatherEvidence(others, judgements, encoded, now)
		for _, prompt := range folds[held] {
			judgement := judgements[prompt.ID]
			for _, id := range judgedOffers(prompt, judgement) {
				if own, current := personal[id]; current {
					examples = append(examples, evidence.features(prompt.Offered, id, prompt.Kind, own, encoded[prompt.ID]))
					relevant = append(relevant, slices.Contains(judgement.Relevant, id))
				}
			}
		}
	}
	if !slices.Contains(relevant, true) || !slices.Contains(relevant, false) {
		return nil
	}
	weights, intercept := fitLogistic(examples, relevant, learnedRidge, learnedSteps)
	return &learnedModel{
		TrainedAt: now.UTC().Format(time.RFC3339), Pairs: len(examples), Weights: weights, Intercept: intercept,
		judgedEvidence: gatherEvidence(prompts, judgements, encoded, now),
	}
}

// meansAndScales returns each feature's mean and standard deviation, or 1 for a
// feature that never varies.
func meansAndScales(examples [][]float64) (means, scales []float64) {
	width, count := len(examples[0]), float64(len(examples))
	means, scales = make([]float64, width), make([]float64, width)
	for _, x := range examples {
		for i, value := range x {
			means[i] += value / count
		}
	}
	for _, x := range examples {
		for i, value := range x {
			scales[i] += (value - means[i]) * (value - means[i]) / count
		}
	}
	for i := range scales {
		if scales[i] = math.Sqrt(scales[i]); scales[i] < 1e-9 {
			scales[i] = 1
		}
	}
	return means, scales
}

// fitLogistic fits ridge logistic regression by Newton's method. The ridge
// applies to standardized features and leaves the intercept free.
func fitLogistic(examples [][]float64, positive []bool, ridge float64, steps int) (weights []float64, intercept float64) {
	means, scales := meansAndScales(examples)
	width := len(means)
	fitted := make([]float64, width+1)
	row := make([]float64, width+1)
	row[width] = 1
	for range steps {
		system := make([][]float64, width+1)
		for i := range system {
			system[i] = make([]float64, width+2)
			if i < width {
				system[i][i], system[i][width+1] = ridge, -ridge*fitted[i]
			}
		}
		for n, x := range examples {
			sum := fitted[width]
			for i, value := range x {
				row[i] = (value - means[i]) / scales[i]
				sum += fitted[i] * row[i]
			}
			chance := chanceOf(sum)
			curvature, residual := max(chance*(1-chance), 1e-9), indicator(positive[n])-chance
			for i := range row {
				for j := range row {
					system[i][j] += curvature * row[i] * row[j]
				}
				system[i][width+1] += residual * row[i]
			}
		}
		for i, change := range solveLinear(system) {
			fitted[i] += change
		}
	}
	weights, intercept = make([]float64, width), fitted[width]
	for i := range weights {
		weights[i] = fitted[i] / scales[i]
		intercept -= weights[i] * means[i]
	}
	return weights, intercept
}

// solveLinear solves the system whose rows end in their right-hand side,
// by elimination without pivoting: the matrix must be positive definite.
func solveLinear(system [][]float64) []float64 {
	size := len(system)
	for i := range size {
		for j := range size {
			if j == i {
				continue
			}
			factor := system[j][i] / system[i][i]
			for k := i; k <= size; k++ {
				system[j][k] -= factor * system[i][k]
			}
		}
	}
	solution := make([]float64, size)
	for i := range solution {
		solution[i] = system[i][size] / system[i][i]
	}
	return solution
}

func (pass *learningPass) saveLearnedModel(model *learnedModel) {
	path := pass.store.dataPath("rule-learning", "learned.bin")
	if model != nil {
		var entries []vectorEntry
		for _, id := range slices.Sorted(maps.Keys(model.vectors)) {
			entries = append(entries, vectorEntry{key: id, vector: model.vectors[id]})
		}
		encoded := encodeVectorFile(entries, vectors.Dimensions())
		model.VectorsChecksum = crc32.ChecksumIEEE(encoded)
		if err := atomicReplace(path, encoded); err != nil {
			pass.fail("store_error")
			return
		}
	} else {
		_ = os.Remove(path)
	}
	pass.saveModel("learned.json", model, model != nil)
}

func (s *Store) loadLearnedModel() *learnedModel {
	data, err := regularFile(s.dataPath("rule-learning", "learned.json"))
	if err != nil {
		return nil
	}
	var model learnedModel
	if json.Unmarshal(data, &model) != nil || len(model.Weights) != learnedFeatureCount() {
		return nil
	}
	data, err = regularFile(s.dataPath("rule-learning", "learned.bin"))
	if err != nil || crc32.ChecksumIEEE(data) != model.VectorsChecksum {
		return nil
	}
	entries, err := decodeVectorFile(data)
	if err != nil {
		return nil
	}
	model.vectors = make(map[string][]float32, len(entries))
	for _, entry := range entries {
		model.vectors[entry.key] = entry.vector
	}
	return &model
}

// A model trained by a build with other features is not read.
func learnedFeatureCount() int {
	return len((&judgedEvidence{}).features(nil, "", "", false, nil))
}
