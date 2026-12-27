package preferences

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
)

const (
	trialOriginal = "Go layout rule one."
	trialReworded = "Lay out Go by rule one."
)

func trialStore(t *testing.T) *Store {
	t.Helper()
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "tidy", map[string]string{
		"go":     "---\nsurface: formatting\ntier: edit\nlanguages: go\n---\n- [r01] " + trialOriginal + "\n",
		"naming": "---\nsurface: naming\ntier: prompt\n---\n- [r01n] Name things plainly.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	trial, _ := json.Marshal(wordingTrial{Name: "action-first", Directives: map[string]string{"shared-tidy/r01": trialReworded, "shared-tidy/r01n": "Name things in plain words."}})
	if err := atomicReplace(s.dataPath("wording-trial.json"), trial); err != nil {
		t.Fatal(err)
	}
	return s
}

// trialSessions finds a session in each arm.
func trialSessions(t *testing.T, s *Store) map[string]string {
	t.Helper()
	sessions := map[string]string{}
	for i := 0; len(sessions) < 2; i++ {
		s.joinWordingTrial(fmt.Sprint("session-", i))
		sessions[s.wordingArm()] = s.wordingSession
	}
	return sessions
}

func TestWordingTrialRewordsPackRulesForTheRewordedArmOnly(t *testing.T) {
	t.Setenv("HUNKYARD_GRADING_SAMPLE_EVERY", "1")
	s := trialStore(t)
	for arm, session := range trialSessions(t, s) {
		response := hookResponse(t, s, "PreToolUse", map[string]any{"session_id": session, "cwd": t.TempDir(), "tool_name": "Edit", "tool_input": map[string]any{"file_path": "/repo/a.go", "new_string": "func main() {}"}})
		edit := textField(record(response["hookSpecificOutput"])["additionalContext"])
		want, other := trialOriginal, trialReworded
		if arm == wordingArmReworded {
			want, other = other, want
		}
		if !strings.Contains(edit, want) || strings.Contains(edit, other) {
			t.Errorf("%s arm edit context = %q", arm, edit)
		}
		queue := s.loadGradingQueue()
		if last := queue[len(queue)-1]; last.Arm != arm || last.Session != digest(session)[:16] {
			t.Errorf("%s arm sample = %+v", arm, last)
		}
		fresh := &Store{config: s.config, dir: s.dir}
		fresh.joinWordingTrial(session)
		shown, err := fresh.showPack("tidy", "naming")
		if err != nil || strings.Contains(shown, "in plain words") != (arm == wordingArmReworded) {
			t.Errorf("%s arm pack show = %q, error = %v", arm, shown, err)
		}
		if command := fresh.packShowCommand("NAME"); !strings.Contains(command, " --session "+shellQuote(session)+" ") {
			t.Errorf("%s arm show command = %q", arm, command)
		}
	}
	current, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range current.Rules.rules {
		if r["pack_key"] == "r01" && r["directive"] != trialOriginal {
			t.Fatalf("stored directive = %q", r["directive"])
		}
	}
	if command := (&Store{config: s.config, dir: s.dir}).packShowCommand("NAME"); strings.Contains(command, "--session") {
		t.Fatalf("show command without a session = %q", command)
	}
}

func TestWordingTrialRestoresARuleOnceInItsArmsWording(t *testing.T) {
	s := trialStore(t)
	t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", deliveryRanked)
	for arm, session := range trialSessions(t, s) {
		transcript := filepath.Join(s.config.Root, "transcripts", session+".jsonl")
		if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
			t.Fatal(err)
		}
		want, other := trialOriginal, trialReworded
		if arm == wordingArmReworded {
			want, other = other, want
		}
		cwd := t.TempDir()
		for _, lines := range []string{"", fmt.Sprintf(strings.ReplaceAll(compactSummaryLine, `"s1"`, `"`+session+`"`), "2026-08-19T13:00:00Z")} {
			if err := os.WriteFile(transcript, []byte(lines), 0o600); err != nil {
				t.Fatal(err)
			}
			response := hookResponse(t, s, "PreToolUse", map[string]any{"session_id": session, "cwd": cwd, "transcript_path": transcript, "tool_name": "Edit", "tool_input": map[string]any{"file_path": "/repo/a.go", "new_string": "func main() {}"}})
			sent := textField(record(response["hookSpecificOutput"])["additionalContext"])
			if strings.Count(sent, want) != 1 || strings.Contains(sent, other) {
				t.Errorf("%s arm, compacted %v: sent %q", arm, lines != "", sent)
			}
		}
		if state := s.loadSession(session); state.Epoch != 1 {
			t.Errorf("%s arm: the compaction was not noticed", arm)
		}
	}
}

