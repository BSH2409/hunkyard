package preferences

import (
	"cmp"
	"slices"
	"sort"
	"strings"

	"github.com/BSH2409/hunkyard/internal/vectors"
)

const (
	// Tuned offline on judged prompts.
	nearestRulesThreshold = 0.45
	nearestRulesLimit     = 3
	vectorNeighbours      = 10
	vectorMinExamples     = 20
)

func ruleVectorText(r rule) string {
	return personaBullet(r) + strings.Join(stringValues(r["surfaces"]), " ")
}

// The cache keeps the vectors of rules outside the call: the rules in scope
// differ between repositories.
func (s *Store) ruleVectors(rules []rule) map[string][]float32 {
	path := s.dataPath("vectors", "rules.bin")
	var entries []vectorEntry
	if data, err := regularFile(path); err == nil {
		entries, _ = decodeVectorFile(data)
	}
	index := make(map[string]int, len(entries))
	for i, e := range entries {
		index[e.key] = i
	}
	out := make(map[string][]float32, len(rules))
	changed := false
	for _, r := range rules {
		id := textField(r["id"])
		text := ruleVectorText(r)
		tag := digest(text)[:16]
		if i, ok := index[id]; ok && entries[i].tag == tag && len(entries[i].vector) == vectors.Dimensions() {
			out[id] = entries[i].vector
			continue
		}
		e := vectorEntry{key: id, tag: tag, vector: vectors.Encode(text)}
		if i, ok := index[id]; ok {
			entries[i] = e
		} else {
			index[id] = len(entries)
			entries = append(entries, e)
		}
		out[id] = e.vector
		changed = true
	}
	if changed && ensureDirectory(s.dataPath("vectors")) == nil {
		_ = atomicReplace(path, encodeVectorFile(entries, vectors.Dimensions()))
	}
	return out
}

type scoredRule struct {
	rule
	cosine float64
}

func rankByVector(rules []rule, ruleVecs map[string][]float32, query []float32) []scoredRule {
	scored := make([]scoredRule, 0, len(rules))
	for _, r := range rules {
		scored = append(scored, scoredRule{rule: r, cosine: vectors.Cosine(ruleVecs[textField(r["id"])], query)})
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].cosine != scored[j].cosine {
			return scored[i].cosine > scored[j].cosine
		}
		return textField(scored[i].rule["id"]) < textField(scored[j].rule["id"])
	})
	return scored
}

// Core rules are left out: they already load at session start.
func nearestRuleCandidates(rules []rule, placed map[string]packPlacement, repo string, languages []string) []rule {
	var pool []rule
	for _, r := range rules {
		if !inScope(r, repo) || r["status"] != "active" && r["status"] != "core" || isCoreRule(r) || !matchesLanguage(r, languages) {
			continue
		}
		if placed[textField(r["id"])].file.Tier == packTierEdit {
			continue
		}
		pool = append(pool, r)
	}
	return pool
}

func nearestPromptsType(examples []vectorEntry, query []float32) (kind string) {
	if len(examples) < vectorMinExamples {
		return ""
	}
	type near struct {
		tag    string
		cosine float64
	}
	nearest := make([]near, 0, len(examples))
	for _, e := range examples {
		nearest = append(nearest, near{e.tag, vectors.Cosine(e.vector, query)})
	}
	sort.SliceStable(nearest, func(i, j int) bool { return nearest[i].cosine > nearest[j].cosine })
	votes := map[string]float64{}
	for _, n := range nearest[:min(vectorNeighbours, len(nearest))] {
		votes[n.tag] += max(n.cosine, 0)
	}
	for tag, weight := range votes {
		if weight > votes[kind] || weight == votes[kind] && tag < kind {
			kind = tag
		}
	}
	if votes[kind] == 0 {
		return ""
	}
	return kind
}

func (s *Store) labelledPromptVectors(key string) []vectorEntry {
	if data, err := regularFile(s.learningProjectPath(key, "neighbours.bin")); err == nil {
		if entries, err := decodeVectorFile(data); err == nil {
			return entries
		}
	}
	prompts := readJSONLines[loggedPrompt](s.learningProjectPath(key, "prompts.jsonl"))
	labels := readJSONLines[promptLabel](s.learningProjectPath(key, "labels.jsonl"))
	if len(labels) == 0 {
		return nil
	}
	return s.rebuildLabelledPromptVectors(key, prompts, labels)
}

func (s *Store) rebuildLabelledPromptVectors(key string, prompts []loggedPrompt, labels []promptLabel) []vectorEntry {
	kinds := map[string]string{}
	for _, label := range labels {
		kinds[label.ID] = label.Kind
	}
	var entries []vectorEntry
	for _, prompt := range prompts {
		if kind, ok := kinds[prompt.ID]; ok {
			entries = append(entries, vectorEntry{key: prompt.ID, tag: kind, vector: vectors.Encode(prompt.Prompt)})
		}
	}
	if ensureDirectory(s.learningProjectPath(key)) == nil {
		_ = atomicReplace(s.learningProjectPath(key, "neighbours.bin"), encodeVectorFile(entries, vectors.Dimensions()))
	}
	return entries
}

func (s *Store) nearestRules(request promptRequest, options selectionOptions, query []float32) []rule {
	languages := append(slices.Clone(options.repoLanguages), routedSurfaces(request.authored)...)
	pool := nearestRuleCandidates(request.rules, options.placed, request.repo, languages)
	var picked []rule
	for _, c := range rankByVector(pool, s.ruleVectors(pool), query) {
		if len(picked) == nearestRulesLimit || c.cosine < nearestRulesThreshold {
			break
		}
		if options.held == nil || !options.held(c.rule) {
			picked = append(picked, c.rule)
		}
	}
	for len(picked) > 0 && estimatedTokens(selectionText(picked)) > cmp.Or(options.budget, rankedPromptBudgetTokens) {
		picked = picked[:len(picked)-1]
	}
	return picked
}
