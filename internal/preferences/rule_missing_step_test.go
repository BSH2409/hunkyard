package preferences

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestObserveStepsReadsACommandInOrder(t *testing.T) {
	for _, tc := range []struct {
		command string
		taken   []string
		want    []string // step, then + when it was taken
	}{
		{command: "git commit -m 'Fix totals'", want: []string{"read-diff"}},
		{command: "git diff --stat && git commit -m 'Fix totals'", want: []string{"read-diff+"}},
		{command: "git commit -m 'Fix totals' && git diff", want: []string{"read-diff"}},
		{command: "cd app && git -C ../shop push origin main", want: []string{"check-target"}},
		{command: "git remote -v; git push", want: []string{"check-target+"}},
		{command: "git push", taken: []string{"check-target"}, want: []string{"check-target+"}},
		{command: "GH_TOKEN=$(gh auth token --user someone) gh pr merge 12", want: []string{"check-target+"}},
		{command: "gh auth status && gh issue comment 4 -b done", want: []string{"check-target+"}},
		{command: "gh pr create --title T --body 'Adds totals.'", want: []string{"check-target", "state-checks"}},
		{command: "gh pr create --title T --body='Adds totals. Verified with go test.'", want: []string{"check-target", "state-checks+"}},
		{command: "gh pr create --fill", want: []string{"check-target"}},
		{command: "gh pr view 12"},
		{command: "git log --oneline"},
		{command: "echo 'git commit' > notes.txt"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			taken := map[string]bool{}
			for _, name := range tc.taken {
				taken[name] = true
			}
			var got []string
			for _, action := range observeSteps(tc.command, taken) {
				name := action.step.name
				if action.taken {
					name += "+"
				}
				got = append(got, name)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMissingStepArmRecordsEachPauseOnceInAContext(t *testing.T) {
	bash := func(command string) map[string]any {
		return map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": command}}
	}
	edit := map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": "invoice.go", "content": "package shop"}}
	compact := map[string]any{"source": "compact"}
	for _, tc := range []struct {
		name, arms string
		unpacked   bool
		calls      []map[string]any
		want       []string // step, then + when it was taken
	}{
		{name: "a commit without the diff read", arms: `"missing-step"`, calls: []map[string]any{bash("git commit -m a"), bash("git commit -m b")}, want: []string{"read-diff"}},
		{name: "the diff read in an earlier command", arms: `"missing-step"`, calls: []map[string]any{bash("git diff"), bash("git commit -m a"), bash("git commit -m b")}, want: []string{"read-diff+"}},
		{name: "an edit after the diff was read", arms: `"missing-step"`, calls: []map[string]any{bash("git diff"), edit, bash("git commit -m a")}, want: []string{"read-diff"}},
		{name: "a miss after an action that had the step", arms: `"missing-step"`, calls: []map[string]any{bash("git diff"), bash("git commit -m a"), edit, bash("git commit -m b")}, want: []string{"read-diff+", "read-diff"}},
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
			cwd := t.TempDir()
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
				if output := record(response["hookSpecificOutput"]); output["permissionDecision"] != nil {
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
	commands := []string{"git diff", "git remote -v", "git commit -m a", "git push", "gh pr create --body 'Adds totals.'"}
	for i := range 20 {
		session := fmt.Sprintf("s%d", i)
		var group sync.WaitGroup
		for _, command := range commands {
			group.Go(func() { s.recordMissingSteps(map[string]any{"session_id": session}, command) })
		}
		group.Wait()
		steps := s.loadSession(session).ActionSteps
		if !steps["read-diff"].Taken || !steps["check-target"].Taken || !steps["state-checks"].Missed {
			t.Fatalf("a parallel command was lost: %+v", steps)
		}
	}
}
