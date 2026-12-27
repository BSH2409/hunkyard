package preferences

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCorrectionCue(t *testing.T) {
	s := testStore(t)
	for prompt, cued := range map[string]bool{
		"use Pod.up.regular, not Pod.regular":               true,
		"we dont use self.class here":                       true,
		"never add single line helpers":                     true,
		"rename this variable to total":                     false,
		"we dont need to start it for them":                 false,
		"should we always use jobs here?":                   false,
		"Always use password=synthetic-value":               false,
		"":                                                  false,
		"always read this: " + strings.Repeat("word ", 300): false,
	} {
		if got := s.correctionCue(prompt, map[string]any{}) != ""; got != cued {
			t.Errorf("%.40q cued = %v, want %v", prompt, got, cued)
		}
	}
	s.hostKind = "claude"
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "sdk-cli")
	if s.correctionCue("never add single line helpers", map[string]any{}) != "" {
		t.Error("a scripted prompt was cued")
	}
}

func TestPromptHookAddsTheCueWithoutSavingMore(t *testing.T) {
	s := testStore(t)
	response := hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "s1", "cwd": t.TempDir(), "prompt": "we dont use self.class here"})
	if context := textField(record(response["hookSpecificOutput"])["additionalContext"]); !strings.Contains(context, "preferences capture --explicit") {
		t.Fatalf("cue missing: %q", context)
	}
	if pending := s.unprocessedCount(nil); pending != 0 {
		t.Fatalf("the cue recorded %d observations", pending)
	}
}

func TestSessionStartOpensWithTheStandingNoteAndStaysWhole(t *testing.T) {
	s := testStore(t)
	context := func(source string) string {
		return textField(record(sessionStartFrom(t, s, t.TempDir(), source)["hookSpecificOutput"])["additionalContext"])
	}
	if got := context("startup"); !strings.HasPrefix(got, standingNote) {
		t.Fatalf("a session without rules starts with %q", got)
	}
	var ids []string
	for i := range 90 {
		captureRule(t, s, fmt.Sprintf("Prefer clear service name number %d %s.", i, strings.Repeat("with words ", 14)), "naming")
	}
	current, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range current.Rules.rules {
		ids = append(ids, textField(r["id"]))
	}
	if err := s.updateSession("s1", func(state *sessionState) { state.noteExposures(current.Rules.rules, "prompt") }); err != nil {
		t.Fatal(err)
	}
	got := context("compact")
	if length := utf8.RuneCountInString(got); length > sessionStartLimit || !strings.HasPrefix(got, standingNote) {
		t.Fatalf("compacted context is %d characters over %d rules", length, len(ids))
	}
}

func TestSessionStartSaysWhereAnOpenReviewStands(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pending int
		working bool
		want    string
	}{
		{"feedback waiting", 2, false, "has 2 published"},
		{"changes to finish", 0, true, "hunkyard --session r1"},
		{"reviewer reading", 0, false, "waiting for the user's comments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			s.hostKind = "claude"
			notices, working := reviewNotices, agentIsWorking
			t.Cleanup(func() { reviewNotices, agentIsWorking = notices, working })
			reviewNotices = func(string, string) []ReviewNotice { return []ReviewNotice{{ReviewID: "r1", Pending: tc.pending}} }
			agentIsWorking = func(string) bool { return tc.working }
			encoded, _ := json.Marshal(sessionStartFrom(t, s, t.TempDir(), "compact"))
			if !strings.Contains(string(encoded), tc.want) {
				t.Fatalf("session start = %s, want %q", encoded, tc.want)
			}
		})
	}
}

// ruleContext is what a hook sent without the texts that are the same in
// every session: the standing note and the correction cue.
func ruleContext(response map[string]any) string {
	context := textField(record(response["hookSpecificOutput"])["additionalContext"])
	context, _, _ = strings.Cut(strings.TrimPrefix(context, standingNote), correctionCueOpening)
	return strings.TrimSpace(context)
}
