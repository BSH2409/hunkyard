package preferences

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const (
	labelBatchSize  = 60
	labelMaxBatches = 10 // one budget for the whole run, every host and project
)

const labelInstructions = `You label developer requests to a coding agent. For each item you get the agent's previous reply (its end) and the developer's next prompt. Name the prompt's request type, one of:

steering (short go-ahead, acknowledgement, choice, continue, meta), question (asks for information or explanation, no change), investigate (debug, diagnose, analyse), implement (write or change code or config), review (review code or a PR), operate (run, deploy, delete, push, remote or data operations), plan (design or plan), write (docs, issues, PR text).

Judge what the developer asks for, not what the agent might do first. When the prompt is only a go-ahead to something the previous reply offered, name the type of the offered action. Output one JSON object per line and nothing else:
{"id":"P001","intent":"operate"}

# Items
`

func (pass *learningPass) labelPrompts(ctx context.Context, prompts []loggedPrompt, labels []promptLabel) []promptLabel {
	done := map[string]bool{}
	for _, label := range labels {
		done[label.ID] = true
	}
	waiting := map[string][]loggedPrompt{}
	for _, prompt := range prompts {
		if done[prompt.ID] {
			continue
		}
		if !slices.Contains(learningHosts, prompt.Host) {
			pass.unlabellable = true
			continue
		}
		waiting[prompt.Host] = append(waiting[prompt.Host], prompt)
	}
	var labelled []promptLabel
	for _, host := range learningHosts {
		if len(waiting[host]) > 0 && !pass.labellers[host] {
			pass.unlabellable = true
		}
		for start := 0; start < len(waiting[host]) && pass.labellers[host] && pass.labelCallsLeft > 0 && pass.mayAsk(); start += labelBatchSize {
			batch := waiting[host][start:min(start+labelBatchSize, len(waiting[host]))]
			got, class := pass.labelBatch(ctx, host, batch, done)
			labelled = append(labelled, got...)
			if class != "" {
				pass.labellers[host] = false
				pass.fail(class)
			}
		}
	}
	return labelled
}

func (pass *learningPass) labelBatch(ctx context.Context, host string, batch []loggedPrompt, done map[string]bool) ([]promptLabel, string) {
	pass.labelCallsLeft--
	pass.run.Counts.LabelCalls++
	output, class := pass.ask(ctx, host, labellingPrompt(batch))
	if class != "" {
		return nil, class
	}
	got := parseLabels(output, batch, done)
	if len(got) == 0 {
		return nil, "invalid_output"
	}
	pass.run.Counts.Labelled += len(got)
	return got, ""
}

func labellingPrompt(batch []loggedPrompt) []byte {
	var text strings.Builder
	text.WriteString(labelInstructions)
	for i, prompt := range batch {
		reply := prompt.Reply
		if reply == "" {
			reply = "(none)"
		}
		fmt.Fprintf(&text, "\n=== P%03d\nPrevious reply (end): %s\nPrompt: %s\n", i+1, reply, prompt.Prompt)
	}
	return []byte(text.String())
}

func parseLabels(output []byte, batch []loggedPrompt, done map[string]bool) []promptLabel {
	var labels []promptLabel
	for _, match := range answerObject.FindAll(output, -1) {
		var item struct {
			ID     string `json:"id"`
			Intent string `json:"intent"`
		}
		if json.Unmarshal(match, &item) != nil || !slices.Contains(requestTypes, item.Intent) {
			continue
		}
		index, ok := answerItemIndex(item.ID, len(batch))
		if !ok || done[batch[index].ID] {
			continue
		}
		done[batch[index].ID] = true
		labels = append(labels, promptLabel{ID: batch[index].ID, Kind: item.Intent})
	}
	return labels
}
