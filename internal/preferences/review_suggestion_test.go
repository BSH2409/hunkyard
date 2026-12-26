package preferences

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	writeTotals = "echo 'func Total() int { return 1 }' >> shop.go"
	commitAll   = "git add -A && git commit -qm totals"
	push        = "git push origin totals"
	writeCart   = "{ echo 'package shop'; for i in $(seq 149); do echo \"// line $i\"; done; } > cart.go"
)

type pushTrial struct {
	t    *testing.T
	s    *Store
	cwd  string
	read func() []map[string]any
}

// newSuggestionTrial checks out a branch named totals in a repository whose
// main is on its remote.
func newSuggestionTrial(t *testing.T, mode string) pushTrial {
	t.Helper()
	read := telemetryOn(t)
	writeGlobalConfig(t, `{"review_suggestions":"`+mode+`"}`)
	s := testStore(t)
	s.hostKind = "claude"
	for _, name := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(name, "t")
	}
	for _, name := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(name, "t@example.com")
	}
	root := t.TempDir()
	setup := exec.Command("sh", "-c", `git init -q --bare -b main remote.git && git init -q -b main shop && cd shop && echo 'package shop' > shop.go &&
		git add . && git commit -qm init && git remote add origin ../remote.git && git push -q origin main && git fetch -q && git switch -qc totals`)
	setup.Dir = root
	if out, err := setup.CombinedOutput(); err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	return pushTrial{t: t, s: s, cwd: filepath.Join(root, "shop"), read: read}
}

func (trial pushTrial) run(command string) {
	trial.t.Helper()
	shell := exec.Command("sh", "-c", command)
	shell.Dir = trial.cwd
	out, err := shell.CombinedOutput()
	if err != nil {
		trial.t.Fatalf("%s: %v\n%s", command, err, out)
	}
	payload := map[string]any{"session_id": "s1", "cwd": trial.cwd, "tool_name": "Bash", "tool_input": map[string]any{"command": command}, "tool_response": map[string]any{"stdout": string(out)}}
	if got := hookResponse(trial.t, trial.s, "PostToolUse", payload); len(got) != 0 {
		trial.t.Fatalf("the push itself said something: %v", got)
	}
}

func (trial pushTrial) stop(extra map[string]any) string {
	trial.t.Helper()
	payload := map[string]any{"session_id": "s1", "cwd": trial.cwd}
	for key, value := range extra {
		payload[key] = value
	}
	return textField(hookResponse(trial.t, trial.s, "Stop", payload)["systemMessage"])
}

func TestReviewSuggestionFollowsAPush(t *testing.T) {
	for _, tc := range []struct {
		name     string
		commands []string
		want     []string // empty: nothing is said
	}{
		{"a large push", []string{writeCart, commitAll, push}, []string{"150 changed lines in 1 file ", "/hunkyard origin/main...totals"}},
		{"a small push", []string{writeTotals, commitAll, push}, nil},
		{"only committed", []string{writeCart, commitAll}, nil},
		{"dry run", []string{writeCart, commitAll, "git push --dry-run origin totals"}, nil},
		{"a document", []string{"seq 200 > NOTES.md", commitAll, push}, nil},
		{"a bundled file", []string{"seq 200 > shop.min.js", commitAll, push}, nil},
		{"a renamed file", []string{writeCart, commitAll, "git push -q origin totals:main && git fetch -q && git mv cart.go basket.go", commitAll, push}, nil},
		{"the default branch", []string{"git switch -q main", writeCart, commitAll, "git push origin main"}, []string{"150 changed lines", "/hunkyard ", ".."}},
		{"a UI file", []string{"mkdir web && seq 120 > web/cart.js && seq 30 > cart.css", commitAll, push}, []string{"150 changed lines in 2 files", "changes 2 UI files", "/hunkyard live"}},
		{"a UI test", []string{"mkdir web && seq 120 > web/cart.test.js", commitAll, push}, []string{"120 changed lines"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trial := newSuggestionTrial(t, "show")
			for _, command := range tc.commands {
				trial.run(command)
			}
			got := trial.stop(nil)
			if len(tc.want) == 0 && got != "" {
				t.Fatalf("said %q", got)
			}
			for _, part := range tc.want {
				if !strings.Contains(got, part) {
					t.Errorf("said %q, want %q in it", got, part)
				}
			}
			if strings.Contains(got, "UI file") != strings.Contains(strings.Join(tc.want, " "), "UI file") {
				t.Errorf("UI line in %q", got)
			}
			if again := trial.stop(nil); again != "" {
				t.Errorf("said again: %q", again)
			}
		})
	}
}

