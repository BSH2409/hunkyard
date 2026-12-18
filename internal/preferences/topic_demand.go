package preferences

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// One prompt in topicDemandEvery is chosen when it is logged, by its random
// id, so every prompt has the same chance whatever the backlog or a host's
// failures. A run judges at most topicDemandRunLimit chosen prompts, apart
// from the rule judge's limit; the rest wait for the next run.
const (
	topicDemandEvery    = 8
	topicDemandRunLimit = 20
)

const topicDemandInstructions = `You judge which rule topics a coding agent should have read before working on a developer's request. You get the topics, one pack per line, then each request with the end of the agent's previous reply.

A topic applies when its rules would shape or check the work the request asks for. A topic that is good advice in general does not apply. When the request is only a go-ahead to something the previous reply offered, judge the offered work. Output one JSON object per line and nothing else, naming each topic as pack/topic, an empty list when none applies:
{"id":"P001","topics":["shared-database/queries-and-indexes"]}

# Topics
`

// topicScope is the packs whose topics the agent could read when the
// prompt was logged.
type topicScope struct {
	Packs []string `json:"packs"`
}

type topicDemand struct {
	ID     string   `json:"id"`
	Topics []string `json:"topics"`
}

type topicSample struct {
	project string
	prompt  loggedPrompt
}

var judgeItemID = regexp.MustCompile(`^P(\d{3,})$`)

func judgeItemNumber(id string, items int) (int, bool) {
	match := judgeItemID.FindStringSubmatch(id)
	if match == nil {
		return 0, false
	}
	n, err := strconv.Atoi(match[1])
	return n, err == nil && n >= 1 && n <= items
}

func topicDemandChosen(id string) bool {
	n, err := strconv.ParseUint(id[:min(len(id), 4)], 16, 64)
	return err == nil && n%topicDemandEvery == 0
}

func (g *intentModelGrowth) sampleTopicDemand(ctx context.Context) {
	labels, pending := g.topicDemandPending()
	registry := g.store.loadPackRegistry()
	added := map[string]int{}
	type group struct {
		host   string
		index  string
		known  map[string]bool
		sample []topicSample
	}
	var groups []*group
	for _, sample := range pending[:min(len(pending), topicDemandRunLimit)] {
		index, known := topicIndex(registry, sample.prompt.TopicScope.Packs)
		if len(known) == 0 {
			labels[sample.project] = append(labels[sample.project], topicDemand{ID: sample.prompt.ID, Topics: []string{}})
			added[sample.project]++
			continue
		}
		at := slices.IndexFunc(groups, func(gr *group) bool { return gr.host == sample.prompt.Host && gr.index == index })
		if at < 0 {
			groups, at = append(groups, &group{host: sample.prompt.Host, index: index, known: known}), len(groups)
		}
		groups[at].sample = append(groups[at].sample, sample)
	}
	for _, gr := range groups {
		if !g.judges[gr.host] {
			continue
		}
		got, class := g.judgeTopics(ctx, gr.host, gr.sample, gr.index, gr.known)
		if class != "" {
			g.judges[gr.host] = false
			g.fail(class)
			continue
		}
		for _, sample := range gr.sample {
			if demand, ok := got[sample.prompt.ID]; ok {
				labels[sample.project] = append(labels[sample.project], demand)
				added[sample.project]++
			}
		}
	}
	for key, count := range added {
		if writeJSONLines(g.store.intentProjectPath(key, "topic_labels.jsonl"), labels[key]) != nil {
			g.fail("store_error")
			continue
		}
		g.run.Counts.TopicsSampled += count
	}
}

func topicIndex(registry packRegistry, packs []string) (string, map[string]bool) {
	var index strings.Builder
	known := map[string]bool{}
	for _, name := range slices.Sorted(slices.Values(packs)) {
		entry, ok := registry.Packs[name]
		if !ok {
			continue
		}
		topics := entry.promptTopics()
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

// topicDemandPending drops each project's verdicts for pruned prompts and
// returns the verdicts kept and the chosen prompts still to judge, oldest
// first. A project whose prompt log cannot be read is left alone.
func (g *intentModelGrowth) topicDemandPending() (map[string][]topicDemand, []topicSample) {
	s := g.store
	labels := map[string][]topicDemand{}
	var pending []topicSample
	entries, _ := os.ReadDir(s.dataPath("intent-model", "projects"))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		key := entry.Name()
		if _, err := regularFile(s.intentProjectPath(key, "prompts.jsonl")); err != nil && !errors.Is(err, os.ErrNotExist) {
			continue
		}
		prompts := readJSONLines[loggedPrompt](s.intentProjectPath(key, "prompts.jsonl"))
		path := s.intentProjectPath(key, "topic_labels.jsonl")
		all := readJSONLines[topicDemand](path)
		labels[key] = slices.DeleteFunc(slices.Clone(all), func(d topicDemand) bool {
			return !slices.ContainsFunc(prompts, func(prompt loggedPrompt) bool { return prompt.ID == d.ID })
		})
		if len(labels[key]) < len(all) && writeJSONLines(path, labels[key]) != nil {
			g.fail("store_error")
		}
		for _, prompt := range prompts {
			if prompt.TopicScope != nil && !slices.ContainsFunc(labels[key], func(d topicDemand) bool { return d.ID == prompt.ID }) {
				pending = append(pending, topicSample{key, prompt})
			}
		}
	}
	slices.SortStableFunc(pending, func(a, b topicSample) int { return cmp.Compare(a.prompt.At, b.prompt.At) })
	return labels, pending
}

func (g *intentModelGrowth) judgeTopics(ctx context.Context, host string, batch []topicSample, index string, known map[string]bool) (map[string]topicDemand, string) {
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
		if json.Unmarshal(match, &item) != nil || item.Topics == nil {
			continue
		}
		n, ok := judgeItemNumber(item.ID, len(batch))
		if !ok {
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
