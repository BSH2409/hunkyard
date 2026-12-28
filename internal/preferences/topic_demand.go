package preferences

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
)

// One prompt in topicDemandEvery is chosen when it is logged, by its random
// id, so every prompt has the same chance whatever the backlog or a host's
// failures. A run judges at most topicDemandRunLimit chosen prompts, apart
// from the rule judge's limit; the rest wait for the next run. A prompt the
// judge answers with no valid verdict topicDemandAttempts times is recorded
// as unanswered.
const (
	topicDemandEvery    = 8
	topicDemandRunLimit = 20
	topicDemandAttempts = 3
)

const topicDemandInstructions = `You judge which rule topics a coding agent should have read before working on a developer's request. You get the topics, one pack per line, then each request with the end of the agent's previous reply.

A topic applies when its rules would shape or check the work the request asks for. A topic that is good advice in general does not apply. When the request is only a go-ahead to something the previous reply offered, judge the offered work. Output one JSON object per line and nothing else, naming each topic as pack/topic, an empty list when none applies:
{"id":"P001","topics":["shared-database/queries-and-indexes"]}

# Topics
`

// topicScope is the pack/topic names the agent could read when the prompt
// was logged.
type topicScope struct {
	Topics []string `json:"topics"`
}

// A verdict with nil Topics is not final: the judge has not yet answered
// the prompt validly.
type topicDemand struct {
	ID         string   `json:"id"`
	Topics     []string `json:"topics"`
	Attempts   int      `json:"attempts,omitempty"`
	Unanswered bool     `json:"unanswered,omitempty"`
}

func (d topicDemand) final() bool { return d.Topics != nil || d.Unanswered }

type topicSample struct {
	project  string
	prompt   loggedPrompt
	attempts int
}

func judgeItemNumber(id string, items int) (int, bool) {
	for n := 1; n <= items; n++ {
		if id == fmt.Sprintf("P%03d", n) {
			return n, true
		}
	}
	return 0, false
}

func topicDemandChosen(id string) bool {
	n, err := strconv.ParseUint(id[:min(len(id), 4)], 16, 64)
	return err == nil && n%topicDemandEvery == 0
}

func (registry packRegistry) promptTopicsInScope(repo string, place func() workingPlace) []string {
	topics := []string{}
	for _, name := range registry.promptPacksInScope(repo, place) {
		for _, topic := range registry.Packs[name].promptTopics() {
			topics = append(topics, name+"/"+topic)
		}
	}
	return topics
}

func (g *intentModelGrowth) sampleTopicDemand(ctx context.Context) {
	if g.skipsTopics || !g.mayAsk() || g.callsToday()+topicDemandRunLimit > modelCallsPerDay {
		return
	}
	labels, pending := g.topicDemandPending()
	changed, answered := map[string]bool{}, map[string]int{}
	settle := func(sample topicSample, demand topicDemand) {
		at := slices.IndexFunc(labels[sample.project], func(d topicDemand) bool { return d.ID == demand.ID })
		if at < 0 {
			labels[sample.project] = append(labels[sample.project], demand)
		} else {
			labels[sample.project][at] = demand
		}
		changed[sample.project] = true
		if demand.Topics != nil {
			answered[sample.project]++
		}
	}
	// A place a host leaves by failing goes to the next pending prompts.
	for left := topicDemandRunLimit; left > 0; {
		pending = slices.DeleteFunc(pending, func(sample topicSample) bool {
			return len(sample.prompt.TopicScope.Topics) > 0 && !g.judges[sample.prompt.Host]
		})
		taken := pending[:min(len(pending), left)]
		pending = pending[len(taken):]
		if len(taken) == 0 {
			break
		}
		for _, gr := range groupTopicSamples(taken) {
			if gr.index != "" && !g.judges[gr.host] {
				continue
			}
			verdicts := g.topicGroupVerdicts(ctx, gr)
			left -= len(verdicts)
			for i, demand := range verdicts {
				settle(gr.samples[i], demand)
			}
		}
	}
	for key := range changed {
		if writeJSONLines(g.store.intentProjectPath(key, "topic_labels.jsonl"), labels[key]) != nil {
			g.fail("store_error")
			continue
		}
		g.run.Counts.TopicsSampled += answered[key]
	}
}

// topicGroupVerdicts returns a verdict for each of the group's samples, or
// none when its host fails for a reason other than its answer.
func (g *intentModelGrowth) topicGroupVerdicts(ctx context.Context, gr *topicSampleGroup) []topicDemand {
	verdicts := make([]topicDemand, len(gr.samples))
	if gr.index == "" {
		for i, sample := range gr.samples {
			verdicts[i] = topicDemand{ID: sample.prompt.ID, Topics: []string{}}
		}
		return verdicts
	}
	got, class := g.judgeTopics(ctx, gr.host, gr.samples, gr.index)
	if class != "" {
		g.judges[gr.host] = false
		g.fail(class)
		if class != "invalid_output" {
			return nil
		}
	}
	for i, sample := range gr.samples {
		demand, ok := got[sample.prompt.ID]
		if !ok {
			demand = topicDemand{ID: sample.prompt.ID, Attempts: sample.attempts + 1}
			demand.Unanswered = demand.Attempts >= topicDemandAttempts
		}
		verdicts[i] = demand
	}
	return verdicts
}

