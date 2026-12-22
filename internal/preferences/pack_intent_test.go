package preferences

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestClassifyRequest(t *testing.T) {
	for _, tc := range []struct {
		name, prompt, reply string
		wantKind, wantFrom  string
	}{
		{"go-ahead alone", "yes", "", requestSteering, "prompt"},
		{"go-ahead to an offered deletion", "yes", "The branch is merged. Want me to delete the remote branch as well?", requestOperate, "reply"},
		{"go-ahead to an offered question", "sure", "Want me to tell you what changed?", requestSteering, "prompt"},
		{"deletion named in the prompt", "yes delete the branch", "", requestOperate, "prompt"},
		{"remote target", "on 829 we run with -e production", "", requestOperate, "prompt"},
		{"code review", "launch chunk based review of the branch", "", requestReview, "prompt"},
		{"failure", "why is the nightly export failing", "", requestInvestigate, "prompt"},
		{"question", "what does the retry wrapper do?", "", requestQuestion, "prompt"},
		{"change", "please add a retry limit to the importer", "", requestImplement, "prompt"},
		{"plan", "lets plan the migration to the new queue", "", requestPlan, "prompt"},
		{"review of a pull request link, misspelt", "revoew of https://github.com/acme/shop/pull/36873", "", requestReview, "prompt"},
		{"impact check", "i want to check the impact on the staging model after the tunnel move", "", requestInvestigate, "prompt"},
		{"research", "lets research how teams store server credentials", "", requestInvestigate, "prompt"},
		{"slowdown", "the sync monitor slows down every time we deploy now", "", requestInvestigate, "prompt"},
		{"understanding", "i want to understand what exact change you need in the deploy repo", "", requestQuestion, "prompt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kind, from := classifyRequest(tc.prompt, tc.reply)
			if kind != tc.wantKind || from != tc.wantFrom {
				t.Fatalf("classifyRequest(%q) = %s from %s, want %s from %s", tc.prompt, kind, from, tc.wantKind, tc.wantFrom)
			}
		})
	}
}

func TestIntentShadowMeasuresRequestTypeRulesWithoutChangingDelivery(t *testing.T) {
	read := telemetryOn(t)
	testutil.SetHome(t, t.TempDir())
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", packPromptPull)
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "investigation", map[string]string{
		"claims": "---\nsurface: reviews\ntier: prompt\n---\n- [anchor-behavior-claims] When explaining existing behavior, cite the implementation location.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	prompt := "what does the settlement job do with refunds?"
	run := func(session string) map[string]any {
		return hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": session, "cwd": cwd, "prompt": prompt})
	}
	baseline := run("baseline")
	if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":["intent","edit"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "observed", "cwd": cwd, "prompt": "<task-notification>\n<task-id>b1</task-id>\n<status>completed</status>\n</task-notification>"})
	if got := len(eventsOf(read(), "pack_shadow")); got != 0 {
		t.Fatalf("a task notification was measured as a prompt: %d shadow events", got)
	}
	result := run("observed")
	if !reflect.DeepEqual(baseline["hookSpecificOutput"], result["hookSpecificOutput"]) || !reflect.DeepEqual(s.loadSession("baseline"), s.loadSession("observed")) {
		t.Fatal("intent shadow changed live output or state")
	}
	events := eventsOf(read(), "pack_shadow")
	if len(events) != 1 {
		t.Fatalf("got %d shadow events, want 1 (the edit arm records no prompt event)", len(events))
	}
	event := events[0]
	refs, _ := event["shadow_rule_refs"].([]any)
	if event["shadow_mode"] != packShadowIntent || event["request_type"] != requestQuestion || event["request_type_source"] != "prompt" || len(refs) != 1 || len(textField(refs[0])) != 12 {
		t.Fatalf("unexpected intent shadow event: %v", event)
	}
	raw, _ := json.Marshal(event)
	for _, private := range []string{prompt, cwd, "cite the implementation"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("shadow telemetry contains %q", private)
		}
	}
}

func TestRequestTypeShadowsSkipRulesTheContextHoldsOnShortPrompts(t *testing.T) {
	for _, tc := range []struct {
		delivery string
		resends  bool
	}{
		{delivery: deliveryRanked},
		{delivery: deliveryClassic, resends: true},
	} {
		t.Run(tc.delivery, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			telemetryOn(t)
			t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", tc.delivery)
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", packShadowIntentModel)
			s := testStore(t)
			s.hostKind = "claude"
			dir := t.TempDir()
			writeHeaderedPack(t, s, dir, "investigation", map[string]string{
				"evidence": "---\nsurface: reviews\ntier: prompt\n---\n- [inspect-run-evidence] Read the run's logs before proposing a cause when diagnosing a failure.\n",
			})
			if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":["intent","intent-model"]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			prompts := []string{"why is the nightly import failing since this morning", "why import failing"}
			if !isTrivialPrompt(prompts[1]) {
				t.Fatalf("%q is not a short prompt", prompts[1])
			}
			for _, prompt := range prompts {
				hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "observed", "cwd": cwd, "prompt": prompt})
			}
			repo, _ := RepositoryKey(cwd)
			logged := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
			if len(logged) != 2 {
				t.Fatalf("logged %d prompts, want 2", len(logged))
			}
			packID := packRuleID("shared-investigation", "inspect-run-evidence")
			for _, arm := range []string{ruleJudgeLiveArm, packShadowIntent, packShadowIntentModel} {
				if !slices.Contains(logged[0].Picks[arm], packID) {
					t.Fatalf("%s did not pick the rule on the first prompt: %v", arm, logged[0].Picks)
				}
				if got := slices.Contains(logged[1].Picks[arm], packID); got != tc.resends {
					t.Errorf("%s picked the rule again on the short prompt: %v, want %v", arm, got, tc.resends)
				}
			}
		})
	}
}