func TestGradingBatchesEditsAndRecordsEachArm(t *testing.T) {
	s := trialStore(t)
	id := packRuleID("shared-tidy", "r01")
	arms := []string{wordingArmOriginal, wordingArmReworded}
	for i := range 7 {
		s.queueGradingSample(gradingSample{Language: "go", Path: fmt.Sprint(i, ".go"), Text: "x := 1", Held: []string{id}, Arm: arms[i%2], Session: fmt.Sprint("s", i)})
	}
	batches := []int{}
	result, err := s.gradeQueue(context.Background(), func(_ context.Context, prompt string) (string, error) {
		if !strings.Contains(prompt, trialOriginal) || strings.Contains(prompt, trialReworded) {
			t.Fatalf("grader prompt = %q", prompt)
		}
		edits := strings.Count(prompt, "## Edit ")
		batches = append(batches, edits)
		answers := map[string]map[string]string{}
		for n := 1; n <= edits; n++ {
			answers[strconv.Itoa(n)] = map[string]string{id: "applies_followed"}
		}
		data, _ := json.Marshal(answers)
		return gradingMarker + " " + string(data), nil
	}, maintenanceGradingLimit)
	if err != nil || result["graded"] != 7 || fmt.Sprint(batches) != "[5 2]" {
		t.Fatalf("grade = %v, batches = %v, error = %v", result, batches, err)
	}
	file, err := os.Open(s.dataPath("wording-trial-grades.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	counts := map[string]int{}
	for scanner := bufio.NewScanner(file); scanner.Scan(); {
		var line map[string]string
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil || line["trial"] != "action-first" || line["outcome"] != outcomeFollowed || line["session"] == "" {
			t.Fatalf("trial line = %s", scanner.Text())
		}
		counts[line["arm"]]++
	}
	if counts[wordingArmOriginal] != 4 || counts[wordingArmReworded] != 3 {
		t.Fatalf("outcomes by arm = %v", counts)
	}
}

func noMaintenance(t *testing.T) maintenanceRunner {
	return func(context.Context, []string, []string, string, []byte) ([]byte, error) {
		t.Fatal("maintenance consulted the adviser with no pending observations")
		return nil, nil
	}
}

func TestScheduledGradingRunsOnceEachHalfDay(t *testing.T) {
	s := trialStore(t)
	id := packRuleID("shared-tidy", "r01")
	prompts := []string{}
	fakeLookPath(t, "claude")
	fakeAdvice(t, answering(t, &prompts, gradingMarker+` {"1":{"`+id+`":"applies_broken"}}`))
	run := func(only string) {
		s.queueGradingSample(gradingSample{Language: "go", Path: "a.go", Text: "x := 1", Fresh: []string{id}})
		global := config.Config{PreferencesMaintenance: config.PreferencesMaintenance{Host: "claude"}, PreferencesAdviser: claudeSet}
		if _, err := s.runAutoJobs(context.Background(), autoJobRequest{global: global, only: only, runner: noMaintenance(t)}); err != nil {
			t.Fatal(err)
		}
	}
	run("")
	run("")
	if len(prompts) != 1 || s.gradingDue() {
		t.Fatalf("adviser calls = %d after two runs in one half day", len(prompts))
	}
	run(jobGrading)
	if len(prompts) != 2 {
		t.Fatalf("adviser calls = %d after a forced run", len(prompts))
	}
}
