package telemetry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
)

type UsageSummary struct {
	Hunkyard          string                      `json:"hunkyard"`
	OS                string                      `json:"os"`
	Arch              string                      `json:"arch"`
	Install           string                      `json:"install"`
	From              string                      `json:"from"`
	To                string                      `json:"to"`
	Counts            map[string]int              `json:"counts"`
	Delivery          map[string]*deliveryUsage   `json:"delivery"`
	Packs             map[string]*packUsage       `json:"packs"`
	PackHintDecisions map[string]int              `json:"pack_hint_decisions,omitempty"`
	PackHintBlocks    map[string]int              `json:"pack_hint_blocks,omitempty"`
	ToolResults       map[string]map[string]int   `json:"tool_results,omitempty"`
	ModelRequests     *modelRequestUsage          `json:"model_requests,omitempty"`
	PackShadow        map[string]*packShadowUsage `json:"pack_shadow,omitempty"`
	// PromptChoices is keyed by delivery and choice, and RuleCoverage by
	// those and whether the rules are the user's own or a pack's.
	PromptChoices map[string]*promptChoiceUsage `json:"prompt_choices,omitempty"`
	RuleCoverage  map[string]*ruleCoverageUsage `json:"rule_coverage,omitempty"`
}

type deliveryUsage struct {
	Events          int `json:"events"`
	WithRules       int `json:"with_rules"`
	Rules           int `json:"rules"`
	RestoredRules   int `json:"restored_rules"`
	EstimatedTokens int `json:"estimated_tokens"`
	WithOmissions   int `json:"with_omissions"`
	OmittedRules    int `json:"omitted_rules"`
}

type modelRequestUsage struct {
	Outcomes       map[string]int   `json:"outcomes"`
	WithTokenUsage int              `json:"with_token_usage"`
	Tokens         map[string]int64 `json:"tokens,omitempty"`
}

type packUsage struct {
	Suggested         int            `json:"suggested"`
	Deliveries        int            `json:"deliveries"`
	Rules             int            `json:"rules"`
	EstimatedTokens   int            `json:"estimated_tokens"`
	Reads             int            `json:"reads"`
	TopicReads        int            `json:"topic_reads"`
	WholePackReads    int            `json:"whole_pack_reads"`
	UnknownScopeReads int            `json:"unknown_scope_reads"`
	AttributedReads   int            `json:"attributed_reads"`
	Topics            map[string]int `json:"topics,omitempty"`
}

type promptChoiceUsage struct {
	Prompts          int `json:"prompts"`
	HeldBack         int `json:"held_back"`
	HeldBackUnjudged int `json:"held_back_unjudged"`
}

type ruleCoverageUsage struct {
	Prompts   int `json:"prompts"`
	Needed    int `json:"needed"`
	InContext int `json:"in_context"`
}

type packShadowUsage struct {
	Evaluations          int            `json:"evaluations"`
	SelectionEvaluations int            `json:"selection_evaluations"`
	LivePackRules        int            `json:"live_pack_rules"`
	ShadowPackRules      int            `json:"shadow_pack_rules"`
	AddedRules           int            `json:"added_rules"`
	RemovedRules         int            `json:"removed_rules"`
	LiveRuleTokens       int            `json:"live_rule_tokens"`
	ShadowRuleTokens     int            `json:"shadow_rule_tokens"`
	LiveHintTokens       int            `json:"live_hint_tokens"`
	ShadowHintTokens     int            `json:"shadow_hint_tokens"`
	HintOutcomes         map[string]int `json:"hint_outcomes"`
}

func newUsageSummary(files []eventFile) UsageSummary {
	summary := UsageSummary{
		Hunkyard: buildinfo.Version,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		Install:  buildinfo.InstallSource(),
		Counts:   map[string]int{},
		Delivery: map[string]*deliveryUsage{},
		Packs:    map[string]*packUsage{},
	}
	if len(files) > 0 {
		summary.From, summary.To = files[0].date, files[len(files)-1].date
	}
	return summary
}

func Summarize(days int) (UsageSummary, error) {
	files := listEventFiles(days)
	summary := newUsageSummary(files)
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(Dir(), file.name))
		if err != nil {
			return UsageSummary{}, err
		}
		if err := summary.addFile(file.name, data); err != nil {
			return UsageSummary{}, err
		}
	}
	return summary, nil
}

