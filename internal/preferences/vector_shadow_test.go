package preferences

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

const (
	predicateRule = "Start boolean predicate method names with a verb such as has or can."
	backupRule    = "Keep fourteen days of database backups on every backup server."
)

func vectorArmStore(t *testing.T, arms string) (*Store, func() []map[string]any) {
	t.Helper()
	read := telemetryOn(t)
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	s.hostKind = "claude"
	if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"preferences_pack_shadow":[`+arms+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	captureRule(t, s, predicateRule, "naming")
	captureRule(t, s, backupRule, "devops")
	return s, read
}

func ruleRef(t *testing.T, s *Store, directive string) string {
	t.Helper()
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		t.Fatal(err)
	}
	for _, r := range current.Rules.rules {
		if r["directive"] == directive {
			return digest(textField(r["id"]))[:12]
		}
	}
	t.Fatalf("no rule %q", directive)
	return ""
}

func shadowEvent(t *testing.T, events []map[string]any, kind, arm string) map[string]any {
	t.Helper()
	for _, e := range eventsOf(events, kind) {
		if e["shadow_mode"] == arm {
			return e
		}
	}
	t.Fatalf("no %s event for %s in %v", kind, arm, events)
	return nil
}

func refsOf(value any) []string {
	var out []string
	for _, x := range value.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestVectorFileRoundTrips(t *testing.T) {
	entries := []vectorEntry{{key: "rule_a", tag: "t1", vector: []float32{0.5, -0.25}}, {key: "p", tag: "review", vector: []float32{1, 0}}}
	decoded, err := decodeVectorFile(encodeVectorFile(entries, 2))
	if err != nil || len(decoded) != 2 || decoded[0].key != "rule_a" || decoded[1].tag != "review" || decoded[0].vector[1] != -0.25 {
		t.Fatalf("decoded %+v, %v", decoded, err)
	}
	for _, broken := range [][]byte{nil, []byte("HYVF1\x00\x00\x00\x01\x00\x00\x00\x02\x00\x00\x00\x05\x00ab")} {
		if _, err := decodeVectorFile(broken); err == nil {
			t.Fatalf("decoded a malformed file %q", broken)
		}
	}
}

func TestRuleVectorsReuseTheCacheUntilARuleChanges(t *testing.T) {
	s, _ := vectorArmStore(t, "")
	current, _ := s.loadCurrent()
	rules := current.Rules.rules
	first := s.ruleVectors(rules)
	data, err := os.ReadFile(s.dataPath("vectors", "rules.bin"))
	if err != nil || len(first) != len(rules) {
		t.Fatalf("cache %v, vectors %d", err, len(first))
	}
	if again := s.ruleVectors(rules); !slices.Equal(again[textField(rules[0]["id"])], first[textField(rules[0]["id"])]) {
		t.Fatal("a cached vector changed")
	}
	if unchanged, _ := os.ReadFile(s.dataPath("vectors", "rules.bin")); string(unchanged) != string(data) {
		t.Fatal("an unchanged rule set rewrote the cache")
	}
	edited := rule(cloneMap(rules[0]))
	edited["directive"] = "Keep every log line under one hundred characters."
	if changed := s.ruleVectors([]rule{edited}); slices.Equal(changed[textField(edited["id"])], first[textField(rules[0]["id"])]) {
		t.Fatal("an edited rule kept its old vector")
	}
}

func TestVectorPushShadowRanksRulesByMeaning(t *testing.T) {
	s, read := vectorArmStore(t, `"vector-push"`)
	hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "s1", "cwd": t.TempDir(), "prompt": "rename this method so the predicate reads as a question with has or can"})
	event := shadowEvent(t, read(), "pack_shadow", packShadowVectorPush)
	candidates := event["vector_candidates"].([]any)
	if len(candidates) != 2 || record(candidates[0])["ref"] != ruleRef(t, s, predicateRule) || record(candidates[0])["pack"] != false {
		t.Fatalf("candidates %v", candidates)
	}
	if !slices.Contains(refsOf(event["shadow_personal_refs"]), ruleRef(t, s, predicateRule)) || slices.Contains(refsOf(event["shadow_personal_refs"]), ruleRef(t, s, backupRule)) {
		t.Fatalf("vector push sent %v", event["shadow_personal_refs"])
	}
}

func TestVectorKNNShadowReadsTheTypeOfTheNearestLabelledPrompts(t *testing.T) {
	s, read := vectorArmStore(t, `"vector-knn"`)
	cwd := t.TempDir()
	repo, _ := RepositoryKey(cwd)
	key := intentProjectKey(repo)
	var labels []promptLabel
	for i := range 15 {
		s.logIntentPrompt(repo, "", "seed", fmt.Sprintf("review this pull request for bugs and risky changes %d", i), "", "", nil, nil)
		s.logIntentPrompt(repo, "", "seed", fmt.Sprintf("restart the sync workers on the production server %d", i), "", "", nil, nil)
	}
	for _, p := range readJSONLines[loggedPrompt](s.intentProjectPath(key, "prompts.jsonl")) {
		intent := "operate"
		if p.Prompt[:6] == "review" {
			intent = "review"
		}
		labels = append(labels, promptLabel{ID: p.ID, Intent: intent})
	}
	if err := writeJSONLines(s.intentProjectPath(key, "labels.jsonl"), labels); err != nil {
		t.Fatal(err)
	}
	hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "s1", "cwd": cwd, "prompt": "please review the diff on this branch for bugs"})
	event := shadowEvent(t, read(), "pack_shadow", packShadowVectorKNN)
	if event["request_type"] != "review" || event["request_type_source"] != "vector" || event["knn_examples"] != float64(30) {
		t.Fatalf("knn event %v", event)
	}
	if _, err := os.Stat(s.intentProjectPath(key, "neighbours.bin")); err != nil {
		t.Fatalf("neighbour vectors not stored: %v", err)
	}
}

func TestVectorEditShadowRanksRulesForTheEditedCode(t *testing.T) {
	s, read := vectorArmStore(t, `"vector-edit"`)
	cwd := t.TempDir()
	name := filepath.Join(cwd, "invoice.go")
	hookResponse(t, s, "PreToolUse", map[string]any{"session_id": "s1", "cwd": cwd, "tool_name": "Write",
		"tool_input": map[string]any{"file_path": name, "content": "func (i Invoice) Paid() bool { return i.paidAt != nil } // predicate named without has or can"}})
	event := shadowEvent(t, read(), "edit_shadow", packShadowVectorEdit)
	candidates := event["vector_candidates"].([]any)
	if len(candidates) == 0 || record(candidates[0])["ref"] != ruleRef(t, s, predicateRule) || event["limit"] != float64(editRuleLimit) {
		t.Fatalf("vector edit event %v", event)
	}
}

func TestVectorPullRanksTopicsAndTagsTheReadsThatFollow(t *testing.T) {
	s, read := vectorArmStore(t, `"vector-pull"`)
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", packPromptPull)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "ops", map[string]string{
		"backups": "---\nsurface: devops\ntier: prompt\n---\n- [keep-backups] Keep fourteen days of database backups and test a restore every month.\n",
		"naming":  "---\nsurface: naming\ntier: prompt\n---\n- [predicates] Name boolean predicates with has or can.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "pull-session", "cwd": t.TempDir(), "prompt": "the nightly database backup did not run, check the restore"})
	if event := shadowEvent(t, read(), "pack_shadow", packShadowVectorPull); event["ranked_topics"] != float64(2) {
		t.Fatalf("pull event %v", event)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "pull-session")
	if _, err := s.showPack("shared-ops", "backups"); err != nil {
		t.Fatal(err)
	}
	for _, e := range eventsOf(read(), "delivery") {
		if e["trigger"] == "pack_show" {
			if e["vector_rank"] != float64(1) || e["vector_ranked_topics"] != float64(2) {
				t.Fatalf("pack read %v", e)
			}
			return
		}
	}
	t.Fatal("no pack read event")
}

func TestRuleVectorsShareOneCacheAcrossSubsets(t *testing.T) {
	s, _ := vectorArmStore(t, "")
	current, _ := s.loadCurrent()
	rules := current.Rules.rules
	s.ruleVectors(rules[:1])
	s.ruleVectors(rules[1:])
	settled, _ := os.ReadFile(s.dataPath("vectors", "rules.bin"))
	s.ruleVectors(rules[:1])
	s.ruleVectors(rules)
	if again, _ := os.ReadFile(s.dataPath("vectors", "rules.bin")); string(again) != string(settled) {
		t.Fatal("asking for a subset already cached rewrote the cache")
	}
	entries, err := decodeVectorFile(settled)
	if err != nil || len(entries) != len(rules) {
		t.Fatalf("cache holds %d entries, want %d (%v)", len(entries), len(rules), err)
	}
}
