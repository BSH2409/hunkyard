package preferences

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestPackShadowLeavesLivePromptDeliveryAndStateIntact(t *testing.T) {
	for _, live := range []string{packPromptPull, packPromptPush} {
		for _, delivery := range []string{"ranked", "classic"} {
			t.Run(live+"/"+delivery, func(t *testing.T) {
				read := telemetryOn(t)
				testutil.SetHome(t, t.TempDir())
				t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", live)
				t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", delivery)
				s := testStore(t)
				dir := t.TempDir()
				writeHeaderedPack(t, s, dir, "investigation", map[string]string{
					"debugging": "---\nsurface: database\ntier: prompt\n---\n- [verify-input] Verify the database input before reporting the cause.\n",
				})
				if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
					t.Fatal(err)
				}
				cwd := t.TempDir()
				prompt := "Find the root cause of this database error"
				run := func(session string) map[string]any {
					return hookResponse(t, s, "UserPromptSubmit", map[string]any{
						"session_id": session, "cwd": cwd, "prompt": prompt,
					})
				}
				baseline := run("baseline")
				if len(eventsOf(read(), "pack_shadow")) != 0 {
					t.Fatal("shadow ran before opt-in")
				}
				if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":["pull","push","push"]}`), 0600); err != nil {
					t.Fatal(err)
				}
				result := run("observed")
				want := textField(record(baseline["hookSpecificOutput"])["additionalContext"])
				got := textField(record(result["hookSpecificOutput"])["additionalContext"])
				if got == "" || got != want || !reflect.DeepEqual(s.loadSession("baseline"), s.loadSession("observed")) {
					t.Fatalf("shadow changed live output or state: %q vs %q", got, want)
				}
				events := eventsOf(read(), "pack_shadow")
				if len(events) != 2 {
					t.Fatalf("got %d shadow events, want 2", len(events))
				}
				for _, event := range events {
					if event["live_mode"] != live || event["control"] != (event["shadow_mode"] == live) {
						t.Fatalf("incorrect arm: %v", event)
					}
					if event["shadow_mode"] == packPromptPull && event["hint_outcome"] != "emitted" ||
						event["shadow_mode"] == packPromptPush && event["shadow_pack_rules"] != float64(1) {
						t.Fatalf("expected real analysis of shadow mode: %v", event)
					}
					if event["shadow_mode"] == packPromptPush {
						refs, _ := event["shadow_rule_refs"].([]any)
						if len(refs) != 1 || len(textField(refs[0])) != 12 {
							t.Fatalf("expected a hashed rule reference: %v", event)
						}
					}
					if event["control"] == true && (event["added_rules"] != float64(0) || event["removed_rules"] != float64(0)) {
						t.Fatalf("same-mode comparison changed selection: %v", event)
					}
					raw, _ := json.Marshal(event)
					for _, private := range []string{prompt, cwd, "Verify the database input"} {
						if strings.Contains(string(raw), private) {
							t.Fatalf("shadow telemetry contains %q", private)
						}
					}
				}
				wantHintCount := 0
				if live == packPromptPull {
					wantHintCount = 2
				}
				if gotCount := len(eventsOf(read(), "pack_hint")); gotCount != wantHintCount {
					t.Fatalf("shadow counted as live hint: got %d want %d", gotCount, wantHintCount)
				}
			})
		}
	}
}
