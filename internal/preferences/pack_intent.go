package preferences

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// packShadowIntent is the shadow arm that sends rules by request type: the
// prompt is classified as one kind of work, and that kind's few rules are
// what would load. It is measured only; it never delivers.
const packShadowIntent = "intent"

// Request types, as the prompt classifier names them.
const (
	requestSteering    = "steering"
	requestQuestion    = "question"
	requestInvestigate = "investigate"
	requestImplement   = "implement"
	requestReview      = "review"
	requestOperate     = "operate"
	requestPlan        = "plan"
	requestWrite       = "write"
)

// requestTypeLead matches where an instruction starts: the start of a
// sentence, a softener such as "can you" or "lets", or a go-ahead such as
// "yes" in "yes delete the branch".
const requestTypeLead = `(?:^|[.;!?\n]\s*|\b(?:lets|let's|let us|please|pls|go ahead and|can you|could you|now|then|and|also|just|yes|yeah|yep|ok|okay|sure),?\s+)`

// requestTypePatterns are tried in order; the first match names the type.
// The review verb also accepts the common misspellings of "review".
var requestTypePatterns = []struct {
	kind    string
	pattern *regexp.Regexp
}{
	{requestSteering, regexp.MustCompile(`(?i)^\s*(?:y|yes|yep|yeah|ok|okay|sure|go|go ahead|continue|proceed|do it|done|thanks|thank you|no|nope|carry on|both|all|\d+|[a-d])\W*$`)},
	{requestReview, regexp.MustCompile(`(?i)\b(?:code[- ]review|re(?:v[a-z]{1,3}|iv[a-z]{1,2}|wi[a-z]{1,2})w(?:ing)?\s+(?:of\s+)?(?:the\s+|this\s+|my\s+|our\s+|that\s+)?(?:pr|prs|pull requests?|branch|diff|changes?|code|commits?|implementation|patch|https?://\S+/pull/\d+)|(?:pr|pull request)\s+review|security review|audit)\b`)},
	{requestOperate, regexp.MustCompile(`(?i)` + requestTypeLead + `(?:deploy|push|merge|delete|remove|drop|stop|start|restart|kill|launch|run|install|uninstall|close|export|import|ssh|create (?:a |the )?(?:branch|issue|pr|pull request)|file an issue|open (?:a |the )?(?:pr|issue)|rebase|cherry[- ]pick|tag|release|rollback|roll back|revert|publish|upload|update the (?:issue|pr)|commit)\b|\b(?:on|in|to|against)\s+(?:prod|production|staging|the server)\b|-e production`)},
	{requestInvestigate, regexp.MustCompile(`(?i)\b(?:why|debug|investigate|diagnose|root cause|failing|fails|failed|broken|not working|isn'?t working|doesn'?t work|error|exception|stack ?trace|crash|regression|slow|slows down|timeout|check (?:why|if|whether|how)|(?:check|analy[sz]e|assess) (?:the )?impact|impact of|analy[sz]e|analysis|research|compare|comparison|pros and cons|look into|figure out|validate|verify why)\b`)},
	{requestPlan, regexp.MustCompile(`(?i)\b(?:plan|design|approach|propose|proposal|brainstorm|architecture|strategy|trade-?offs?)\b`)},
	{requestWrite, regexp.MustCompile(`(?i)\b(?:write|draft|document|docs|readme|description|changelog|summari[sz]e|write-?up)\b`)},
	{requestQuestion, regexp.MustCompile(`(?i)\b(?:explain|understand|walk me through|tell me (?:what|how|why|where))\b`)},
	{requestImplement, regexp.MustCompile(`(?i)` + requestTypeLead + `(?:add|implement|fix|change|update|refactor|build|make|create|rename|move|replace|support|wire|migrate|convert|extract)\b`)},
	{requestQuestion, regexp.MustCompile(`(?i)\?\s*$|^\s*(?:what|how|where|which|who|when|is|are|does|do|did|can|could|should|would|will|whats|hows)\b`)},
}

// agentOffer finds the action an agent proposes at the end of its reply, so
// a go-ahead such as "yes" reads as that action.
var agentOffer = regexp.MustCompile(`(?i)(?:want me to|should i|shall i|do you want|would you like me to|i can|ready to|next,? i(?:'ll| will)|proceed (?:with|to))\s+([^?.\n]{3,160})`)

// replyOfferWindow is how much of the end of the agent's reply is searched
// for an offer.
const replyOfferWindow = 600

// classifyRequest names the prompt's request type and where it was read
// from: the prompt itself, or the action the agent's previous reply offered
// when the prompt is only a go-ahead.
func classifyRequest(prompt, reply string) (kind, source string) {
	kind = classifyPrompt(prompt)
	if kind != requestSteering || reply == "" {
		return kind, "prompt"
	}
	if len(reply) > replyOfferWindow {
		reply = reply[len(reply)-replyOfferWindow:]
	}
	offers := agentOffer.FindAllStringSubmatch(reply, -1)
	if len(offers) == 0 {
		return kind, "prompt"
	}
	if offered := classifyPrompt("please " + offers[len(offers)-1][1]); offered != requestSteering && offered != requestQuestion {
		return offered, "reply"
	}
	return kind, "prompt"
}

