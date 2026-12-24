package preferences

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func promptContext(t *testing.T, s *Store, session, prompt string) string {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": session, "cwd": t.TempDir(), "prompt": prompt})
	var out bytes.Buffer
	s.hook("UserPromptSubmit", bytes.NewReader(payload), &out, &bytes.Buffer{})
	var response map[string]any
	if err := json.Unmarshal(out.Bytes(), &response); err != nil || response["continue"] != true {
		t.Fatalf("invalid response %q", out.String())
	}
	return textField(record(response["hookSpecificOutput"])["additionalContext"])
}

func captureRule(t *testing.T, s *Store, directive string, surfaces ...string) {
	t.Helper()
	input := CaptureInput{Feedback: directive, Directive: directive, Scope: "global", Surfaces: surfaces, Explicit: true, Source: "cli", SessionID: "seed", TurnID: directive}
	if _, err := s.Capture(input); err != nil {
		t.Fatal(err)
	}
}

func TestTrivialPromptInjectsNothing(t *testing.T) {
	s := testStore(t)
	captureRule(t, s, "Use only info and error log levels.", "naming")
	for _, prompt := range []string{"next", "status?", "continue", "<task-notification>done</task-notification>"} {
		if got := promptContext(t, s, "s1", prompt); got != "" {
			t.Fatalf("trivial prompt %q injected %q", prompt, got)
		}
	}
	if isTrivialPrompt("fix the rails migration") {
		t.Fatal("short prompt naming a surface is not trivial")
	}
}

func TestStickyRuleStaysAfterTopicChange(t *testing.T) {
	t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", "classic")
	s := testStore(t)
	captureRule(t, s, "Use only info and error log levels in Ruby services.", "ruby")
	captureRule(t, s, "Prefer domain names for database columns.", "database")
	first := promptContext(t, s, "s1", "add logging to the ruby service for slow requests")
	if !strings.Contains(first, "log levels") {
		t.Fatalf("ruby rule not selected: %q", first)
	}
	second := promptContext(t, s, "s1", "now design the database migration for this table")
	if !strings.Contains(second, "log levels") || !strings.Contains(second, "database columns") {
		t.Fatalf("sticky rule dropped or new rule missing: %q", second)
	}
	if other := promptContext(t, s, "s2", "now design the database migration for this table"); strings.Contains(other, "log levels") {
		t.Fatal("stickiness leaked across sessions")
	}
}

func TestCommitIntentRecorded(t *testing.T) {
	s := testStore(t)
	promptContext(t, s, "s1", "looks good, commit and push this")
	if !s.loadSession("s1").CommitRequested {
		t.Fatal("commit intent not recorded")
	}
}

func TestCommitWordInsideHostBlockIgnored(t *testing.T) {
	s := testStore(t)
	promptContext(t, s, "s1", "<task-notification>agent wants to commit and push</task-notification> review this file please")
	if s.loadSession("s1").CommitRequested {
		t.Fatal("host-inserted text granted commit intent")
	}
}

func TestShortCorrectionIsNotTrivial(t *testing.T) {
	if isTrivialPrompt("no, inline it instead") || isTrivialPrompt("never use warn") {
		t.Fatal("short corrections carry meaning and must load preferences")
	}
}

const rubyPrompt = "add logging to the ruby service for slow requests"

func rankedStore(t *testing.T) *Store {
	t.Helper()
	t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", "ranked")
	s := testStore(t)
	captureRule(t, s, "Use only info and error log levels in Ruby services.", "ruby")
	captureRule(t, s, "Prefer domain names for database columns.", "database")
	return s
}

func TestRankedPromptSendsOnlyNewRules(t *testing.T) {
	s := rankedStore(t)
	if first := promptContext(t, s, "s1", rubyPrompt); !strings.Contains(first, "log levels") {
		t.Fatalf("ruby rule not selected: %q", first)
	}
	second := promptContext(t, s, "s1", "now design the database migration for this table")
	if !strings.Contains(second, "database columns") || strings.Contains(second, "log levels") {
		t.Fatalf("second prompt must carry only the new rule: %q", second)
	}
	if third := promptContext(t, s, "s1", rubyPrompt); third != "" {
		t.Fatalf("nothing is new on the third prompt: %q", third)
	}
	if other := promptContext(t, s, "s2", rubyPrompt); !strings.Contains(other, "log levels") {
		t.Fatalf("another session starts with nothing present: %q", other)
	}
}

