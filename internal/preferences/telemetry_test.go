package preferences

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// telemetryOn isolates the telemetry folder and returns a reader of its events.
func telemetryOn(t *testing.T) func() []map[string]any {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "telemetry")
	t.Setenv("HUNKYARD_TELEMETRY_DIR", dir)
	t.Setenv("HUNKYARD_TELEMETRY", "1")
	telemetry.ResetForTest()
	t.Cleanup(telemetry.ResetForTest)
	return func() []map[string]any {
		var events []map[string]any
		files, _ := filepath.Glob(filepath.Join(dir, "events-*.jsonl"))
		for _, name := range files {
			f, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			scanner := bufio.NewScanner(f)
			for scanner.Scan() {
				var ev map[string]any
				if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
					t.Fatal(err)
				}
				events = append(events, ev)
			}
			f.Close()
		}
		return events
	}
}

func eventsOf(events []map[string]any, kind string) []map[string]any {
	var out []map[string]any
	for _, ev := range events {
		if ev["kind"] == kind {
			out = append(out, ev)
		}
	}
	return out
}

func onlyEvent(t *testing.T, events []map[string]any, kind string) map[string]any {
	t.Helper()
	got := eventsOf(events, kind)
	if len(got) != 1 {
		t.Fatalf("want one %s event, got %d in %v", kind, len(got), events)
	}
	return got[0]
}

func TestPackHintDecisions(t *testing.T) {
	read := telemetryOn(t)
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", "pull")
	s := testStore(t)
	repo := guardRepo(t)
	for _, tc := range []struct {
		mode, prompt, outcome, reason string
	}{
		{"pull", "<task-notification>incident response</task-notification>", "empty_prompt", ""},
		{"pull", "Check this tiny change", "no_match", ""},
		{"pull", "Start an incident response", "blocked", "pack_missing"},
		{"push", "Start an incident response", "push_mode", ""},
	} {
		t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", tc.mode)
		before := len(read())
		payload, _ := json.Marshal(map[string]any{
			"hook_event_name": "UserPromptSubmit", "session_id": "test-session",
			"turn_id": "synthetic-turn-id", "cwd": repo, "prompt": tc.prompt,
		})
		var out bytes.Buffer
		s.hook("UserPromptSubmit", bytes.NewReader(payload), &out, &bytes.Buffer{})
		events := read()[before:]
		decision := onlyEvent(t, events, "pack_hint_decision")
		if decision["outcome"] != tc.outcome || decision["pack_mode"] != tc.mode ||
			decision["turn_id"] != telemetry.HashSession("synthetic-turn-id") {
			t.Fatalf("got %v for %q", decision, tc.prompt)
		}
		if tc.reason != "" {
			blocks, _ := decision["blocked_candidates"].(map[string]any)
			if blocks[tc.reason] != float64(1) {
				t.Fatalf("missing %s in %v", tc.reason, decision)
			}
		}
		raw, _ := json.Marshal(decision)
		for _, private := range []string{tc.prompt, repo, "synthetic-turn-id"} {
			if strings.Contains(string(raw), private) {
				t.Fatalf("decision exposes %q", private)
			}
		}
		if len(eventsOf(events, "pack_hint")) != 0 {
			t.Fatalf("unexpected hint for %q", tc.prompt)
		}
	}
}

