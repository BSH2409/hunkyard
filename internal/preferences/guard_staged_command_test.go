package preferences

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

		{"", "cat > new-plan.md <<EOF\nx\nEOF\ngit add new-plan.md && git commit -m x", true},
		{"", "echo x > new-plan.md && git add . && git commit -m x", true},
		{"", "echo x > sub/new-plan.md && git add sub && git commit -m x", true},
		{"", "cd sub && echo x > new-plan.md && git add '*.md' && git commit -m x", true},
		{"", "echo x | tee new-plan.md >/dev/null; git add -A; git commit -m x", true},
		{"", "touch new-plan.md && git add new-plan.md && git commit -m x", true},
		{"", "cp code.go new-plan.md && git add -A && git commit -m x", true},
		{"", "cp old-plan.md sub && git add -A && git commit -m x", true},
		{"", "awk 'BEGIN { print > \"new-plan.md\" }' && git add new-plan.md && git commit -m x", true},
		{"", "sed -i.bak s/p/q/ old-plan.md && git commit -am x", true},
		{"", "sed -i.bak s/p/q/ old-plan.md && git add -u && git commit -m x", true},
		{"", "sed -i.bak s/p/q/ old-plan.md && git commit -m x old-plan.md", true},
		{"echo y >> old-plan.md", "git commit -m x old-plan.md", true},
		{"echo y >> old-plan.md", "git commit old-plan.md -m x", true},
		{"echo '*-plan.md' > .git/info/exclude; echo x > new-plan.md", "git add -f new-plan.md && git commit -m x", true},
		{staged, "timeout 60 git commit -m x", true},
		{staged, "timeout -k 5 60 git commit -m x", true},
		{staged, "command git commit -m x", true},
		{staged, "nice git commit -m x", true},
		{staged, "nice -n 5 git commit -m x", true},
		{staged, "env -u X git commit -m x", true},
		{staged, "git --git-dir .git commit -m x", true},
		{untracked, "git add {new,other}-plan.md; git add new-plan.md; git commit -m x", true},
		{untracked + "; echo x > other-plan.md", "git add {new,other}-plan.md && git commit -m x", true},
		{untracked, `for f in *.md; do git add "$f"; done; git commit -m x`, true},
		{untracked, "git stage new-plan.md && git commit -m x", true},
		{"", "git mv code.go new-plan.md && git commit -m x", true},
		{"mkdir docs-plan.md; echo x > 'docs-plan.md/é.go'; git add -A", "git commit -m x", false},
		{"echo x > 'é-plan.md'; git add -A", "git commit -m x", true},
		{"echo x > 'my new-plan.md'; git add -A", "git commit -m x", true},
		{"git rm -q old-plan.md", "git commit -m x", false},
		{"", "git rm -q old-plan.md && git commit -m x", false},
		{"rm old-plan.md", "git commit -am x", false},
		{"rm old-plan.md", "git add old-plan.md && git commit -m x", false},
		{"rm old-plan.md", "git commit -m x old-plan.md", false},

		{"", "echo x > new-plan.md && echo c >> code.go && git commit -am x", false},
		{"", "echo x > new-plan.md && echo c >> code.go && git add code.go && git commit -m x", false},
		{"", "echo x > new-plan.md && git add -A && git reset -q new-plan.md && git commit --allow-empty -m x", false},
		{"", "echo c >> code.go; echo x > new-plan.md; git add . ':!new-plan.md' && git commit -m x", false},
		{"echo '*-plan.md' > .git/info/exclude", "echo x > new-plan.md; echo c >> code.go; git add . && git commit -m x", false},
		{"", "cat old-plan.md > /dev/null; echo c >> code.go; git commit -am x", false},
		{"", "cp old-plan.md notes.txt && git add -A && git commit -m x", false},
		{"", "mv old-plan.md notes.txt && git add -A && git commit -m x", false},
		{"", "echo c >> code.go && git commit -a -m 'Drop new-plan.md'", false},
		{"", "echo c >> code.go && git commit --author 'a <a@example.com>' -am x", false},
		{staged, "git commit -m x code.go", false},
	} {
		repo := guardRepo(t)
		shell := func(script string) string {
			command := exec.Command("bash", "-c", script)
			command.Dir = repo
			command.Env = append(os.Environ(), "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
			output, _ := command.CombinedOutput()
			return string(output)
		}
		shell("mkdir sub; echo s > sub/s.go; echo a > code.go; echo p > old-plan.md; git add -A; git commit -qm first; git tag before; " + tc.before)
		blocked, _ := denied(preToolUse(t, s, "s1", repo, tc.command))
		shell(tc.command)
		if committed := regexp.MustCompile(`(?m)-plan\.md$`).MatchString(shell("git -c core.quotepath=off diff --name-only --diff-filter=d before HEAD")); committed != tc.commitsPlan {
			t.Errorf("%s: git committed the plan = %v; the case expects %v", tc.command, committed, tc.commitsPlan)
		}
		if blocked != tc.commitsPlan {
			t.Errorf("%s (after %s): blocked = %v, want %v", tc.command, tc.before, blocked, tc.commitsPlan)
		}
	}
}
