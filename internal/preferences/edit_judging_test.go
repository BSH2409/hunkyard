package preferences

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestEditShadowLogsTheEditWithEachArmsPicks(t *testing.T) {
	predicateEdit := "// Start boolean predicate method names with a verb such as has or can.\nfunc (i Invoice) HasPaid() bool { return i.paidAt != nil }"
	cases := []struct {
		name, arms, file, content string
		wantFiles                 string
	}{
		{name: "logged with every arm's picks", arms: `"edit","vector-edit","intent-model"`, file: "invoice.go", content: predicateEdit, wantFiles: "invoice.go (go)"},
		{name: "nothing picked", arms: `"edit","vector-edit","intent-model"`, file: "notes.txt", content: "lunch at noon"},
		{name: "intent-model off", arms: `"edit","vector-edit"`, file: "invoice.go", content: predicateEdit},
		{name: "path filtered", arms: `"vector-edit","intent-model"`, file: "jane.doe@example.com.go", content: predicateEdit, wantFiles: "[EMAIL] (go)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := vectorArmStore(t, tc.arms)
			dir := t.TempDir()
			writeHeaderedPack(t, s, dir, "go", map[string]string{
				"methods": "---\nsurface: formatting\ntier: edit\nlanguages: go\n---\n- [group-methods] Keep the methods of one Go receiver type together.\n",
			})
			if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			hookResponse(t, s, "PreToolUse", map[string]any{"session_id": "s1", "cwd": cwd, "tool_name": "Write",
				"tool_input": map[string]any{"file_path": filepath.Join(cwd, tc.file), "content": tc.content}})
			repo, _ := RepositoryKey(cwd)
			edits := readJSONLines[loggedEdit](s.intentProjectPath(intentProjectKey(repo), "edits.jsonl"))
			if tc.wantFiles == "" {
				if len(edits) != 0 {
					t.Fatalf("edits = %+v", edits)
				}
				return
			}
			if len(edits) != 1 || edits[0].Files != tc.wantFiles || !strings.Contains(edits[0].Text, "HasPaid()") || edits[0].Session == "s1" {
				t.Fatalf("edits = %+v", edits)
			}
			picks := edits[0].Picks
			if _, ok := picks[ruleJudgeLiveArm]; !ok || len(picks[packShadowVectorEdit]) == 0 {
				t.Fatalf("picks = %v", picks)
			}
			if strings.Contains(tc.arms, `"edit"`) && len(picks[packShadowEdit]) == 0 {
				t.Fatalf("edit arm picks missing: %v", picks)
			}
		})
	}
}

func TestEditedFilesLabelNamesEveryFile(t *testing.T) {
	files := []editedFile{{name: "internal/invoice.go", inside: true}, {name: "/home/jane/scratch/check.py"}}
	if got := editedFilesLabel(files); got != "internal/invoice.go (go), check.py (python)" {
		t.Fatalf("label = %q", got)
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
	s.logShadowEdit("/work/shop", "s1", []editedFile{{name: "invoice.go", inside: true}}, "func (i Invoice) Paid() bool { return true }",
		map[string][]string{ruleJudgeLiveArm: {first}, packShadowVectorEdit: {second}})
	var prompts []string
	runner := func(_ context.Context, _ []string, _ []string, _ string, stdin []byte) ([]byte, error) {
		prompts = append(prompts, string(stdin))
		return []byte(`{"id":"P001","relevant":["R1"]}`), nil
	}
	global := config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}
	s.runIntentModelJob(context.Background(), global, true, runner)
	key := intentProjectKey("/work/shop")
	labelsPath := s.intentProjectPath(key, "edit_rule_labels.jsonl")
	labels := readJSONLines[ruleJudgement](labelsPath)
	if len(prompts) != 1 || !strings.Contains(prompts[0], "Files: invoice.go (go)\nEdited text:") || len(labels) != 1 || len(labels[0].Judged) != 2 || len(labels[0].Relevant) != 1 {
		t.Fatalf("prompts %q, labels %+v", prompts, labels)
	}
	counts := s.lastIntentModelRun().Counts
	if !slices.Contains(labels[0].Judged, first) || !slices.Contains(labels[0].Judged, second) || counts.EditsJudged != 1 || counts.Judged != 0 {
		t.Fatalf("labels %+v, counts %+v", labels, counts)
	}
	*now = now.Add(intentPromptRetention + 1)
	s.runIntentModelJob(context.Background(), global, true, runner)
	if left := readJSONLines[loggedEdit](s.intentProjectPath(key, "edits.jsonl")); len(left) != 0 || len(prompts) != 1 {
		t.Fatalf("edits past retention = %d, judge calls %d", len(left), len(prompts))
	}
	if data, err := os.ReadFile(labelsPath); err != nil || len(strings.TrimSpace(string(data))) != 0 {
		t.Fatalf("verdicts past retention = %q (%v)", data, err)
	}
}
