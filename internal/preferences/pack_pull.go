package preferences

import (
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// Prompt-time pack rules are pulled, pushed or both. Pulled (the
// default), they are not sent with prompts: at session start, and again
// after a compaction, the agent gets a short index of the packs and their
// topics, and reads a pack's rules with `pack show` when its work turns to
// that topic. Pushed, they are matched to each prompt and sent with it.
// The intent and intent-model deliveries keep the pull index and push the
// rules of the request type that arm gives each prompt. The intent-personal
// and rerank deliveries keep it too and send what that arm scores relevant
// (scoredDeliveryArms). Edit-time and core rules are pushed either way. The
// global setting preferences_pack_delivery chooses;
// HUNKYARD_PACK_PROMPT_DELIVERY overrides it.

const (
	packPromptPull = "pull"
	packPromptPush = "push"
)

func packTypesPushed(mode string) bool {
	return mode == packShadowIntent || mode == packShadowIntentModel
}

func packPromptDelivery() string {
	mode, _ := packPromptDeliveryConfig()
	return mode
}

func packPromptDeliveryConfig() (string, []string) {
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	mode := os.Getenv("HUNKYARD_PACK_PROMPT_DELIVERY")
	if !slices.Contains(config.PreferencesPackDeliveryModes, mode) {
		mode = global.PreferencesPackDelivery
	}
	if mode == "" {
		mode = packPromptPull
	}
	return mode, global.PreferencesPackShadow
}

// packIndex is the session-start text that lists the packs whose
// prompt-time rules the agent reads on demand, with the command to read
// them. It is empty when rules are pushed.
func (s *Store) packIndex(repo, cwd string) string {
	if packPromptDelivery() == packPromptPush {
		return ""
	}
	registry := s.loadPackRegistry()
	var lines []string
	for _, name := range registry.promptPacksInScope(repo, func() workingPlace { return s.workingPlace(cwd) }) {
		entry := registry.Packs[name]
		lines = append(lines, fmt.Sprintf("- %s (%s): %s", name, strings.TrimSpace(entry.Emoji+" "+entry.Title), strings.Join(entry.promptTopics(), ", ")))
	}
	if len(lines) == 0 {
		return ""
	}
	return "Rule packs to consult before planning or changing code in their area. When your work touches one, read its rules first with `" + s.packShowCommand("NAME [--topic TOPIC]") + "`:\n" + strings.Join(lines, "\n") + "\n"
}

func (registry packRegistry) promptPacksInScope(repo string, place func() workingPlace) []string {
	names := []string{}
	for _, name := range slices.Sorted(maps.Keys(registry.Packs)) {
		entry := registry.Packs[name]
		if entry.packScopeBlock(repo, place) == "" && len(entry.promptTopics()) > 0 {
			names = append(names, name)
		}
	}
	return names
}

func (entry packEntry) promptTopics() []string {
	topics := []string{}
	for _, file := range entry.Files {
		if file.Tier == packTierPrompt && slices.ContainsFunc(file.Rules, func(id string) bool {
			return !slices.Contains(entry.Muted, id)
		}) {
			topics = append(topics, strings.TrimSuffix(strings.TrimPrefix(file.Name, "reference/"), ".md"))
		}
	}
	return topics
}

func (s *Store) packShowCommand(target string) string {
	binary, err := s.binaryCommand()
	if err != nil {
		binary = "hunkyard"
	}
	command := binary + " preferences pack show " + target
	if s.wording != nil {
		command += " --session " + shellQuote(s.wordingSession)
	}
	if s.config.explicitRoot {
		command += " --root " + shellQuote(s.config.Root)
	}
	return command
}

var workflowPackTopics = []struct {
	pack    string
	topic   string
	pattern *regexp.Regexp
}{
	{"shared-design-review", "review-questions", regexp.MustCompile(`(?i)\b(?:design review|review (?:the |this )?(?:design|proposal|implementation plan))\b`)},
	{"shared-planning", "requirements", regexp.MustCompile(`(?i)\b(?:acceptance criteria|gather requirements|define requirements|refine requirements|feature requirements|implementation plan|(?:software|engineering|development) planning)\b`)},
	{"shared-planning", "work-breakdown", regexp.MustCompile(`(?i)\b(?:work breakdown|break down (?:the |this )?(?:work|feature|project))\b`)},
	{"shared-issue-management", "triage", regexp.MustCompile(`(?i)\b(?:issue triage|issue management|triage (?:a |an |the |this |these |open )?(?:issues?|bugs?|reports?))\b`)},
	{"shared-teamwork", "coordination", regexp.MustCompile(`(?i)\b(?:team manag(?:e|ement)|team coordination|team handoff|engineering handoff)\b`)},
	{"shared-investigation", "debugging", regexp.MustCompile(`(?i)\b(?:root cause|debug (?:the |this )?(?:failure|crash|hang|regression)|diagnose (?:the |this )?(?:failure|crash|hang|regression))\b`)},
	{"shared-delivery", "rollout", regexp.MustCompile(`(?i)\b(?:staged rollout|canary release|rollback plan|release readiness)\b`)},
	{"shared-reliability", "incident-response", regexp.MustCompile(`(?i)\b(?:incident response|production incident|incident postmortem)\b`)},
	{"shared-maintenance", "upgrades-and-retirement", regexp.MustCompile(`(?i)\b(?:dependency upgrade|deprecation plan|service retirement)\b`)},
	{"shared-accessibility", "keyboard-and-focus", regexp.MustCompile(`(?i)\b(?:keyboard navigation|keyboard accessibility|focus order)\b`)},
}

type packHintDecision struct {
	outcome string
	reasons map[string]int
	packs   map[string]int
	text    string
}

func (s *Store) evaluatePackHints(prompt, repo, cwd, mode string, measure bool) packHintDecision {
	decision := packHintDecision{outcome: "no_match"}
	if mode == packPromptPush {
		decision.outcome = "push_mode"
		return decision
	}
	if prompt == "" {
		decision.outcome = "empty_prompt"
		return decision
	}

	var commands []string
	var registry packRegistry
	place := sync.OnceValue(func() workingPlace { return s.workingPlace(cwd) })
	if measure {
		decision.reasons = map[string]int{}
		decision.packs = map[string]int{}
	}
	for _, workflow := range workflowPackTopics {
		if !workflow.pattern.MatchString(prompt) {
			continue
		}
		if len(commands) == 3 {
			if !measure {
				break
			}
			decision.reasons["hint_limit"]++
			continue
		}
		if registry.Packs == nil {
			registry = s.loadPackRegistry()
		}
		entry, ok := registry.Packs[workflow.pack]
		reason := "pack_missing"
		if ok {
			reason = entry.promptTopicBlock(workflow.topic, repo, place)
		}
		if reason != "" {
			decision.outcome = "blocked"
			if measure {
				decision.reasons[reason]++
			}
			continue
		}
		commands = append(commands, "- `"+s.packShowCommand(workflow.pack+" --topic "+workflow.topic)+"`")
		if measure {
			decision.packs[telemetry.PackLabel(workflow.pack, gitOf(entry.Source))]++
		}
	}
	if len(commands) > 0 {
		decision.outcome = "emitted"
		decision.text = "Pack topics for this request:\n" + strings.Join(commands, "\n") + "\n"
	}
	return decision
}

func (decision packHintDecision) record(mode, turnID string, state sessionState, start time.Time) {
	fields := map[string]any{
		"outcome": decision.outcome, "pack_mode": mode, "matcher_revision": 1,
		"duration_ms": telemetry.Since(start), "turn": state.Turn, "context_epoch": state.Epoch,
	}
	if turnID != "" {
		fields["turn_id"] = telemetry.HashSession(turnID)
	}
	if len(decision.reasons) > 0 {
		fields["blocked_candidates"] = decision.reasons
	}
	if len(decision.packs) > 0 {
		fields["hint_tokens"] = estimatedTokens(decision.text)
		telemetry.Record("pack_hint", map[string]any{"packs": decision.packs})
	}
	telemetry.Record("pack_hint_decision", fields)
}

func (entry packEntry) packScopeBlock(repo string, place func() workingPlace) string {
	if entry.Disabled {
		return "pack_disabled"
	}
	if entry.Scope == "repository" && entry.RepoKey != repo {
		return "repository_scope"
	}
	if len(entry.Reach) > 0 {
		location := place()
		if !slices.ContainsFunc(entry.Reach, func(reach packReach) bool { return reach.covers(location) }) {
			return "outside_reach"
		}
	}
	return ""
}

func (entry packEntry) promptTopicBlock(topic, repo string, place func() workingPlace) string {
	if reason := entry.packScopeBlock(repo, place); reason != "" {
		return reason
	}
	for _, file := range entry.Files {
		if file.Tier == packTierPrompt && file.Name == "reference/"+topic+".md" {
			if slices.ContainsFunc(file.Rules, func(id string) bool { return !slices.Contains(entry.Muted, id) }) {
				return ""
			}
			return "topic_muted"
		}
	}
	return "topic_missing"
}

// showPack is the text of a pack's prompt-time rules, optionally one
// topic, as the agent reads them. Muted rules and those overruled in the
// current repository are left out.
func (s *Store) showPack(name, topic string) (string, error) {
	entry, known := s.loadPackRegistry().Packs[name]
	if !known && !strings.HasPrefix(name, "shared-") {
		name = "shared-" + name
		entry, known = s.loadPackRegistry().Packs[name]
	}
	if !known {
		return "", fmt.Errorf("no installed pack named %s", name)
	}
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return "", err
	}
	repo, _ := RepositoryKey(".")
	byID := map[string]rule{}
	for _, r := range withoutOverruled(s.reworded(current.Rules.rules), repo) {
		byID[textField(r["id"])] = r
	}
	var text strings.Builder
	var shown []rule
	for _, file := range entry.Files {
		short := strings.TrimSuffix(strings.TrimPrefix(file.Name, "reference/"), ".md")
		if file.Tier != packTierPrompt || topic != "" && short != topic {
			continue
		}
		fmt.Fprintf(&text, "%s · %s:\n", strings.TrimSpace(entry.Emoji+" "+entry.Title), short)
		for _, id := range file.Rules {
			if r, ok := byID[id]; ok && r["status"] == "active" {
				text.WriteString(personaBullet(r))
				shown = append(shown, r)
			}
		}
	}
	if text.Len() == 0 {
		return "", fmt.Errorf("pack %s has no topic %q", name, topic)
	}
	s.recordPackRead(name, topic, gitOf(entry.Source), Selection{rules: shown, EstimatedTokens: estimatedTokens(text.String())})
	return text.String(), nil
}
