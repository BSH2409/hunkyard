package preferences

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
	"time"
)

func requireAnnouncement(t *testing.T, response map[string]any, want announcement) string {
	t.Helper()
	line := textField(response["systemMessage"])
	if !strings.HasPrefix(line, want.emoji+" Hunkyard ") {
		t.Fatalf("line = %q, want %s", line, want.emoji)
	}
	return line
}

func requireQuiet(t *testing.T, response map[string]any) {
	t.Helper()
	if response["systemMessage"] != nil {
		t.Fatalf("announced %q", response["systemMessage"])
	}
}

func TestEachAnnouncementHasItsOwnEmojiAndNamesHunkyard(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range []announcement{rulesLoaded, rulesRestored, rulesRead, correctionNoted, ruleSaved, commandBlocked, checksFailed, reviewDelivered, reviewSorted, reviewHandled} {
		if a.emoji == "" || seen[a.emoji] || len(a.lines) == 0 {
			t.Errorf("%q is missing or shared, or has no lines", a.emoji)
		}
		seen[a.emoji] = true
		for _, line := range a.lines {
			if !strings.HasPrefix(line, "Hunkyard ") {
				t.Errorf("%q does not name Hunkyard", line)
			}
		}
	}
}

func TestPromptAnnouncesOneLine(t *testing.T) {
	s := testStore(t)
	captureRule(t, s, "Prefer clear names for services.", "naming")
	prompt := func(session, text string) map[string]any {
		return hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": session, "cwd": t.TempDir(), "prompt": text})
	}
	one := requireAnnouncement(t, prompt("s1", "rename this service with better names"), rulesLoaded)
	if !strings.Contains(one, "1 preference") || strings.Contains(one, "preferences") || strings.Contains(one, "clear names") {
		t.Fatalf("line for one rule = %q", one)
	}
	requireQuiet(t, prompt("s1", "rename this service with better names"))

	both := prompt("s2", "no, never give services single word names again")
	if both["hookSpecificOutput"] == nil {
		t.Fatal("the prompt loaded no rules, so it does not test the priority")
	}
	requireAnnouncement(t, both, correctionNoted)

	captureRule(t, s, "Name services by their operation.", "naming")
	if two := requireAnnouncement(t, prompt("s3", "rename this service with better names"), rulesLoaded); !strings.Contains(two, "2 preferences") {
		t.Fatalf("line for two rules = %q", two)
	}
}

func TestEditAnnouncesHunkyardAndNotThePack(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "tidy", map[string]string{"go": "---\nsurface: formatting\ntier: edit\nlanguages: go\n---\n- [group-methods] Keep the methods of one Go receiver type together.\n"})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	edit := map[string]any{"file_path": "/repo/internal/server/server.go"}
	line := requireAnnouncement(t, editContext(t, s, "Edit", edit), rulesLoaded)
	for _, content := range []string{"tidy", "server", "receiver"} {
		if strings.Contains(line, content) {
			t.Errorf("%q shows %q", line, content)
		}
	}
	requireQuiet(t, editContext(t, s, "Edit", edit))
}

func TestCompactionAnnouncesRestoredRules(t *testing.T) {
	s := testStore(t)
	captureRule(t, s, "Prefer clear names for services.", "naming")
	hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "s1", "cwd": t.TempDir(), "prompt": "rename this service with better names"})
	start := func(source string) map[string]any {
		return hookResponse(t, s, "SessionStart", map[string]any{"session_id": "s1", "cwd": t.TempDir(), "source": source})
	}
	requireQuiet(t, start("resume"))
	if line := requireAnnouncement(t, start("compact"), rulesRestored); !strings.Contains(line, "1 preference ") {
		t.Fatalf("line = %q", line)
	}
}

func TestStopShowsAPublishedReviewOnce(t *testing.T) {
	s := testStore(t)
	s.hostKind = "claude"
	withReviews(t, []ReviewNotice{{ReviewID: "aaaaaaaaaaaa", Pending: 1, BatchID: "batch_1", Disposition: "request_changes"}})
	signal := filepath.Join(s.StatuslineDir(), "s1.json")
	stop := func() {
		requireQuiet(t, hookResponse(t, s, "Stop", map[string]any{"session_id": "s1", "cwd": t.TempDir()}))
	}
	stop()
	if got := s.currentMotion("s1"); got != reviewDelivered.motion {
		t.Fatalf("status line shows %q", got)
	}
	if err := os.Remove(signal); err != nil {
		t.Fatal(err)
	}
	stop()
	if _, err := os.Stat(signal); !os.IsNotExist(err) {
		t.Fatalf("shown again: %v", err)
	}
}