func TestHookEvents(t *testing.T) {
	read := telemetryOn(t)
	s := testStore(t)
	s.hostKind = "claude"
	captureRule(t, s, "Write Ruby method definitions over multiple lines.", "ruby")
	repo := guardRepo(t)
	run := func(event string, payload map[string]any) string {
		t.Helper()
		payload["hook_event_name"] = event
		data, _ := json.Marshal(payload)
		var out bytes.Buffer
		s.hook(event, bytes.NewReader(data), &out, &bytes.Buffer{})
		return out.String()
	}

	out := run("UserPromptSubmit", map[string]any{"session_id": "s1", "cwd": repo, "prompt": "refactor my ruby code"})
	var response struct {
		Hook struct {
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &response); err != nil || response.Hook.Context == "" {
		t.Fatalf("no rules delivered: %q", out)
	}
	events := read()
	hook := onlyEvent(t, events, "hook")
	if hook["event"] != "UserPromptSubmit" || hook["outcome"] != "ok" || hook["host"] != "claude" || hook["session"] != telemetry.HashSession("s1") {
		t.Fatalf("hook event: %v", hook)
	}
	if _, ok := hook["duration_ms"]; !ok {
		t.Fatal("no duration")
	}
	delivery := onlyEvent(t, events, "delivery")
	if delivery["trigger"] != "prompt" || delivery["rules"] != float64(1) || delivery["tokens"] != float64(estimatedTokens(response.Hook.Context)) {
		t.Fatalf("delivery event: %v", delivery)
	}
	if layers := delivery["by_layer"].(map[string]any); layers["global"] != float64(1) {
		t.Fatalf("by_layer: %v", layers)
	}
	for _, leak := range []string{"ruby", "Ruby", "refactor", repo} {
		for _, ev := range events {
			if raw, _ := json.Marshal(ev); strings.Contains(string(raw), leak) {
				t.Fatalf("event leaks %q: %s", leak, raw)
			}
		}
	}

	before := len(read())
	run("SessionStart", map[string]any{"session_id": "s2", "cwd": repo, "source": "startup"})
	events = read()[before:]
	if h := onlyEvent(t, events, "hook"); h["event"] != "SessionStart" || h["outcome"] != "ok" {
		t.Fatalf("session start hook: %v", h)
	}
	if d := onlyEvent(t, events, "delivery"); d["trigger"] != "session_start" || d["mode"] != "ranked" {
		t.Fatalf("session start delivery: %v", d)
	}

	before = len(read())
	run("Interrupt", map[string]any{"session_id": "s2", "cwd": repo})
	run("Stop", map[string]any{"session_id": "s2", "cwd": repo})
	run("Nothing", map[string]any{})
	hooks := eventsOf(read()[before:], "hook")
	if len(hooks) != 3 || hooks[0]["event"] != "Interrupt" || hooks[1]["event"] != "Stop" || hooks[2]["outcome"] != "skipped" {
		t.Fatalf("hooks: %v", hooks)
	}
}

func TestHookEventForBadPayloadIsAnError(t *testing.T) {
	read := telemetryOn(t)
	s := testStore(t)
	var out bytes.Buffer
	s.hook("UserPromptSubmit", strings.NewReader("{not json"), &out, &bytes.Buffer{})
	hook := onlyEvent(t, read(), "hook")
	if hook["outcome"] != "error" || hook["error_class"] != "invalid_payload" {
		t.Fatalf("hook event: %v", hook)
	}
}

func TestHookEventsOffWritesNothing(t *testing.T) {
	read := telemetryOn(t)
	t.Setenv("HUNKYARD_TELEMETRY", "0")
	telemetry.ResetForTest()
	s := testStore(t)
	hookResponse(t, s, "SessionStart", map[string]any{"session_id": "s", "cwd": guardRepo(t)})
	if got := read(); len(got) != 0 {
		t.Fatalf("events while off: %v", got)
	}
}

func TestEditDelivery(t *testing.T) {
	read := telemetryOn(t)
	s := testStore(t)
	captureRule(t, s, "Write Ruby method definitions over multiple lines.", "ruby")
	editContext(t, s, "Edit", map[string]any{"file_path": "/repo/app/models/user.rb"})
	events := read()
	d := onlyEvent(t, events, "delivery")
	if d["trigger"] != "edit" || d["rules"] != float64(1) || d["restored"] != float64(0) {
		t.Fatalf("edit delivery: %v", d)
	}
	if h := onlyEvent(t, events, "hook"); h["event"] != "PreToolUse" {
		t.Fatalf("hook: %v", h)
	}
}

func TestPackShowDelivery(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "private-session-value")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CLAUDE_SESSION_ID", "")
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", "")
	read := telemetryOn(t)
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "database", map[string]string{
		"queries": "---\nsurface: database\ntier: prompt\n---\n- [bound-values] Pass input-derived SQL values as bound parameters.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.showPack("database", "queries"); err != nil {
		t.Fatal(err)
	}
	d := onlyEvent(t, read(), "delivery")
	if d["trigger"] != "pack_show" || d["rules"] != float64(1) || d["mode"] != "pull" {
		t.Fatalf("pack show delivery: %v", d)
	}
	if d["pack_read_scope"] != "topic" || !strings.HasPrefix(textField(d["pack_topic"]), "private-") ||
		d["host"] != "codex" || d["session"] != telemetry.HashSession("private-session-value") {
		t.Fatalf("pack read identity: %v", d)
	}
	for name := range d["by_pack"].(map[string]any) {
		if !strings.HasPrefix(name, "private-") {
			t.Fatalf("local pack name %q not hidden", name)
		}
	}
}

func TestByPackLabels(t *testing.T) {
	pack := func(name string) rule {
		return rule{"origin": "team_pack", "pack": name, "directive": "Do the thing " + name, "scope": map[string]any{"kind": "global"}}
	}
	sel := Selection{rules: []rule{pack("shared-go"), pack("shared-secret"), {"directive": "own", "scope": map[string]any{"kind": "global"}}}}
	fields := deliveryFields("prompt", sel, "ranked", map[string]string{"shared-go": "https://github.com/BSH2409/hunkyard-packs", "shared-secret": "/home/me/private"})
	byPack := fields["by_pack"].(map[string]any)
	if _, ok := byPack["shared-go"]; !ok {
		t.Fatalf("public pack renamed: %v", byPack)
	}
	if _, ok := byPack["shared-secret"]; ok || len(byPack) != 2 {
		t.Fatalf("private pack not hidden: %v", byPack)
	}
	if fields["rules"] != 3 || fields["by_layer"].(map[string]int)["team_pack"] != 2 {
		t.Fatalf("fields: %v", fields)
	}
}

