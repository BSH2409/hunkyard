package preferences

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLanguageRulesLoadOnlyWhereTheirLanguageIsInPlay(t *testing.T) {
	ruleFor := func(directive, scopeKind string, surfaces ...string) rule {
		scope := map[string]any{"kind": scopeKind, "repo_key": nil}
		if scopeKind == "repository" {
			scope["repo_key"] = "shop-a1b2c3d4e5f6"
		}
		r := newRule(directive, scope, surfaces, "feedback", fixedNow)
		r["status"] = "active"
		return r
	}
	rubyNaming := ruleFor("Name value modules for what the values are.", "global", "naming", "ruby")
	shopNaming := ruleFor("Root-qualify other classes with a leading ::.", "repository", "naming", "ruby")
	naming := ruleFor("Name a value for the role it plays.", "global", "naming")
	rules := []rule{rubyNaming, shopNaming, naming}
	tests := []struct {
		name      string
		prompt    string
		languages []string
		want      []rule
	}{
		{name: "go repository", prompt: "rename the selector helper", want: []rule{shopNaming, naming}},
		{name: "ruby repository", prompt: "rename the selector helper", languages: []string{"ruby"}, want: rules},
		{name: "prompt names the language", prompt: "rename the helper in the rails app", want: rules},
		{name: "another language's repository", prompt: "rename the selector helper", languages: []string{"wordpress"}, want: []rule{shopNaming, naming}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := selectPersona(rules, tc.prompt, "shop-a1b2c3d4e5f6", selectionOptions{repoLanguages: tc.languages}).RuleIDs
			var want []string
			for _, r := range tc.want {
				want = append(want, textField(r["id"]))
			}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("selected %v, want %v", got, want)
			}
		})
	}
}

func TestRepositoryLanguagesReadTheRepositoryRoot(t *testing.T) {
	tests := []struct {
		name  string
		files []string
		want  []string
	}{
		{name: "go", files: []string{"go.mod"}},
		{name: "ruby", files: []string{"Gemfile"}, want: []string{"ruby"}},
		{name: "rails", files: []string{"Gemfile", "config/application.rb"}, want: []string{"ruby", "rails"}},
		{name: "wordpress", files: []string{"wp-content/themes/.keep"}, want: []string{"wordpress"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, name := range append(tc.files, ".git/HEAD", "app/models/.keep") {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, name), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := repositoryLanguages(filepath.Join(root, "app", "models")); !slices.Equal(got, tc.want) {
				t.Fatalf("repositoryLanguages = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestExplicitLanguageRulesStayInTheRepositoryTheyCameFrom(t *testing.T) {
	repo := t.TempDir()
	gitCommand(t, repo, "init", "-q")
	key, err := RepositoryKey(repo)
	if err != nil || key == "" {
		t.Fatalf("RepositoryKey = %q, %v", key, err)
	}
	tests := []struct {
		name       string
		surfaces   []string
		cwd        string
		wantScope  map[string]any
		wantReason string
	}{
		{name: "language rule from a repository", surfaces: []string{"naming", "ruby"}, cwd: repo, wantScope: map[string]any{"kind": "repository", "repo_key": key}, wantReason: "language_rule_scoped_to_repository"},
		{name: "general rule from a repository", surfaces: []string{"naming"}, cwd: repo, wantScope: map[string]any{"kind": "global", "repo_key": nil}},
		{name: "language rule outside any repository", surfaces: []string{"naming", "ruby"}, wantScope: map[string]any{"kind": "global", "repo_key": nil}},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			directive := fmt.Sprintf("Name value modules for what the values are (%d).", i)
			result, err := s.Capture(CaptureInput{Feedback: directive, Directive: directive, Scope: "global", Surfaces: tc.surfaces, CWD: tc.cwd, Explicit: true, Source: "review", SessionID: "seed", TurnID: "seed"})
			if err != nil || result.Action != "activated" || result.Reason != tc.wantReason {
				t.Fatalf("Capture = %+v, %v", result, err)
			}
			current, err := s.loadCurrent()
			if err != nil {
				t.Fatal(err)
			}
			learned := current.Rules.rules[slices.IndexFunc(current.Rules.rules, func(r rule) bool { return r["id"] == result.RuleID })]
			if !sameValue(learned["scope"], tc.wantScope) {
				t.Fatalf("scope = %v, want %v", learned["scope"], tc.wantScope)
			}
			observations, _ := mapArray(learned["observations"])
			if wantRepo := map[bool]any{true: key, false: nil}[tc.cwd != ""]; len(observations) != 1 || observations[0]["repo_key"] != wantRepo {
				t.Fatalf("observation repository = %v, want %v", observations, wantRepo)
			}
		})
	}
}
