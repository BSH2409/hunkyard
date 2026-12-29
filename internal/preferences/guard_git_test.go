package preferences

import (
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/shellscript"
)

func firstGitAction(command string) (gitAction, bool) {
	if actions := gitActions(command); len(actions) > 0 {
		return actions[0], true
	}
	return gitAction{}, false
}

func TestGitActions(t *testing.T) {
	tests := []struct {
		command string
		ok      bool
		want    gitAction
	}{
		{`git commit -m "x"`, true, gitAction{Verb: "commit", Message: "x"}},
		{`git -C /r commit -am "x"`, true, gitAction{Verb: "commit", Dir: "/r", Message: "x", All: true}},
		{`cd /r && git commit -m a -m b`, true, gitAction{Verb: "commit", Dir: "/r", Message: "a\n\nb"}},
		{`git commit --message="fix; it"`, true, gitAction{Verb: "commit", Message: "fix; it"}},
		{`GIT_AUTHOR_NAME=x git push origin main`, true, gitAction{Verb: "push"}},
		{`go test ./... && git push`, true, gitAction{Verb: "push"}},
		{`echo "git commit"`, false, gitAction{}},
		{`grep commit file`, false, gitAction{}},
		{`git status`, false, gitAction{}},
	}
	for _, tt := range tests {
		got, ok := firstGitAction(tt.command)
		if ok != tt.ok || ok && (got.Verb != tt.want.Verb || got.Dir != tt.want.Dir || got.Message != tt.want.Message || got.All != tt.want.All) {
			t.Errorf("firstGitAction(%q) = %+v, %v; want %+v, %v", tt.command, got, ok, tt.want, tt.ok)
		}
	}
}

func TestGlobMatchesRepositoryPaths(t *testing.T) {
	tests := []struct {
		pattern, path string
		want          bool
	}{
		{"docs/superpowers/**", "docs/superpowers/plans/a.md", true},
		{"*-plan.md", "notes/release-plan.md", true},
		{"spec/**", "spec/models/user_spec.rb", true},
		{"spec/**", "app/spec.rb", false},
		{"*-plan.md", "planner.md", false},
	}
	for _, tt := range tests {
		if got := matchGuardPattern(tt.pattern, tt.path); got != tt.want {
			t.Errorf("matchGuardPattern(%q, %q) = %v", tt.pattern, tt.path, got)
		}
	}
}

func TestGitActionsHeredocMessage(t *testing.T) {
	command := "git commit -m \"$(cat <<'EOF'\nRefs #12: fix the guard\n\nBody line.\nEOF\n)\""
	action, ok := firstGitAction(command)
	if !ok || action.Message != "Refs #12: fix the guard\n\nBody line." {
		t.Fatalf("heredoc message not extracted: %q %v", action.Message, ok)
	}
	if action, _ := firstGitAction(`git commit -m "$(generate-message)"`); action.Message != "" {
		t.Fatalf("unknown substitution must skip format checks: %q", action.Message)
	}
}

func TestGitActionsShellWrappers(t *testing.T) {
	for _, command := range []string{`sh -c 'git commit -m x'`, `bash -lc "git commit -m x"`, `env git commit -m x`, `/usr/bin/env FOO=1 git commit -m x`} {
		if action, ok := firstGitAction(command); !ok || action.Verb != "commit" {
			t.Errorf("wrapped commit missed: %q", command)
		}
	}
	if text := shellscript.CommandText([]any{"bash", "-l", "-c", "git commit -m x"}); !strings.HasPrefix(text, "git commit") {
		t.Fatalf("array with separate -c not unwrapped: %q", text)
	}
}
