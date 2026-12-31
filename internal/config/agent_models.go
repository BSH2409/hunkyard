package config

import (
	"cmp"
	"context"
	"encoding/json"
	"os/exec"
	"time"
)

// AgentModels are the models of the jobs that run on whichever agent takes part, so
// each job has one for Claude Code and one for Codex.
type AgentModels struct {
	ReviewChat   HostModels `json:"review_chat,omitzero"`
	RuleLearning HostModels `json:"rule_learning,omitzero"`
}

type HostModels struct {
	Claude string `json:"claude,omitempty"`
	Codex  string `json:"codex,omitempty"`
}

func (m HostModels) on(host string) string {
	return map[string]string{"claude": m.Claude, "codex": m.Codex}[host]
}

// Claude Code reads haiku as the latest Haiku.
var reviewChatDefaults = HostModels{Claude: "haiku", Codex: "gpt-6.1-sol"}

func (m AgentModels) ReviewChatOn(host string) string {
	return cmp.Or(m.ReviewChat.on(host), reviewChatDefaults.on(host))
}

func (m AgentModels) RuleLearningOn(host string) string {
	return cmp.Or(m.RuleLearning.on(host), AdviserDefault(AdviserResolve, host).Model)
}

func checkedAgentModels(m AgentModels, path string) AgentModels {
	for name, model := range map[string]*string{
		"review_chat.claude": &m.ReviewChat.Claude, "review_chat.codex": &m.ReviewChat.Codex,
		"rule_learning.claude": &m.RuleLearning.Claude, "rule_learning.codex": &m.RuleLearning.Codex,
	} {
		if *model != "" && !ValidAdviserModel(*model) {
			warnf("invalid agent_models.%s %q in %s (letters, digits, '.', '-', '_' and ':' only); using the default", name, *model, path)
			*model = ""
		}
	}
	return m
}

// LoadCodexModels puts the models that the installed Codex offers this user in
// AdviserModels, in place of the built-in ones. Those stay when Codex does not
// answer. Claude Code has no command that lists its models. Screens call it before
// they start, because AdviserModels has no lock.
func LoadCodexModels() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "codex", "debug", "models").Output()
	if err != nil {
		return
	}
	var catalog struct {
		Models []struct{ Slug, Description, Visibility string }
	}
	if json.Unmarshal(output, &catalog) != nil {
		return
	}
	var offered []string
	for _, model := range catalog.Models {
		if model.Visibility == "list" && ValidAdviserModel(model.Slug) {
			offered = append(offered, model.Slug)
			ModelNotes[model.Slug] = model.Description
		}
	}
	if len(offered) > 0 {
		AdviserModels["codex"] = offered
	}
}
