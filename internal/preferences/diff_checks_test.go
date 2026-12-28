package preferences

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func flags(t *testing.T, name, path, line string) bool {
	t.Helper()
	check, ok := builtInChecks[name]
	if !ok {
		t.Fatalf("missing check %s", name)
	}
	findings, err := testStore(t).runCheck(check, []ChangedFile{newFile(path, line)})
	if err != nil {
		t.Fatal(err)
	}
	return len(findings) > 0
}

func TestRubySingleLineDefCheck(t *testing.T) {
	tests := []struct {
		line string
		want bool
	}{
		{"def a; 1; end", true},
		{"  def name = @name", true},
		{"def empty; end", true},
		{"def call(x)", false},
		{"  default = 1", false},
	}
	for _, tt := range tests {
		if got := flags(t, "ruby_single_line_def", "a.rb", tt.line); got != tt.want {
			t.Errorf("ruby_single_line_def(%q) = %v", tt.line, got)
		}
	}
	if flags(t, "ruby_single_line_def", "a.go", "def a; 1; end") {
		t.Fatal("ruby check ran on a Go file")
	}
}

func TestRubySemicolonStatementCheck(t *testing.T) {
	tests := []struct {
		line string
		want bool
	}{
		{"a = 1; b = 2", true},
		{`puts "a; b"`, false},
		{"x = 1 # one; two", false},
		{"x = 'a;' ; y", true},
		{"x = 1; # done", true},
	}
	for _, tt := range tests {
		if got := flags(t, "ruby_semicolon_statement", "a.rb", tt.line); got != tt.want {
			t.Errorf("ruby_semicolon_statement(%q) = %v", tt.line, got)
		}
	}
}

func stopRepo(t *testing.T) (*Store, string) {
	t.Helper()
	s, _ := guardedStore(t, "diff_check", "ruby_single_line_def")
	repo := guardRepo(t)
	stage(t, repo, "app.rb")
	if out, err := exec.Command("git", "-C", repo, "commit", "-qm", "init").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(repo, "app.rb"), []byte("x\ndef a; 1; end\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return s, repo
}

func stopResponse(t *testing.T, s *Store, repo string, active bool) map[string]any {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"hook_event_name": "Stop", "session_id": "s1", "cwd": repo, "stop_hook_active": active})
	var out bytes.Buffer
	s.hook("Stop", bytes.NewReader(payload), &out, &bytes.Buffer{})
	var response map[string]any
	if err := json.Unmarshal(out.Bytes(), &response); err != nil {
		t.Fatalf("invalid response %q", out.String())
	}
	return response
}

func TestStopBlocksOnceThenAllows(t *testing.T) {
	s, repo := stopRepo(t)
	first := stopResponse(t, s, repo, false)
	if first["decision"] != "block" || !strings.Contains(textField(first["reason"]), "app.rb:2") {
		t.Fatalf("violation not blocked: %v", first)
	}
	requireAnnouncement(t, first, checksFailed)
	if second := stopResponse(t, s, repo, false); second["decision"] == "block" {
		t.Fatal("blocked twice for the same changes")
	}
}

func TestStopSkipsWhenTurnChangedNothing(t *testing.T) {
	s, repo := stopRepo(t)
	if err := s.updateSession("s1", func(state *sessionState) { state.TurnDiffDigest = workingDiffDigest(repo) }); err != nil {
		t.Fatal(err)
	}
	if response := stopResponse(t, s, repo, false); response["decision"] == "block" {
		t.Fatal("blocked although this turn changed nothing")
	}
}

func TestStopHonoursStopHookActive(t *testing.T) {
	s, repo := stopRepo(t)
	if response := stopResponse(t, s, repo, true); response["decision"] == "block" {
		t.Fatal("blocked during a stop-hook continuation")
	}
}

func TestPromptRecordsTurnDiffDigest(t *testing.T) {
	s, repo := stopRepo(t)
	payload, _ := json.Marshal(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "cwd": repo, "prompt": "keep going with the service refactor"})
	s.hook("UserPromptSubmit", bytes.NewReader(payload), &bytes.Buffer{}, &bytes.Buffer{})
	if got := s.loadSession("s1").TurnDiffDigest; got != workingDiffDigest(repo) {
		t.Fatalf("turn start not fingerprinted: %q", got)
	}
	if response := stopResponse(t, s, repo, false); response["decision"] == "block" {
		t.Fatal("changes from before this turn were reviewed")
	}
}