func TestByPackCappedAtTwenty(t *testing.T) {
	var rules []rule
	for i := 0; i < 25; i++ {
		rules = append(rules, rule{"origin": "team_pack", "pack": fmt.Sprintf("p%02d", i), "directive": strings.Repeat("x", i+1), "scope": map[string]any{"kind": "global"}})
	}
	fields := deliveryFields("prompt", Selection{rules: rules}, "ranked", nil)
	if n := len(fields["by_pack"].(map[string]any)); n != 20 {
		t.Fatalf("by_pack has %d packs", n)
	}
}

func TestDeliveryWithNoRules(t *testing.T) {
	fields := deliveryFields("prompt", Selection{}, "classic", nil)
	if fields["rules"] != 0 || fields["tokens"] != 0 || fields["mode"] != "classic" {
		t.Fatalf("fields: %v", fields)
	}
}

func TestGuardEvent(t *testing.T) {
	read := telemetryOn(t)
	s, _ := guardedStore(t, "staged_paths", "docs/superpowers/**")
	repo := guardRepo(t)
	stage(t, repo, "docs/superpowers/plans/a.md")
	if blocked, _ := denied(preToolUse(t, s, "s1", repo, `git commit -m "add plan"`)); !blocked {
		t.Fatal("not blocked")
	}
	g := onlyEvent(t, read(), "guard")
	if g["rule_count"] != float64(1) || g["blocked"] != true || g["dry_run"] != false {
		t.Fatalf("guard event: %v", g)
	}
}

func TestCaptureEvent(t *testing.T) {
	read := telemetryOn(t)
	s := testStore(t)
	input := captureInput()
	if _, err := s.Capture(input); err != nil {
		t.Fatal(err)
	}
	c := onlyEvent(t, read(), "capture")
	if c["source"] != "hook" || c["action"] != "created" {
		t.Fatalf("capture event: %v", c)
	}
	if raw, _ := json.Marshal(c); strings.Contains(string(raw), "early returns") {
		t.Fatalf("feedback text leaked: %s", raw)
	}
}

func TestErrorClassNeverText(t *testing.T) {
	leaky := errors.New("open /home/someone/secret-project/file: boom")
	if got := errorClass(leaky); got != "unknown" {
		t.Fatalf("class = %q", got)
	}
	if got := errorClass(fmt.Errorf("wrapped: %w", &StoreTooNewError{Format: 9})); got != "store_format_outdated" {
		t.Fatalf("class = %q", got)
	}
	if got := errorClass(&os.PathError{Op: "open", Path: "/secret", Err: os.ErrPermission}); got != "io_error" {
		t.Fatalf("class = %q", got)
	}
	var syntax *json.SyntaxError
	if err := json.Unmarshal([]byte("{"), &map[string]any{}); !errors.As(err, &syntax) || errorClass(err) != "invalid_payload" {
		t.Fatalf("json class = %q", errorClass(err))
	}
	if errorClass(nil) != "" {
		t.Fatal("nil error has a class")
	}
}

func TestHookHostAndEventAreValidated(t *testing.T) {
	read := telemetryOn(t)
	s := testStore(t)
	s.hostKind = "acme-agent"
	var out bytes.Buffer
	s.hook("Acme-Event", strings.NewReader(`{"session_id":"s"}`), &out, &bytes.Buffer{})
	hook := onlyEvent(t, read(), "hook")
	if hook["event"] != "other" || hook["host"] != nil && hook["host"] != "other" {
		t.Fatalf("hook event: %v", hook)
	}
	if telemetryHost("codex") != "codex" || telemetryHost("") != "" || telemetryHost("x") != "other" {
		t.Fatal("telemetryHost")
	}
}

func TestSessionStartSweepsOncePerDay(t *testing.T) {
	_ = telemetryOn(t)
	telemetry.MarkHookProcess() // a hook process: only SessionStart may sweep
	dir := os.Getenv("HUNKYARD_TELEMETRY_DIR")
	s := testStore(t)
	s.hostKind = "claude"
	old := time.Now().AddDate(0, 0, -10).Format("2006-01-02")
	plain := filepath.Join(dir, "events-"+old+".jsonl")
	marker := filepath.Join(dir, ".last-sweep")
	seed := func() {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		os.Remove(plain + ".gz")
		if err := os.WriteFile(plain, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fire := func(event string) {
		var out bytes.Buffer
		s.hook(event, strings.NewReader(`{"session_id":"s"}`), &out, &bytes.Buffer{})
	}
	has := func(p string) bool { _, err := os.Stat(p); return err == nil }

	seed()
	fire("UserPromptSubmit")
	fire("PreToolUse")
	fire("Stop")
	if !has(plain) || has(marker) {
		t.Fatal("a per-prompt hook swept")
	}
	fire("SessionStart")
	if has(plain) || !has(plain+".gz") || !has(marker) {
		t.Fatal("SessionStart without a marker did not sweep")
	}
	seed()
	fire("SessionStart")
	if !has(plain) {
		t.Fatal("SessionStart with a fresh marker swept")
	}
}
