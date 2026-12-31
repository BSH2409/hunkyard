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

// The judge sees one sorted list per prompt, never which source offered a
// rule, so it cannot favour a source. Each prompt goes to its own host's model family.
const (
	// Two runs a day at this limit cover the busiest day seen so far.
	ruleJudgeMaxPrompts = 500
	ruleJudgeBatchSize  = 10
)

const ruleJudgeInstructions = `You judge which coding rules apply to a developer's request to a coding agent. For each item you get the end of the agent's previous reply, the developer's prompt, and numbered candidate rules.

A rule applies when following it would shape or check the agent's work on this request: the request touches what the rule is about, or leads to a step the rule governs, such as running tests, committing, pushing, deploying, changing a remote system or finding a cause, whether or not the prompt names that step. A rule that is good advice in general, or only shares the request's language or tool, does not apply. When the prompt is only a go-ahead to something the previous reply offered, judge the offered work. Output one JSON object per line and nothing else, listing the rules that apply, an empty list when none does:
{"id":"P001","relevant":["R1","R4"]}

# Items
`

type promptVerdict struct {
	ID       string   `json:"id"`
	Judged   []string `json:"judged"`
	Relevant []string `json:"relevant"`
}

type ruleJudgeItem struct {
	id      string
	context string
	rules   []rule
}

func (pass *learningPass) judgeRules(ctx context.Context, key string, prompts []loggedPrompt) error {
	path := pass.store.learningProjectPath(key, "verdicts.jsonl")
	verdicts := slices.DeleteFunc(readJSONLines[promptVerdict](path), func(j promptVerdict) bool {
		return !slices.ContainsFunc(prompts, func(p loggedPrompt) bool { return p.ID == j.ID })
	})
	waiting := map[string][]ruleJudgeItem{}
	for _, prompt := range prompts {
		if slices.ContainsFunc(verdicts, func(j promptVerdict) bool { return j.ID == prompt.ID }) {
			continue
		}
		if rules := pass.judgeableRules(prompt.Offered); len(rules) > 0 {
			context := fmt.Sprintf("Previous reply (end): %s\nPrompt: %s\n", cmp.Or(prompt.Reply, "(none)"), prompt.Prompt)
			waiting[prompt.Host] = append(waiting[prompt.Host], ruleJudgeItem{id: prompt.ID, context: context, rules: rules})
		}
	}
	var judged []promptVerdict
	for _, host := range learningHosts {
		items := waiting[host]
		for start := 0; start < len(items) && pass.judges[host] && pass.judgePromptsLeft > 0 && pass.mayAsk(); start += ruleJudgeBatchSize {
			got, class := pass.judgeBatch(ctx, host, items[start:min(start+ruleJudgeBatchSize, len(items), start+pass.judgePromptsLeft)])
			judged = append(judged, got...)
			if class != "" {
				pass.judges[host] = false
				pass.fail(class)
			}
		}
	}
	pass.run.Counts.Judged += len(judged)
	if err := writeJSONLines(path, append(verdicts, judged...)); err != nil {
		return err
	}
	pass.recordRuleCoverage(prompts, judged)
	return nil
}

// judgeableRules is every rule offered for a prompt, sorted by id so the
// judge cannot tell which source offered it.
func (pass *learningPass) judgeableRules(offered map[string][]string) []rule {
	var ids []string
	for _, picked := range offered {
		ids = append(ids, picked...)
	}
	slices.Sort(ids)
	var rules []rule
	for _, id := range slices.Compact(ids) {
		if r, ok := pass.rulesByID()[id]; ok && strings.TrimSpace(textField(r["directive"])) != "" {
			rules = append(rules, r)
		}
	}
	return rules
}

// Rules retired since a prompt was logged are still judged.
func (pass *learningPass) rulesByID() map[string]rule {
	if pass.rules == nil {
		pass.rules = map[string]rule{}
		if current, err := pass.store.loadCurrent(); err == nil && current != nil {
			for _, r := range current.Rules.rules {
				pass.rules[textField(r["id"])] = r
			}
		}
	}
	return pass.rules
}

func (pass *learningPass) judgeBatch(ctx context.Context, host string, batch []ruleJudgeItem) ([]promptVerdict, string) {
	pass.judgePromptsLeft -= len(batch)
	pass.run.Counts.JudgeCalls++
	output, class := pass.ask(ctx, host, ruleJudgePrompt(batch))
	if class != "" {
		return nil, class
	}
	got := parseRuleJudgements(output, batch)
	if len(got) == 0 {
		return nil, "invalid_output"
	}
	return got, ""
}

func ruleJudgePrompt(batch []ruleJudgeItem) []byte {
	var text strings.Builder
	text.WriteString(ruleJudgeInstructions)
	for i, item := range batch {
		fmt.Fprintf(&text, "\n=== P%03d\n%sRules:\n", i+1, item.context)
		for n, r := range item.rules {
			fmt.Fprintf(&text, "R%d. %s\n", n+1, strings.Join(strings.Fields(textField(r["directive"])), " "))
		}
	}
	return []byte(text.String())
}

func parseRuleJudgements(output []byte, batch []ruleJudgeItem) []promptVerdict {
	var judgements []promptVerdict
	answered := map[int]bool{}
	for _, match := range answerObject.FindAll(output, -1) {
		var item struct {
			ID       string   `json:"id"`
			Relevant []string `json:"relevant"`
		}
		if json.Unmarshal(match, &item) != nil || item.Relevant == nil {
			continue
		}
		index, ok := answerItemIndex(item.ID, len(batch))
		if !ok || answered[index] {
			continue
		}
		rules := batch[index].rules
		judgement := promptVerdict{ID: batch[index].id, Relevant: []string{}}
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

// answerItemIndex finds the item an answer names: P001 is the first.
func answerItemIndex(id string, items int) (int, bool) {
	for i := range items {
		if id == fmt.Sprintf("P%03d", i+1) {
			return i, true
		}
	}
	return 0, false
}

// ask sends one input to the host's model, away from the user's session and
// files.
func (pass *learningPass) ask(ctx context.Context, host string, input []byte) (output []byte, errorClass string) {
	ctx, cancel := context.WithTimeout(ctx, learningCallTimeout)
	defer cancel()
	output, err := pass.runner(ctx, learningArgv(host), isolatedModelEnv(os.Environ()), pass.emptyDir, input)
	return output, modelCallFailure(errors.Is(ctx.Err(), context.DeadlineExceeded), err, output)
}
