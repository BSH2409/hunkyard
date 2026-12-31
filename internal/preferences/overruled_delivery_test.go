package preferences

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestDeliveriesLeaveOutOverruledPackRules(t *testing.T) {
	const packRule, personal, prompt = "Backfill a database column in batches", "Prefer domain names for database columns.", "now design the database migration for this table"
	sent := func(t *testing.T, s *Store, event string, payload map[string]any) string {
		t.Helper()
		payload["session_id"] = "s1"
		return textField(record(hookResponse(t, s, event, payload)["hookSpecificOutput"])["additionalContext"])
	}
	submit := func(t *testing.T, s *Store, cwd string) {
		t.Helper()
		sent(t, s, "UserPromptSubmit", map[string]any{"cwd": cwd, "prompt": prompt})
		loadRule(t, s, packRule)
	}
	for _, tc := range []struct {
		name, tier, delivery string
		load                 func(*testing.T, *Store, string)
		deliver              func(*testing.T, *Store, string) string
	}{
		{"core rules at session start", "core", deliveryRanked, nil, func(t *testing.T, s *Store, cwd string) string {
			return sent(t, s, "SessionStart", map[string]any{"cwd": cwd, "source": "startup"})
		}},
		{"core rules at subagent start", "core", deliveryRanked, nil, func(t *testing.T, s *Store, cwd string) string {
			return sent(t, s, "SubagentStart", map[string]any{"cwd": cwd, "agent_id": "a1", "agent_type": "general-purpose"})
		}},
		{"loaded rules after a compaction", "prompt", deliveryRanked, submit, func(t *testing.T, s *Store, cwd string) string {
			return sent(t, s, "SessionStart", map[string]any{"cwd": cwd, "source": "compact"})
		}},
		{"loaded rules after an unannounced compaction", "prompt", deliveryRanked, submit, func(t *testing.T, s *Store, cwd string) string {
			transcript := filepath.Join(s.config.Root, "transcripts", "s1.jsonl")
			if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(transcript, fmt.Appendf(nil, compactSummaryLine, "2026-08-19T13:00:00Z"), 0o600); err != nil {
				t.Fatal(err)
			}
			return sent(t, s, "UserPromptSubmit", map[string]any{"cwd": cwd, "prompt": "continue", "transcript_path": transcript})
		}},
		{"loaded rules on a classic prompt", "prompt", deliveryClassic, submit, func(t *testing.T, s *Store, cwd string) string {
			return sent(t, s, "UserPromptSubmit", map[string]any{"cwd": cwd, "prompt": prompt})
		}},
		{"rules for an edit", "edit", deliveryRanked, nil, func(t *testing.T, s *Store, cwd string) string {
			return sent(t, s, "PreToolUse", map[string]any{"cwd": cwd, "tool_name": "Edit", "tool_input": map[string]any{"file_path": "db/migrate/20260819_add_state.rb"}})
		}},
		{"rules the agent reads from the pack", "prompt", deliveryRanked, nil, func(t *testing.T, s *Store, _ string) string {
			text, err := s.showPack("database", "")
			if err != nil {
				t.Fatal(err)
			}
			return text
		}},
	} {
		for _, settled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, settled %v", tc.name, settled), func(t *testing.T) {
				testutil.SetHome(t, t.TempDir())
				t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", tc.delivery)
				s := testStore(t)
				s.hostKind = "claude"
				dir, cwd := t.TempDir(), t.TempDir()
				writeHeaderedPack(t, s, dir, "database", map[string]string{
					"backfill": "---\nsurface: database\ntier: " + tc.tier + "\n---\n- [batch-backfill] " + packRule + " during a migration.\n",
				})
				if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
					t.Fatal(err)
				}
				captureRule(t, s, personal, "database")
				if tc.load != nil {
					tc.load(t, s, cwd)
				}
				if settled {
					settleAgainstPack(t, s, textField(storedRule(t, s, personal)["id"]), textField(storedRule(t, s, packRule)["id"]))
				}
				if got := tc.deliver(t, s, cwd); strings.Contains(got, packRule) == settled {
					t.Fatalf("sent %q", got)
				}
			})
		}
	}
}

// loadRule marks a rule as sent to session s1 with its last prompt, as rule
// learning sends one no word of the prompt matches.
func loadRule(t *testing.T, s *Store, directive string) {
	t.Helper()
	r := storedRule(t, s, directive)
	if err := s.updateSession("s1", func(state *sessionState) {
		state.noteExposures([]rule{r}, "prompt")
		state.InjectedRuleIDs = append(state.InjectedRuleIDs, textField(r["id"]))
	}); err != nil {
		t.Fatal(err)
	}
}

func settleAgainstPack(t *testing.T, s *Store, personal, pack string) {
	t.Helper()
	if _, err := s.curate("resolved", func(c *catalog, _ *generation) (string, []string, error) {
		a, _ := c.knownRule(personal)
		b, _ := c.knownRule(pack)
		a["conflicts_with"], b["conflicts_with"] = []string{pack}, []string{personal}
		return personal, nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveConflict(personal); err != nil {
		t.Fatal(err)
	}
}