func (s *UsageSummary) addFile(name string, data []byte) error {
	if filepath.Ext(name) == ".gz" {
		events, err := gunzip(data)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		data = events
	}
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		if len(line) > 0 {
			s.addEvent(line)
		}
	}
	return nil
}

func (s *UsageSummary) addEvent(line []byte) {
	var event struct {
		packShadowObservation
		Kind       string           `json:"kind"`
		Trigger    string           `json:"trigger"`
		Rules      int              `json:"rules"`
		Tokens     int              `json:"tokens"`
		Omitted    int              `json:"omitted"`
		Restored   int              `json:"restored"`
		Session    string           `json:"session"`
		Scope      string           `json:"pack_read_scope"`
		Topic      string           `json:"pack_topic"`
		Category   string           `json:"category"`
		Outcome    string           `json:"outcome"`
		TokenUsage map[string]int64 `json:"token_usage"`
		Hints      map[string]int   `json:"packs"`
		HintBlocks map[string]int   `json:"blocked_candidates"`
		ByPack     map[string]struct {
			Rules  int `json:"rules"`
			Tokens int `json:"tokens"`
		} `json:"by_pack"`
	}
	if json.Unmarshal(line, &event) != nil || event.Kind == "" {
		return
	}
	s.Counts[event.Kind]++
	switch event.Kind {
	case "tool_result":
		s.countToolResult(event.Category, event.Outcome)
		return
	case "model_request":
		s.countModelRequest(event.Outcome, event.TokenUsage)
		return
	case "pack_shadow":
		s.countPackShadow(event.packShadowObservation)
		return
	case "prompt_choice", "rule_coverage":
		s.countPromptRules(event.Kind, line)
		return
	case "pack_hint_decision":
		s.countPackHintDecision(event.Outcome, event.HintBlocks)
		return
	case "pack_hint":
		s.countPackHints(event.Hints)
		return
	}
	if event.Kind != "delivery" || event.Trigger == "" {
		return
	}
	delivery := s.delivery(event.Trigger)
	delivery.Events++
	delivery.Rules += event.Rules
	delivery.RestoredRules += event.Restored
	delivery.EstimatedTokens += event.Tokens
	delivery.OmittedRules += event.Omitted
	if event.Rules > 0 {
		delivery.WithRules++
	}
	if event.Omitted > 0 {
		delivery.WithOmissions++
	}
	for name, contribution := range event.ByPack {
		pack := s.pack(name)
		pack.Deliveries++
		pack.Rules += contribution.Rules
		pack.EstimatedTokens += contribution.Tokens
		if event.Trigger == "pack_show" {
			pack.recordRead(event.Scope, event.Topic, event.Session != "")
		}
	}
}

func (s *UsageSummary) countPromptRules(kind string, line []byte) {
	var event struct {
		ruleCoverageUsage
		Delivery         string `json:"delivery"`
		Choice           string `json:"choice"`
		Layer            string `json:"layer"`
		HeldBack         int    `json:"held_back"`
		HeldBackUnjudged int    `json:"held_back_unjudged"`
	}
	if json.Unmarshal(line, &event) != nil || event.Delivery == "" {
		return
	}
	key := event.Delivery + ":" + event.Choice
	if kind == "rule_coverage" {
		if s.RuleCoverage == nil {
			s.RuleCoverage = map[string]*ruleCoverageUsage{}
		}
		key += ":" + event.Layer
		if s.RuleCoverage[key] == nil {
			s.RuleCoverage[key] = &ruleCoverageUsage{}
		}
		s.RuleCoverage[key].Prompts += event.Prompts
		s.RuleCoverage[key].Needed += event.Needed
		s.RuleCoverage[key].InContext += event.InContext
		return
	}
	if s.PromptChoices == nil {
		s.PromptChoices = map[string]*promptChoiceUsage{}
	}
	if s.PromptChoices[key] == nil {
		s.PromptChoices[key] = &promptChoiceUsage{}
	}
	s.PromptChoices[key].Prompts++
	s.PromptChoices[key].HeldBack += event.HeldBack
	s.PromptChoices[key].HeldBackUnjudged += event.HeldBackUnjudged
}