func TestPromptSkipsDiffBaselineForOtherRepositories(t *testing.T) {
	s := testStore(t)
	repo := guardRepo(t)
	result, err := s.Capture(CaptureInput{
		Feedback: "Write Ruby methods over several lines.", Directive: "Write Ruby methods over several lines.",
		Scope: "repository", RepoKey: "other-0123456789ab", Surfaces: []string{"ruby"},
		Explicit: true, Source: "cli", SessionID: "seed", TurnID: "seed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.addGuard("diff_check", result.RuleID, []string{"ruby_single_line_def"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "cwd": repo, "prompt": "status?"})
	s.hook("UserPromptSubmit", bytes.NewReader(payload), &bytes.Buffer{}, &bytes.Buffer{})
	state := s.loadSession("s1")
	if state.TurnDiffDigest != "" || len(state.TurnAddedLines) != 0 {
		t.Fatal("an out-of-scope guard captured the repository diff")
	}
}

func TestStopIgnoresLinesPresentAtTurnStart(t *testing.T) {
	s, repo := stopRepo(t)
	payload, _ := json.Marshal(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "cwd": repo, "prompt": "update the readme wording for the service"})
	s.hook("UserPromptSubmit", bytes.NewReader(payload), &bytes.Buffer{}, &bytes.Buffer{})
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("docs\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", repo, "add", "-N", "README.md").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if response := stopResponse(t, s, repo, false); response["decision"] == "block" {
		t.Fatalf("blocked on the user's own earlier line: %v", response["reason"])
	}
	if err := os.WriteFile(filepath.Join(repo, "app.rb"), []byte("x\ndef a; 1; end\ndef b; 2; end\n"), 0600); err != nil {
		t.Fatal(err)
	}
	response := stopResponse(t, s, repo, false)
	reason := textField(response["reason"])
	if response["decision"] != "block" || !strings.Contains(reason, "app.rb:3") || strings.Contains(reason, "app.rb:2") {
		t.Fatalf("new violation not isolated: %q", reason)
	}
}

func TestStopChecksNewUntrackedFiles(t *testing.T) {
	s, repo := stopRepo(t)
	payload, _ := json.Marshal(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "cwd": repo, "prompt": "add the new service file please"})
	s.hook("UserPromptSubmit", bytes.NewReader(payload), &bytes.Buffer{}, &bytes.Buffer{})
	if err := os.MkdirAll(filepath.Join(repo, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "lib", "service.rb"), []byte("class Service\n  def call; run; end\nend\n"), 0600); err != nil {
		t.Fatal(err)
	}
	response := stopResponse(t, s, repo, false)
	if response["decision"] != "block" || !strings.Contains(textField(response["reason"]), "lib/service.rb:2") {
		t.Fatalf("new untracked file not checked: %v", response["reason"])
	}
}

func TestStopChecksTheWholeRepositoryFromASubfolder(t *testing.T) {
	s, repo := stopRepo(t)
	web := filepath.Join(repo, "web")
	for _, dir := range []string{web, filepath.Join(repo, "lib")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(repo, filepath.FromSlash(name)), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("lib/earlier.rb", "def early; 1; end\n")
	hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "s1", "cwd": web, "prompt": "add the new service files please"})
	if response := stopResponse(t, s, web, false); response["decision"] == "block" {
		t.Fatalf("blocked although this turn changed nothing: %v", response["reason"])
	}
	write("lib/new.rb", "def a; 1; end\n")
	write("web/new.rb", "def b; 1; end\n")
	reason := textField(stopResponse(t, s, web, false)["reason"])
	if !strings.Contains(reason, "- lib/new.rb:1") || !strings.Contains(reason, "- web/new.rb:1") || strings.Contains(reason, "earlier.rb") {
		t.Fatalf("checks from a subfolder: %q", reason)
	}
}
