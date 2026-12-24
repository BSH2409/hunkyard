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

func TestEditRateArmLogsWhichOfLivesEditRulesItKeeps(t *testing.T) {
	content := "func (i Invoice) HasPaid() bool { return i.paidAt != nil }"
	grouped, checked := packRuleID("shared-go", "group-methods"), packRuleID("shared-go", "check-errors")
	verdicts := editRates{grouped: {8, 10}, checked: {0, 60}}
	for _, tc := range []struct {
		name, arms, file string
		rates            editRates
		wantFiles        string
		want             []string
	}{
		{name: "keeps the rule judged relevant", arms: `"edit-rate","intent-model"`, file: "invoice.go", rates: verdicts, wantFiles: "invoice.go (go)", want: []string{grouped}},
		{name: "logs live alone before any verdict", arms: `"edit-rate","intent-model"`, file: "invoice.go", wantFiles: "invoice.go (go)"},
		{name: "address in the path", arms: `"edit-rate","intent-model"`, file: "jane.doe@example.com.go", rates: verdicts, wantFiles: "[EMAIL] (go)", want: []string{grouped}},
		{name: "no rule for the file", arms: `"edit-rate","intent-model"`, file: "notes.txt", rates: verdicts},
		{name: "intent-model off", arms: `"edit-rate"`, file: "invoice.go", rates: verdicts},
		{name: "switched off", arms: `"intent-model"`, file: "invoice.go", rates: verdicts},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, read := vectorArmStore(t, tc.arms)
			dir := t.TempDir()
			writeHeaderedPack(t, s, dir, "go", map[string]string{
				"methods": "---\nsurface: formatting\ntier: edit\nlanguages: go\n---\n- [group-methods] Keep the methods of one Go receiver type together.\n- [check-errors] Wrap an error with the operation that failed before returning it.\n",
			})
			if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
				t.Fatal(err)
			}
			if tc.rates != nil {
				writeTrainedModel(t, s, "edit_rates.json", tc.rates)
			}
			cwd := t.TempDir()
			response := hookResponse(t, s, "PreToolUse", map[string]any{"session_id": "s1", "cwd": cwd, "tool_name": "Write",
				"tool_input": map[string]any{"file_path": filepath.Join(cwd, tc.file), "content": content}})
			sent := textField(record(response["hookSpecificOutput"])["additionalContext"])
			if strings.HasSuffix(tc.file, ".go") && (!strings.Contains(sent, "Keep the methods") || !strings.Contains(sent, "Wrap an error")) {
				t.Fatalf("the arm changed what live sent: %q", sent)
			}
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
			live, kept := edits[0].Picks[ruleJudgeLiveArm], edits[0].Picks[packShadowEditRate]
			if !slices.Contains(live, grouped) || !slices.Contains(live, checked) || !slices.Equal(kept, tc.want) {
				t.Fatalf("live %v, edit-rate %v, want %v", live, kept, tc.want)
			}
			if events := eventsOf(read(), "edit_shadow"); (len(events) == 1) != (tc.want != nil) {
				t.Fatalf("edit_shadow events = %v", events)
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
	s, _ := vectorArmStore(t, `"edit-rate"`)
	now := movableClock(s, halfDayStart)
	current, _ := s.loadCurrent()
	first, second := textField(current.Rules.rules[0]["id"]), textField(current.Rules.rules[1]["id"])
	s.hostKind = "claude"
	s.logShadowEdit("/work/shop", "s1", []editedFile{{name: "invoice.go", inside: true}}, "func (i Invoice) Paid() bool { return true }",
		map[string][]string{ruleJudgeLiveArm: {first}, packShadowEditRate: {second}})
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
	rates := s.loadEditRates()
	if total := rates[first][0] + rates[second][0]; len(rates) != 2 || total != 1 || rates[first][1] != 1 || rates[second][1] != 1 {
		t.Fatalf("edit rates %v from %+v", rates, labels[0])
	}
	*now = now.Add(intentPromptRetention + 1)
	s.runIntentModelJob(context.Background(), global, true, runner)
	if left := readJSONLines[loggedEdit](s.intentProjectPath(key, "edits.jsonl")); len(left) != 0 || len(prompts) != 1 {
		t.Fatalf("edits past retention = %d, judge calls %d", len(left), len(prompts))
	}
	if data, err := os.ReadFile(labelsPath); err != nil || len(strings.TrimSpace(string(data))) != 0 {
		t.Fatalf("verdicts past retention = %q (%v)", data, err)
	}
	if s.loadEditRates() != nil {
		t.Fatal("rates from expired verdicts are still used")
	}
}