type packShadowObservation struct {
	LiveMode           string `json:"live_mode"`
	ShadowMode         string `json:"shadow_mode"`
	HintOutcome        string `json:"hint_outcome"`
	SelectionEvaluated bool   `json:"selection_evaluated"`
	LivePackRules      int    `json:"live_pack_rules"`
	ShadowPackRules    int    `json:"shadow_pack_rules"`
	AddedRules         int    `json:"added_rules"`
	RemovedRules       int    `json:"removed_rules"`
	LiveRuleTokens     int    `json:"live_rule_tokens"`
	ShadowRuleTokens   int    `json:"shadow_rule_tokens"`
	LiveHintTokens     int    `json:"live_hint_tokens"`
	ShadowHintTokens   int    `json:"hint_tokens"`
}

func (s *UsageSummary) countPackShadow(event packShadowObservation) {
	if event.LiveMode == "" || event.ShadowMode == "" {
		return
	}
	if s.PackShadow == nil {
		s.PackShadow = map[string]*packShadowUsage{}
	}
	key := event.LiveMode + ":" + event.ShadowMode
	comparison := s.PackShadow[key]
	if comparison == nil {
		comparison = &packShadowUsage{HintOutcomes: map[string]int{}}
		s.PackShadow[key] = comparison
	}
	comparison.Evaluations++
	if event.SelectionEvaluated {
		comparison.SelectionEvaluations++
	}
	comparison.LivePackRules += event.LivePackRules
	comparison.ShadowPackRules += event.ShadowPackRules
	comparison.AddedRules += event.AddedRules
	comparison.RemovedRules += event.RemovedRules
	comparison.LiveRuleTokens += event.LiveRuleTokens
	comparison.ShadowRuleTokens += event.ShadowRuleTokens
	comparison.LiveHintTokens += event.LiveHintTokens
	comparison.ShadowHintTokens += event.ShadowHintTokens
	comparison.HintOutcomes[event.HintOutcome]++
}

func (s *UsageSummary) countPackHints(packs map[string]int) {
	for name, count := range packs {
		s.pack(name).Suggested += count
	}
}

func (s *UsageSummary) countPackHintDecision(outcome string, blocks map[string]int) {
	if outcome == "" {
		return
	}
	if s.PackHintDecisions == nil {
		s.PackHintDecisions = map[string]int{}
	}
	s.PackHintDecisions[outcome]++
	for reason, count := range blocks {
		if s.PackHintBlocks == nil {
			s.PackHintBlocks = map[string]int{}
		}
		s.PackHintBlocks[reason] += count
	}
}

func (p *packUsage) recordRead(scope, topic string, attributed bool) {
	p.Reads++
	if attributed {
		p.AttributedReads++
	}
	switch scope {
	case "topic":
		p.TopicReads++
		if topic != "" {
			if p.Topics == nil {
				p.Topics = map[string]int{}
			}
			p.Topics[topic]++
		}
	case "whole_pack":
		p.WholePackReads++
	default:
		p.UnknownScopeReads++
	}
}

func (s *UsageSummary) delivery(trigger string) *deliveryUsage {
	if s.Delivery[trigger] == nil {
		s.Delivery[trigger] = &deliveryUsage{}
	}
	return s.Delivery[trigger]
}

func (s *UsageSummary) pack(name string) *packUsage {
	if s.Packs[name] == nil {
		s.Packs[name] = &packUsage{}
	}
	return s.Packs[name]
}

func (s *UsageSummary) countToolResult(category, outcome string) {
	if category == "" || outcome == "" {
		return
	}
	if s.ToolResults == nil {
		s.ToolResults = map[string]map[string]int{}
	}
	if s.ToolResults[category] == nil {
		s.ToolResults[category] = map[string]int{}
	}
	s.ToolResults[category][outcome]++
}

func (s *UsageSummary) countModelRequest(outcome string, tokens map[string]int64) {
	if outcome == "" {
		return
	}
	if s.ModelRequests == nil {
		s.ModelRequests = &modelRequestUsage{Outcomes: map[string]int{}, Tokens: map[string]int64{}}
	}
	s.ModelRequests.Outcomes[outcome]++
	if len(tokens) == 0 {
		return
	}
	s.ModelRequests.WithTokenUsage++
	for key, count := range tokens {
		s.ModelRequests.Tokens[key] += count
	}
}
