package preferences

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestHookCapturesOnlyTypedPrompts(t *testing.T) {
	for _, test := range []struct {
		name, host, entrypoint string
		// source is the origin in the transcript, "null" for no transcript.
		source   string
		captured int
	}{
		{"claude terminal", "claude", "cli", "", 1},
		{"claude -p", "claude", "sdk-cli", "", 0},
		{"claude agent SDK", "claude", "sdk-py", "", 0},
		{"codex terminal", "codex", "", `"cli"`, 1},
		{"codex editor", "codex", "", `"vscode"`, 1},
		{"codex exec", "codex", "", `"exec"`, 0},
		{"codex subagent", "codex", "", `{"subagent":{"thread_spawn":{"depth":1}}}`, 0},
		{"codex exec --ephemeral", "codex", "", "null", 0},
		{"codex that does not name a transcript", "codex", "", "", 1},
		{"codex started by claude -p", "codex", "sdk-cli", `"cli"`, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := testStore(t)
			s.hostKind = test.host
			t.Setenv("CLAUDE_CODE_ENTRYPOINT", test.entrypoint)
			cwd := t.TempDir()
			payload := map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "cwd": cwd, "prompt": "No, always prefer early returns"}
			switch test.source {
			case "":
			case "null":
				payload["transcript_path"] = nil
			default:
				transcript := filepath.Join(cwd, ".codex", "rollout.jsonl")
				if err := os.MkdirAll(filepath.Dir(transcript), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(transcript, []byte(`{"type":"session_meta","payload":{"id":"s1","source":`+test.source+`}}`+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				payload["transcript_path"] = transcript
			}
			encoded, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			var out, errOut bytes.Buffer
			s.hook("UserPromptSubmit", bytes.NewReader(encoded), &out, &errOut)
			if errOut.Len() != 0 {
				t.Fatal(errOut.String())
			}
			if captured := len(pendingObservations(t, s)); captured != test.captured {
				t.Fatalf("captured %d observations, want %d", captured, test.captured)
			}
		})
	}
}
