package preferences

import (
	"regexp"
	"slices"
	"strings"
)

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

const requestTypeLead = `(?:^|[.;!?\n]\s*|\b(?:lets|let's|let us|please|pls|go ahead and|can you|could you|now|then|and|also|just|yes|yeah|yep|ok|okay|sure),?\s+)`

type requestTypePattern struct {
	kind    string
	pattern *regexp.Regexp
}

// Order matters: the first match wins. The review verb accepts common
// misspellings.
var requestTypePatterns = []requestTypePattern{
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

var agentOffer = regexp.MustCompile(`(?i)(?:want me to|should i|shall i|do you want|would you like me to|i can|ready to|next,? i(?:'ll| will)|proceed (?:with|to))\s+([^?.\n]{3,160})`)

const replyOfferWindow = 600

// A bare go-ahead takes the type of the action the agent's reply offered.
func classifyRequest(prompt, reply string) (kind, source string) {
	kind = classifyPrompt(prompt)
	if kind != requestSteering {
		return kind, "prompt"
	}
	if offer := replyOffer(reply); offer != "" {
		if offered := classifyPrompt("please " + offer); offered != requestSteering && offered != requestQuestion {
			return offered, "reply"
		}
	}
	return kind, "prompt"
}

func classifyPrompt(prompt string) string {
	if kind, matched := matchedRequestType(prompt); matched {
		return kind
	}
	if len(strings.Fields(prompt)) <= 5 {
		return requestSteering
	}
	return requestImplement
}

func matchedRequestType(prompt string) (kind string, matched bool) {
	text := strings.TrimSpace(prompt)
	for _, candidate := range requestTypePatterns {
		if candidate.pattern.MatchString(text) {
			return candidate.kind, true
		}
	}
	return "", false
}

// replyTail is the end of a reply, where an agent makes its offer.
func replyTail(reply string) string { return reply[max(0, len(reply)-replyOfferWindow):] }

func replyOffer(reply string) string {
	offers := agentOffer.FindAllStringSubmatch(replyTail(reply), -1)
	if len(offers) == 0 {
		return ""
	}
	return offers[len(offers)-1][1]
}

type packRuleKey struct{ pack, key string }

// Learned from labelled prompts: the rules at least a tenth of a type's
// prompts needed, at most three per type.
var requestTypeRules = map[string][]packRuleKey{
	requestQuestion:    {{"shared-investigation", "anchor-behavior-claims"}},
	requestInvestigate: {{"shared-investigation", "inspect-run-evidence"}, {"shared-investigation", "anchor-behavior-claims"}, {"shared-investigation", "trace-effective-configuration"}},
	requestImplement:   {{"shared-reviews", "read-callers"}, {"shared-reviews", "review-final-diff"}},
	requestReview:      {{"shared-reviews", "review-against-requirements"}, {"shared-reviews", "trace-reachable-failure"}, {"shared-reviews", "compare-with-base"}},
	requestOperate:     {{"shared-conduct", "confirm-active-target"}, {"shared-conduct", "confirm-destructive-action"}, {"shared-conduct", "report-observed-verification"}},
	requestPlan:        {{"shared-planning", "state-observable-acceptance"}, {"shared-design-review", "compare-viable-designs"}, {"shared-planning", "sequence-real-dependencies"}},
	requestWrite:       {{"shared-security", "runtime-secrets"}, {"shared-conduct", "resolve-material-ambiguity"}, {"shared-conduct", "confirm-destructive-action"}},
}

func rulesForRequestType(rules []rule, kind, repo string) []rule {
	var picked []rule
	for _, want := range requestTypeRules[kind] {
		index := slices.IndexFunc(rules, func(r rule) bool {
			return r["origin"] == "team_pack" && textField(r["pack"]) == want.pack && textField(r["pack_key"]) == want.key
		})
		if index < 0 {
			continue
		}
		r := rules[index]
		if !inScope(r, repo) || !isActiveRule(r) || isCoreRule(r) {
			continue
		}
		picked = append(picked, r)
	}
	return picked
}
