package preferences

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func standingStore(t *testing.T, setting string) *Store {
	t.Helper()
	writeGlobalConfig(t, setting)
	s := testStore(t)
	captureCoreRule(t, s)
	counts := map[string][2]int{}
	for directive, relevant := range map[string]int{"Check the account first.": 30, "Run the changed tests.": 20, "Name the reviewer model.": 10, "Never judged relevant.": 0} {
		captureRule(t, s, directive, "database")
		counts[textField(storedRule(t, s, directive)["id"])] = [2]int{relevant, 40}
	}
	counts[textField(storedRule(t, s, "naming-analyzer")["id"])] = [2]int{40, 40}
	writeRerankModel(t, s, &rerankModel{Pairs: 1, Rules: counts})
	return s
}

func startContext(t *testing.T, s *Store, source string) string {
	t.Helper()
	return textField(record(sessionStartFrom(t, s, t.TempDir(), source)["hookSpecificOutput"])["additionalContext"])
}

func TestStandingRulesOpenEveryContext(t *testing.T) {
	const often, second, third = "Check the account first.", "Run the changed tests.", "Name the reviewer model."
	for _, test := range []struct {
		name, setting string
		want          []string
	}{
		{"unset", `{}`, nil},
		{"two", `{"preferences_standing_rules": 2}`, []string{often, second}},
		{"more than were ever relevant", `{"preferences_standing_rules": 9}`, []string{often, second, third}},
		{"negative", `{"preferences_standing_rules": -1}`, nil},
		{"classic delivery", `{"preferences_standing_rules": 2, "preferences_delivery": "classic"}`, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := standingStore(t, test.setting)
			for _, source := range []string{"startup", "compact"} {
				context := startContext(t, s, source)
				if strings.Count(context, "naming-analyzer") != 1 {
					t.Errorf("%s: core rule not sent once: %q", source, context)
				}
				for _, directive := range []string{often, second, third, "Never judged relevant."} {
					want := 0
					if slices.Contains(test.want, directive) {
						want = 1
					}
					if got := strings.Count(context, directive); got != want {
						t.Errorf("%s: %q sent %d times, want %d", source, directive, got, want)
					}
				}
			}
		})
	}
}

func TestStandingRulesThatDoNotFitAreNotRecorded(t *testing.T) {
	s := standingStore(t, `{"preferences_standing_rules": 2}`)
	current, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	rules := current.Rules.rules
	standing := s.standingRules(rules, "")
	state := &sessionState{}
	room := len(selectionText(standing[:1]))
	sent := state.noteContextStart(rules, nil, standing, "", false, room)
	if len(standing) != 2 || len(sent) != 1 || sent[0]["id"] != standing[0]["id"] {
		t.Fatalf("sent %v of %v", idsOf(sent), idsOf(standing))
	}
	if absent := absentRules(standing, *state); len(absent) != 1 || absent[0]["id"] != standing[1]["id"] {
		t.Fatalf("the rule left out was recorded as sent: %v", idsOf(absent))
	}
}

func TestStandingRulesAreNotSentTwiceInAContext(t *testing.T) {
	s := standingStore(t, `{"preferences_standing_rules": 1}`)
	startContext(t, s, "startup")
	if resumed := startContext(t, s, "resume"); strings.Contains(resumed, "Check the account first.") {
		t.Errorf("sent again on resume: %q", resumed)
	}
	state := s.loadSession("s1")
	if !state.isPresent(storedRule(t, s, "Check the account first.")) {
		t.Error("a prompt would send the standing rule again")
	}
}

