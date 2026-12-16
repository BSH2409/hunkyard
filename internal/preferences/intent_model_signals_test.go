package preferences

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

const claudeTurn = `{"type":"user","sessionId":"s1","timestamp":"2026-12-16T10:00:00Z","message":{"role":"user","content":"add a migration for the invoices table"}}
{"type":"assistant","sessionId":"s1","timestamp":"2026-12-16T10:00:05Z","message":{"role":"assistant","content":[{"type":"text","text":"Done, want me to run it?"}]}}
{"type":"user","sessionId":"s1","timestamp":"2026-12-16T10:01:00Z","message":{"role":"user","content":"yes and run the specs"}}
{"type":"assistant","sessionId":"s1","timestamp":"2026-12-16T10:01:02Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/repo/db/migrate/1_add_invoices.rb"}},{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"bundle exec rspec spec/models/invoice_spec.rb"}},{"type":"tool_use","id":"t3","name":"Edit","input":{"file_path":"/repo/app/models/invoice.rb"}},{"type":"tool_use","id":"t4","name":"Bash","input":{"command":"bin/rails db:migrate"}}]}}
{"type":"user","sessionId":"s1","timestamp":"2026-12-16T10:01:30Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t2","content":"3 examples, 1 failure"},{"type":"tool_result","tool_use_id":"t4","is_error":true,"content":"boom"}]}}
`

const codexTurn = `{"timestamp":"2026-12-16T10:00:00Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"check why the sync job is slow"}]}}
{"timestamp":"2026-12-16T10:00:10Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c1","arguments":"{\"cmd\":\"go test ./internal/sync/...\"}"}}
{"timestamp":"2026-12-16T10:00:20Z","type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"FAIL internal/sync\nProcess exited with code 1"}}
{"timestamp":"2026-12-16T10:00:30Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c2","arguments":"{\"cmd\":\"git commit -m wip\"}"}}
{"timestamp":"2026-12-16T10:00:40Z","type":"response_item","payload":{"type":"function_call_output","call_id":"c2","output":"Exit code: 0"}}
`

func TestTurnSignalsReadTheTurnBeforeThePrompt(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 2, 0, 0, time.UTC)
	gap := func(seconds int) *int { return &seconds }
	cases := []struct {
		name       string
		transcript string
		prompt     string
		want       promptSignals
	}{
		{
			name:       "claude turn with reads, a failing test, an edit and a failed command",
			transcript: claudeTurn,
			prompt:     "now tidy the model",
			want: promptSignals{
				PreviousPrompts: []string{"yes and run the specs", "add a migration for the invoices table"},
				Commands:        []string{"test", "migrate"},
				Reads:           []string{".rb", "database", "rails", "ruby"},
				Edits:           []string{".rb", "rails", "ruby"},
				Errors:          1,
				TestFailed:      true,
				GapSeconds:      gap(60),
			},
		},
		{
			name:       "the submitted prompt already in the transcript is not its own previous prompt",
			transcript: claudeTurn + `{"type":"user","sessionId":"s1","timestamp":"2026-12-16T10:01:50Z","message":{"role":"user","content":"now tidy the model"}}` + "\n",
			prompt:     "now tidy the model",
			want: promptSignals{
				PreviousPrompts: []string{"yes and run the specs", "add a migration for the invoices table"},
				Commands:        []string{"test", "migrate"},
				Reads:           []string{".rb", "database", "rails", "ruby"},
				Edits:           []string{".rb", "rails", "ruby"},
				Errors:          1,
				TestFailed:      true,
				GapSeconds:      gap(60),
			},
		},
		{
			name:       "codex turn with a failing test run and a commit",
			transcript: codexTurn,
			prompt:     "ok fix it",
			want: promptSignals{
				PreviousPrompts: []string{"check why the sync job is slow"},
				Commands:        []string{"test", "git_commit"},
				Errors:          1,
				TestFailed:      true,
				GapSeconds:      gap(120),
			},
		},
		{
			name:       "another session's lines are ignored",
			transcript: strings.ReplaceAll(claudeTurn, `"sessionId":"s1"`, `"sessionId":"other"`),
			prompt:     "now tidy the model",
			want:       promptSignals{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := turnSignals([]byte(tc.transcript), "s1", tc.prompt, "/repo", now)
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(tc.want)
			if string(gotJSON) != string(wantJSON) {
				t.Fatalf("signals\n got  %s\n want %s", gotJSON, wantJSON)
			}
		})
	}
}

func TestIntentModelShadowLogsTheTurnSignalsWithThePrompt(t *testing.T) {
	telemetryOn(t)
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	s.hostKind = "claude"
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	transcript := filepath.Join(home, "projects", "repo", "s1.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte(claudeTurn), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":["intent-model"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "s1", "cwd": cwd, "prompt": "now tidy the invoice model", "transcript_path": transcript})
	repo, _ := RepositoryKey(cwd)
	logged := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
	if len(logged) != 1 || logged[0].Signals == nil {
		t.Fatalf("logged prompts = %+v", logged)
	}
	signals := logged[0].Signals
	if !slices.Equal(signals.Commands, []string{"test", "migrate"}) || !signals.TestFailed || signals.Errors != 1 || signals.Turn != 1 || len(signals.PreviousPrompts) != 2 {
		t.Fatalf("signals = %+v", signals)
	}
	raw, _ := os.ReadFile(s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
	if strings.Contains(string(raw), "/repo/") || strings.Contains(string(raw), "1 failure") {
		t.Fatalf("the log keeps a path or command output: %s", raw)
	}
}
