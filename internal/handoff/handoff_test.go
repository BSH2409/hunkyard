package handoff

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

const (
	claudeID = "11111111-aaaa-4bbb-8ccc-0000001a2b3c"
	codexID  = "01999999-aaaa-7bbb-8ccc-0000004d5e6f"
)

type entry = map[string]any

func lines(t *testing.T, entries ...any) string {
	t.Helper()
	var text strings.Builder
	for _, one := range entries {
		if raw, isRaw := one.(string); isRaw {
			text.WriteString(raw + "\n")
			continue
		}
		data, err := json.Marshal(one)
		if err != nil {
			t.Fatal(err)
		}
		text.Write(append(data, '\n'))
	}
	return text.String()
}

func typed(folder, text string) entry {
	return entry{"type": "user", "cwd": folder, "entrypoint": "cli", "origin": entry{"kind": "human"}, "message": entry{"role": "user", "content": text}}
}

func answered(text string) entry {
	return entry{"type": "assistant", "message": entry{"role": "assistant", "model": "m", "content": []any{entry{"type": "thinking", "thinking": "hidden thought"}, entry{"type": "text", "text": text}}}}
}

func codexMeta(folder string, source any) entry {
	return entry{"type": "session_meta", "payload": entry{"id": codexID, "cwd": folder, "source": source}}
}

func codexRaw(role string, texts ...string) entry {
	blocks := []any{}
	for _, text := range texts {
		blocks = append(blocks, entry{"type": map[string]string{"user": "input_text", "assistant": "output_text"}[role], "text": text})
	}
	return entry{"type": "response_item", "payload": entry{"type": "message", "role": role, "content": blocks}}
}

func codexItem(kind, text string) entry {
	return entry{"type": "event_msg", "payload": entry{"type": "item_completed", "item": entry{"type": kind, "content": []any{entry{"type": "text", "text": text}}}}}
}

func writeClaude(t *testing.T, home, profile, folder, id, content string) string {
	t.Helper()
	path := filepath.Join(home, profile, "projects", claudeProjectPattern(folder), id+".jsonl")
	testutil.WriteFile(t, path, content)
	return path
}

func writeCodex(t *testing.T, home, content string) string {
	t.Helper()
	path := filepath.Join(home, ".codex", "sessions", "2026", "12", "28", "rollout-2026-12-28T10-00-00-"+codexID+".jsonl")
	testutil.WriteFile(t, path, content)
	return path
}

func newHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	testutil.SetHome(t, home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	return home
}

