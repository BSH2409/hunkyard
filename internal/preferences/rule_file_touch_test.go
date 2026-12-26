package preferences

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type touchTrial struct {
	t    *testing.T
	s    *Store
	cwd  string
	read func() []map[string]any
}

func newTouchTrial(t *testing.T, arms string) touchTrial {
	t.Helper()
	s, read := vectorArmStore(t, arms)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "code", map[string]string{
		"go":   "---\nsurface: formatting\ntier: edit\nlanguages: go\n---\n- [group-methods] Keep the methods of one Go receiver type together.\n",
		"ruby": "---\nsurface: formatting\ntier: edit\nlanguages: ruby\n---\n- [guard-clauses] Return early from a Ruby method instead of nesting its body.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"main.go": "package main\n", "user.rb": "class User\nend\n"} {
		if err := os.WriteFile(filepath.Join(cwd, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return touchTrial{t: t, s: s, cwd: cwd, read: read}
}

func (trial touchTrial) call(tool string, input map[string]any) map[string]any {
	trial.t.Helper()
	return hookResponse(trial.t, trial.s, "PreToolUse", map[string]any{"session_id": "s1", "cwd": trial.cwd, "tool_name": tool, "tool_input": input})
}

func (trial touchTrial) bash(command string) map[string]any {
	return trial.call("Bash", map[string]any{"command": command})
}

func (trial touchTrial) moments() []string {
	var got []string
	for _, e := range eventsOf(trial.read(), "touch_shadow") {
		moment := fmt.Sprint(e["moment"], " ", e["file_type"])
		if e["moment"] == "write" {
			moment += fmt.Sprint(" ", e["in_time"])
		}
		got = append(got, moment)
	}
	return got
}

func (trial touchTrial) loggedWrites() []loggedEdit {
	repo, _ := RepositoryKey(trial.cwd)
	return slices.DeleteFunc(readJSONLines[loggedEdit](trial.s.intentProjectPath(intentProjectKey(repo), "edits.jsonl")), func(edit loggedEdit) bool {
		_, ofFileTouch := edit.Picks[packShadowFileTouch]
		return !ofFileTouch
	})
}

func TestFileTouchComesBeforeTheFirstWrite(t *testing.T) {
	trial := newTouchTrial(t, `"file-touch"`)
	for _, response := range []map[string]any{
		trial.call("Read", map[string]any{"file_path": filepath.Join(trial.cwd, "main.go")}),
		trial.bash("cat main.go"),
		trial.bash("sed -i 's/main/shop/' main.go"),
		trial.bash("sed -i 's/shop/main/' main.go"),
		trial.bash("sed -i 's/User/Account/' user.rb"),
	} {
		if response["hookSpecificOutput"] != nil {
			t.Fatalf("the arm sent something: %v", response)
		}
	}
	if got, want := trial.moments(), []string{"touch go", "write go true", "touch ruby", "write ruby false"}; !slices.Equal(got, want) {
		t.Fatalf("moments = %v, want %v", got, want)
	}
	group, guard := packRuleID("shared-code", "group-methods"), packRuleID("shared-code", "guard-clauses")
	writes := trial.loggedWrites()
	if len(writes) != 2 || writes[0].Files != "main.go (go)" || !strings.Contains(writes[0].Text, "s/main/shop/") {
		t.Fatalf("writes = %+v", writes)
	}
	if picks := writes[0].Picks; !slices.Equal(picks[packShadowFileTouch], []string{group}) || !slices.Equal(picks[touchLowerLimit], []string{group}) || !slices.Equal(picks[touchOtherType], []string{guard}) {
		t.Fatalf("picks of the write in time = %v", picks)
	}
	if picks := writes[1].Picks; len(picks[packShadowFileTouch]) != 0 || !slices.Equal(picks[touchOtherType], []string{group}) {
		t.Fatalf("picks of the write without an earlier touch = %v", picks)
	}
}

func TestFileTouchLeavesLiveEditRulesAlone(t *testing.T) {
	edit := func(arms string) (string, touchTrial) {
		trial := newTouchTrial(t, arms)
		trial.bash("cat main.go")
		response := trial.call("Edit", map[string]any{"file_path": filepath.Join(trial.cwd, "main.go"), "old_string": "main", "new_string": "shop"})
		return textField(record(response["hookSpecificOutput"])["additionalContext"]), trial
	}
	with, trial := edit(`"file-touch"`)
	without, off := edit(`"push"`)
	if !strings.Contains(with, "Keep the methods") || strings.ReplaceAll(with, trial.cwd, "") != strings.ReplaceAll(without, off.cwd, "") {
		t.Fatalf("with the arm %q, without %q", with, without)
	}
	if got := off.moments(); got != nil || off.loggedWrites() != nil {
		t.Fatalf("recorded while off: %v", got)
	}
}

func TestFileTouchStartsAgainInANewContext(t *testing.T) {
	trial := newTouchTrial(t, `"file-touch"`)
	trial.bash("cat main.go")
	hookResponse(t, trial.s, "SessionStart", map[string]any{"session_id": "s1", "cwd": trial.cwd, "source": "compact"})
	trial.bash("cat main.go")
	hookResponse(t, trial.s, "PreToolUse", map[string]any{"session_id": "s1", "agent_id": "a1", "cwd": trial.cwd, "tool_name": "Bash", "tool_input": map[string]any{"command": "cat main.go"}})
	events := eventsOf(trial.read(), "touch_shadow")
	if len(events) != 3 || events[1]["context_epoch"] == events[0]["context_epoch"] || events[1]["rule_count"] != events[0]["rule_count"] || events[2]["subagent"] != true {
		t.Fatalf("events = %v", events)
	}
}

func TestFileTouchIgnoresFilesOutsideARepository(t *testing.T) {
	trial := newTouchTrial(t, `"file-touch"`)
	scratch := filepath.Join(t.TempDir(), "try.go")
	trial.bash("cat > " + scratch + " <<'E'\npackage main\nE")
	if got := trial.moments(); got != nil {
		t.Fatalf("moments = %v", got)
	}
}

func TestWithinTokensStopsAtTheLimit(t *testing.T) {
	long := rule{"directive": strings.Repeat("word ", 100)}
	kept, tokens := withinTokens([]rule{long, long, long}, 300)
	if len(kept) != 2 || tokens > 300 {
		t.Fatalf("kept %d rules, %d tokens", len(kept), tokens)
	}
}

func TestClaudeReadsReachTheHookOnlyForFileTouch(t *testing.T) {
	for _, tc := range []struct {
		arms, host string
		want       bool
	}{{`"file-touch"`, "claude", true}, {`"push"`, "claude", false}, {`"file-touch"`, "codex", false}} {
		newTouchTrial(t, tc.arms)
		for _, event := range hookEventsFor(tc.host) {
			if want := tc.want && event.name == "PreToolUse"; slices.Contains(strings.Split(event.matcher, "|"), readTool) != want {
				t.Errorf("%s on %s: %s matcher %q", tc.arms, tc.host, event.name, event.matcher)
			}
		}
	}
}

func TestEditRatesLeaveOutFileTouchVerdicts(t *testing.T) {
	trial := newTouchTrial(t, `"file-touch"`)
	trial.bash("cat main.go")
	trial.bash("sed -i 's/main/shop/' main.go")
	write := trial.loggedWrites()[0]
	repo, _ := RepositoryKey(trial.cwd)
	labels := trial.s.intentProjectPath(intentProjectKey(repo), "edit_rule_labels.jsonl")
	if err := writeJSONLines(labels, []ruleJudgement{{ID: write.ID, Judged: write.Picks[packShadowFileTouch]}}); err != nil {
		t.Fatal(err)
	}
	if rates := (&intentModelGrowth{store: trial.s}).trainEditRates(); len(rates) != 0 {
		t.Fatalf("rates = %v", rates)
	}
}

func TestFileTouchMarksTheRulesWithinTheLowerLimit(t *testing.T) {
	trial := newTouchTrial(t, `"file-touch"`)
	if err := trial.s.updateSession("s1", func(state *sessionState) { state.TouchTokens = touchLowerTokenLimit }); err != nil {
		t.Fatal(err)
	}
	trial.bash("cat main.go")
	trial.bash("sed -i 's/main/shop/' main.go")
	picks := trial.loggedWrites()[0].Picks
	if len(picks[packShadowFileTouch]) != 1 || len(picks[touchLowerLimit]) != 0 {
		t.Fatalf("picks past the lower limit = %v", picks)
	}
}
