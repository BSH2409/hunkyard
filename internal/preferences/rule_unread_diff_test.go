package preferences

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// pushTrial runs commands for real in a clone and hands each to the hook.
type pushTrial struct {
	t    *testing.T
	s    *Store
	cwd  string
	read func() []map[string]any
}

func newPushTrial(t *testing.T, arms string) pushTrial {
	t.Helper()
	s, read := vectorArmStore(t, arms)
	pack := t.TempDir()
	writeHeaderedPack(t, s, pack, "reviews", map[string]string{
		"review": "---\nsurface: conduct\ntier: core\n---\n- [review-final-diff] Review the complete diff before handing off changes.\n",
	})
	if _, err := s.importPack(pack, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(name, "t")
	}
	for _, name := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(name, "t@example.com")
	}
	root := t.TempDir()
	trial := pushTrial{t: t, s: s, cwd: filepath.Join(root, "shop"), read: read}
	setup := exec.Command("sh", "-c", `git init -q --bare -b main remote.git && git init -q -b main shop && cd shop && echo 'package shop' > shop.go &&
		git add . && git commit -qm init && git remote add origin ../remote.git && git push -q origin main && git fetch -q && git switch -qc totals`)
	setup.Dir = root
	if out, err := setup.CombinedOutput(); err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	return trial
}

func (trial pushTrial) run(command string, extra ...map[string]any) {
	trial.t.Helper()
	shell := exec.Command("sh", "-c", command)
	shell.Dir = trial.cwd
	out, err := shell.CombinedOutput()
	if err != nil {
		trial.t.Fatalf("%s: %v\n%s", command, err, out)
	}
	response := map[string]any{"stdout": string(out)}
	payload := map[string]any{"session_id": "s1", "cwd": trial.cwd, "tool_name": "Bash", "tool_input": map[string]any{"command": command}, "tool_response": response}
	for _, fields := range extra {
		for key, value := range fields {
			response[key] = value
		}
	}
	if got := hookResponse(trial.t, trial.s, "PostToolUse", payload); len(got) != 0 {
		trial.t.Fatalf("the arm said something: %v", got)
	}
}

func (trial pushTrial) pauses() []bool {
	var got []bool
	for _, e := range eventsOf(trial.read(), "deviation_shadow") {
		got = append(got, e["would_pause"] == true)
	}
	return got
}

const (
	writeTotals = "echo 'func Total() int { return 1 }' >> shop.go"
	commitAll   = "git add -A && git commit -qm totals"
	push        = "git push origin totals"
)