func find(t *testing.T, home, id string) Session {
	t.Helper()
	session, err := Find(home, id)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

func expect(t *testing.T, document string, present, absent []string) {
	t.Helper()
	for _, text := range present {
		if !strings.Contains(document, text) {
			t.Errorf("missing %q in\n%s", text, document)
		}
	}
	for _, text := range absent {
		if strings.Contains(document, text) {
			t.Errorf("unexpected %q in\n%s", text, document)
		}
	}
}

func TestClaudeSessionKeepsOnlyWhatWasTypedAndAnswered(t *testing.T) {
	home := newHome(t)
	notTyped := typed("/work", "from a plugin")
	notTyped["origin"] = entry{"kind": "plugin"}
	skill := typed("/work", "Base directory for this skill: /s")
	skill["isMeta"] = true
	sidechain := answered("subagent words")
	sidechain["isSidechain"] = true
	failed := answered("API Error: 529")
	failed["isApiErrorMessage"] = true
	writeClaude(t, home, ".claude", "/work", claudeID, lines(t,
		entry{"type": "queue-operation", "content": "queue words"},
		typed("/work", "Add a login page\n# with a heading<system-reminder>reminder words</system-reminder>"),
		answered("I will start"),
		entry{"type": "user", "message": entry{"content": []any{entry{"type": "tool_result", "content": "tool words"}}}},
		notTyped, skill, sidechain, failed,
		typed("/work", "<task-notification>notification words</task-notification>"),
		typed("/work", "<command-name>/model</command-name><command-args>opus</command-args>"),
		typed("/work", "<command-message>ship</command-message>\n<command-name>/ship</command-name>\n<command-args>the login page</command-args>"),
		typed("/work", `Fix <pasted_content name="x">the pasted error</pasted_content> please`),
		typed("/work", "[Request interrupted by user]"),
		entry{"type": "attachment", "attachment": entry{"type": "queued_command", "commandMode": "prompt", "origin": entry{"kind": "human"}, "prompt": "Use the blue logo"}},
		entry{"type": "attachment", "attachment": entry{"type": "queued_command", "commandMode": "task-notification", "origin": entry{"kind": "task-notification"}, "prompt": "queued notification"}},
		answered("The page is done"),
	))
	session := find(t, home, claudeID)
	if session.Host != tools.Claude || session.Folder != "/work" {
		t.Errorf("session = %s in %s", session.Host, session.Folder)
	}
	expect(t, session.document(Changes{}),
		[]string{
			"## Original request\n\n> Add a login page\n> # with a heading\n", "> /ship the login page\n", "> Fix the pasted error please\n",
			"> Use the blue logo\n", "> I will start\n", "> The page is done\n", claudeID,
		},
		[]string{"words", "from a plugin", "Base directory", "API Error", "notification", "/model", "interrupted", "hidden thought", "left out]\n\n>"})
}

func TestCompactedClaudeSession(t *testing.T) {
	home := newHome(t)
	summary := typed("/work", "This session is being continued: summary words")
	summary["isCompactSummary"] = true
	writeClaude(t, home, ".claude", "/work", claudeID, lines(t, typed("/work", "The first request"), summary, typed("/work", "And then this")))
	expect(t, find(t, home, claudeID).document(Changes{}), []string{"> The first request\n", "> And then this\n"}, []string{"summary words", "no longer holds"})

	writeClaude(t, home, ".claude", "/work", claudeID, lines(t, summary, typed("/work", "And then this")))
	expect(t, find(t, home, claudeID).document(Changes{}), []string{"no longer holds the original request", "> And then this\n"}, []string{"summary words"})
}

func TestCodexSession(t *testing.T) {
	home := newHome(t)
	writeCodex(t, home, lines(t,
		codexMeta("/work", "cli"),
		codexRaw("developer", "developer words"),
		codexRaw("user", "# AGENTS.md instructions for /work\nrule words", "<environment_context>context words</environment_context>"),
		codexRaw("user", "Add a login page"), codexItem("UserMessage", "Add a login page"),
		codexRaw("user", "<skill>skill words</skill>"), codexRaw("user", "<hook_prompt>hook words</hook_prompt>"),
		entry{"type": "response_item", "payload": entry{"type": "function_call_output", "output": "tool words"}},
		codexItem("AgentMessage", "Half way"), codexRaw("assistant", "Half way"),
		entry{"type": "compacted", "payload": entry{"message": "summary words", "replacement_history": []any{}}},
		codexItem("UserMessage", "Use the blue logo"),
		codexItem("AgentMessage", "The page is done"),
	))
	session := find(t, home, codexID)
	document := session.document(Changes{})
	expect(t, document, []string{"## Original request\n\n> Add a login page\n", "> Use the blue logo\n", "> Half way\n", "> The page is done\n"}, []string{"words", "no longer holds"})
	for _, once := range []string{"Add a login page", "Half way"} {
		if strings.Count(document, once) != 1 {
			t.Errorf("%q is repeated in\n%s", once, document)
		}
	}
}

func TestCodexSessionWithoutItemEvents(t *testing.T) {
	home := newHome(t)
	history := []any{codexRaw("user", "An older request")["payload"]}
	writeCodex(t, home, lines(t,
		codexMeta("/work", "cli"),
		entry{"type": "compacted", "payload": entry{"message": "summary words", "replacement_history": history}},
		codexRaw("user", "Go on"), codexRaw("assistant", "Done"),
	))
	expect(t, find(t, home, codexID).document(Changes{}), []string{"no longer holds the original request", "> An older request\n", "> Go on\n", "> Done\n"}, []string{"summary words"})
}

func TestLongSessionSaysWhatWasCut(t *testing.T) {
	home := newHome(t)
	entries := []any{typed("/work", "START "+strings.Repeat("é", requestLimit+500))}
	for i := range 40 {
		entries = append(entries, typed("/work", fmt.Sprint(i, strings.Repeat("x", messageLimit))), answered(fmt.Sprint(i, strings.Repeat("y", messageLimit))))
	}
	entries = append(entries, entry{"type": "user", "message": entry{"content": []any{entry{"type": "tool_result", "content": strings.Repeat("z", 3<<20)}}}}, answered("NEWEST"))
	writeClaude(t, home, ".claude", "/work", claudeID, lines(t, entries...))
	document := find(t, home, claudeID).document(Changes{})
	expect(t, document, []string{"> START é", "[cut here: 506 more characters]", "earlier messages left out]", "> NEWEST\n"}, []string{"zzz", "\uFFFD"})
	if characters := len([]rune(document)); characters > requestLimit+laterLimit+repliesLimit+2_000 {
		t.Errorf("the file has %d characters", characters)
	}
}

func TestUnknownLinesAreSkipped(t *testing.T) {
	home := newHome(t)
	oddOrigin := typed("/work", "Add a login page")
	oddOrigin["origin"] = "human"
	writeClaude(t, home, ".claude", "/work", claudeID, lines(t, "{not json", "", "null", "[1]", `"text"`, entry{"type": 7}, entry{"type": "user", "message": "odd"}, entry{"type": "user", "message": entry{"content": 5}}, oddOrigin)+`{"type":"user","mess`)
	expect(t, find(t, home, claudeID).document(Changes{}), []string{"> Add a login page\n"}, nil)
}

func TestOverlongLineIsSkipped(t *testing.T) {
	var visited []string
	err := eachLine(strings.NewReader("one\n"+strings.Repeat("x", 300)+"\ntwo\nlast"), 16, 100, func(line []byte) bool {
		visited = append(visited, string(line))
		return true
	})
	if err != nil || strings.Join(visited, ",") != "one,two,last" {
		t.Errorf("visited %q, %v", visited, err)
	}
}

func TestEmptySession(t *testing.T) {
	home := newHome(t)
	for _, content := range []string{"", lines(t, answered("hello"))} {
		writeClaude(t, home, ".claude", "/work", claudeID, content)
		if _, err := Find(home, claudeID); err == nil || !strings.Contains(err.Error(), "no request") {
			t.Errorf("err = %v", err)
		}
	}
}

func TestFindRefusesAPathAsSession(t *testing.T) {
	for _, id := range []string{"../secret", "a/b", "*", "missing"} {
		if _, err := Find(newHome(t), id); err == nil {
			t.Errorf("%q was found", id)
		}
	}
}

func TestNewestSessionOfTheFolder(t *testing.T) {
	home := newHome(t)
	now := time.Now()
	aged := func(path string, age time.Duration) {
		if err := os.Chtimes(path, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	scripted := typed("/my/work", "scripted")
	scripted["entrypoint"] = "sdk-cli"
	aged(writeClaude(t, home, ".claude", "/my/work", "older", lines(t, typed("/my/work", "older"))), 5*time.Hour)
	aged(writeClaude(t, home, ".claude-office", "/my/work", "wanted", lines(t, typed("/my/work", "wanted"))), 4*time.Hour)
	// Claude Code stores /my-work beside /my/work.
	aged(writeClaude(t, home, ".claude", "/my-work", "neighbour", lines(t, typed("/my-work", "neighbour"))), 3*time.Hour)
	aged(writeClaude(t, home, ".claude", "/my/work", "scripted", lines(t, scripted)), 2*time.Hour)
	aged(writeClaude(t, home, ".claude", "/my/work", "unused", lines(t, entry{"type": "system", "cwd": "/my/work"})), time.Hour)
	codex := writeCodex(t, home, lines(t, codexMeta("/my/work", entry{"subagent": "review"}), codexRaw("user", "subagent")))

	newest := func() Session {
		t.Helper()
		session, err := Newest(home, "/my/work")
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	if session := newest(); session.ID != "wanted" {
		t.Errorf("newest = %s", session.ID)
	}
	testutil.WriteFile(t, codex, lines(t, codexMeta("/my/work", "cli"), codexRaw("user", "in codex")))
	if session := newest(); session.Host != tools.Codex || session.ID != codexID {
		t.Errorf("newest = %s %s", session.Host, session.ID)
	}
	if _, err := Newest(home, "/elsewhere"); err == nil {
		t.Error("found a session in a folder without one")
	}
}

func TestChangesIncludeBranchAndUntrackedFiles(t *testing.T) {
	newHome(t)
	vcs.ResetDefaultBranchOnceForTest()
	t.Chdir(t.TempDir())
	folder := testutil.InitTestRepo(t)
	testutil.Git(t, folder, "checkout", "-b", "login")
	testutil.WriteFile(t, filepath.Join(folder, "committed.go"), "package a\n")
	testutil.Git(t, folder, "add", "committed.go")
	testutil.Git(t, folder, "commit", "-m", "Add")
	testutil.WriteFile(t, filepath.Join(folder, "README.md"), "changed")
	testutil.WriteFile(t, filepath.Join(folder, "notes", "new file.txt"), "new")
	expect(t, Session{}.document(EnterRepository(filepath.Join(folder, "notes"))), []string{"- Branch: `login`\n", "- Base: `main`\n", "- added `committed.go`\n", "- modified `README.md`\n", "- untracked `notes/new file.txt`\n"}, nil)

	expect(t, Session{}.document(EnterRepository(t.TempDir())), []string{"Not a Git repository."}, []string{"- Branch"})
}

func TestSessionThatMovedToAWorktree(t *testing.T) {
	home := newHome(t)
	folder := testutil.InitTestRepo(t)
	worktree := filepath.Join(folder, ".claude", "worktrees", "login")
	testutil.Git(t, folder, "worktree", "add", worktree)
	inside := filepath.Join(folder, "docs")
	if err := os.Mkdir(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	for latest, want := range map[string]string{worktree: worktree, inside: folder, filepath.Join(folder, "gone"): folder} {
		writeClaude(t, home, ".claude", folder, claudeID, lines(t, typed(folder, "Add a login page"), typed(latest, "Go on")))
		got, _ := filepath.EvalSymlinks(find(t, home, claudeID).Folder)
		if want, _ := filepath.EvalSymlinks(want); got != want {
			t.Errorf("a session last in %s is handed off in %s", latest, got)
		}
	}
}

func TestWriteKeepsTheFilePrivateAndDeletesOldOnes(t *testing.T) {
	home := newHome(t)
	folder := filepath.Join(home, ".hunkyard", "handoffs")
	expired, recentFile := filepath.Join(folder, "old.md"), filepath.Join(folder, "recent.md")
	testutil.WriteFile(t, expired, "x")
	testutil.WriteFile(t, recentFile, "x")
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	for path, age := range map[string]time.Duration{expired: 7*24*time.Hour + time.Minute, recentFile: 6 * 24 * time.Hour} {
		if err := os.Chtimes(path, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	session := Session{Host: tools.Claude, ID: claudeID, Folder: "/work/It's a $(folder) `x`"}
	path, err := Write(home, session, Changes{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(folder, "It-s-a-folder-x-1228-1a2b3c.md"); path != want {
		t.Errorf("path = %s, want %s", path, want)
	}
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Error("the expired file is still there")
	}
	if _, err := os.Stat(recentFile); err != nil {
		t.Error(err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	for name, want := range map[string]os.FileMode{path: 0o600, folder: 0o700} {
		if info, err := os.Stat(name); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v %v", name, info.Mode(), err)
		}
	}
}

func TestStartCommand(t *testing.T) {
	const file = "/home/me/.hunkyard/handoffs/shop-1228-1a2b3c.md"
	for _, c := range []struct{ goos, folder, want string }{
		{"linux", "", `codex 'Continue from ~/.hunkyard/handoffs/shop-1228-1a2b3c.md'`},
		{"linux", "/home/me/shop", `cd ~/shop && codex 'Continue from ~/.hunkyard/handoffs/shop-1228-1a2b3c.md'`},
		{"linux", "/home/me", `cd ~ && codex 'Continue from ~/.hunkyard/handoffs/shop-1228-1a2b3c.md'`},
		{"linux", "/home/me/It's mine", `cd ~/'It'\''s mine' && codex 'Continue from ~/.hunkyard/handoffs/shop-1228-1a2b3c.md'`},
		{"darwin", "/srv/$(x)", `cd '/srv/$(x)' && codex 'Continue from ~/.hunkyard/handoffs/shop-1228-1a2b3c.md'`},
		{"windows", "/It's", `cd '/It''s'; codex 'Continue from /home/me/.hunkyard/handoffs/shop-1228-1a2b3c.md'`},
	} {
		if got := startCommand(c.goos, "/home/me", tools.Codex, c.folder, file); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
}

func TestStartCommandSurvivesTheShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	home := t.TempDir()
	for _, name := range []string{"a b", "It's", `q"uote`, "$(touch x)", "`id`", "-dash", "new\nline", "ünï", "a\\b", "~", "!x"} {
		folder := filepath.Join(home, "projects", name)
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		command := StartCommand(home, tools.Codex, folder, filepath.Join(home, ".hunkyard", "handoffs", "x.md"))
		shell := exec.Command("sh", "-c", `codex() { printf '%s|%s|%s' "$PWD" "$#" "$1"; }; `+command)
		shell.Env = append(os.Environ(), "HOME="+home)
		output, err := shell.CombinedOutput()
		if want := folder + "|1|Continue from ~/.hunkyard/handoffs/x.md"; err != nil || string(output) != want {
			t.Errorf("%s\ngave %q, %v; want %q", command, output, err, want)
		}
	}
}
