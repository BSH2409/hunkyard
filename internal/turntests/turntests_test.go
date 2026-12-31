//go:build !windows

package turntests

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/toolhooks"
	"github.com/BSH2409/hunkyard/internal/tools"
)

type agentSession struct {
	t          *testing.T
	home, repo string
	limit      time.Duration
}

// startSession sets a command that counts its runs in the ignored file runs.
func startSession(t *testing.T, command string) agentSession {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	repo := t.TempDir()
	testutil.Git(t, repo, "init", "-q")
	s := agentSession{t: t, home: t.TempDir(), repo: repo, limit: 10 * time.Second}
	s.write(".gitignore", "runs\n")
	s.write("main.go", "package main\n")
	testutil.Git(t, repo, "add", "-A")
	testutil.Git(t, repo, "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-qm", "start")
	if err := SetCommand(s.home, repo, "echo run >> runs; "+command); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s agentSession) write(name, text string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.repo, name), []byte(text), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s agentSession) event(event string) toolhooks.Reply {
	s.t.Helper()
	call := toolhooks.Call{Host: tools.Claude, Event: event, Session: "s1", Cwd: s.repo, Tool: "Bash"}
	reply, err := answer(s.home, call, s.limit)
	if err != nil {
		s.t.Fatal(err)
	}
	return reply
}

// turn is one tool call that writes main.go, or none when text is empty.
func (s agentSession) turn(text string) toolhooks.Reply {
	s.t.Helper()
	if text != "" {
		s.event(toolhooks.PreToolUse)
		s.write("main.go", text)
	}
	return s.event(toolhooks.Stop)
}

func (s agentSession) runs() int {
	data, _ := os.ReadFile(filepath.Join(s.repo, "runs"))
	return strings.Count(string(data), "run")
}

func TestPassingTestsAreANotice(t *testing.T) {
	s := startSession(t, "true")
	if reply := s.turn("package a\n"); reply.Continue != "" || !strings.HasPrefix(reply.Notice, "Tests after edits: passed in ") {
		t.Fatalf("reply = %+v", reply)
	}
}

func TestATurnWithoutEditsRunsNothing(t *testing.T) {
	s := startSession(t, "false")
	if reply := s.turn(""); reply != (toolhooks.Reply{}) {
		t.Errorf("without a tool call: %+v", reply)
	}
	s.event(toolhooks.PreToolUse)
	if reply := s.event(toolhooks.Stop); reply != (toolhooks.Reply{}) {
		t.Errorf("with a tool call that read: %+v", reply)
	}
	s.write("main.go", "package byuser\n")
	s.write("zebra.go", "package byuser\n")
	s.event(toolhooks.PreToolUse)
	testutil.Git(t, s.repo, "add", "-A")
	testutil.Git(t, s.repo, "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-qm", "user's edit")
	if reply := s.event(toolhooks.Stop); reply != (toolhooks.Reply{}) || s.runs() != 0 {
		t.Errorf("after the user's own edit and a commit: %+v, %d runs", reply, s.runs())
	}
}

func TestEveryKindOfChangeRunsTheTests(t *testing.T) {
	s := startSession(t, "true")
	for name, change := range map[string]func() error{
		"new file": func() error { return os.WriteFile(filepath.Join(s.repo, "new.go"), nil, 0o644) },
		"mode":     func() error { return os.Chmod(filepath.Join(s.repo, "main.go"), 0o755) },
		"deletion": func() error { return os.Remove(filepath.Join(s.repo, ".gitignore")) },
	} {
		s.event(toolhooks.PreToolUse)
		if err := change(); err != nil {
			t.Fatal(err)
		}
		// Later calls of the turn must not move its start.
		s.event(toolhooks.PreToolUse)
		if s.event(toolhooks.Stop).Notice == "" {
			t.Errorf("%s: no run", name)
		}
	}
}

func TestAFailureIsSentBackOnce(t *testing.T) {
	s := startSession(t, `for i in $(seq 1 80); do echo "line $i"; done; echo broken >&2; test "$(cat main.go)" = fixed`)
	first := s.turn("one")
	if first.Notice != "Tests after edits: failed, sent back to Claude Code" {
		t.Errorf("notice = %q", first.Notice)
	}
	for text, isWanted := range map[string]bool{"seq 1 80": true, "exit status 1": true, "line 32\n": true, "broken": true, "line 31\n": false} {
		if strings.Contains(first.Continue, text) != isWanted {
			t.Errorf("%q wanted %v in:\n%s", text, isWanted, first.Continue)
		}
	}
	if second := s.turn("two"); second.Continue != "" || second.Notice != "Tests after edits: failed again" {
		t.Errorf("second failure: %+v", second)
	}
	if third := s.turn("three"); third.Continue == "" {
		t.Errorf("the next prompt's failure was not sent back: %+v", third)
	}
	if fixed := s.turn("fixed"); fixed.Continue != "" || !strings.Contains(fixed.Notice, "passed") {
		t.Errorf("after the fix: %+v", fixed)
	}
	if later := s.turn("four"); later.Continue == "" {
		t.Errorf("a failure after a pass was not sent back: %+v", later)
	}
}

func TestAnUnansweredFailureEndsTheRow(t *testing.T) {
	s := startSession(t, "false")
	s.turn("one")
	if reply := s.turn(""); reply != (toolhooks.Reply{}) || s.runs() != 1 {
		t.Fatalf("no edits after the failure: %+v, %d runs", reply, s.runs())
	}
	if reply := s.turn("two"); reply.Continue == "" {
		t.Fatalf("a new turn's failure was not sent back: %+v", reply)
	}
}

