package preferences

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

func workingTree(t *testing.T, parent, name string) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestObserveStepsReadsACommandInOrder(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	root := t.TempDir()
	shop := workingTree(t, root, "shop")
	workingTree(t, root, "blog")
	workingTree(t, shop, "worktrees/totals")
	if err := os.MkdirAll(filepath.Join(shop, "app/models"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"checked.md": "Verified with go test.", "bare.md": "Adds totals."} {
		if err := os.WriteFile(filepath.Join(shop, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, command string
		seen          []string
		want          []string // step, then + when it was taken
	}{
		{name: "no diff", command: "git commit -m 'Fix totals'", want: []string{"read-diff"}},
		{name: "diff first", command: "git diff --stat && git commit -m 'Fix totals'", want: []string{"read-diff+"}},
		{name: "diff after", command: "git commit -m 'Fix totals' && git diff", want: []string{"read-diff"}},
		{name: "diff in an earlier command", seen: []string{"git diff"}, command: "git commit -m a", want: []string{"read-diff+"}},
		{name: "push elsewhere", command: "cd app && git -C ../../blog push origin main", want: []string{"check-target"}},
		{name: "remote read", command: "git remote -v; git push", want: []string{"check-target+"}},
		{name: "account named", command: "GH_TOKEN=$(gh auth token --user someone) gh pr merge 12", want: []string{"check-target+"}},
		{name: "account exported", seen: []string{"export GH_TOKEN=$(gh auth token --user someone)"}, command: "git push", want: []string{"check-target+"}},
		{name: "account checked", command: "gh auth status && gh issue comment 4 -b done", want: []string{"check-target+"}},
		{name: "read only", command: "gh pr view 12; git log --oneline"},
		{name: "quoted", command: "echo 'git commit' > notes.txt"},

		{name: "text of a here-document", command: "cat <<'EOF' > notes\ngit diff\nit's (done)\nEOF\ngit commit -m a", want: []string{"read-diff"}},
		{name: "message in a here-document", command: "git commit -F - <<EOF\nFix totals\n\ngit push works again\nEOF", want: []string{"read-diff"}},
		{name: "message in a substitution", command: "git diff; git commit -m \"$(cat <<'EOF'\nDon't \"round\" (twice)\nEOF\n)\" && git push", want: []string{"read-diff+", "check-target"}},
		{name: "two here-documents on a line", command: "diff <(cat <<A) <(cat <<B)\ngit diff\nA\ngit push\nB\ngit commit -m a", want: []string{"read-diff"}},
		{name: "indented terminator", command: "cat <<-END\n\tgit push\n\tEND\ngit commit -m a", want: []string{"read-diff"}},
		{name: "here-string", command: "cat <<<EOF\ngit commit -m a\nEOF", want: []string{"read-diff"}},
		{name: "comment", command: "# don't git push yet\ngit commit -m a # git push", want: []string{"read-diff"}},
		{name: "parentheses", command: "(git diff --cached && git commit -m totals)", want: []string{"read-diff+"}},
		{name: "substitution", command: "changed=$(git diff --stat) && git commit -m a", want: []string{"read-diff+"}},
		{name: "loop and condition", command: "for r in a b; do git push; done; if true; then git commit -m a; fi", want: []string{"check-target", "read-diff"}},
		{name: "unfinished quote", command: "git commit -m 'a", want: []string{"read-diff"}},

		{name: "diff of another repository", command: "git -C ../blog diff && git commit -m a", want: []string{"read-diff"}},
		{name: "diff of another worktree", command: "git -C worktrees/totals diff && git commit -m a", want: []string{"read-diff"}},
		{name: "diff from a subfolder", command: "cd app/models && git diff && git -C " + shop + " commit -m a", want: []string{"read-diff+"}},
		{name: "folder in a variable", command: "W=../blog; cd $W && git diff; cd ${W} && git commit -m a", want: []string{"read-diff+"}},
		{name: "other folder in a variable", command: "W=" + root + "; B=$W/blog; git -C \"$B\" diff; git commit -m a", want: []string{"read-diff"}},
		{name: "folder only the shell knows", command: "cd $(mktemp -d) && git diff; git commit -m a", want: []string{"read-diff+"}},
		{name: "worktree the command adds", command: "git worktree add ../new && cd ../new && git diff && git commit -m a", want: []string{"read-diff+"}},
		{name: "remote of another repository", command: "git -C ../blog remote -v; git push", want: []string{"check-target"}},

		{name: "body without a check", command: "gh pr create --title T --body 'Adds totals.'", want: []string{"check-target", "state-checks"}},
		{name: "body with one", command: "gh pr create --title T --body='Adds totals. Verified with go test.'", want: []string{"check-target", "state-checks+"}},
		{name: "body about tests", command: "gh pr create -b 'Adds a test fixture. No tests run.'", want: []string{"check-target", "state-checks"}},
		{name: "body about passing a value", command: "gh pr create -b 'The job passes the total to every stage.'", want: []string{"check-target", "state-checks"}},
		{name: "body naming a test command", command: "gh pr create -b 'Adds totals.\n\n- `go test ./...`'", want: []string{"check-target", "state-checks+"}},
		{name: "body in a substitution", command: "gh pr create --body \"$(cat <<'EOF'\nAdds totals.\n\n## Testing\nmake\nEOF\n)\"", want: []string{"check-target", "state-checks+"}},
		{name: "body from standard input", command: "gh pr create --body-file - <<'EOF'\nAdds totals.\nEOF", want: []string{"check-target", "state-checks"}},
		{name: "body file", command: "gh pr create --body-file checked.md", want: []string{"check-target", "state-checks+"}},
		{name: "body file without a check", command: "D=" + shop + "; gh pr create -F $D/bare.md", want: []string{"check-target", "state-checks"}},
		{name: "body file the command writes", command: "cat > bare.md <<'EOF'\nAll tests pass.\nEOF\ngh pr create --body-file bare.md", want: []string{"check-target", "state-checks+"}},
		{name: "body file not found", command: "gh pr create --body-file gone.md", want: []string{"check-target"}},
		{name: "body only the shell knows", command: "gh pr create --body \"$body\"", want: []string{"check-target"}},
		{name: "body file named after tests", command: "cat > tests-passed.md <<'EOF'\nAdds totals.\nEOF\ngh pr create -F tests-passed.md", want: []string{"check-target", "state-checks"}},
		{name: "no body", command: "gh pr create --fill", want: []string{"check-target"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := map[string]actionStepState{}
			for _, command := range tc.seen {
				observeSteps(command, shop, steps)
			}
			var got []string
			for _, action := range observeSteps(tc.command, shop, steps) {
				name := action.step.name
				if action.taken {
					name += "+"
				}
				got = append(got, name)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("%q gave %v, want %v", tc.command, got, tc.want)
			}
		})
	}
}

func TestMissingStepArmRecordsEachPauseOnceInAContext(t *testing.T) {
	bash := func(command string) map[string]any {
		return map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": command}}
	}
	edit := map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": "invoice.go", "content": "package shop"}}
	editElsewhere := map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": "../notes.md", "content": "Totals"}}
	compact := map[string]any{"source": "compact"}
	for _, tc := range []struct {
		name, arms string
		unpacked   bool
		format     string // of a commit message, held by a guard
		calls      []map[string]any
		want       []string // step, then + when it was taken
	}{
		{name: "a commit without the diff read", arms: `"missing-step"`, calls: []map[string]any{bash("git commit -m a"), bash("git commit -m b")}, want: []string{"read-diff"}},
		{name: "the diff read in an earlier command", arms: `"missing-step"`, calls: []map[string]any{bash("git diff"), bash("git commit -m a"), bash("git commit -m b")}, want: []string{"read-diff+"}},
		{name: "an edit after the diff was read", arms: `"missing-step"`, calls: []map[string]any{bash("git diff"), edit, bash("git commit -m a")}, want: []string{"read-diff"}},
		{name: "a miss after an action that had the step", arms: `"missing-step"`, calls: []map[string]any{bash("git diff"), bash("git commit -m a"), edit, bash("git commit -m b")}, want: []string{"read-diff+", "read-diff"}},
		{name: "an edit outside the repository", arms: `"missing-step"`, calls: []map[string]any{bash("git diff"), editElsewhere, bash("git commit -m a")}, want: []string{"read-diff+"}},
		{name: "a commit a guard blocks", arms: `"missing-step"`, format: "^Refs ", calls: []map[string]any{bash("git commit -m Totals"), bash("git diff"), bash("git commit -m 'Refs 12'")}, want: []string{"read-diff+"}},
		{name: "a new context", arms: `"missing-step"`, calls: []map[string]any{bash("git commit -m a"), compact, bash("git commit -m b")}, want: []string{"read-diff", "read-diff"}},
		{name: "no rule asks for the step", arms: `"missing-step"`, unpacked: true, calls: []map[string]any{bash("git commit -m a")}},
		{name: "switched off", arms: `"push"`, calls: []map[string]any{bash("git commit -m a")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, read := vectorArmStore(t, tc.arms)
			if !tc.unpacked {
				dir := t.TempDir()
				writeHeaderedPack(t, s, dir, "reviews", map[string]string{
					"diff": "---\nsurface: reviews\ntier: prompt\n---\n- [review-final-diff] Review the complete diff as one change before handing off changes.\n",
				})
				if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
					t.Fatal(err)
				}
			}
			if tc.format != "" {
				if _, err := s.addGuard("commit_message_format", textField(storedRule(t, s, "complete diff")["id"]), []string{tc.format}, nil, nil); err != nil {
					t.Fatal(err)
				}
			}
			cwd := workingTree(t, t.TempDir(), "shop")
			for _, call := range tc.calls {
				payload := map[string]any{"session_id": "s1", "cwd": cwd}
				for key, value := range call {
					payload[key] = value
				}
				event := "PreToolUse"
				if payload["source"] != nil {
					event = "SessionStart"
				} else if input := record(payload["tool_input"]); input["file_path"] != nil {
					payload["tool_input"] = map[string]any{"file_path": filepath.Join(cwd, textField(input["file_path"])), "content": input["content"]}
				}
				response := hookResponse(t, s, event, payload)
				if output := record(response["hookSpecificOutput"]); output["permissionDecision"] != nil && tc.format == "" {
					t.Fatalf("the shadow answered %v", output)
				}
			}
			var got []string
			for _, event := range eventsOf(read(), "step_shadow") {
				name := textField(event["step"])
				if event["would_pause"] == false {
					name += "+"
				}
				got = append(got, name)
				if event["rule_count"] != float64(1) || strings.Contains(fmt.Sprint(event), "git commit") {
					t.Fatalf("event %v", event)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("recorded %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMissingStepArmKeepsWhatParallelCommandsSaw(t *testing.T) {
	s, _ := vectorArmStore(t, `"missing-step"`)
	cwd := workingTree(t, t.TempDir(), "shop")
	commands := []string{"git diff", "git remote -v", "git commit -m a", "git push", "gh pr create --body 'Adds totals.'"}
	for i := range 20 {
		session := fmt.Sprintf("s%d", i)
		var group sync.WaitGroup
		for _, command := range commands {
			group.Go(func() { s.recordMissingSteps(map[string]any{"session_id": session, "cwd": cwd}, command) })
		}
		group.Wait()
		steps := s.loadSession(session).ActionSteps
		if len(steps["read-diff"].TakenIn) == 0 || len(steps["check-target"].TakenIn) == 0 || !steps["state-checks"].Missed {
			t.Fatalf("a parallel command was lost: %+v", steps)
		}
	}
}
