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
	// Prompt judging leaves this much of a run's limit for edits.
	editJudgeReserve = ruleJudgeRunLimit / 4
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
	id      string
	context string
	rules   []rule
}

func (g *intentModelGrowth) judgeRules(ctx context.Context, key string, prompts []loggedPrompt) error {
	var kept []string
	for _, prompt := range prompts {
		kept = append(kept, prompt.ID)
	}
	judged, err := g.judgeLog(ctx, g.store.intentProjectPath(key, "rule_labels.jsonl"), kept, ruleJudgeInstructions, editJudgeReserve, func(done map[string]bool) map[string][]ruleJudgeItem {
		waiting := map[string][]ruleJudgeItem{}
		for _, prompt := range prompts {
			if done[prompt.ID] || !slices.Contains(intentLabelHosts, prompt.Host) {
				continue
			}
			context := fmt.Sprintf("Previous reply (end): %s\nPrompt: %s\n", cmp.Or(prompt.Reply, "(none)"), prompt.Prompt)
			if rules := g.candidateRules(prompt.Picks); len(rules) > 0 {
				waiting[prompt.Host] = append(waiting[prompt.Host], ruleJudgeItem{id: prompt.ID, context: context, rules: rules})
			}
		}
		return waiting
	})
	g.run.Counts.Judged += judged
	return err
}

func (g *intentModelGrowth) judgeLog(ctx context.Context, path string, kept []string, instructions string, reserve int, waitingItems func(done map[string]bool) map[string][]ruleJudgeItem) (int, error) {
	var judgements []ruleJudgement
	done := map[string]bool{}
	for _, j := range readJSONLines[ruleJudgement](path) {
		if slices.Contains(kept, j.ID) && !done[j.ID] {
			judgements, done[j.ID] = append(judgements, j), true
		}
	}
	waiting, judged := waitingItems(done), 0
	for _, host := range intentLabelHosts {
		items := waiting[host]
		for start := 0; start < len(items) && g.judges[host] && g.judgeLeft > reserve; start += ruleJudgeBatch {
			batch := items[start:min(start+ruleJudgeBatch, len(items), start+g.judgeLeft-reserve)]
			got, class := g.judgeBatch(ctx, host, batch, ruleJudgePrompt(instructions, batch))
			judged += len(got)
			judgements = append(judgements, got...)
			if class != "" {
				g.judges[host], g.run.Outcome, g.run.ErrorClass = false, "failed", class
			}
		}
	}
	if len(judgements) == 0 {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
	}
	return judged, writeJSONLines(path, judgements)
}

// candidateRules is every rule any arm picked, sorted by id so the judge
// cannot tell which arm picked it.
func (g *intentModelGrowth) candidateRules(picks map[string][]string) []rule {
	var ids []string
	for _, picked := range picks {
		ids = append(ids, picked...)
	}
	slices.Sort(ids)
	var rules []rule
	for _, id := range slices.Compact(ids) {
		if r, ok := g.ruleByID()[id]; ok && strings.TrimSpace(textField(r["directive"])) != "" {
			rules = append(rules, r)
		}
	}
	return rules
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
	return got, ""
}

func ruleJudgePrompt(instructions string, batch []ruleJudgeItem) []byte {
	var text strings.Builder
	text.WriteString(instructions)
	for i, item := range batch {
		fmt.Fprintf(&text, "\n=== P%03d\n%sRules:\n", i+1, item.context)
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
		judgement := ruleJudgement{ID: batch[index-1].id, Relevant: []string{}}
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
