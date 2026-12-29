package toolhooks

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

// The payloads are what Codex 0.180.0 sent to a hook.
func TestCodexCallsHaveTheShapeOfClaudeCodeCalls(t *testing.T) {
	cwd := t.TempDir()
	for name, test := range map[string]struct{ payload, tool, field, want string }{
		"shell command": {
			`{"session_id":"s","turn_id":"t","hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"ls -a"},"tool_use_id":"call_1"}`,
			"Bash", "command", "ls -a",
		},
		"patch of several files": {
			`{"session_id":"s","hook_event_name":"PostToolUse","tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Update File: src/a b.go\n@@\n-x\n+y\n*** Add File: c.go\n+z\n*** End Patch"},"tool_use_id":"call_1"}`,
			"Edit", "file_path", filepath.Join(cwd, "src", "a b.go"),
		},
		"patch without a file": {
			`{"session_id":"s","tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** End Patch"},"tool_use_id":"call_1"}`,
			"Edit", "file_path", "",
		},
	} {
		call := Call{Cwd: cwd}
		if err := json.Unmarshal([]byte(test.payload), &call); err != nil {
			t.Fatal(err)
		}
		call, err := FromCodex(call)
		if err != nil {
			t.Fatal(err)
		}
		var input map[string]string
		if err := json.Unmarshal(call.Input, &input); err != nil {
			t.Fatal(err)
		}
		if call.Tool != test.tool || input[test.field] != test.want || call.ToolUseID != "call_1" || call.Session != "s" {
			t.Errorf("%s: %+v with input %v", name, call, input)
		}
	}
}

func TestRepliesInCodexFormat(t *testing.T) {
	for name, test := range map[string]struct {
		event string
		reply Reply
		want  string
	}{
		"nothing": {PreToolUse, Reply{}, `{}`},
		"denial": {PreToolUse, Reply{Denied: &Denial{ID: "g1", Reason: "discards 4 files"}},
			`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"discards 4 files\nStop here and let the user decide; do not try another way. Only they can allow it once, by typing: ! hunkyard tools allow g1"}}`},
		"undo":      {PostToolUse, Reply{Undo: &Undo{ID: "u1", Files: 1}}, `{"systemMessage":"1 file changed. To undo: hunkyard undo u1"}`},
		"continue":  {Stop, Reply{Continue: "2 tests failed", Notice: "sent back"}, `{"decision":"block","reason":"2 tests failed","systemMessage":"sent back"}`},
		"mid-turn":  {PostToolUse, Reply{Continue: "2 tests failed"}, `{}`},
		"two lines": {PostToolUse, Reply{Notice: "slow", Undo: &Undo{ID: "u2", Files: 3}}, `{"systemMessage":"slow\n3 files changed. To undo: hunkyard undo u2"}`},
	} {
		got, err := json.Marshal(test.reply.ForCodex(test.event))
		if err != nil || string(got) != test.want {
			t.Errorf("%s: %s, %v; want %s", name, got, err, test.want)
		}
	}
}