func TestBlockedCommandIsAnnounced(t *testing.T) {
	s := testStore(t)
	run := func(command string) map[string]any {
		return hookResponse(t, s, "PreToolUse", map[string]any{"session_id": "s1", "cwd": t.TempDir(), "tool_name": "Bash", "tool_input": map[string]any{"command": command}})
	}
	response := run("hunkyard preferences allow rule_x --once")
	if record(response["hookSpecificOutput"])["permissionDecision"] != "deny" {
		t.Fatalf("not denied: %v", response)
	}
	requireAnnouncement(t, response, commandBlocked)
	requireQuiet(t, run("ls"))
}

func TestAgentCommandsAreAnnouncedByWhatTheyDid(t *testing.T) {
	for _, tc := range []struct {
		name, command, output string
		want                  *announcement
	}{
		{"saved rule", "printf x | '/usr/bin/hunkyard' preferences capture --explicit --json", `{"action":"activated","id":"obs_1","status":"success"}`, &ruleSaved},
		{"saved rule, text", "hunkyard preferences capture --explicit", `action="activated" id="obs_1" status="success"`, &ruleSaved},
		{"noted correction", "hunkyard preferences capture --json", `{"action":"created","id":"obs_1","status":"success"}`, &correctionNoted},
		{"duplicate", "hunkyard preferences capture --json", `{"action":"duplicate","id":"obs_1","status":"success"}`, nil},
		{"nothing to save", "hunkyard preferences capture --json", `{"action":"ignored","id":null,"status":"no_work"}`, nil},
		{"read rules", "cd /repo && hunkyard preferences pack show shared-database --topic data", "🗄️ Vault · data:\n- Add a limit.\n", &rulesRead},
		{"read rules as JSON", "hunkyard preferences pack show shared-database --json", `{"rules":"🗄️ Vault · data:\n- Add a limit.\n","status":"success"}`, &rulesRead},
		{"unknown pack", "hunkyard preferences pack show nope || true", "", nil},
		{"classified", "hunkyard feedback learn --session a --batch b --json", `{"report":{},"status":"classified"}`, &reviewSorted},
		{"acknowledged", "HUNKYARD_OWNER_ID=x hunkyard feedback ack --session a --batch b --json", `{"status":"acknowledged"}`, &reviewHandled},
		{"saved while classifying", "hunkyard feedback learn --json; hunkyard preferences capture --json", "{\"status\":\"classified\"}\n{\"action\":\"activated\"}", &ruleSaved},
		{"only mentioned", "grep -r 'hunkyard preferences capture' .", `docs: {"action":"activated"}`, nil},
		{"printed", "echo hunkyard feedback ack", `{"status":"acknowledged"}`, nil},
		{"another command", "hunkyard preferences list --json", `{"status":"success"}`, nil},
		{"started in the background", "hunkyard", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			for host, result := range map[string]any{
				"claude": map[string]any{"stdout": tc.output, "stderr": "", "interrupted": false},
				"codex":  "Chunk ID: x\nWall time: 0.002 seconds\nProcess exited with code 0\nFinal output:\n" + tc.output,
			} {
				s.hostKind = host
				response := hookResponse(t, s, "PostToolUse", map[string]any{"session_id": "s1", "tool_name": "Bash", "tool_use_id": "t1", "tool_input": map[string]any{"command": tc.command}, "tool_response": result})
				switch {
				case host == "claude":
					requireQuiet(t, response)
					want := ""
					if tc.want != nil {
						want = tc.want.motion
					}
					if got := s.currentMotion("s1"); got != want {
						t.Fatalf("status line shows %q, want %q", got, want)
					}
				case tc.want == nil:
					requireQuiet(t, response)
				default:
					requireAnnouncement(t, response, *tc.want)
				}
			}
		})
	}
}

