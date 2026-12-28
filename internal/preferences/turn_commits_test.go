package preferences

import (
	"os/exec"
	"strings"
	"testing"
)

func TestStopChecksLinesCommittedDuringTheTurn(t *testing.T) {
	const violation = `printf 'def b; 2; end\n' > new.rb; `
	for name, tc := range map[string]struct {
		before, turn string
		want         string
	}{
		"committed":                         {"", violation + "git add -A; git commit -qm b", "new.rb:1"},
		"committed, then moved down":        {"", violation + "git add -A; git commit -qm b; printf 'x\\ndef b; 2; end\\n' > new.rb", "new.rb:2"},
		"committed, then fixed":             {"", violation + "git add -A; git commit -qm b; echo x > new.rb; git commit -qam fix", ""},
		"amended":                           {"", violation + "git add -A; git commit -q --amend -m b", "new.rb:1"},
		"committed, then on another branch": {"", "git checkout -qb work; " + violation + "git add -A; git commit -qm b", "new.rb:1"},
		"committed, then rebased":           {"", violation + "git add -A; git commit -qm b; git rebase -q other", "new.rb:1"},
		"committed, then back to the start": {"", violation + "git add -A; git commit -qm b; git checkout -q --detach; git checkout -q main", "new.rb:1"},
		"committed before the turn":         {violation + "git add -A; git commit -qm b", "echo x > y.rb; git add -A; git commit -qm y", ""},
		"written before, committed now":     {violation, "git add -A; git commit -qm b", ""},
		"brought by a fast-forward":         {"", "git merge -q --ff-only other", ""},
		"brought by a merge":                {"", "echo x > y.rb; git add -A; git commit -qm y; git merge -q -m m other", ""},
		"brought by a rebase":               {"", "echo x > y.rb; git add -A; git commit -qm y; git rebase -q other", ""},
		"brought by a pull":                 {"", "git pull -q . other", ""},
		"brought by a checkout":             {"", "git checkout -q other", ""},
	} {
		t.Run(name, func(t *testing.T) {
			s, repo := stopRepo(t)
			shell := func(script string) {
				command := exec.Command("sh", "-ec", script)
				command.Dir = repo
				if out, err := command.CombinedOutput(); err != nil {
					t.Fatalf("%s: %v %s", script, err, out)
				}
			}
			shell(`git checkout -q -- .; git branch -M main; git checkout -qb other; printf 'def o; 3; end\n' > other.rb; git add -A; git commit -qm other; git checkout -q main; ` + tc.before)
			hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "s1", "cwd": repo, "prompt": "add the new service files please"})
			shell(tc.turn)
			response := stopResponse(t, s, repo, false)
			reason := textField(response["reason"])
			if tc.want == "" && response["decision"] == "block" || !strings.Contains(reason, tc.want) || strings.Contains(reason, "other.rb") {
				t.Fatalf("reason = %q, want %q", reason, tc.want)
			}
			if again := stopResponse(t, s, repo, false); again["decision"] == "block" {
				t.Fatalf("blocked twice for the same commits: %v", again["reason"])
			}
		})
	}
}

func TestStopChecksTheFirstCommitOfARepository(t *testing.T) {
	s, _ := guardedStore(t, "diff_check", "ruby_single_line_def")
	repo := guardRepo(t)
	hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "s1", "cwd": repo, "prompt": "add the new service files please"})
	if out, err := exec.Command("sh", "-c", `cd "$1" && printf 'def b; 2; end\n' > new.rb && git add -A && git commit -qm b`, "sh", repo).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if reason := textField(stopResponse(t, s, repo, false)["reason"]); !strings.Contains(reason, "new.rb:1") {
		t.Fatalf("reason = %q", reason)
	}
}