func TestRankedPromptAfterEpochResendsRule(t *testing.T) {
	s := rankedStore(t)
	promptContext(t, s, "s1", rubyPrompt)
	if err := s.updateSession("s1", func(state *sessionState) { state.startEpoch("2026-08-19T12:00:00Z") }); err != nil {
		t.Fatal(err)
	}
	if again := promptContext(t, s, "s1", rubyPrompt); !strings.Contains(again, "log levels") {
		t.Fatalf("rule not resent in the new epoch: %q", again)
	}
}

func TestRankedPromptResendsEditedRule(t *testing.T) {
	s := rankedStore(t)
	promptContext(t, s, "s1", rubyPrompt)
	id := textField(storedRule(t, s, "log levels")["id"])
	if _, err := s.EditRule(id, RuleEdit{Directive: "Use only the error log level in Ruby services."}); err != nil {
		t.Fatal(err)
	}
	if edited := promptContext(t, s, "s1", rubyPrompt); !strings.Contains(edited, "only the error log level") {
		t.Fatalf("edited rule not resent: %q", edited)
	}
	if again := promptContext(t, s, "s1", rubyPrompt); again != "" {
		t.Fatalf("edited rule sent twice: %q", again)
	}
}

func TestRankedTurnCounter(t *testing.T) {
	s := rankedStore(t)
	for _, prompt := range []string{rubyPrompt, "next", "now design the database migration for this table"} {
		promptContext(t, s, "s1", prompt)
	}
	if turn := s.loadSession("s1").Turn; turn != 2 {
		t.Fatalf("turn = %d, want 2", turn)
	}
}

func TestClassicPromptFillsLedger(t *testing.T) {
	t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", "classic")
	s := testStore(t)
	captureRule(t, s, "Use only info and error log levels in Ruby services.", "ruby")
	promptContext(t, s, "s1", rubyPrompt)
	state := s.loadSession("s1")
	if state.Turn != 1 || !state.isPresent(storedRule(t, s, "log levels")) {
		t.Fatalf("classic must record exposures: %+v", state)
	}
}

