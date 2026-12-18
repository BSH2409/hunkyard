package preferences

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestEditShadowLogsTheEditWithEachArmsPicks(t *testing.T) {
	s, _ := vectorArmStore(t, `"vector-edit"`)
	cwd := t.TempDir()
	name := filepath.Join(cwd, "invoice.go")
	hookResponse(t, s, "PreToolUse", map[string]any{"session_id": "s1", "cwd": cwd, "tool_name": "Write",
		"tool_input": map[string]any{"file_path": filepath.Join(cwd, "notes.txt"), "content": "lunch at noon"}})
	hookResponse(t, s, "PreToolUse", map[string]any{"session_id": "s1", "cwd": cwd, "tool_name": "Write",
		"tool_input": map[string]any{"file_path": name, "content": "// Start boolean predicate method names with a verb such as has or can.\nfunc (i Invoice) HasPaid() bool { return i.paidAt != nil }"}})
	repo, _ := RepositoryKey(cwd)
	edits := readJSONLines[loggedEdit](s.intentProjectPath(intentProjectKey(repo), "edits.jsonl"))
	if len(edits) != 1 || edits[0].Language != "go" || !strings.Contains(edits[0].Text, "HasPaid()") || edits[0].Session == "s1" {
		t.Fatalf("edits = %+v", edits)
	}
	if _, ok := edits[0].Picks[ruleJudgeLiveArm]; !ok || len(edits[0].Picks[packShadowVectorEdit]) == 0 {
		t.Fatalf("picks = %v", edits[0].Picks)
	}
}

func TestIntentModelJobJudgesLoggedEdits(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s, _ := vectorArmStore(t, `"vector-edit"`)
	now := movableClock(s, halfDayStart)
	current, _ := s.loadCurrent()
	first, second := textField(current.Rules.rules[0]["id"]), textField(current.Rules.rules[1]["id"])
	s.hostKind = "claude"
	s.logShadowEdit("/work/shop", "s1", "invoice.go", "go", "func (i Invoice) Paid() bool { return true }",
		map[string][]string{ruleJudgeLiveArm: {first}, packShadowVectorEdit: {second}})
	var prompts []string
	runner := func(_ context.Context, _ []string, _ []string, _ string, stdin []byte) ([]byte, error) {
		prompts = append(prompts, string(stdin))
		return []byte(`{"id":"P001","relevant":["R1"]}`), nil
	}
	global := config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}
	s.runIntentModelJob(context.Background(), global, true, runner)
	key := intentProjectKey("/work/shop")
	labels := readJSONLines[ruleJudgement](s.intentProjectPath(key, "edit_rule_labels.jsonl"))
	if len(prompts) != 1 || !strings.Contains(prompts[0], "Edited text:") || len(labels) != 1 || len(labels[0].Judged) != 2 || len(labels[0].Relevant) != 1 {
		t.Fatalf("prompts %d, labels %+v", len(prompts), labels)
	}
	if !slices.Contains(labels[0].Judged, first) || !slices.Contains(labels[0].Judged, second) || s.lastIntentModelRun().Counts.EditsJudged != 1 {
		t.Fatalf("labels %+v, run %+v", labels, s.lastIntentModelRun())
	}
	*now = now.Add(intentPromptRetention + 1)
	s.runIntentModelJob(context.Background(), global, true, runner)
	if left := readJSONLines[loggedEdit](s.intentProjectPath(key, "edits.jsonl")); len(left) != 0 || len(prompts) != 1 {
		t.Fatalf("edits past retention = %d, judge calls %d", len(left), len(prompts))
	}
}
