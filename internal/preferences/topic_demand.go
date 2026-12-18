package preferences

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
)

// A run judges this many prompts drawn at random, whatever any arm picked
// for them, so the verdicts estimate how often each topic is needed. Only
// prompts logged with the arms' picks are drawn, so each verdict can be
// set against what the arms offered.
const topicDemandSample = 5

const topicDemandInstructions = `You judge which rule topics a coding agent should have read before working on a developer's request. You get the topics, one pack per line, then each request with the end of the agent's previous reply.

A topic applies when its rules would shape or check the work the request asks for. A topic that is good advice in general does not apply. When the request is only a go-ahead to something the previous reply offered, judge the offered work. Output one JSON object per line and nothing else, naming each topic as pack/topic, an empty list when none applies:
{"id":"P001","topics":["shared-database/queries-and-indexes"]}

# Topics
`

type topicDemand struct {
	ID     string   `json:"id"`
	Topics []string `json:"topics"`
}

type topicSample struct {
	project string
	prompt  loggedPrompt
}

func (g *intentModelGrowth) sampleTopicDemand(ctx context.Context) {
	index, known := topicIndex(g.store.loadPackRegistry())
	if len(known) == 0 {
		return
	}
	labels, pool := g.topicDemandPool()
	rand.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	pool = pool[:min(len(pool), topicDemandSample, max(g.judgeLeft, 0))]
	for _, host := range intentLabelHosts {
		batch := slices.DeleteFunc(slices.Clone(pool), func(sample topicSample) bool { return sample.prompt.Host != host })
		if len(batch) == 0 {
			continue
		}
		got, class := g.judgeTopics(ctx, host, batch, index, known)
		if class != "" {
			g.judges[host], g.run.Outcome, g.run.ErrorClass = false, "failed", class
			continue
		}
		for _, sample := range batch {
			if demand, ok := got[sample.prompt.ID]; ok {
				labels[sample.project] = append(labels[sample.project], demand)
				g.run.Counts.TopicsSampled++
			}
		}
	}
	for key, demands := range labels {
		if len(demands) > 0 && writeJSONLines(g.store.intentProjectPath(key, "topic_labels.jsonl"), demands) != nil {
			g.run.Outcome, g.run.ErrorClass = "failed", "store_error"
		}
	}
}

func topicIndex(registry packRegistry) (string, map[string]bool) {
	var index strings.Builder
	known := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(registry.Packs)) {
		topics := registry.Packs[name].promptTopics()
		if len(topics) == 0 {
			continue
		}
		fmt.Fprintf(&index, "- %s: %s\n", name, strings.Join(topics, ", "))
		for _, topic := range topics {
			known[name+"/"+topic] = true
		}
	}
	return index.String(), known
}

// topicDemandPool drops each project's verdicts for pruned prompts and
// returns the verdicts kept and the prompts a judge can still sample.
func (g *intentModelGrowth) topicDemandPool() (map[string][]topicDemand, []topicSample) {
	s := g.store
	labels := map[string][]topicDemand{}
	var pool []topicSample
	entries, _ := os.ReadDir(s.dataPath("intent-model", "projects"))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		key := entry.Name()
		prompts := readJSONLines[loggedPrompt](s.intentProjectPath(key, "prompts.jsonl"))
		path := s.intentProjectPath(key, "topic_labels.jsonl")
		all := readJSONLines[topicDemand](path)
		labels[key] = slices.DeleteFunc(slices.Clone(all), func(d topicDemand) bool {
			return !slices.ContainsFunc(prompts, func(prompt loggedPrompt) bool { return prompt.ID == d.ID })
		})
		if len(labels[key]) < len(all) && writeJSONLines(path, labels[key]) != nil {
			g.run.Outcome, g.run.ErrorClass = "failed", "store_error"
		}
		for _, prompt := range prompts {
			if prompt.Picks != nil && g.judges[prompt.Host] && !slices.ContainsFunc(labels[key], func(d topicDemand) bool { return d.ID == prompt.ID }) {
				pool = append(pool, topicSample{key, prompt})
			}
		}
	}
	return labels, pool
}

func (g *intentModelGrowth) judgeTopics(ctx context.Context, host string, batch []topicSample, index string, known map[string]bool) (map[string]topicDemand, string) {
	g.judgeLeft -= len(batch)
	g.run.Counts.JudgeCalls++
	var text strings.Builder
	text.WriteString(topicDemandInstructions)
	text.WriteString(index)
	text.WriteString("\n# Requests\n")
	for i, sample := range batch {
		fmt.Fprintf(&text, "\n=== P%03d\nPrevious reply (end): %s\nPrompt: %s\n", i+1, cmp.Or(sample.prompt.Reply, "(none)"), sample.prompt.Prompt)
	}
	runCtx, cancel := context.WithTimeout(ctx, intentLabelTimeout)
	defer cancel()
	output, err := g.runner(runCtx, intentLabellerArgv(host), maintenanceChildEnv(os.Environ()), g.emptyDir, []byte(text.String()))
	if class := labellerFailure(errors.Is(runCtx.Err(), context.DeadlineExceeded), err, output); class != "" {
		return nil, class
	}
	got := map[string]topicDemand{}
	for _, match := range intentLabelLine.FindAll(output, -1) {
		var item topicDemand
		var n int
		if json.Unmarshal(match, &item) != nil || item.Topics == nil {
			continue
		}
		if _, err := fmt.Sscanf(item.ID, "P%d", &n); err != nil || n < 1 || n > len(batch) {
			continue
		}
		id := batch[n-1].prompt.ID
		if _, seen := got[id]; seen || slices.ContainsFunc(item.Topics, func(topic string) bool { return !known[topic] }) {
			continue
		}
		slices.Sort(item.Topics)
		got[id] = topicDemand{ID: id, Topics: slices.Compact(item.Topics)}
	}
	if len(got) == 0 {
		return nil, "invalid_output"
	}
	return got, ""
}
