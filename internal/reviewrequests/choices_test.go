//go:build !windows

package reviewrequests

import (
	"context"
	"slices"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/tools"
)

func TestTheAccountsOfGHCanBePicked(t *testing.T) {
	startGitHub(t, fakeGitHub{Tokens: map[string]string{"octocat": "token-octocat", "octocat-work": ""}})
	choices, err := AccountChoices(context.Background())
	want := []tools.Choice{{Value: "octocat"}, {Value: "octocat-work", Detail: "needs gh auth login"}}
	if err != nil || !slices.Equal(choices, want) {
		t.Errorf("%+v, %v", choices, err)
	}
}

func TestOwnersComeBeforeTheirRepositories(t *testing.T) {
	startGitHub(t, fakeGitHub{Viewers: map[string]fakeViewer{
		"octocat":      {Repositories: []string{"octocat/shop", "example/cart"}},
		"octocat-work": {Organizations: []string{"example", "empty-org"}, Repositories: []string{"example/site", "example/cart", "elsewhere/tool"}},
	}})
	choices, err := RepositoryChoices(context.Background(), []string{"octocat", "octocat-work"})
	want := []tools.Choice{
		{Value: "octocat/*", Detail: "everything there, 1 repository now"},
		{Value: "octocat-work/*", Detail: "everything there, 0 repositories now"},
		{Value: "example/*", Detail: "everything there, 2 repositories now"},
		{Value: "empty-org/*", Detail: "everything there, 0 repositories now"},
		{Value: "octocat/shop"}, {Value: "example/cart"}, {Value: "example/site"}, {Value: "elsewhere/tool"},
	}
	if err != nil || !slices.Equal(choices, want) {
		t.Errorf("%+v, %v", choices, err)
	}
}

func TestOneSignedOutAccountStillLeavesTheOthersToPick(t *testing.T) {
	startGitHub(t, fakeGitHub{Tokens: map[string]string{"octocat": "token-octocat"}, Viewers: map[string]fakeViewer{"octocat": {Repositories: []string{"octocat/shop"}}}})
	choices, err := RepositoryChoices(context.Background(), []string{"octocat-work", "octocat"})
	if err == nil || len(choices) != 2 {
		t.Errorf("%+v, %v", choices, err)
	}
}

func TestTheModelsOfAnAgentStartWithItsDefault(t *testing.T) {
	builtIn := config.AdviserModels["codex"]
	t.Cleanup(func() { config.AdviserModels["codex"] = builtIn; clear(config.ModelNotes) })
	codex := startAgent(t, "codex")
	codex.answer("models", "an older Codex has no such command")
	if choices := ModelChoices("codex", "gpt-6.2-sol"); len(choices) != len(builtIn) || choices[0] != (tools.Choice{Value: "gpt-6.2-sol", Detail: "default"}) {
		t.Errorf("without an answer: %+v", choices)
	}
	codex.answer("models", `{"models":[{"slug":"gpt-new","description":"The newest.","visibility":"list"},{"slug":"gpt-internal","visibility":"hide"},{"slug":"gpt-6.2-sol","description":"Everyday work.","visibility":"list"}]}`)
	want := []tools.Choice{{Value: "gpt-6.2-sol", Detail: "default. Everyday work."}, {Value: "gpt-new", Detail: "The newest."}}
	if choices := ModelChoices("codex", "gpt-6.2-sol"); !slices.Equal(choices, want) {
		t.Errorf("codex: %+v", choices)
	}
	if choices := ModelChoices("claude", "claude-opus-5-5"); len(choices) < 2 || choices[0] != (tools.Choice{Value: "claude-opus-5-5", Detail: "default"}) {
		t.Errorf("claude: %+v", choices)
	}
}
