package preferences

import (
	"strings"
	"testing"
)

func TestGuardChecksEveryCommitAndPush(t *testing.T) {
	s, ruleID := guardedStore(t, "commit_message_format", `^Refs #\d+: `)
	repo := guardRepo(t)
	for name, tc := range map[string]struct {
		command string
		blocked bool
	}{
		"commit after a push":       {"git push; git commit -m wip", true},
		"second of two commits":     {"git commit -m 'Refs #1: Fix' && git add . && git commit -m wip", true},
		"commit in a later script":  {"git push && bash -c 'git commit -m wip'", true},
		"commits that both match":   {"git commit -m 'Refs #1: Fix' && git commit -m 'Refs #1: Test' && git push", false},
		"unrelated command between": {"git push; git log -1 --format=wip; git push", false},
	} {
		if blocked, reason := denied(preToolUse(t, s, "s1", repo, tc.command)); blocked != tc.blocked {
			t.Errorf("%s: blocked = %v %q", name, blocked, reason)
		}
	}

	if _, err := s.allowOnce(ruleID); err != nil {
		t.Fatal(err)
	}
	before, _ := s.readActivity()
	const twice = "git commit -m wip && git commit -m more"
	if blocked, reason := denied(preToolUse(t, s, "s1", repo, twice)); blocked {
		t.Fatalf("one allow-once did not cover the command: %q", reason)
	}
	if after, _ := s.readActivity(); len(after) != len(before)+1 {
		t.Errorf("the override was recorded %d times", len(after)-len(before))
	}
	if blocked, _ := denied(preToolUse(t, s, "s1", repo, twice)); !blocked {
		t.Error("the allow-once covered a second command")
	}
}

func TestGuardFollowsEachActionsRepository(t *testing.T) {
	s := testStore(t)
	other := guardRepo(t)
	key, _ := RepositoryKey(other)
	result, err := s.Capture(CaptureInput{Feedback: "Name the issue in commits.", Directive: "Name the issue in commits.", Scope: "repository", RepoKey: key, Surfaces: []string{"devops"}, Explicit: true, Source: "cli", SessionID: "seed", TurnID: "seed"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.addGuard("commit_message_format", result.RuleID, []string{`^Refs #\d+: `}, nil, nil); err != nil {
		t.Fatal(err)
	}
	here := guardRepo(t)
	for command, want := range map[string]bool{
		"git commit -m wip && git -C " + other + " commit -m wip":            true,
		"git commit -m wip && git -C " + other + " commit -m 'Refs #1: Fix'": false,
	} {
		if blocked, _ := denied(preToolUse(t, s, "s1", here, command)); blocked != want {
			t.Errorf("%q blocked = %v, want %v", strings.ReplaceAll(command, other, "OTHER"), blocked, want)
		}
	}
}