func TestRequestTypeSelectionSkipsCoreAndOutOfScopeRules(t *testing.T) {
	packRule := func(pack, key, status, kind string) rule {
		return rule{"id": "rule_" + key, "origin": "team_pack", "pack": pack, "pack_key": key, "status": status, "scope": map[string]any{"kind": kind, "repo_key": "other"}}
	}
	rules := []rule{
		packRule("shared-conduct", "confirm-active-target", "active", "global"),
		packRule("shared-conduct", "confirm-destructive-action", "core", "global"),
		packRule("shared-conduct", "report-observed-verification", "active", "repository"),
	}
	got := requestTypeSelection(rules, requestOperate, "repo")
	if len(got) != 1 || got[0]["pack_key"] != "confirm-active-target" {
		t.Fatalf("got %v, want only the in-scope non-core rule", got)
	}
}

func TestShadowEditRulesGatesPackFilesAndKeepsLiveSlots(t *testing.T) {
	fastapi := packPlacement{file: packFile{Name: "reference/fastapi.md", Tier: packTierEdit, Languages: []string{"python"}}}
	idioms := packPlacement{file: packFile{Name: "reference/idioms.md", Tier: packTierEdit, Languages: []string{"python"}}}
	placed := map[string]packPlacement{"depends": fastapi, "with": {file: idioms.file, position: 0}, "none": {file: idioms.file, position: 1}}
	candidates := []rule{
		{"id": "depends", "origin": "team_pack", "pack": "shared-python", "directive": "Obtain sessions through `Depends` in route handlers."},
		{"id": "with", "origin": "team_pack", "pack": "shared-python", "directive": "Acquire files with a `with` statement."},
		{"id": "none", "origin": "team_pack", "pack": "shared-python", "directive": "Use None as the default for a mutable parameter."},
	}
	rank := func(r rule) float64 {
		return map[string]float64{"depends": 0.9, "with": 0.5, "none": 0.4}[textField(r["id"])]
	}
	for _, tc := range []struct {
		name, file, code string
		wantFirst        string
		wantGated        int
	}{
		{"plain script", "app/users.py", "with open(path) as report:\n    rows = report.read()", "with", 1},
		{"fastapi route", "app/users.py", "from fastapi import Depends\n@router.get('/users')\ndef users(db = Depends(get_db)):", "depends", 0},
		{"document", "docs/Design.MD", "Obtain sessions with Depends and open files with a with statement.", "", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, gated := shadowEditRules(candidates, placed, tc.file, tc.code, rank)
			first := ""
			if len(got) > 0 {
				first = textField(got[0]["id"])
			}
			if gated != tc.wantGated || first != tc.wantFirst {
				t.Fatalf("got %v (gated %d), want %s first and %d gated", got, gated, tc.wantFirst, tc.wantGated)
			}
		})
	}
}

func TestIntentDeliveryKeepsThePullIndexAndPushesTheRequestTypeRules(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "investigation", map[string]string{
		"claims": "---\nsurface: reviews\ntier: prompt\n---\n- [anchor-behavior-claims] Cite the implementation location when explaining existing behavior.\n- [other-claims] Keep claims about logs to what the logs show.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	const question = "what does the settlement job do with refunds?"
	for _, tc := range []struct {
		mode            string
		pushed, indexed bool
	}{
		{packPromptPull, false, true},
		{packPromptPush, false, false},
		{packShadowIntent, true, true},
		{packShadowIntentModel, true, true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", tc.mode)
			session := "session-" + tc.mode
			start := hookResponse(t, s, "SessionStart", map[string]any{"session_id": session, "cwd": cwd})
			index := textField(record(start["hookSpecificOutput"])["additionalContext"])
			if strings.Contains(index, "shared-investigation") != tc.indexed {
				t.Errorf("session start = %q", index)
			}
			first := promptContextIn(t, s, session, cwd, question)
			if strings.Contains(first, "Cite the implementation location") != tc.pushed || strings.Contains(first, "what the logs show") {
				t.Errorf("first prompt = %q", first)
			}
			if again := promptContextIn(t, s, session, cwd, "and what does it do with chargebacks?"); strings.Contains(again, "Cite the implementation location") {
				t.Errorf("a rule the context holds was sent again: %q", again)
			}
		})
	}
}

func promptContextIn(t *testing.T, s *Store, session, cwd, prompt string) string {
	t.Helper()
	response := hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": session, "cwd": cwd, "prompt": prompt})
	return textField(record(response["hookSpecificOutput"])["additionalContext"])
}