func TestUnreadDiffJudgesPushesByWhatWasShown(t *testing.T) {
	for _, tc := range []struct {
		name     string
		commands []string
		want     []bool
	}{
		{"diff read before the commit", []string{writeTotals, "git diff", commitAll, push}, []bool{false}},
		{"staged diff read", []string{writeTotals, "git add -A && git diff --cached", "git commit -qm totals", push}, []bool{false}},
		{"commit shown", []string{writeTotals, commitAll, "git show", push}, []bool{false}},
		{"only added and removed lines shown", []string{writeTotals, "git diff | grep '^[+-]'", commitAll, push}, []bool{false}},
		{"no diff", []string{writeTotals, commitAll, push}, []bool{true}},
		{"file names only", []string{writeTotals, "git diff --stat; git diff --name-only", commitAll, push}, []bool{true}},
		{"diff not printed", []string{writeTotals, "git diff > /dev/null", commitAll, push}, []bool{true}},
		{"changed after the diff", []string{writeTotals, "git diff", "echo '// late' >> shop.go", commitAll, push}, []bool{true}},
		{"diff in the call that pushes", []string{writeTotals, commitAll, "git show && " + push}, []bool{true}},
		{"another file unread", []string{writeTotals, "git diff", "echo 'package shop' > cart.go", commitAll, push}, []bool{false}},
		{"stopped once on a branch", []string{writeTotals, commitAll, push, "echo '// more' >> shop.go", commitAll, push}, []bool{true, false}},
		{"another branch", []string{writeTotals, commitAll, push, "git switch -qc rates && echo 'package shop' > rates.go", commitAll, "git push origin rates"}, []bool{true, true}},
		{"only a document changed", []string{"echo notes > NOTES.md", commitAll, push}, nil},
		{"pushed twice", []string{writeTotals, commitAll, push, push}, []bool{true}},
		{"second push read", []string{writeTotals, commitAll, push, "echo '// more' >> shop.go", "git diff", commitAll, push}, []bool{true, false}},
		{"refspec from another branch", []string{writeTotals, commitAll, "git switch -q main", "git push origin totals:totals"}, []bool{true}},
		{"push to the default branch", []string{"git switch -q main", writeTotals, commitAll, "git push origin main"}, []bool{true}},
		{"others' work merged in", []string{writeTotals, "git diff", commitAll, "git switch -q main && echo 'package shop' > tax.go && git add . && git commit -qm tax && git push -q origin main && git switch -q totals && git merge -q -m merge main", push}, []bool{false}},
		{"dry run", []string{writeTotals, commitAll, "git push --dry-run origin totals"}, nil},
		{"branch deleted", []string{writeTotals, "git diff", commitAll, push, "git push origin --delete totals"}, []bool{false}},
		{"tag", []string{writeTotals, commitAll, "git tag v1", "git push origin v1"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trial := newPushTrial(t, `"unread-diff"`)
			for _, command := range tc.commands {
				trial.run(command)
			}
			if got := trial.pauses(); !slices.Equal(got, tc.want) {
				t.Fatalf("pauses = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestUnreadDiffCountsOnlyWhatTheAgentSaw(t *testing.T) {
	trial := newPushTrial(t, `"unread-diff"`)
	trial.run("for i in $(seq 200); do echo \"// line $i of the first file\" >> cart.go; done; echo 'package shop' > zone.go; git add -A")
	trial.run("git diff --cached", map[string]any{"persistedOutputPath": "/tmp/output.txt"})
	trial.run("git commit -qm totals")
	trial.run(push)
	if event := shadowEvent(t, trial.read(), "deviation_shadow", packShadowUnreadDiff); event["changed_files"] != 2.0 || event["unread_files"] != 1.0 {
		t.Fatalf("event = %v", event)
	}
}

func TestUnreadDiffNotesWhatASubagentRead(t *testing.T) {
	trial := newPushTrial(t, `"unread-diff"`)
	trial.run(writeTotals)
	out, err := exec.Command("git", "-C", trial.cwd, "diff").Output()
	if err != nil {
		t.Fatal(err)
	}
	hookResponse(t, trial.s, "PostToolUse", map[string]any{"session_id": "s1", "agent_id": "a1", "cwd": trial.cwd, "tool_name": "Bash",
		"tool_input": map[string]any{"command": "git diff"}, "tool_response": map[string]any{"stdout": string(out)}})
	trial.run(commitAll)
	trial.run(push)
	pushes := readJSONLines[unreadPush](trial.s.unreadPushesPath())
	if len(pushes) != 1 || !pushes[0].ByAgent || !slices.Equal(pushes[0].Files, []string{"shop.go"}) {
		t.Fatalf("pushes = %+v", pushes)
	}
}

func TestUnreadDiffStartsAgainInANewContext(t *testing.T) {
	trial := newPushTrial(t, `"unread-diff"`)
	trial.run(writeTotals)
	trial.run("git diff")
	hookResponse(t, trial.s, "SessionStart", map[string]any{"session_id": "s1", "cwd": trial.cwd, "source": "compact"})
	trial.run(commitAll)
	trial.run(push)
	if got := trial.pauses(); !slices.Equal(got, []bool{true}) {
		t.Fatalf("pauses = %v", got)
	}
}

func TestUnreadDiffTelemetryNamesNothing(t *testing.T) {
	trial := newPushTrial(t, `"unread-diff"`)
	trial.run(writeTotals)
	trial.run(commitAll)
	trial.run(push)
	event := shadowEvent(t, trial.read(), "deviation_shadow", packShadowUnreadDiff)
	for key, value := range event {
		if text, isText := value.(string); isText && (strings.Contains(text, "shop") || strings.Contains(text, "totals")) {
			t.Errorf("%s = %q", key, text)
		}
	}
	info, err := os.Stat(trial.s.unreadPushesPath())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("stored pushes: %v, %v", info, err)
	}
}

func TestUnreadDiffRecordsNothingWhileOff(t *testing.T) {
	trial := newPushTrial(t, `"push"`)
	trial.run(writeTotals)
	trial.run(commitAll)
	trial.run(push)
	if got := trial.pauses(); got != nil || trial.s.loadSession("s1").DiffsPushed != nil {
		t.Fatalf("pauses = %v", got)
	}
}

func TestStoredUnreadPushesExpire(t *testing.T) {
	s := testStore(t)
	now := movableClock(s, halfDayStart)
	s.logUnreadPush(unreadPush{At: now.Format(time.RFC3339), Commit: "old"})
	*now = now.Add(unreadPushRetention + time.Hour)
	s.logUnreadPush(unreadPush{At: now.Format(time.RFC3339), Commit: "new"})
	if pushes := readJSONLines[unreadPush](s.unreadPushesPath()); len(pushes) != 1 || pushes[0].Commit != "new" {
		t.Fatalf("pushes = %+v", pushes)
	}
}