func TestFilesTheTestsWriteDoNotRunThemAgain(t *testing.T) {
	s := startSession(t, "date +%N > report.txt; echo formatted > main.go")
	s.turn("one")
	s.event(toolhooks.PreToolUse)
	s.event(toolhooks.Stop)
	if s.runs() != 1 {
		t.Fatalf("%d runs", s.runs())
	}
}

func TestATimeoutStopsTheWholeCommandAndIsNotSentBack(t *testing.T) {
	s := startSession(t, "sleep 60 & echo $! > child; wait")
	s.limit = 300 * time.Millisecond
	started := time.Now()
	if reply := s.turn("one"); reply.Continue != "" || reply.Notice != "Tests after edits: stopped after 300ms" {
		t.Errorf("reply = %+v", reply)
	}
	if spent := time.Since(started); spent > 5*time.Second {
		t.Errorf("took %s", spent)
	}
	s.expectChildGone()
}

func TestAChildLeftBehindIsStopped(t *testing.T) {
	s := startSession(t, "sleep 60 & echo $! > child")
	if reply := s.turn("one"); !strings.Contains(reply.Notice, "passed") {
		t.Errorf("reply = %+v", reply)
	}
	s.expectChildGone()
}

func (s agentSession) expectChildGone() {
	s.t.Helper()
	data, err := os.ReadFile(filepath.Join(s.repo, "child"))
	if err != nil {
		s.t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		s.t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		// A container without an init keeps the killed child as a zombie.
		if stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil && strings.Contains(string(stat), ") Z ") {
			return
		}
	}
	s.t.Error("the child is still running")
}

func TestACommandThatCannotStartIsNotSentBack(t *testing.T) {
	s := startSession(t, "no-such-command-here")
	if reply := s.turn("one"); reply.Continue != "" || !strings.HasPrefix(reply.Notice, "Tests after edits: could not start: ") || !strings.Contains(reply.Notice, "no-such-command-here") {
		t.Errorf("reply = %+v", reply)
	}
	t.Setenv("SHELL", "/no/such/shell")
	if reply := s.turn("two"); reply.Continue != "" || !strings.Contains(reply.Notice, "could not start") {
		t.Errorf("without a shell: %+v", reply)
	}
}

func TestOutputSentBackIsBounded(t *testing.T) {
	s := startSession(t, "head -c 5000000 /dev/zero | tr '\\0' x; echo; echo the end; exit 1")
	if reply := s.turn("one"); len(reply.Continue) > outputLimit+1000 || !strings.Contains(reply.Continue, "the end") {
		t.Errorf("%d bytes", len(reply.Continue))
	}
}

func TestLinkedWorktreesShareTheCommandAndRunInTheirOwnRoot(t *testing.T) {
	s := startSession(t, "pwd > where")
	linked := filepath.Join(t.TempDir(), "linked")
	testutil.Git(t, s.repo, "worktree", "add", "-q", linked)
	if err := os.Mkdir(filepath.Join(linked, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(s.repo, link); err != nil {
		t.Fatal(err)
	}
	for _, cwd := range []string{linked, link} {
		if command, err := Command(s.home, cwd); err != nil || !strings.HasSuffix(command, "pwd > where") {
			t.Errorf("%s: %q, %v", cwd, command, err)
		}
	}
	s.repo = filepath.Join(linked, "sub")
	s.turn("package sub\n")
	where, _ := os.ReadFile(filepath.Join(linked, "where"))
	if filepath.Base(strings.TrimSpace(string(where))) != "linked" {
		t.Errorf("ran in %q", where)
	}
}

func TestSilentWithoutACommand(t *testing.T) {
	s := startSession(t, "true")
	if err := SetCommand(s.home, s.repo, ""); err != nil {
		t.Fatal(err)
	}
	if reply := s.turn("one"); reply != (toolhooks.Reply{}) {
		t.Errorf("reply = %+v", reply)
	}
	outside := t.TempDir()
	if SetCommand(s.home, outside, "true") == nil {
		t.Error("a command was set outside a repository")
	}
}

func TestStateIsPrivateAndRemoved(t *testing.T) {
	s := startSession(t, "true")
	folder := filepath.Join(s.home, ".hunkyard", "tools", "tests")
	s.event(toolhooks.PreToolUse)
	entries, _ := os.ReadDir(folder)
	if len(entries) != 1 {
		t.Fatalf("entries = %v", entries)
	}
	if info, _ := entries[0].Info(); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", info.Mode())
	}
	stale := filepath.Join(folder, "stale.json")
	if err := os.WriteFile(stale, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(stale, past, past); err != nil {
		t.Fatal(err)
	}
	s.event(toolhooks.Stop)
	s.event(toolhooks.PreToolUse)
	s.event(toolhooks.Stop)
	if entries, _ := os.ReadDir(folder); len(entries) != 0 {
		t.Errorf("left %v", entries)
	}
}

func TestTheTimeLimitIsTheUsersAndCodexHasItsOwn(t *testing.T) {
	home := t.TempDir()
	limits := func() [2]time.Duration {
		var limits [2]time.Duration
		for i, host := range []tools.Host{tools.Claude, tools.Codex} {
			switches, err := tools.Read(tools.File(home))
			if err != nil {
				t.Fatal(err)
			}
			limits[i] = timeLimit(switches, host)
		}
		return limits
	}
	for text, want := range map[string][2]time.Duration{"": {2 * time.Minute, 2 * time.Minute}, "1": {time.Minute, time.Minute}, "9": {9 * time.Minute, 2 * time.Minute}} {
		if err := tools.SetOption(tools.File(home), tools.TestMinutes, text); err != nil {
			t.Fatal(err)
		}
		if got := limits(); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}