func TestLatestCompactionAt(t *testing.T) {
	summary := func(session, at string) string {
		return `{"type":"user","sessionId":"` + session + `","isCompactSummary":true,"timestamp":"` + at + `","message":{"role":"user","content":"summary"}}`
	}
	plain := `{"type":"user","sessionId":"s1","timestamp":"2026-08-19T13:00:00Z","message":{"role":"user","content":"hello"}}`
	tests := []struct {
		name, tail, want string
	}{
		{name: "no summary", tail: plain},
		{name: "latest of two", tail: summary("s1", "2026-08-19T10:00:00Z") + "\n" + plain + "\n" + summary("s1", "2026-08-19T11:00:00Z"), want: "2026-08-19T11:00:00Z"},
		{name: "another session", tail: summary("s2", "2026-08-19T10:00:00Z")},
		{name: "malformed lines", tail: "{not json\n" + summary("s1", "2026-08-19T10:00:00Z") + "\n{\"isCompactSummary\":true", want: "2026-08-19T10:00:00Z"},
		{name: "empty", tail: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := latestCompactionAt([]byte(tc.tail), "s1"); got != tc.want {
				t.Fatalf("latestCompactionAt = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRankedTranscriptCompactionStartsEpochOnce(t *testing.T) {
	s := rankedStore(t)
	transcript := filepath.Join(s.config.Root, "transcripts", "s1.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	prompt := func() string {
		payload, _ := json.Marshal(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "cwd": t.TempDir(), "prompt": rubyPrompt, "transcript_path": transcript})
		var out bytes.Buffer
		s.hook("UserPromptSubmit", bytes.NewReader(payload), &out, &bytes.Buffer{})
		var response map[string]any
		if err := json.Unmarshal(out.Bytes(), &response); err != nil {
			t.Fatalf("invalid response %q", out.String())
		}
		return textField(record(response["hookSpecificOutput"])["additionalContext"])
	}
	write := func(lines string) {
		if err := os.WriteFile(transcript, []byte(lines), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"type":"user","sessionId":"s1","timestamp":"2026-08-19T11:00:00Z","message":{"role":"user","content":"hello"}}` + "\n")
	if first := prompt(); !strings.Contains(first, "log levels") {
		t.Fatalf("rule not sent: %q", first)
	}
	write(`{"type":"user","sessionId":"s1","isCompactSummary":true,"timestamp":"2026-08-19T11:30:00Z","message":{"role":"user","content":"summary"}}` + "\n")
	if afterCompaction := prompt(); !strings.Contains(afterCompaction, "log levels") {
		t.Fatalf("rule not resent after the transcript showed a compaction: %q", afterCompaction)
	}
	if state := s.loadSession("s1"); state.Epoch != 1 {
		t.Fatalf("epoch = %d, want 1", state.Epoch)
	}
	if again := prompt(); again != "" || s.loadSession("s1").Epoch != 1 {
		t.Fatalf("the same compaction started a second epoch: %q", again)
	}
}

func hookHealth(t *testing.T, s *Store) map[string]any {
	t.Helper()
	data, err := os.ReadFile(s.dataPath("hook-health.json"))
	if err != nil {
		t.Fatal(err)
	}
	var health map[string]any
	if err := json.Unmarshal(data, &health); err != nil {
		t.Fatal(err)
	}
	return health
}

func TestShadowNumbersInClassic(t *testing.T) {
	t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", "classic")
	s := testStore(t)
	captureRule(t, s, "Use only info and error log levels in Ruby services.", "ruby")
	promptContext(t, s, "s1", rubyPrompt)
	first := hookHealth(t, s)
	if first["delivery_mode"] != "classic" || first["shadow_rule_count"] != float64(1) || first["shadow_tokens"] != first["emitted_tokens"] {
		t.Fatalf("first prompt health = %v", first)
	}
	promptContext(t, s, "s1", rubyPrompt)
	second := hookHealth(t, s)
	if emitted, _ := second["emitted_tokens"].(float64); emitted <= 0 {
		t.Fatalf("classic re-sends the rule: %v", second)
	}
	if second["shadow_rule_count"] != float64(0) || second["shadow_tokens"] != float64(0) {
		t.Fatalf("ranked would send nothing on the second prompt: %v", second)
	}
}

func TestNoShadowNumbersInRanked(t *testing.T) {
	s := rankedStore(t)
	promptContext(t, s, "s1", rubyPrompt)
	health := hookHealth(t, s)
	_, hasCount := health["shadow_rule_count"]
	_, hasTokens := health["shadow_tokens"]
	if health["delivery_mode"] != "ranked" || hasCount || hasTokens {
		t.Fatalf("ranked health = %v", health)
	}
	if emitted, _ := health["emitted_tokens"].(float64); emitted <= 0 {
		t.Fatalf("emitted tokens missing: %v", health)
	}
}

const compactSummaryLine = `{"type":"user","sessionId":"s1","isCompactSummary":true,"timestamp":"%s","message":{"role":"user","content":"summary"}}` + "\n"

// transcriptSession is a ranked store with a core rule and a transcript
// the test can rewrite; run sends one hook event for session s1.
func transcriptSession(t *testing.T) (s *Store, write func(string), run func(event string, fields map[string]any) string) {
	t.Helper()
	s = rankedStore(t)
	captureCoreRule(t, s)
	transcript := filepath.Join(s.config.Root, "transcripts", "s1.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	write = func(lines string) {
		if err := os.WriteFile(transcript, []byte(lines), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run = func(event string, fields map[string]any) string {
		fields["session_id"], fields["cwd"], fields["transcript_path"] = "s1", cwd, transcript
		return textField(record(hookResponse(t, s, event, fields)["hookSpecificOutput"])["additionalContext"])
	}
	write("")
	return s, write, run
}

func TestRankedTrivialPromptAfterTranscriptCompaction(t *testing.T) {
	s, write, run := transcriptSession(t)
	run("SessionStart", map[string]any{"source": "startup"})
	run("UserPromptSubmit", map[string]any{"prompt": rubyPrompt})
	write(fmt.Sprintf(compactSummaryLine, "2026-08-19T13:00:00Z"))
	recovered := run("UserPromptSubmit", map[string]any{"prompt": "continue"})
	if !strings.Contains(recovered, "naming-analyzer") || !strings.Contains(recovered, "log levels") {
		t.Fatalf("a compaction seen on a trivial prompt must re-send core and working set: %q", recovered)
	}
	state := s.loadSession("s1")
	if state.Epoch != 1 || state.Exposures[textField(storedRule(t, s, "log levels")["id"])].Via != "working_set" {
		t.Fatalf("state = epoch %d, %+v", state.Epoch, state.Exposures)
	}
	if again := run("UserPromptSubmit", map[string]any{"prompt": "continue"}); again != "" {
		t.Fatalf("recovery sent twice: %q", again)
	}
}

func TestRankedPromptAfterTranscriptCompactionKeepsWorkingSet(t *testing.T) {
	_, write, run := transcriptSession(t)
	run("SessionStart", map[string]any{"source": "startup"})
	run("UserPromptSubmit", map[string]any{"prompt": "now design the database migration for this table"})
	write(fmt.Sprintf(compactSummaryLine, "2026-08-19T13:00:00Z"))
	recovered := run("UserPromptSubmit", map[string]any{"prompt": rubyPrompt})
	for _, want := range []string{"naming-analyzer", "database columns", "log levels"} {
		if strings.Count(recovered, want) != 1 {
			t.Fatalf("want core, working set and the new rule once each, missing or repeated %q: %q", want, recovered)
		}
	}
}

func TestDeliveryTelemetryCountsRulesRestoredAfterACompaction(t *testing.T) {
	migration := map[string]any{"prompt": "now design the database migration for this table"}
	for _, tc := range []struct {
		name            string
		event           string
		fields          map[string]any
		rules, restored float64
	}{
		{"a prompt that restores rules only", "UserPromptSubmit", map[string]any{"prompt": "continue"}, 2, 2},
		{"a prompt that also selects a rule", "UserPromptSubmit", map[string]any{"prompt": rubyPrompt}, 3, 2},
		{"an edit that restores rules only", "PreToolUse", map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "/repo/notes.txt"}}, 2, 2},
		{"an edit that also selects a rule", "PreToolUse", map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "/repo/app/models/user.rb"}}, 3, 2},
		{"an edit that names no file", "PreToolUse", map[string]any{"tool_name": "Edit", "tool_input": map[string]any{}}, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := telemetryOn(t)
			_, write, run := transcriptSession(t)
			run("SessionStart", map[string]any{"source": "startup"})
			run("UserPromptSubmit", maps.Clone(migration))
			write(fmt.Sprintf(compactSummaryLine, "2026-08-19T13:00:00Z"))
			before := len(read())
			sent := run(tc.event, tc.fields)
			d := onlyEvent(t, read()[before:], "delivery")
			layers := 0.0
			for _, n := range d["by_layer"].(map[string]any) {
				layers += n.(float64)
			}
			if d["rules"] != tc.rules || d["restored"] != tc.restored || layers != tc.rules {
				t.Fatalf("delivery counts %v rules, %v restored, %v by layer; want %v and %v for %q", d["rules"], d["restored"], layers, tc.rules, tc.restored, sent)
			}
			if tokens, whole := d["tokens"].(float64), float64(estimatedTokens(sent)); math.Abs(tokens-whole) > 2 {
				t.Fatalf("delivery counts %v tokens of about %v sent", tokens, whole)
			}
		})
	}
}

func TestRestoredWorkingSetFollowsPackReach(t *testing.T) {
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", "push")
	s, write, run := transcriptSession(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "database", map[string]string{
		"queries": "---\nsurface: database\ntier: prompt\n---\n- [bound-values] Pass input-derived SQL values as bound parameters in a database query.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		compactedAt string
		reach       []packReach
		restored    bool
	}{
		{"2026-08-19T13:00:00Z", nil, true},
		{"2026-08-19T14:00:00Z", []packReach{{PathPrefix: t.TempDir()}}, false},
	} {
		if _, err := s.setPackReach("shared-database", tc.reach); err != nil {
			t.Fatal(err)
		}
		run("UserPromptSubmit", map[string]any{"prompt": "now write the database query for this table"})
		write(fmt.Sprintf(compactSummaryLine, tc.compactedAt))
		if sent := run("UserPromptSubmit", map[string]any{"prompt": "continue"}); strings.Contains(sent, "bound parameters") != tc.restored {
			t.Fatalf("reach %v: restored the pack's rule %v, want %v: %q", tc.reach, !tc.restored, tc.restored, sent)
		}
	}
}

func TestRankedEditAfterTranscriptCompaction(t *testing.T) {
	s, write, run := transcriptSession(t)
	run("SessionStart", map[string]any{"source": "startup"})
	run("UserPromptSubmit", map[string]any{"prompt": "now design the database migration for this table"})
	write(fmt.Sprintf(compactSummaryLine, "2026-08-19T13:00:00Z"))
	recovered := run("PreToolUse", map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "/repo/db/migrate/001_x.rb"}})
	if !strings.Contains(recovered, "naming-analyzer") || strings.Count(recovered, "database columns") != 1 {
		t.Fatalf("an edit after an unannounced compaction must re-send core and the database rule once: %q", recovered)
	}
	if epoch := s.loadSession("s1").Epoch; epoch != 1 {
		t.Fatalf("epoch = %d, want 1", epoch)
	}
}

func TestSessionStartCompactThenTranscriptSummaryIsOneEpoch(t *testing.T) {
	s, write, run := transcriptSession(t)
	run("SessionStart", map[string]any{"source": "startup"})
	run("UserPromptSubmit", map[string]any{"prompt": rubyPrompt})
	write(fmt.Sprintf(compactSummaryLine, "2026-08-19T11:59:58Z"))
	run("SessionStart", map[string]any{"source": "compact"})
	if after := run("UserPromptSubmit", map[string]any{"prompt": rubyPrompt}); after != "" {
		t.Fatalf("the compaction SessionStart handled must not re-send again: %q", after)
	}
	if epoch := s.loadSession("s1").Epoch; epoch != 1 {
		t.Fatalf("epoch = %d, want 1", epoch)
	}
}

func TestRulesRestoredAfterAnUnannouncedCompactionAreLoggedApartFromLive(t *testing.T) {
	dbEdit := func(name string) map[string]any {
		return map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "/repo/db/migrate/" + name, "new_string": "add_column :users, :name, :string"}}
	}
	for _, tc := range []struct {
		name, event   string
		before, after map[string]any
	}{
		{"a prompt", "UserPromptSubmit", nil, map[string]any{"prompt": rubyPrompt}},
		{"an edit", "PreToolUse", nil, dbEdit("001_x.rb")},
		{"an edit whose only rules were restored", "PreToolUse", dbEdit("001_x.rb"), dbEdit("002_y.rb")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			telemetryOn(t)
			s, write, run := transcriptSession(t)
			s.hostKind = "claude"
			if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":["intent-model","edit-rate"]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			writeTrainedModel(t, s, "edit_rates.json", editRates{"judged": {1, 1}})
			run("SessionStart", map[string]any{"source": "startup"})
			run("UserPromptSubmit", map[string]any{"prompt": "now design the database migration for this table"})
			if tc.before != nil {
				run(tc.event, tc.before)
			}
			log := s.intentProjectPath(intentProjectKey(""), map[string]string{"UserPromptSubmit": "prompts.jsonl", "PreToolUse": "edits.jsonl"}[tc.event])
			logged := len(readJSONLines[map[string]any](log))
			write(fmt.Sprintf(compactSummaryLine, "2026-08-19T13:00:00Z"))
			run(tc.event, tc.after)
			lines := readJSONLines[map[string]any](log)
			if len(lines) != logged+1 {
				t.Fatalf("%d entries logged after the compaction, want 1", len(lines)-logged)
			}
			encoded, _ := json.Marshal(lines[len(lines)-1]["picks"])
			var picks map[string][]string
			_ = json.Unmarshal(encoded, &picks)
			restored := []string{textField(storedRule(t, s, "naming-analyzer")["id"]), textField(storedRule(t, s, "database columns")["id"])}
			for _, id := range restored {
				if !slices.Contains(picks["restored"], id) {
					t.Fatalf("restored %v, want %s among them; picks %v", picks["restored"], id, picks)
				}
			}
			for _, id := range picks["restored"] {
				if slices.Contains(picks["live"], id) {
					t.Fatalf("rule %s is both restored and live's own pick: %v", id, picks)
				}
			}
			if _, recorded := picks[packShadowEditRate]; tc.event == "PreToolUse" && !recorded {
				t.Fatalf("edit-rate ran without recording its picks: %v", picks)
			}
			judged := (&intentModelGrowth{store: s}).candidateRules(picks)
			for _, id := range restored {
				if !slices.ContainsFunc(judged, func(r rule) bool { return textField(r["id"]) == id }) {
					t.Fatalf("restored rule %s is not judged: %v", id, judged)
				}
			}
		})
	}
}
