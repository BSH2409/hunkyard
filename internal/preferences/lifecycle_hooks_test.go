package preferences

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

func TestSubagentStartLoadsOwnRules(t *testing.T) {
	read := telemetryOn(t)
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", "pull")
	s := testStore(t)
	s.hostKind = "codex"
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "reviews", map[string]string{
		"core":   "---\nsurface: reviews\ntier: core\n---\n- [check-evidence] Check that review findings have evidence.\n",
		"review": "---\nsurface: reviews\ntier: prompt\n---\n- [check-change] Read the changed API through its entry point.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	hookResponse(t, s, "SessionStart", map[string]any{"session_id": "parent", "cwd": cwd})
	sub := hookResponse(t, s, "SubagentStart", map[string]any{"session_id": "parent", "agent_id": "private-child", "agent_type": "reviewer", "cwd": cwd})
	context := textField(record(sub["hookSpecificOutput"])["additionalContext"])
	if !strings.Contains(context, "review findings have evidence") || !strings.Contains(context, "shared-reviews --topic review") || strings.Contains(context, "changed API") {
		t.Fatalf("subagent context: %q", context)
	}
	parent, child := s.loadSession("parent"), s.loadSession(hookContextID(map[string]any{"session_id": "parent", "agent_id": "private-child"}))
	if len(child.Exposures) != 1 || len(parent.Exposures) != 1 {
		t.Fatalf("exposure counts: parent %d, child %d", len(parent.Exposures), len(child.Exposures))
	}
	for _, event := range read() {
		if event["kind"] == "delivery" && event["trigger"] == "subagent_start" {
			if event["session"] == telemetry.HashSession("parent") || event["session"] == "private-child" {
				t.Fatalf("subagent identity: %v", event)
			}
			return
		}
	}
	t.Fatal("no subagent delivery event")
}

func TestPostToolUseConfirmsGradingSamples(t *testing.T) {
	t.Setenv("HUNKYARD_GRADING_SAMPLE_EVERY", "1")
	s := testStore(t)
	s.hostKind, s.confirmEdits = "claude", true
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "layout", map[string]string{
		"ruby": "---\nsurface: ruby\ntier: edit\nlanguages: ruby\n---\n- [named-values] Name values for their domain role.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{"session_id": "parent", "agent_id": "child", "cwd": t.TempDir(), "tool_name": "Edit",
		"tool_input": map[string]any{"file_path": "example.rb", "new_string": "def example; true; end"}}
	fire := func(event, id string) {
		payload["tool_use_id"] = id
		hookResponse(t, s, event, payload)
	}
	fire("PreToolUse", "failed")
	fire("PreToolUse", "good")
	if got := len(s.loadGradingQueue()); got != 0 {
		t.Fatalf("queued %d edits before tool completion", got)
	}
	fire("PostToolUseFailure", "failed")
	fire("PostToolUse", "failed")
	record(payload["tool_input"])["new_string"] = "def rewritten_example; false; end"
	fire("PostToolUse", "good")
	fire("PostToolUse", "good")
	queue := s.loadGradingQueue()
	if len(queue) != 1 || queue[0].Text != "def rewritten_example; false; end" {
		t.Fatalf("grading queue = %+v, want one sample from the completed edit", queue)
	}
}

func TestModelRequestHookUsesAllowlistedCounters(t *testing.T) {
	read := telemetryOn(t)
	s := testStore(t)
	s.hostKind = "codex"
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	event := map[string]any{"session_id": "private-session", "agent_id": "private-agent", "request_id": "private-request",
		"status": "completed", "model": "private-model", "error": "private-error",
		"token_usage": map[string]any{"input_tokens": 12, "output_tokens": 3, "total_tokens": 15, "private-counter": 20}}
	hookResponse(t, s, "PostModelRequest", event)
	if len(read()) != 0 {
		t.Fatal("model hook recorded without opt-in")
	}
	if err := os.WriteFile(filepath.Join(home, ".hunkyard.config.json"), []byte(`{"telemetry_model_requests":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	hookResponse(t, s, "PostModelRequest", event)
	request := onlyEvent(t, read(), "model_request")
	tokens := record(request["token_usage"])
	if request["outcome"] != "completed" || len(tokens) != 3 || tokens["input_tokens"] != float64(12) || request["model"] != nil || request["error"] != nil || request["request_id"] != nil {
		t.Fatalf("model event: %v", request)
	}
}

func TestPostToolUseRecordsVerificationOutcomes(t *testing.T) {
	read := telemetryOn(t)
	s := testStore(t)
	s.hostKind = "codex"
	bash := map[string]any{"session_id": "parent", "tool_name": "Bash", "tool_use_id": "private-call",
		"tool_input": map[string]any{"command": "go test ./private"}, "tool_response": "Chunk ID: 1\nWall time: 0.0000 seconds\nProcess exited with code 1\nFinal output:\nprivate output"}
	hookResponse(t, s, "PostToolUse", bash)
	result := onlyEvent(t, read(), "tool_result")
	if result["category"] != "verification" || result["outcome"] != "failed" ||
		result["tool_input"] != nil || result["tool_response"] != nil || result["tool_use_id"] != nil {
		t.Fatalf("tool result: %v", result)
	}
}

func TestCodexPostToolUseClassifiesObservedResultFormats(t *testing.T) {
	for _, fixture := range []struct {
		tool, response, outcome string
	}{
		{"apply_patch", "Exit code: 0\nWall time: 0 seconds\nOutput:\nSuccess. Updated the following files:\nA generated.go\n", "succeeded"},
		{"apply_patch", "Exit code: 1\nWall time: 0 seconds\nOutput:\nPatch rejected\n", "failed"},
		{"Bash", "go: toolchain not available\n", "unknown"},
		{"Bash", "Chunk ID: x\nWall time: 0.002 seconds\nProcess exited with code 0\nFinal output:\nok", "succeeded"},
		{"Bash", "Output:\nProcess exited with code 0\n", "unknown"},
		{"Bash", "Process exited with code 0\n", "unknown"},
	} {
		if got := toolOutcome("codex", "PostToolUse", fixture.tool, map[string]any{"tool_response": fixture.response}); got != fixture.outcome {
			t.Errorf("%s %q: got %s, want %s", fixture.tool, fixture.response, got, fixture.outcome)
		}
	}
}
