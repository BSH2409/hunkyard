package preferences

import (
	"sort"

	"github.com/BSH2409/hunkyard/internal/vectors"
)

// Tuned offline on judged prompts.
const (
	vectorNeighbours  = 10
	vectorMinExamples = 20
)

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
	kinds := kindsByPrompt(labels)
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