func TestStandingRulesReturnAfterAnUnannouncedCompaction(t *testing.T) {
	s := standingStore(t, `{"preferences_standing_rules": 1}`)
	startContext(t, s, "startup")
	transcript := filepath.Join(s.config.Root, "transcripts", "s1.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	summary := `{"type":"user","sessionId":"s1","isCompactSummary":true,"timestamp":"2026-08-19T13:30:00Z","message":{"role":"user","content":"summary"}}` + "\n"
	if err := os.WriteFile(transcript, []byte(summary), 0o600); err != nil {
		t.Fatal(err)
	}
	restored := s.recoverCompaction(map[string]any{"session_id": "s1", "cwd": t.TempDir(), "transcript_path": transcript}, "s1", "")
	if got := strings.Count(selectionText(restored), "Check the account first."); got != 1 {
		t.Fatalf("standing rule restored %d times, want once: %v", got, idsOf(restored))
	}
}

func TestStandingRulesNeedVerdicts(t *testing.T) {
	writeGlobalConfig(t, `{"preferences_standing_rules": 3}`)
	s := testStore(t)
	captureRule(t, s, "Check the account first.", "database")
	if context := startContext(t, s, "startup"); strings.Contains(context, "Check the account first.") {
		t.Fatalf("sent without a verdict: %q", context)
	}
}

func TestStandingRulesLeaveTheWorkingSetItsBudget(t *testing.T) {
	s := standingStore(t, `{"preferences_standing_rules": 3}`)
	for _, letter := range []string{"a", "b", "c"} {
		captureRule(t, s, strings.Repeat(letter+"long ", 80), "database")
	}
	counts := map[string][2]int{}
	for _, letter := range []string{"a", "b", "c"} {
		counts[textField(storedRule(t, s, letter+"long")["id"])] = [2]int{9, 10}
	}
	writeRerankModel(t, s, &rerankModel{Pairs: 1, Rules: counts})
	used := storedRule(t, s, "Check the account first.")
	if err := s.updateSession("s1", func(state *sessionState) {
		state.noteExposures([]rule{used}, "prompt")
		state.Turn++
	}); err != nil {
		t.Fatal(err)
	}
	startContext(t, s, "resume")
	if context := startContext(t, s, "compact"); !strings.Contains(context, "Check the account first.") {
		t.Fatalf("the standing rules took the working set's budget: %q", context)
	}
}

func TestStandingRulesStayInTheArmsPicks(t *testing.T) {
	for _, delivery := range []string{"pull", "push", "intent-model", "intent-personal", "rerank"} {
		t.Run(delivery, func(t *testing.T) { standingRuleStaysInPicks(t, delivery) })
	}
}

func standingRuleStaysInPicks(t *testing.T, delivery string) {
	t.Helper()
	writeGlobalConfig(t, `{"preferences_standing_rules": 1, "preferences_pack_delivery": "`+delivery+`", "preferences_pack_shadow": ["push", "pull", "intent-model", "vector-push"]}`)
	telemetryOn(t)
	s := testStore(t)
	s.hostKind = "claude"
	const directive = "Add database indexes concurrently."
	captureRule(t, s, directive, "database")
	id := textField(storedRule(t, s, directive)["id"])
	writeRerankModel(t, s, &rerankModel{Pairs: 1, Rules: map[string][2]int{id: {9, 10}}})
	cwd := t.TempDir()
	if context := textField(record(sessionStartFrom(t, s, cwd, "startup")["hookSpecificOutput"])["additionalContext"]); !strings.Contains(context, directive) {
		t.Fatalf("standing rule not sent at the start: %q", context)
	}
	payload, _ := json.Marshal(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "cwd": cwd, "prompt": "add an index to the invoices database table"})
	var out bytes.Buffer
	s.hook("UserPromptSubmit", bytes.NewReader(payload), &out, &bytes.Buffer{})
	if strings.Contains(out.String(), directive) {
		t.Errorf("sent again with the prompt: %s", out.String())
	}
	repo, err := RepositoryKey(cwd)
	if err != nil {
		t.Fatal(err)
	}
	logged := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
	if len(logged) != 1 || !slices.Contains(rerankCandidates(logged[0].Picks), id) {
		t.Fatalf("the judge would never see the standing rule again: %+v", logged)
	}
}

func TestStandingRulesReachSubagents(t *testing.T) {
	const often, second = "Check the account first.", "Run the changed tests."
	for _, test := range []struct {
		name, setting, agent string
		want                 int
	}{
		{"working agent", `{"preferences_standing_rules": 2}`, "general-purpose", 1},
		{"read-only agent", `{"preferences_standing_rules": 2}`, "Explore", 0},
		{"unset", `{}`, "general-purpose", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := standingStore(t, test.setting)
			cwd := t.TempDir()
			response := hookResponse(t, s, "SubagentStart", map[string]any{"session_id": "s1", "agent_id": "a1", "agent_type": test.agent, "cwd": cwd})
			context := textField(record(response["hookSpecificOutput"])["additionalContext"])
			if strings.Count(context, "naming-analyzer") != 1 {
				t.Errorf("core rule not sent once: %q", context)
			}
			for _, directive := range []string{often, second} {
				if got := strings.Count(context, directive); got != test.want {
					t.Errorf("%q sent %d times, want %d", directive, got, test.want)
				}
			}
			if strings.Contains(context, "Name the reviewer model.") {
				t.Error("sent more rules than the setting allows")
			}
			state := s.loadSession(hookContextID(map[string]any{"session_id": "s1", "agent_id": "a1"}))
			exposure, sent := state.Exposures[textField(storedRule(t, s, often)["id"])]
			if sent != (test.want == 1) || sent && exposure.Via != exposedStanding {
				t.Errorf("exposure = %+v, %v", exposure, sent)
			}
		})
	}
}
