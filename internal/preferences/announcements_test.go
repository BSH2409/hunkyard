package preferences

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func TestStopAnnouncesAPublishedReview(t *testing.T) {
	s := testStore(t)
	s.hostKind = "claude"
	withReviews(t, []ReviewNotice{{ReviewID: "aaaaaaaaaaaa", Pending: 1, BatchID: "batch_1", Disposition: "request_changes"}})
	stop := func() map[string]any {
		return hookResponse(t, s, "Stop", map[string]any{"session_id": "s1", "cwd": t.TempDir()})
	}
	if line := requireAnnouncement(t, stop(), reviewDelivered); strings.Contains(line, "aaaa") {
		t.Fatalf("line shows the review: %q", line)
	}
	requireQuiet(t, stop())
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
				if tc.want == nil {
					requireQuiet(t, response)
				} else {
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

func TestStatusLineShowsTheLastAnnouncementBriefly(t *testing.T) {
	s := testStore(t)
	captureRule(t, s, "Prefer clear names.", "naming")
	now := time.Now()
	s.config.Clock = func() time.Time { return now }
	line := s.announce(ruleSaved, 0, "seed")
	var out bytes.Buffer
	if exit := Run([]string{"statusline", "--root", s.config.Root}, strings.NewReader(""), &out, &bytes.Buffer{}); exit != 0 || !strings.HasSuffix(strings.TrimSpace(out.String()), " · "+line) {
		t.Fatalf("exit %d, status line %q, want it to end with %q", exit, out.String(), line)
	}
	s.config.Clock = func() time.Time { return now.Add(announcementLasts + time.Second) }
	if got := s.currentAnnouncement(); got != "" {
		t.Fatalf("still shown after it expired: %q", got)
	}
	if err := os.WriteFile(filepath.Join(s.dataPath(), "announcement.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := s.currentAnnouncement(); got != "" {
		t.Fatalf("damaged file shown: %q", got)
	}
}
