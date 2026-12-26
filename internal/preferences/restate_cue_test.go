package preferences

import (
	"os"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestRestateCue(t *testing.T) {
	words := func(count int) string { return strings.TrimSpace(strings.Repeat("word ", count)) }
	for _, tc := range []struct {
		name, setting, prompt string
		scripted, want        bool
	}{
		{name: "long prompt", setting: "40", prompt: words(40), want: true},
		{name: "short prompt", setting: "40", prompt: words(39)},
		{name: "pasted text", setting: "40", prompt: words(601)},
		{name: "attached document", setting: "40", prompt: "read this <pasted_content id=\"1\">" + words(100) + "</pasted_content>"},
		{name: "off", setting: "0", prompt: words(40)},
		{name: "scripted", setting: "40", prompt: words(40), scripted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"restate_prompt_words":`+tc.setting+`}`), 0o600); err != nil {
				t.Fatal(err)
			}
			s := testStore(t)
			s.hostKind = "claude"
			t.Setenv("CLAUDE_CODE_ENTRYPOINT", map[bool]string{true: "sdk-cli", false: "cli"}[tc.scripted])
			response := hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "s1", "cwd": t.TempDir(), "prompt": tc.prompt})
			context := textField(record(response["hookSpecificOutput"])["additionalContext"])
			if got := strings.Contains(context, restateCueText); got != tc.want {
				t.Fatalf("cued = %v, want %v: %q", got, tc.want, context)
			}
		})
	}
}