type topicSampleGroup struct {
	host, index string
	samples     []topicSample
}

// Samples with an empty scope share one group with no host and no index.
func groupTopicSamples(samples []topicSample) []*topicSampleGroup {
	var groups []*topicSampleGroup
	for _, sample := range samples {
		host, index := sample.prompt.Host, topicIndex(sample.prompt.TopicScope.Topics)
		if index == "" {
			host = ""
		}
		at := slices.IndexFunc(groups, func(gr *topicSampleGroup) bool { return gr.host == host && gr.index == index })
		if at < 0 {
			groups, at = append(groups, &topicSampleGroup{host: host, index: index}), len(groups)
		}
		groups[at].samples = append(groups[at].samples, sample)
	}
	return groups
}

func topicIndex(topics []string) string {
	var index strings.Builder
	pack := ""
	for _, name := range slices.Sorted(slices.Values(topics)) {
		owner, topic, _ := strings.Cut(name, "/")
		switch {
		case owner != pack && pack == "":
			fmt.Fprintf(&index, "- %s: %s", owner, topic)
		case owner != pack:
			fmt.Fprintf(&index, "\n- %s: %s", owner, topic)
		default:
			fmt.Fprintf(&index, ", %s", topic)
		}
		pack = owner
	}
	if pack != "" {
		index.WriteString("\n")
	}
	return index.String()
}

// topicDemandPending drops each project's verdicts for pruned prompts and
// returns the verdicts kept and the chosen prompts still to judge, the
// least attempted and oldest first. A project whose prompt log or verdicts
// cannot be read is left alone.
func (g *intentModelGrowth) topicDemandPending() (map[string][]topicDemand, []topicSample) {
	s := g.store
	labels := map[string][]topicDemand{}
	var pending []topicSample
	entries, _ := os.ReadDir(s.dataPath("intent-model", "projects"))
	for _, entry := range entries {
		key := entry.Name()
		if !entry.IsDir() {
			continue
		}
		path := s.intentProjectPath(key, "topic_labels.jsonl")
		prompts, promptErr := loadJSONLines[loggedPrompt](s.intentProjectPath(key, "prompts.jsonl"))
		all, labelErr := loadJSONLines[topicDemand](path)
		if promptErr != nil || labelErr != nil {
			continue
		}
		labels[key] = slices.DeleteFunc(slices.Clone(all), func(d topicDemand) bool {
			return !slices.ContainsFunc(prompts, func(prompt loggedPrompt) bool { return prompt.ID == d.ID })
		})
		if len(labels[key]) < len(all) && writeJSONLines(path, labels[key]) != nil {
			g.fail("store_error")
		}
		for _, prompt := range prompts {
			if prompt.TopicScope == nil || prompt.TopicScope.Topics == nil {
				continue
			}
			at := slices.IndexFunc(labels[key], func(d topicDemand) bool { return d.ID == prompt.ID })
			if at < 0 {
				pending = append(pending, topicSample{project: key, prompt: prompt})
			} else if !labels[key][at].final() {
				pending = append(pending, topicSample{project: key, prompt: prompt, attempts: labels[key][at].Attempts})
			}
		}
	}
	slices.SortStableFunc(pending, func(a, b topicSample) int {
		return cmp.Or(cmp.Compare(a.attempts, b.attempts), cmp.Compare(a.prompt.At, b.prompt.At))
	})
	return labels, pending
}

func (g *intentModelGrowth) judgeTopics(ctx context.Context, host string, batch []topicSample, index string) (map[string]topicDemand, string) {
	g.run.Counts.JudgeCalls++
	known := batch[0].prompt.TopicScope.Topics
	var text strings.Builder
	text.WriteString(topicDemandInstructions)
	text.WriteString(index)
	text.WriteString("\n# Requests\n")
	for i, sample := range batch {
		fmt.Fprintf(&text, "\n=== P%03d\nPrevious reply (end): %s\nPrompt: %s\n", i+1, cmp.Or(sample.prompt.Reply, "(none)"), sample.prompt.Prompt)
	}
	runCtx, cancel := context.WithTimeout(ctx, intentLabelTimeout)
	defer cancel()
	output, err := g.runner(runCtx, intentLabellerArgv(host), isolatedModelEnv(os.Environ()), g.emptyDir, []byte(text.String()))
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
		if _, seen := got[id]; seen || slices.ContainsFunc(item.Topics, func(topic string) bool { return !slices.Contains(known, topic) }) {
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
