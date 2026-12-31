package config

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestTheJobsOfBothAgentsHaveTheirOwnModels(t *testing.T) {
	cfg, warned := loadCapturingStderr(t, `{"agent_models": {"review_chat": {"claude": "claude-opus-5-6", "codex": "two words"}, "rule_learning": {"codex": "gpt-new"}}}`)
	got := []string{
		cfg.AgentModels.ReviewChatOn("claude"), cfg.AgentModels.ReviewChatOn("codex"),
		cfg.AgentModels.RuleLearningOn("claude"), cfg.AgentModels.RuleLearningOn("codex"),
	}
	if want := []string{"claude-opus-5-6", "gpt-6.1-sol", "claude-sonnet-5-5", "gpt-new"}; !slices.Equal(got, want) {
		t.Errorf("models %v, want %v", got, want)
	}
	if !strings.Contains(warned, "agent_models.review_chat.codex") {
		t.Errorf("warned %q", warned)
	}
}

func TestARepositoryCannotChooseTheModelsOfJobs(t *testing.T) {
	project := Config{AgentModels: AgentModels{ReviewChat: HostModels{Claude: "claude-opus-5-6"}}}
	if merged := mergeConfigs(Config{}, project, ConfigPresence{}); merged.AgentModels != (AgentModels{}) {
		t.Errorf("merged %+v", merged.AgentModels)
	}
}

func TestCodexSaysWhichModelsItOffers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake codex is a shell script")
	}
	builtIn := maps.Clone(AdviserModels)
	t.Cleanup(func() { AdviserModels = builtIn; clear(ModelNotes) })
	folder := t.TempDir()
	t.Setenv("PATH", folder)
	answer := func(script string) {
		if err := os.WriteFile(filepath.Join(folder, "codex"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		LoadCodexModels()
	}
	for _, script := range []string{"exit 2", "echo not JSON", `echo '{"models":[]}'`} {
		if answer(script); !slices.Equal(AdviserModels["codex"], builtIn["codex"]) {
			t.Errorf("after %q: %v", script, AdviserModels["codex"])
		}
	}
	answer(`echo '{"models":[{"slug":"gpt-new","description":"The newest.","visibility":"list"},{"slug":"gpt-internal","visibility":"hide"}]}'`)
	if !slices.Equal(AdviserModels["codex"], []string{"gpt-new"}) || ModelNotes["gpt-new"] != "The newest." {
		t.Errorf("models %v, notes %v", AdviserModels["codex"], ModelNotes)
	}
	if !slices.Equal(AdviserModels["claude"], builtIn["claude"]) {
		t.Errorf("claude: %v", AdviserModels["claude"])
	}
}
