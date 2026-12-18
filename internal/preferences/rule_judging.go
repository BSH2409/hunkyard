package preferences

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// The judge sees one sorted list per prompt, never which arm picked a rule,
// so it cannot favour an arm. Each prompt goes to its own host's model family.
const (
	// Two runs a day at this limit cover the busiest day seen so far.
	ruleJudgeRunLimit = 200
	ruleJudgeBatch    = 10
	ruleJudgeLiveArm  = "live"
)

const ruleJudgeInstructions = `You judge which coding rules apply to a developer's request to a coding agent. For each item you get the end of the agent's previous reply, the developer's prompt, and numbered candidate rules.

A rule applies when following it would shape or check the agent's work on this request: the request touches what the rule is about. A rule that is good advice in general, or only shares the request's language or tool, does not apply. When the prompt is only a go-ahead to something the previous reply offered, judge the offered work. Output one JSON object per line and nothing else, listing the rules that apply, an empty list when none does:
{"id":"P001","relevant":["R1","R4"]}

# Items
`

type ruleJudgement struct {
	ID       string   `json:"id"`
	Judged   []string `json:"judged"`
	Relevant []string `json:"relevant"`
}

type ruleJudgeItem struct {
	prompt loggedPrompt
	rules  []rule
}

func (g *intentModelGrowth) judgeRules(ctx context.Context, key string, prompts []loggedPrompt) error {
	s := g.store
	kept := map[string]bool{}
	for _, prompt := range prompts {
		kept[prompt.ID] = true
	}
	var judgements []ruleJudgement
	judged := map[string]bool{}
	for _, j := range readJSONLines[ruleJudgement](s.intentProjectPath(key, "rule_labels.jsonl")) {
		if kept[j.ID] && !judged[j.ID] {
			judgements, judged[j.ID] = append(judgements, j), true
		}
	}
	waiting := g.ruleJudgeItems(prompts, judged)
	for _, host := range intentLabelHosts {
		items := waiting[host]
		for start := 0; start < len(items) && g.judges[host] && g.judgeLeft > 0; start += ruleJudgeBatch {
			batch := items[start:min(start+ruleJudgeBatch, len(items), start+g.judgeLeft)]
			got, class := g.judgeBatch(ctx, host, batch, ruleJudgePrompt(batch))
			judgements = append(judgements, got...)
			if class != "" {
				g.judges[host], g.run.Outcome, g.run.ErrorClass = false, "failed", class
			}
		}
	}
	if len(judgements) == 0 {
		if _, err := os.Lstat(s.intentProjectPath(key, "rule_labels.jsonl")); errors.Is(err, os.ErrNotExist) {
			return nil
		}
	}
	return writeJSONLines(s.intentProjectPath(key, "rule_labels.jsonl"), judgements)
}

func (g *intentModelGrowth) ruleJudgeItems(prompts []loggedPrompt, judged map[string]bool) map[string][]ruleJudgeItem {
	waiting := map[string][]ruleJudgeItem{}
	for _, prompt := range prompts {
		if judged[prompt.ID] || len(prompt.Picks) == 0 || !slices.Contains(intentLabelHosts, prompt.Host) {
			continue
		}
		var ids []string
		for _, picked := range prompt.Picks {
			ids = append(ids, picked...)
		}
		slices.Sort(ids)
		var rules []rule
		for _, id := range slices.Compact(ids) {
			if r, ok := g.ruleByID()[id]; ok && strings.TrimSpace(textField(r["directive"])) != "" {
				rules = append(rules, r)
			}
		}
		if len(rules) > 0 {
			waiting[prompt.Host] = append(waiting[prompt.Host], ruleJudgeItem{prompt: prompt, rules: rules})
		}
	}
	return waiting
}

// Rules retired since a prompt was logged are still judged.
func (g *intentModelGrowth) ruleByID() map[string]rule {
	if g.rules == nil {
		g.rules = map[string]rule{}
		if current, err := g.store.loadCurrent(); err == nil && current != nil {
			for _, r := range current.Rules.rules {
				g.rules[textField(r["id"])] = r
			}
		}
	}
	return g.rules
}

func (g *intentModelGrowth) judgeBatch(ctx context.Context, host string, batch []ruleJudgeItem, prompt []byte) ([]ruleJudgement, string) {
	g.judgeLeft -= len(batch)
	g.run.Counts.JudgeCalls++
	runCtx, cancel := context.WithTimeout(ctx, intentLabelTimeout)
	defer cancel()
	output, err := g.runner(runCtx, intentLabellerArgv(host), maintenanceChildEnv(os.Environ()), g.emptyDir, prompt)
	if class := labellerFailure(errors.Is(runCtx.Err(), context.DeadlineExceeded), err, output); class != "" {
		return nil, class
	}
	got := parseRuleJudgements(output, batch)
	if len(got) == 0 {
		return nil, "invalid_output"
	}
	g.run.Counts.Judged += len(got)
	return got, ""
}

func ruleJudgePrompt(batch []ruleJudgeItem) []byte {
	var text strings.Builder
	text.WriteString(ruleJudgeInstructions)
	for i, item := range batch {
		fmt.Fprintf(&text, "\n=== P%03d\nPrevious reply (end): %s\nPrompt: %s\nRules:\n", i+1, cmp.Or(item.prompt.Reply, "(none)"), item.prompt.Prompt)
		for n, r := range item.rules {
			fmt.Fprintf(&text, "R%d. %s\n", n+1, strings.Join(strings.Fields(textField(r["directive"])), " "))
		}
	}
	return []byte(text.String())
}

func parseRuleJudgements(output []byte, batch []ruleJudgeItem) []ruleJudgement {
	var judgements []ruleJudgement
	answered := map[int]bool{}
	for _, match := range intentLabelLine.FindAll(output, -1) {
		var item struct {
			ID       string   `json:"id"`
			Relevant []string `json:"relevant"`
		}
		var index int
		if json.Unmarshal(match, &item) != nil || item.Relevant == nil {
			continue
		}
		if _, err := fmt.Sscanf(item.ID, "P%d", &index); err != nil || index < 1 || index > len(batch) || answered[index] {
			continue
		}
		rules := batch[index-1].rules
		judgement := ruleJudgement{ID: batch[index-1].prompt.ID, Relevant: []string{}}
		for _, r := range rules {
			judgement.Judged = append(judgement.Judged, textField(r["id"]))
		}
		valid := true
		for _, ref := range item.Relevant {
			var n int
			if _, err := fmt.Sscanf(ref, "R%d", &n); err != nil || n < 1 || n > len(rules) {
				valid = false
				break
			}
			if id := textField(rules[n-1]["id"]); !slices.Contains(judgement.Relevant, id) {
				judgement.Relevant = append(judgement.Relevant, id)
			}
		}
		if valid {
			answered[index] = true
			judgements = append(judgements, judgement)
		}
	}
	return judgements
}
