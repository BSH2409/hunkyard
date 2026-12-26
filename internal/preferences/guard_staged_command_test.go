package preferences

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGuardSeesPathsStagedEarlierInTheSameCommand(t *testing.T) {
	s, _ := guardedStore(t, "staged_paths", "docs/superpowers/**")
	repo := guardRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, "docs/superpowers/plans"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "docs/superpowers/plans/b.md"), []byte("plan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{
		`git add . && git commit -m "update"`,
		`git add -A; git commit -m "update"`,
		`git add docs/superpowers/plans/b.md && git commit -m "update"`,
		`git add docs && git commit -m "update"`,
	} {
		if blocked, _ := denied(preToolUse(t, s, "s1", repo, command)); !blocked {
			t.Errorf("%s committed the plan file", command)
		}
	}
	if blocked, _ := denied(preToolUse(t, s, "s1", repo, `git add app.go && git commit -m "code"`)); blocked {
		t.Error("staging only code was blocked")
	}
}

// Every command runs for real after the guard has judged it, so the guard is
// held to what git then committed.
func TestGuardAgreesWithWhatGitCommits(t *testing.T) {
	s, _ := guardedStore(t, "staged_paths", "*-plan.md")
	const (
		untracked = "echo x > new-plan.md; echo c >> code.go"
		staged    = untracked + "; git add -A"
	)
	for _, tc := range []struct {
		before, command string
		commitsPlan     bool
	}{
		{untracked, "git add -u && git commit -m x", false},
		{untracked, "git add -u code.go && git commit -m x", false},
		{untracked, "git add -A code.go && git commit -m x", false},
		{untracked, "cd sub && git add -A && git commit -m x", true},
		{untracked, "git add -A && git commit -m x", true},
		{untracked, "git add -A && git add -u && git commit -m x", true},
		{"echo y >> old-plan.md", "git add -u && git commit -m x", true},
		{"echo y >> old-plan.md", "cd sub && git add -u && git commit -m x", true},
		{staged, "git commit -m x", true},
		{staged, "git restore --staged new-plan.md && git commit -m x", false},
		{staged, "git restore -S -- '*-plan.md' && git commit -m x", false},
		{staged, "git reset -q HEAD new-plan.md && git commit -m x", false},
		{staged, "git reset -- new-plan.md && git commit -m x", false},
		{staged, "git rm --cached new-plan.md && git commit -m x", false},
		{staged, "cd sub && git restore --staged ../new-plan.md && git commit -m x", false},
		{staged, "git reset -q && git add code.go && git commit -m x", false},
		{untracked, "git add -A && git restore --staged new-plan.md && git commit -m x", false},
		{staged, "git restore --staged code.go && git commit -m x", true},
		{staged, "git restore --staged new-plan.md && git add new-plan.md && git commit -m x", true},
		{staged, "git restore --staged new-plan.md && git add -u && git commit -m x", false},
		{staged, "git restore new-plan.md && git commit -m x", true},
		{staged, "git reset --soft HEAD && git commit -m x", true},
		{staged, "git commit -m x && git reset -q new-plan.md", true},
		{untracked + "; git add code.go", "git commit -m x && git add new-plan.md", false},
		{staged, "git commit -m x -- code.go", false},
		{staged, "git commit -m x -- new-plan.md", true},
		{untracked, "git add new-plan.md && git commit -m x -- new-plan.md", true},
		{untracked, "git commit -m x -- .", false},
		{staged, "git commit -m x -i -- code.go", true},
		{"echo y >> old-plan.md", "git restore --staged old-plan.md && git commit -am x", true},
	} {
		repo := guardRepo(t)
		shell := func(script string) string {
			command := exec.Command("sh", "-c", script)
			command.Dir = repo
			command.Env = append(os.Environ(), "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
			output, _ := command.CombinedOutput()
			return string(output)
		}
		shell("mkdir sub; echo s > sub/s.go; echo a > code.go; echo p > old-plan.md; git add -A; git commit -qm first; git tag before; " + tc.before)
		blocked, _ := denied(preToolUse(t, s, "s1", repo, tc.command))
		shell(tc.command)
		if committed := strings.Contains(shell("git diff --name-only before HEAD"), "-plan.md"); committed != tc.commitsPlan {
			t.Errorf("%s: git committed the plan = %v; the case expects %v", tc.command, committed, tc.commitsPlan)
		}
		if blocked != tc.commitsPlan {
			t.Errorf("%s (after %s): blocked = %v, want %v", tc.command, tc.before, blocked, tc.commitsPlan)
		}
	}
}