func classifyPrompt(prompt string) string {
	text := strings.TrimSpace(prompt)
	for _, candidate := range requestTypePatterns {
		if candidate.pattern.MatchString(text) {
			return candidate.kind
		}
	}
	if len(strings.Fields(text)) <= 5 {
		return requestSteering
	}
	return requestImplement
}

// packRuleKey names a pack rule by its pack and key.
type packRuleKey struct{ pack, key string }

// requestTypeRules are each request type's rules, learned from 397 real
// prompts labelled by two models: the rules at least a tenth of a type's
// prompts needed, at most three. Core rules among them are already in
// context and are skipped.
var requestTypeRules = map[string][]packRuleKey{
	requestQuestion:    {{"shared-investigation", "anchor-behavior-claims"}},
	requestInvestigate: {{"shared-investigation", "inspect-run-evidence"}, {"shared-investigation", "anchor-behavior-claims"}, {"shared-investigation", "trace-effective-configuration"}},
	requestImplement:   {{"shared-reviews", "read-callers"}, {"shared-reviews", "review-final-diff"}},
	requestReview:      {{"shared-reviews", "review-against-requirements"}, {"shared-reviews", "trace-reachable-failure"}, {"shared-reviews", "compare-with-base"}},
	requestOperate:     {{"shared-conduct", "confirm-active-target"}, {"shared-conduct", "confirm-destructive-action"}, {"shared-conduct", "report-observed-verification"}},
	requestPlan:        {{"shared-planning", "state-observable-acceptance"}, {"shared-design-review", "compare-viable-designs"}, {"shared-planning", "sequence-real-dependencies"}},
	requestWrite:       {{"shared-security", "runtime-secrets"}, {"shared-conduct", "resolve-material-ambiguity"}, {"shared-conduct", "confirm-destructive-action"}},
}

// requestTypeSelection picks the live, in-scope, non-core pack rules of the
// request type, in the order the type lists them.
func requestTypeSelection(rules []rule, kind, repo string) []rule {
	var picked []rule
	for _, want := range requestTypeRules[kind] {
		index := slices.IndexFunc(rules, func(r rule) bool {
			return r["origin"] == "team_pack" && textField(r["pack"]) == want.pack && textField(r["pack_key"]) == want.key
		})
		if index < 0 {
			continue
		}
		r := rules[index]
		if !inScope(r, repo) || r["status"] != "active" && r["status"] != "core" || isCoreRule(r) {
			continue
		}
		picked = append(picked, r)
	}
	return picked
}

// recordRequestTypeShadow measures what request-type delivery would send
// for this prompt beside what the live mode sent, with the type read by
// the arm: keyword patterns for intent, keyword patterns and the learned
// layers for intent-model. Unlike the keyword arms it runs on trivial
// prompts too, since a go-ahead can carry an action.
func (s *Store) recordRequestTypeShadow(arm, repo, cwd, turnID, prompt, reply string, state sessionState, options selectionOptions, rules []rule, live Selection) []string {
	start := time.Now()
	if rules == nil {
		current, err := s.loadCurrent()
		if err != nil || current == nil {
			return nil
		}
		rules = s.reachableRules(current.Rules.rules, cwd)
	}
	kind, source := classifyRequest(prompt, reply)
	projectLayer := false
	if arm == packShadowIntentModel && !matchesRequestTypePattern(prompt) {
		project, _ := s.loadIntentProjectLayer(intentProjectKey(repo))
		projectLayer = project != nil
		kind, source = predictRequestType(loadGlobalIntentLayer(), project, prompt, reply)
	}
	picked := requestTypeSelection(rules, kind, repo)
	if options.held != nil {
		picked = absentRules(picked, state)
	}
	shadow := explainedSelection(picked, 0, prompt, nil)
	refs := func(selection Selection) (int, []string) {
		var out []string
		count := 0
		for _, r := range selection.rules {
			if r["origin"] != "team_pack" || options.placed[textField(r["id"])].file.Tier != packTierPrompt {
				continue
			}
			count++
			if len(out) < maxShadowRuleRefs {
				out = append(out, digest(textField(r["id"]))[:12])
			}
		}
		return count, out
	}
	livePackRules, liveRuleRefs := refs(live)
	shadowPackRules, shadowRuleRefs := refs(shadow)
	shared := 0
	for _, id := range shadow.RuleIDs {
		if slices.Contains(live.RuleIDs, id) {
			shared++
		}
	}
	fields := map[string]any{
		"live_mode": options.packMode, "shadow_mode": arm, "control": false,
		"turn": state.Turn, "context_epoch": state.Epoch,
		"request_type": kind, "request_type_source": source, "reply_available": reply != "",
		"selection_evaluated": true, "duration_ms": telemetry.Since(start),
		"live_rule_tokens": live.EstimatedTokens, "shadow_rule_tokens": shadow.EstimatedTokens,
		"live_pack_rules": livePackRules, "shadow_pack_rules": shadowPackRules,
		"live_rule_refs": liveRuleRefs, "shadow_rule_refs": shadowRuleRefs,
		"shared_rules": shared, "added_rules": len(shadow.RuleIDs) - shared, "removed_rules": len(live.RuleIDs) - shared,
	}
	if arm == packShadowIntentModel {
		fields["project_layer"] = projectLayer
	}
	if turnID != "" {
		fields["turn_id"] = telemetry.HashSession(turnID)
	}
	telemetry.Record("pack_shadow", fields)
	return shadow.RuleIDs
}