func TestReviewSuggestionSkipsWhatWasOpened(t *testing.T) {
	trial := newSuggestionTrial(t, "show")
	repo, err := RepositoryKey(trial.cwd)
	if err != nil {
		t.Fatal(err)
	}
	trial.run(writeCart)
	if err := trial.s.NoteOpenedReview(repo, "totals", map[string]int{"cart.go": 150}); err != nil {
		t.Fatal(err)
	}
	trial.run(commitAll)
	trial.run(push)
	if got := trial.stop(nil); got != "" {
		t.Fatalf("suggested an opened change: %q", got)
	}
	trial.run("echo '// fix' >> cart.go && " + commitAll + " && " + push)
	if got := trial.stop(nil); got != "" {
		t.Fatalf("suggested a one-line fix: %q", got)
	}
	trial.run("seq -f '// more %g' 120 >> cart.go && " + commitAll + " && " + push)
	if got := trial.stop(nil); !strings.Contains(got, "121 changed lines") {
		t.Fatalf("said %q, want the 121 lines added since", got)
	}
}

func TestReviewSuggestionWaitsForAQuietStop(t *testing.T) {
	trial := newSuggestionTrial(t, "show")
	open := true
	wired := reviewIsOpen
	SetReviewIsOpen(func(string) bool { return open })
	t.Cleanup(func() { SetReviewIsOpen(wired) })
	trial.run(writeCart)
	trial.run(commitAll)
	trial.run(push)
	if got := trial.stop(nil); got != "" {
		t.Fatalf("spoke during a review: %q", got)
	}
	open = false
	if got := trial.stop(map[string]any{"background_tasks": []any{map[string]any{"id": "b1"}}}); got != "" {
		t.Fatalf("spoke while background work ran: %q", got)
	}
	if got := trial.stop(map[string]any{"stop_hook_active": true}); got != "" {
		t.Fatalf("spoke during a continued stop: %q", got)
	}
	if got := trial.stop(nil); got == "" {
		t.Fatal("said nothing at the quiet stop")
	}
}

func TestReviewSuggestionDoesNotNag(t *testing.T) {
	trial := newSuggestionTrial(t, "show")
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	trial.s.config.Clock = func() time.Time { return now }
	pushMore := func(lines string) string {
		trial.run("seq -f '// more %g' " + lines + " >> cart.go && " + commitAll + " && " + push)
		return trial.stop(nil)
	}
	trial.run("echo 'package shop' > cart.go")
	if pushMore("150") == "" {
		t.Fatal("no first line")
	}
	if got := pushMore("1200"); got != "" {
		t.Fatalf("spoke again the same day: %q", got)
	}
	now = now.Add(25 * time.Hour)
	if pushMore("10") == "" {
		t.Fatal("no second line a day and 1,000 lines later")
	}
	now = now.Add(25 * time.Hour)
	if got := pushMore("3000"); got != "" {
		t.Fatalf("spoke a third time: %q", got)
	}
}

func TestReviewSuggestionRecordsWithoutSpeaking(t *testing.T) {
	trial := newSuggestionTrial(t, "record")
	trial.run(writeCart)
	trial.run(commitAll)
	trial.run(push)
	if got := trial.stop(nil); got != "" {
		t.Fatalf("said %q", got)
	}
	events := eventsOf(trial.read(), "review_suggestion")
	if len(events) != 1 || events[0]["shown"] != false || events[0]["changed_lines"] != 150.0 || events[0]["changed_files"] != 1.0 {
		t.Fatalf("events = %v", events)
	}
}

func TestReviewedBranch(t *testing.T) {
	trial := newSuggestionTrial(t, "show")
	for commitRange, want := range map[string]string{
		"": "main", "origin/main...HEAD": "main", "origin/main...totals": "totals", "main..totals": "totals", "main..0123456789": "main",
	} {
		if got := ReviewedBranch(trial.cwd, commitRange, "main"); got != want {
			t.Errorf("ReviewedBranch(%q) = %q, want %q", commitRange, got, want)
		}
	}
}