func TestFailedAgentCommandIsNotAnnounced(t *testing.T) {
	s := testStore(t)
	payload := map[string]any{"session_id": "s1", "tool_name": "Bash", "tool_input": map[string]any{"command": "hunkyard feedback ack --json"}}
	s.hostKind = "claude"
	payload["tool_response"] = `{"status":"acknowledged"}`
	requireQuiet(t, hookResponse(t, s, "PostToolUseFailure", payload))
	s.hostKind = "codex"
	requireQuiet(t, hookResponse(t, s, "PostToolUse", payload))
	payload["tool_response"] = "Chunk ID: x\nWall time: 0.002 seconds\nProcess exited with code 1\nFinal output:\n{\"status\":\"acknowledged\"}"
	requireQuiet(t, hookResponse(t, s, "PostToolUse", payload))
}

func TestStatusLineMarksEachEventForOneRefresh(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	t.Setenv(statuslineAnimatedEnv, "")
	s := testStore(t)
	captureRule(t, s, "Prefer clear names.", "naming")
	s.hostKind = "claude"
	statusline := func(session string, args ...string) string {
		var out bytes.Buffer
		if exit := Run(append([]string{"statusline", "--root", s.config.Root}, args...), strings.NewReader(`{"session_id":"`+session+`","model":{"id":"x"}}`), &out, &bytes.Buffer{}); exit != 0 {
			t.Fatalf("exit %d", exit)
		}
		return strings.TrimSuffix(out.String(), "\n")
	}
	plain := statusline("s1", "--events")
	if !strings.HasPrefix(plain, "◆ Hunkyard: 1 rules · 0 pending · ") || strings.Contains(plain, "\x1b") {
		t.Fatalf("plain line = %q", plain)
	}
	for _, tc := range []struct {
		event announcement
		want  string
	}{
		{rulesLoaded, "\x1b[1;38;5;51m◈ Hunkyard: 1 rules"},
		{correctionNoted, "\x1b[1;38;5;220m0 pending ▲\x1b[22;39m · maint"},
		{commandBlocked, "\x1b[1;38;5;203m◈ Hunkyard: 1 rules"},
	} {
		s.config.Clock = time.Now
		response := map[string]any{}
		s.announce(response, tc.event, 1, "s1", "seed")
		requireQuiet(t, response)
		if got := statusline("s1", "--events"); !strings.Contains(got, tc.want) {
			t.Errorf("%s line = %q, want %q", tc.event.motion, got, tc.want)
		}
		if other, unasked := statusline("s2", "--events"), statusline("s1"); other != plain || unasked != plain {
			t.Errorf("shown outside its session (%q) or without --events (%q)", other, unasked)
		}
		s.config.Clock = func() time.Time { return time.Now().Add(statuslineFrameLasts) }
		if got := s.currentMotion("s1"); got != "" {
			t.Errorf("%s still shown after its refresh", got)
		}
	}
	s.config.Clock = time.Now
	s.announce(map[string]any{}, rulesLoaded, 1, "s1", "seed")
	t.Setenv(statuslineAnimatedEnv, "1")
	if got := statusline("s1", "--events"); got != plain {
		t.Fatalf("event shown although the mod draws it: %q", got)
	}
}

func TestStatuslineSignalsStayInTheirFolderAndExpire(t *testing.T) {
	s := testStore(t)
	s.hostKind = "claude"
	s.config.Clock = time.Now
	s.announce(map[string]any{}, rulesLoaded, 1, "../escape", "")
	if _, err := os.Stat(s.StatuslineDir()); !os.IsNotExist(err) {
		t.Fatalf("a signal was written for an unsafe session: %v", err)
	}
	s.announce(map[string]any{}, rulesLoaded, 1, "old", "")
	old := filepath.Join(s.StatuslineDir(), "old.json")
	if err := os.Chtimes(old, time.Time{}, time.Now().Add(-signalKept-time.Minute)); err != nil {
		t.Fatal(err)
	}
	s.announce(map[string]any{}, rulesLoaded, 1, "new", "")
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("an expired signal was kept: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.StatuslineDir(), "new.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := s.currentMotion("new"); got != "" {
		t.Fatalf("damaged signal shown: %q", got)
	}
}
