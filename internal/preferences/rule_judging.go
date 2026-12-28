package preferences

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The judge sees one sorted list per prompt, never which arm picked a rule,
// so it cannot favour an arm. Each prompt goes to its own host's model family.
const (
	// Two runs a day at this limit cover the busiest day seen so far.
	ruleJudgeRunLimit = 200
	ruleJudgeBatch    = 10
	ruleJudgeLiveArm  = "live"
	// ruleJudgeRestored keys the rules re-sent after a compaction the host
	// did not announce: delivered and judged with the picks, though no
	// arm chose them for the prompt.
	ruleJudgeRestored = "restored"
	// Prompt judging leaves this much of a run's limit for edits.
	editJudgeReserve = ruleJudgeRunLimit / 4
	// A judged prompt also gets this many personal rules and, on average,
	// as many pack rules no arm offered, drawn at random, to estimate what
	// every arm misses.
	ruleSampleDraws     = 2
	rulePackSampleFloor = 0.5
)

const ruleJudgeInstructions = `You judge which coding rules apply to a developer's request to a coding agent. For each item you get the end of the agent's previous reply, the developer's prompt, and numbered candidate rules.

A rule applies when following it would shape or check the agent's work on this request: the request touches what the rule is about, or leads to a step the rule governs, such as running tests, committing, pushing, deploying, changing a remote system or finding a cause, whether or not the prompt names that step. A rule that is good advice in general, or only shares the request's language or tool, does not apply. When the prompt is only a go-ahead to something the previous reply offered, judge the offered work. Output one JSON object per line and nothing else, listing the rules that apply, an empty list when none does:
{"id":"P001","relevant":["R1","R4"]}

# Items
`

type ruleJudgement struct {
	ID       string   `json:"id"`
	Judged   []string `json:"judged"`
	Relevant []string `json:"relevant"`
	// Sample is nil on verdicts judged before rules were sampled.
	Sample *ruleSample `json:"sample,omitempty"`
}

// ruleSample is what was drawn for a prompt from the rules no arm offered,
// with the sizes of the pools drawn from: a prompt can draw no pack rule.
type ruleSample struct {
	PersonalPool int `json:"personal_pool"`
	PackPool     int `json:"pack_pool"`
	// PacksChanged marks a prompt logged before the installed packs last
	// changed, or before they were fingerprinted: no pack rule is drawn,
	// since which ones it could be offered is no longer known.
	PacksChanged bool                   `json:"packs_changed,omitempty"`
	Rules        map[string]sampledRule `json:"rules"`
}

type sampledRule struct {
	Chance float64 `json:"chance"`
	Pack   string  `json:"pack,omitempty"`
}

type ruleJudgeItem struct {
	id      string
	context string
	rules   []rule
	sample  *ruleSample
}

func (g *intentModelGrowth) judgeRules(ctx context.Context, key string, prompts []loggedPrompt) error {
	pool := g.samplePool(g.store.loadIntentProject(key).Repo)
	var kept []string
	for _, prompt := range prompts {
		kept = append(kept, prompt.ID)
	}
	path := g.store.intentProjectPath(key, "rule_labels.jsonl")
	earlier := map[string]bool{}
	judged, err := g.judgeLog(ctx, path, kept, ruleJudgeInstructions, editJudgeReserve, func(done map[string]bool) map[string][]ruleJudgeItem {
		earlier = done
		waiting := map[string][]ruleJudgeItem{}
		for _, prompt := range prompts {
			if done[prompt.ID] || !slices.Contains(intentLabelHosts, prompt.Host) {
				continue
			}
			context := fmt.Sprintf("Previous reply (end): %s\nPrompt: %s\n", cmp.Or(prompt.Reply, "(none)"), prompt.Prompt)
			if rules := g.candidateRules(prompt.Picks); len(rules) > 0 {
				sample := pool.draw(prompt, rules)
				for _, id := range slices.Sorted(maps.Keys(sample.Rules)) {
					rules = append(rules, g.ruleByID()[id])
				}
				slices.SortFunc(rules, func(a, b rule) int { return strings.Compare(textField(a["id"]), textField(b["id"])) })
				waiting[prompt.Host] = append(waiting[prompt.Host], ruleJudgeItem{id: prompt.ID, context: context, rules: rules, sample: sample})
			}
		}
		return waiting
	})
	g.run.Counts.Judged += judged
	if judged > 0 && err == nil {
		g.recordRuleCoverage(prompts, slices.DeleteFunc(readJSONLines[ruleJudgement](path), func(j ruleJudgement) bool { return earlier[j.ID] }))
	}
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
		for start := 0; start < len(items) && g.judges[host] && g.judgeLeft > reserve && g.mayAsk(); start += ruleJudgeBatch {
			batch := items[start:min(start+ruleJudgeBatch, len(items), start+g.judgeLeft-reserve)]
			got, class := g.judgeBatch(ctx, host, batch, ruleJudgePrompt(instructions, batch))
			judged += len(got)
			judgements = append(judgements, got...)
			if class != "" {
				g.judges[host] = false
				g.fail(class)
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

// samplePool holds the active rules a prompt-time arm could offer in a
// repository, or outside any when repo is empty, that a judged prompt's
// sample is drawn from. Pack reach is left out: the job does not know
// where a prompt was written.
type samplePool struct {
	personal, packs []rule
	packTerms       []map[string]bool
	packSizes       map[string]int
	packState       string
	demand          packDemand
}

func (g *intentModelGrowth) samplePool(repo string) samplePool {
	registry := g.store.loadPackRegistry()
	pool := samplePool{packSizes: map[string]int{}, packState: registry.state(), demand: g.packDemand()}
	placed := registry.placements()
	for _, id := range slices.Sorted(maps.Keys(g.ruleByID())) {
		r := g.ruleByID()[id]
		if r["status"] != "active" || isCoreRule(r) || strings.TrimSpace(textField(r["directive"])) == "" {
			continue
		}
		pack := textField(r["pack"])
		entry, installed := registry.Packs[pack]
		switch {
		case pack == "" && inScope(r, repo):
			pool.personal = append(pool.personal, r)
		case installed && placed[id].file.Tier != packTierEdit && (entry.Scope != "repository" || entry.RepoKey == repo):
			pool.packs = append(pool.packs, r)
			pool.packTerms = append(pool.packTerms, termSet(textField(r["directive"])))
			pool.packSizes[pack]++
		}
	}
	return pool
}

var (
	lexicalWord = regexp.MustCompile(`[a-z0-9]+`)
	lexicalStop = map[string]bool{}
)

func init() {
	for _, word := range strings.Fields("a an the of to in on for and or with by is are be it this that its as at from when before after each every one any not no do does into than then their they them you your use using while during") {
		lexicalStop[word] = true
	}
}

func lexicalTerms(text string) []string {
	var terms []string
	for _, word := range lexicalWord.FindAllString(strings.ToLower(text), -1) {
		if len(word) < 2 || lexicalStop[word] {
			continue
		}
		for _, suffix := range []string{"ations", "ation", "ings", "ing", "ies", "ied", "es", "ed", "s"} {
			if strings.HasSuffix(word, suffix) && len(word)-len(suffix) >= 4 {
				word = word[:len(word)-len(suffix)]
				break
			}
		}
		terms = append(terms, word)
	}
	return terms
}

func termSet(text string) map[string]bool {
	terms := map[string]bool{}
	for _, term := range lexicalTerms(text) {
		terms[term] = true
	}
	return terms
}

// packDemand counts, over every project's rule verdicts, the judged prompts
// and each pack's relevant rules that were not already restored to context, overall under the empty type and within
// each type the prompt was logged with.
type packDemand struct {
	prompts map[string]int
	hits    map[[2]string]int
}

func (g *intentModelGrowth) packDemand() packDemand {
	if g.demand != nil {
		return *g.demand
	}
	demand := packDemand{prompts: map[string]int{}, hits: map[[2]string]int{}}
	entries, _ := os.ReadDir(g.store.dataPath("intent-model", "projects"))
	for _, entry := range entries {
		prompts := map[string]loggedPrompt{}
		for _, prompt := range readJSONLines[loggedPrompt](g.store.intentProjectPath(entry.Name(), "prompts.jsonl")) {
			prompts[prompt.ID] = prompt
		}
		for _, judgement := range readJSONLines[ruleJudgement](g.store.intentProjectPath(entry.Name(), "rule_labels.jsonl")) {
			prompt, logged := prompts[judgement.ID]
			if !logged {
				continue
			}
			kind := prompt.Kind
			keys := []string{""}
			if kind != "" {
				keys = append(keys, kind)
			}
			for _, key := range keys {
				demand.prompts[key]++
				for _, id := range judgement.Relevant {
					if pack := textField(g.ruleByID()[id]["pack"]); pack != "" && !slices.Contains(prompt.Picks[ruleJudgeRestored], id) {
						demand.hits[[2]string{pack, key}]++
					}
				}
			}
		}
	}
	g.demand = &demand
	return demand
}

// weight is how likely a pack rule is to apply to a prompt of this type: its
// pack's relevant rules per judged prompt of the type, shrunk towards the
// pack's rate over every type and that towards a small rate, so a pack no
// verdict has found yet still counts, shared by the pack's rules and raised
// by the words the rule shares with the prompt.
func (demand packDemand) weight(pack, kind string, size, overlap int) float64 {
	packRate := float64(demand.hits[[2]string{pack, ""}]+1) / float64(demand.prompts[""]+10)
	typeRate := (float64(demand.hits[[2]string{pack, kind}]) + 2*packRate) / float64(demand.prompts[kind]+2)
	return typeRate / float64(size) * float64(1+overlap)
}

// draw picks rules no arm offered that could have been offered when the
// prompt was logged, the same ones for the same prompt: ruleSampleDraws
// personal rules uniformly, and pack rules one by one at the chances
// packChances gives them, since a uniform draw from a thousand pack rules
// almost never finds one that applies.
func (pool samplePool) draw(prompt loggedPrompt, offered []rule) *ruleSample {
	drawable := func(r rule) bool {
		return !isOffered(r, offered) && createdBefore(r, prompt.At) && !slices.Contains(prompt.OutOfReach, textField(r["pack"]))
	}
	seed := fnv.New64a()
	_, _ = seed.Write([]byte(prompt.ID))
	random := rand.New(rand.NewPCG(seed.Sum64(), 0))
	personal := slices.DeleteFunc(slices.Clone(pool.personal), func(r rule) bool { return !drawable(r) })
	sample := &ruleSample{PersonalPool: len(personal), PacksChanged: prompt.PackState != pool.packState, Rules: map[string]sampledRule{}}
	var packs []rule
	var chances []float64
	if !sample.PacksChanged {
		packs, chances = pool.packChances(prompt, drawable)
		sample.PackPool = len(packs)
	}
	draws := min(ruleSampleDraws, len(personal))
	for _, at := range random.Perm(len(personal))[:draws] {
		sample.Rules[textField(personal[at]["id"])] = sampledRule{Chance: float64(draws) / float64(len(personal))}
	}
	for at, chance := range chances {
		if random.Float64() < chance {
			sample.Rules[textField(packs[at]["id"])] = sampledRule{Chance: chance, Pack: textField(packs[at]["pack"])}
		}
	}
	return sample
}

func isOffered(r rule, offered []rule) bool {
	return slices.ContainsFunc(offered, func(o rule) bool { return textField(o["id"]) == textField(r["id"]) })
}

// createdBefore is whether a rule existed when the prompt was logged. Both
// times are in whole seconds, so a rule from the same second is left out.
func createdBefore(r rule, at string) bool {
	created, err := time.Parse(time.RFC3339Nano, textField(r["created_at"]))
	logged, loggedErr := time.Parse(time.RFC3339Nano, at)
	return err != nil || loggedErr != nil || created.Before(logged)
}

// packChances spreads ruleSampleDraws expected draws over the drawable pack
// rules: rulePackSampleFloor of them evenly, so a rule no verdict points to
// keeps half its uniform chance, and the rest by weight. A chance is capped
// at 1.
func (pool samplePool) packChances(prompt loggedPrompt, drawable func(rule) bool) ([]rule, []float64) {
	asked := termSet(prompt.Prompt + "\n" + prompt.Reply)
	var packs []rule
	var weights []float64
	total := 0.0
	for at, r := range pool.packs {
		if !drawable(r) {
			continue
		}
		overlap := 0
		for term := range pool.packTerms[at] {
			if asked[term] {
				overlap++
			}
		}
		pack := textField(r["pack"])
		weight := pool.demand.weight(pack, prompt.Kind, pool.packSizes[pack], overlap)
		packs, weights, total = append(packs, r), append(weights, weight), total+weight
	}
	chances := make([]float64, len(packs))
	for at, weight := range weights {
		even := float64(ruleSampleDraws) / float64(len(packs))
		chances[at] = min(1, rulePackSampleFloor*even+(1-rulePackSampleFloor)*float64(ruleSampleDraws)*weight/total)
	}
	return packs, chances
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
	output, err := g.runner(runCtx, intentLabellerArgv(host), isolatedModelEnv(os.Environ()), g.emptyDir, prompt)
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
		if json.Unmarshal(match, &item) != nil || item.Relevant == nil {
			continue
		}
		index, ok := judgeItemNumber(item.ID, len(batch))
		if !ok || answered[index] {
			continue
		}
		rules := batch[index-1].rules
		judgement := ruleJudgement{ID: batch[index-1].id, Relevant: []string{}, Sample: batch[index-1].sample}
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
