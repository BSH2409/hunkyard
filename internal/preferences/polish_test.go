package preferences

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	polishMilo  = "milo-a1b2c3d4e5f6"
	polishOrion = "orion-a1b2c3d4e5f6"
)

func TestPolishSkillIsTheOneThatShips(t *testing.T) {
	shipped, err := os.ReadFile(filepath.Join("..", "..", "integrations", "preferences-polish", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(shipped) != polishSkill {
		t.Fatal("assets/polish-skill.md differs from integrations/preferences-polish/SKILL.md; run go generate ./...")
	}
}

func TestPolishMethod(t *testing.T) {
	if count := strings.Count(polishSkill, polishAgentHeading); count != 1 {
		t.Fatalf("the skill has %d %q headings, want 1: the method ends there", count, strings.TrimSpace(polishAgentHeading))
	}
	method := polishMethod()
	if !strings.HasPrefix(method, "# Polish preference rules\n") {
		t.Errorf("method starts %q", method[:min(len(method), 60)])
	}
	for _, part := range []string{"## What to review", "### Merge", "### Reword", "### Nothing", "## Each proposal"} {
		if !strings.Contains(method, part) {
			t.Errorf("method lacks %q", part)
		}
	}
	for _, part := range []string{"name: hunkyard-preferences-polish", "In an agent session", "list --json", "! hunkyard preferences"} {
		if strings.Contains(method, part) {
			t.Errorf("method has %q, which is for an agent session", part)
		}
	}
}

// polishRule is a live personal rule; an empty repoKey makes it global.
func polishRule(id, repoKey string, surfaces ...string) InventoryRule {
	r := InventoryRule{ID: id, Directive: "Directive of " + id + ".", Status: "active", ScopeKind: "global", RepoKey: repoKey, Surfaces: surfaces, IsEditable: true}
	if repoKey != "" {
		r.ScopeKind = "repository"
	}
	return r
}

// numberedRules is count rules named prefix1, prefix2, … in one scope.
func numberedRules(prefix, repoKey string, count int) []InventoryRule {
	rules := []InventoryRule{}
	for i := 1; i <= count; i++ {
		rules = append(rules, polishRule(prefix+strconv.Itoa(i), repoKey, "api"))
	}
	return rules
}

func batchIDs(batches []PolishBatch) [][]string {
	ids := [][]string{}
	for _, batch := range batches {
		call := []string{}
		for _, r := range batch.Rules {
			call = append(call, r.ID)
		}
		ids = append(ids, call)
	}
	return ids
}

func setPolishBatchRules(t *testing.T, limit int) {
	t.Helper()
	previous := polishBatchRules
	polishBatchRules = limit
	t.Cleanup(func() { polishBatchRules = previous })
}

func TestPolishBatches(t *testing.T) {
	imported := polishRule("imported", "", "api")
	imported.IsEditable = false
	retired := polishRule("retired", "", "api")
	retired.Status = "superseded"
	naming := polishRule("naming", "", "naming")
	naming.Directive = "Zebra names last."
	apiLate, apiEarly := polishRule("api-late", "", "api"), polishRule("api-early", "", "api")
	apiLate.Directive, apiEarly.Directive = "Version every endpoint.", "authenticate every endpoint."
	mixed := slices.Concat(numberedRules("o", polishOrion, 1), numberedRules("g", "", 3), numberedRules("m", polishMilo, 2))
	tests := []struct {
		name  string
		rules []InventoryRule
		scope PolishScope
		limit int
		want  [][]string
	}{
		{name: "no rules", want: [][]string{}},
		{name: "every scope in one call, global first", rules: mixed, limit: 80, want: [][]string{{"g1", "g2", "g3", "m1", "m2", "o1"}}},
		{name: "global only", rules: mixed, scope: PolishScope{ScopeKind: "global"}, limit: 80, want: [][]string{{"g1", "g2", "g3"}}},
		{name: "one repository", rules: mixed, scope: PolishScope{"repository", polishMilo}, limit: 80, want: [][]string{{"m1", "m2"}}},
		{name: "a repository without rules", rules: mixed, scope: PolishScope{"repository", "falcon-a1b2c3d4e5f6"}, limit: 80, want: [][]string{}},
		{name: "imported and retired rules are left out", rules: []InventoryRule{imported, retired, polishRule("mine", "", "api")}, limit: 80, want: [][]string{{"mine"}}},
		{name: "a call takes whole scopes while they fit", rules: mixed, limit: 4, want: [][]string{{"g1", "g2", "g3"}, {"m1", "m2", "o1"}}},
		{name: "a call is full at the limit", rules: mixed, limit: 5, want: [][]string{{"g1", "g2", "g3", "m1", "m2"}, {"o1"}}},
		{name: "a scope over the limit is split evenly", rules: numberedRules("g", "", 9), limit: 4, want: [][]string{{"g1", "g2", "g3"}, {"g4", "g5", "g6"}, {"g7", "g8", "g9"}}},
		{name: "a split scope's last call takes the next scope", rules: slices.Concat(numberedRules("g", "", 5), numberedRules("m", polishMilo, 1)), limit: 4, want: [][]string{{"g1", "g2", "g3"}, {"g4", "g5", "m1"}}},
		{name: "a scope is ordered by surface, then wording", rules: []InventoryRule{naming, apiLate, apiEarly}, limit: 80, want: [][]string{{"api-early", "api-late", "naming"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setPolishBatchRules(t, max(tc.limit, 1))
			got := batchIDs(PolishBatches(Inventory{Rules: tc.rules}, tc.scope))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("calls = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPolishBatchScopes(t *testing.T) {
	batch := PolishBatch{slices.Concat(numberedRules("g", "", 2), numberedRules("m", polishMilo, 2))}
	if got, want := batch.Scopes(), []PolishScope{{ScopeKind: "global"}, {"repository", polishMilo}}; !slices.Equal(got, want) {
		t.Fatalf("scopes = %v, want %v", got, want)
	}
}

func TestPolishPrompt(t *testing.T) {
	pinned := polishRule("g1", "", "naming", "ruby")
	pinned.Status, pinned.IsPinned, pinned.Observations, pinned.Sessions, pinned.Explicit = "core", true, 4, 3, 1
	pinned.Examples = []string{strings.Repeat("x", polishExampleRunes) + "TAIL", "a second example"}
	pinned.Example = &RuleExample{Prefer: "has_x?", Avoid: "x?"}
	bare := polishRule("m1", polishMilo)
	prompt := polishPrompt(PolishBatch{[]InventoryRule{pinned, bare}})
	for _, part := range []string{
		polishMethod(),
		polishAnswer,
		"## The rules\n\nEvery ID below is one you may use.\n\n### Scope: global\n",
		"### Scope: global\n\nID: g1\nDirective: Directive of g1.\nSurfaces: naming, ruby\nStatus: core, pinned\nEvidence: 4 observations in 3 sessions, 1 explicit\nExample prefer: has_x?\nExample avoid: x?\nThe developer said: " + strings.Repeat("x", polishExampleRunes) + "\n",
		"### Scope: repository " + polishMilo + "\n\nID: m1\nDirective: Directive of m1.\nSurfaces: none\nStatus: active\nEvidence: 0 observations in 0 sessions, 0 explicit\nExample: none\n",
	} {
		if !strings.Contains(prompt, part) {
			t.Errorf("prompt lacks %q", part)
		}
	}
	for _, part := range []string{"TAIL", "a second example", "In an agent session"} {
		if strings.Contains(prompt, part) {
			t.Errorf("prompt has %q", part)
		}
	}
}

func polishText(t *testing.T, proposals ...map[string]any) string {
	t.Helper()
	encoded, err := json.Marshal(map[string]any{"proposals": proposals})
	if err != nil {
		t.Fatal(err)
	}
	return "The notes.\n" + polishMarker + " " + string(encoded)
}

func TestParsePolish(t *testing.T) {
	batch := PolishBatch{slices.Concat(numberedRules("g", "", 2), numberedRules("m", polishMilo, 3), numberedRules("o", polishOrion, 1))}
	merge := func(kept string, merged []string, fields ...string) map[string]any {
		proposal := map[string]any{"action": "merge", "rule_id": kept, "merged_ids": merged, "directive": "One wording for all.", "reason": "They say the same."}
		for i := 0; i+1 < len(fields); i += 2 {
			proposal[fields[i]] = fields[i+1]
		}
		return proposal
	}
	reword := func(id, directive string) map[string]any {
		return map[string]any{"action": "reword", "rule_id": id, "directive": directive, "reason": "Shorter."}
	}
	merged := func(kept string, mergedIDs []string, scopeKind string) Advice {
		return Advice{Action: "merge", RuleID: kept, MergedIDs: mergedIDs, Directive: "One wording for all.", ScopeKind: scopeKind, Reason: "They say the same."}
	}
	reworded := func(id, directive string) Advice {
		return Advice{Action: "reword", RuleID: id, Directive: directive, Reason: "Shorter."}
	}
	withReason := reword("g1", "Say it briefly.")
	withReason["reason"], withReason["surfaces"], withReason["suggestion_key"], withReason["scope_kind"] = "  Two\nlines.  "+strings.Repeat("x", 400), []string{"api"}, "duplicate:1", "global"
	longReason := reworded("g1", "Say it briefly.")
	longReason.Reason = "Two lines. " + strings.Repeat("x", 289)
	tests := []struct {
		name        string
		proposals   []map[string]any
		want        []Advice
		wantDropped int
	}{
		{name: "nothing to change", proposals: []map[string]any{}},
		{name: "merge in one scope", proposals: []map[string]any{merge("m1", []string{"m2", "m3"})}, want: []Advice{merged("m1", []string{"m2", "m3"}, "")}},
		{name: "merge naming the rules' own scope", proposals: []map[string]any{merge("m1", []string{"m2"}, "scope_kind", "repository", "repo_key", polishMilo)}, want: []Advice{merged("m1", []string{"m2"}, "")}},
		{name: "merge naming the scope without its key", proposals: []map[string]any{merge("m1", []string{"m2"}, "scope_kind", "repository")}, want: []Advice{merged("m1", []string{"m2"}, "")}},
		{name: "merge of global rules that says global", proposals: []map[string]any{merge("g1", []string{"g2"}, "scope_kind", "global")}, want: []Advice{merged("g1", []string{"g2"}, "")}},
		{name: "merge keeping the kept rule's wording", proposals: []map[string]any{merge("m1", []string{"m2"}, "directive", "")}, want: []Advice{{Action: "merge", RuleID: "m1", MergedIDs: []string{"m2"}, Reason: "They say the same."}}},
		{name: "merge across scopes that says global", proposals: []map[string]any{merge("m1", []string{"o1"}, "scope_kind", "global", "repo_key", polishMilo)}, want: []Advice{merged("m1", []string{"o1"}, "global")}},
		{name: "merge of one repository's rules into a global rule", proposals: []map[string]any{merge("m1", []string{"m2"}, "scope_kind", "global")}, want: []Advice{merged("m1", []string{"m2"}, "global")}},
		{name: "merge across scopes without saying global", proposals: []map[string]any{merge("m1", []string{"o1"})}, wantDropped: 1},
		{name: "merge across scopes into one repository", proposals: []map[string]any{merge("m1", []string{"o1"}, "scope_kind", "repository", "repo_key", polishMilo)}, wantDropped: 1},
		{name: "merge into another repository", proposals: []map[string]any{merge("m1", []string{"m2"}, "scope_kind", "repository", "repo_key", polishOrion)}, wantDropped: 1},
		{name: "merge into an unknown scope kind", proposals: []map[string]any{merge("m1", []string{"m2"}, "scope_kind", "team")}, wantDropped: 1},
		{name: "merge keeping an unknown rule", proposals: []map[string]any{merge("nope", []string{"m2"})}, wantDropped: 1},
		{name: "merge of an unknown rule", proposals: []map[string]any{merge("m1", []string{"nope"})}, wantDropped: 1},
		{name: "merge of the kept rule into itself", proposals: []map[string]any{merge("m1", []string{"m1"})}, wantDropped: 1},
		{name: "merge naming a rule twice", proposals: []map[string]any{merge("m1", []string{"m2", "m2"})}, wantDropped: 1},
		{name: "merge of nothing", proposals: []map[string]any{merge("m1", []string{})}, wantDropped: 1},
		{name: "merge with wording too long", proposals: []map[string]any{merge("m1", []string{"m2"}, "directive", strings.Repeat("x", 241))}, wantDropped: 1},
		{name: "reword", proposals: []map[string]any{reword("g1", "  Say it\n briefly. ")}, want: []Advice{reworded("g1", "Say it briefly.")}},
		{name: "reword at the length limit", proposals: []map[string]any{reword("g1", strings.Repeat("é", 240))}, want: []Advice{reworded("g1", strings.Repeat("é", 240))}},
		{name: "reword past the length limit", proposals: []map[string]any{reword("g1", strings.Repeat("é", 241))}, wantDropped: 1},
		{name: "reword to nothing", proposals: []map[string]any{reword("g1", " ")}, wantDropped: 1},
		{name: "reword to the same wording", proposals: []map[string]any{reword("g1", " Directive of  g1. ")}, wantDropped: 1},
		{name: "reword with a private detail", proposals: []map[string]any{reword("g1", "Ask bob@example.com before deploying.")}, wantDropped: 1},
		{name: "reword of an unknown rule", proposals: []map[string]any{reword("nope", "Say it briefly.")}, wantDropped: 1},
		{name: "reword that names rules to merge", proposals: []map[string]any{{"action": "reword", "rule_id": "m1", "merged_ids": []string{"m2"}, "directive": "Say it briefly."}}, wantDropped: 1},
		{name: "an action polish does not have", proposals: []map[string]any{{"action": "retire", "rule_id": "g1"}}, wantDropped: 1},
		{name: "a rule in two proposals keeps the first", proposals: []map[string]any{merge("m1", []string{"m2"}), reword("m2", "Say it briefly."), merge("m3", []string{"m1"}), reword("m3", "Say it briefly.")}, want: []Advice{merged("m1", []string{"m2"}, ""), reworded("m3", "Say it briefly.")}, wantDropped: 2},
		{name: "a dropped proposal does not hold its rules", proposals: []map[string]any{merge("m1", []string{"o1"}), reword("m1", "Say it briefly.")}, want: []Advice{reworded("m1", "Say it briefly.")}, wantDropped: 1},
		{name: "fields polish does not use are dropped", proposals: []map[string]any{withReason}, want: []Advice{longReason}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, dropped, err := parsePolish(polishText(t, tc.proposals...), batch)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) || dropped != tc.wantDropped {
				t.Fatalf("proposals = %+v, dropped %d; want %+v, dropped %d", got, dropped, tc.want, tc.wantDropped)
			}
		})
	}
}

func TestParsePolishFindsTheAnswer(t *testing.T) {
	batch := PolishBatch{numberedRules("g", "", 2)}
	const proposals = `{"proposals":[{"action":"reword","rule_id":"g1","directive":"Say it briefly."}]}`
	tests := []struct {
		name, text string
		want       int
		wantErr    bool
	}{
		{name: "after the marker", text: "Notes.\nPROPOSALS: " + proposals, want: 1},
		{name: "after the last marker", text: `PROPOSALS: {"proposals":[]}` + "\nAgain.\nPROPOSALS: " + proposals, want: 1},
		{name: "in a code fence after the marker", text: "PROPOSALS:\n```json\n" + proposals + "\n```", want: 1},
		{name: "without the marker, as the last object", text: "Notes.\n" + proposals, want: 1},
		{name: "an empty list", text: `PROPOSALS: {"proposals": []}`},
		{name: "no answer", text: "I would merge the first two rules.", wantErr: true},
		{name: "an object without proposals", text: `PROPOSALS: {"action":"reword"}`, wantErr: true},
		{name: "a broken object", text: `PROPOSALS: {"proposals":[`, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, dropped, err := parsePolish(tc.text, batch)
			if tc.wantErr {
				if !errors.Is(err, errNoDecision) {
					t.Fatalf("err = %v, want errNoDecision", err)
				}
				return
			}
			if err != nil || len(got) != tc.want || dropped != 0 {
				t.Fatalf("proposals = %+v, dropped %d, err %v; want %d", got, dropped, err, tc.want)
			}
		})
	}
}

// polishStore holds two milo rules about test files, a wordy milo rule, an
// orion rule and a global one, with an imported and a retired rule that a
// polish leaves out. It returns the fixtures' placeholders for the IDs.
func polishStore(t *testing.T) (*Store, *strings.Replacer, map[string]string) {
	t.Helper()
	s := testStore(t)
	rules := map[string]rule{
		"@tests@":   observedRule(t, "Keep test files out of commits.", polishMilo, "obs_tests", "devops"),
		"@local@":   observedRule(t, "Never commit test files; leave them local.", polishMilo, "obs_local", "devops"),
		"@subject@": observedRule(t, "When you are writing a commit message, please always remember to keep the subject line under 72 characters.", polishMilo, "obs_subject", "communication"),
		"@returns@": observedRule(t, "Prefer early returns.", polishOrion, "obs_returns", "ruby"),
		"@names@":   candidateRule("Name boolean helpers with a question prefix.", "global", "", "naming"),
		"@team@":    teamRule(t, "Return early from handlers.", "api"),
		"@retired@": candidateRule("Prefer short functions.", "global", "", "ruby"),
	}
	rules["@retired@"]["retired_at"] = "2026-08-19T12:00:00Z"
	seeded, pairs, ids := []rule{}, []string{}, map[string]string{}
	for _, placeholder := range slices.Sorted(maps.Keys(rules)) {
		seeded = append(seeded, rules[placeholder])
		ids[placeholder] = textField(rules[placeholder]["id"])
		pairs = append(pairs, placeholder, ids[placeholder])
	}
	seedRules(t, s, seeded...)
	return s, strings.NewReplacer(pairs...), ids
}

func TestPolish(t *testing.T) {
	cases := []struct {
		host, fixture string
		notes         []string
	}{
		{"claude", "polish-claude.jsonl", []string{"Two rules keep test files out of commits; one wording holds both.\n", "The commit subject rule is one instruction inside a long request.\nThe early returns rule is already clear.\n\n"}},
		{"codex", "polish-codex.jsonl", []string{"Reading the rules scope by scope.\n", "Two rules keep test files out of commits; one wording holds both.\nThe commit subject rule is one instruction inside a long request.\nThe early returns rule is already clear.\n\n"}},
	}
	for _, tc := range cases {
		t.Run(tc.host, func(t *testing.T) {
			s, replacer, ids := polishStore(t)
			before := inventoryOf(t, s)
			var argv, env []string
			var dir, prompt string
			fakeAdvice(t, func(_ context.Context, gotArgv, gotEnv []string, gotDir string, stdin []byte) (io.Reader, func() error, error) {
				argv, env, dir, prompt = gotArgv, gotEnv, gotDir, string(stdin)
				return strings.NewReader(replacer.Replace(readFixture(t, tc.fixture))), func() error { return nil }, nil
			})
			adviser := Adviser{Host: tc.host, Model: "m", Effort: "low"}
			kinds, received := []string{}, []string{}
			result, err := s.Polish(context.Background(), adviser, PolishScope{}, func(event AdviceEvent) {
				if kinds = append(kinds, event.Kind); event.Kind == "note" {
					received = append(received, event.Text)
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			want := PolishResult{Dropped: 1, Rules: 5, Proposals: []Advice{
				{Action: "merge", RuleID: ids["@tests@"], MergedIDs: []string{ids["@local@"]}, Directive: "Keep test files out of commits; leave them local.", Reason: "Both rules keep test files out of commits."},
				{Action: "reword", RuleID: ids["@subject@"], Directive: "Keep commit subject lines under 72 characters.", Reason: "The instruction was buried in a request."},
			}}
			if !reflect.DeepEqual(result, want) {
				t.Fatalf("result = %+v\nwant %+v", result, want)
			}
			if !slices.Equal(received, tc.notes) || kinds[0] != "batch" || slices.Index(kinds[1:], "batch") >= 0 {
				t.Errorf("notes = %q, kinds = %q", received, kinds)
			}
			if !slices.Equal(argv, adviceArgv(adviser)) || dir != s.config.Root || !slices.Contains(env, "LEARN_PREFERENCES_MAINTENANCE=1") {
				t.Errorf("argv %q dir %q env has marker %v", argv, dir, slices.Contains(env, "LEARN_PREFERENCES_MAINTENANCE=1"))
			}
			for placeholder, id := range ids {
				if sent, live := strings.Contains(prompt, "ID: "+id+"\n"), placeholder != "@team@" && placeholder != "@retired@"; sent != live {
					t.Errorf("prompt has rule %s: %v, want %v", placeholder, sent, live)
				}
			}
			after := inventoryOf(t, s)
			if after.GenerationID != before.GenerationID || !reflect.DeepEqual(after.Rules, before.Rules) {
				t.Errorf("generation %s became %s", before.GenerationID, after.GenerationID)
			}
			if events, err := s.readActivity(); err != nil || len(events) != 0 {
				t.Errorf("activity = %+v %v", events, err)
			}
		})
	}
}

// answering is a runner that gives each call the next of answers as a
// claude stream, and records each call's prompt.
func answering(t *testing.T, prompts *[]string, answers ...string) adviceRunner {
	t.Helper()
	return func(_ context.Context, _, _ []string, _ string, stdin []byte) (io.Reader, func() error, error) {
		call := len(*prompts)
		*prompts = append(*prompts, string(stdin))
		if call >= len(answers) {
			return strings.NewReader(claudeStream(t, map[string]any{"type": "result", "is_error": true, "result": "API Error: overloaded"})), func() error { return errors.New("exit status 1") }, nil
		}
		return strings.NewReader(claudeStream(t, nil, answers[call])), func() error { return nil }, nil
	}
}

func TestPolishCallsBatchByBatch(t *testing.T) {
	s, _, ids := polishStore(t)
	setPolishBatchRules(t, 3)
	rewordOf := func(placeholder string) string {
		return fmt.Sprintf(`PROPOSALS: {"proposals":[{"action":"reword","rule_id":%q,"directive":"Say it briefly."}]}`, ids[placeholder])
	}
	tests := []struct {
		name      string
		scope     PolishScope
		answers   []string
		wantRules []string // the proposals' rules
		wantCalls [][]string
		wantKinds []string
		wantErr   string
		wantCode  string
		wantCount int // rules reviewed
	}{
		{
			name: "every scope", answers: []string{"Global.\n" + rewordOf("@names@"), "Milo.\n" + rewordOf("@tests@"), "Orion.\n" + rewordOf("@returns@")},
			wantRules: []string{"@names@", "@tests@", "@returns@"},
			// Global alone, then milo's three rules, then orion: milo fills a call.
			wantCalls: [][]string{{"@names@"}, {"@local@", "@subject@", "@tests@"}, {"@returns@"}},
			wantKinds: []string{"batch", "note", "batch", "note", "batch", "note"}, wantCount: 5,
		},
		{
			name: "one scope", scope: PolishScope{"repository", polishMilo}, answers: []string{rewordOf("@subject@")},
			wantRules: []string{"@subject@"}, wantCalls: [][]string{{"@local@", "@subject@", "@tests@"}}, wantKinds: []string{"batch"}, wantCount: 3,
		},
		{
			name: "a rule of another call is not this call's to change", answers: []string{rewordOf("@tests@"), `PROPOSALS: {"proposals":[]}`, `PROPOSALS: {"proposals":[]}`},
			wantRules: []string{}, wantCalls: [][]string{{"@names@"}, {"@local@", "@subject@", "@tests@"}, {"@returns@"}}, wantKinds: []string{"batch", "batch", "batch"}, wantCount: 5,
		},
		{
			name: "a failed call keeps the finished calls' proposals", answers: []string{rewordOf("@names@")},
			wantRules: []string{"@names@"}, wantCalls: [][]string{{"@names@"}, {"@local@", "@subject@", "@tests@"}}, wantKinds: []string{"batch", "batch"},
			wantErr: "claude failed: API Error: overloaded", wantCode: "adviser_failed", wantCount: 1,
		},
		{
			name: "a call without proposals stops the run", answers: []string{rewordOf("@names@"), "I would change nothing."},
			wantRules: []string{"@names@"}, wantCalls: [][]string{{"@names@"}, {"@local@", "@subject@", "@tests@"}}, wantKinds: []string{"batch", "batch", "note"},
			wantErr: "claude gave no proposals", wantCode: "no_decision", wantCount: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prompts := []string{}
			fakeAdvice(t, answering(t, &prompts, tc.answers...))
			kinds := []string{}
			result, err := s.Polish(context.Background(), Adviser{"claude", "m", "low"}, tc.scope, func(event AdviceEvent) { kinds = append(kinds, event.Kind) })
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || err.Error() != tc.wantErr || curationCode(err) != tc.wantCode) {
				t.Fatalf("err = %v (%s), want %q (%s)", err, curationCode(err), tc.wantErr, tc.wantCode)
			}
			proposed := []string{}
			for _, proposal := range result.Proposals {
				proposed = append(proposed, proposal.RuleID)
			}
			wantProposed := []string{}
			for _, placeholder := range tc.wantRules {
				wantProposed = append(wantProposed, ids[placeholder])
			}
			if !slices.Equal(proposed, wantProposed) || result.Rules != tc.wantCount {
				t.Errorf("proposals for %v, %d rules reviewed; want %v, %d", proposed, result.Rules, wantProposed, tc.wantCount)
			}
			if len(prompts) != len(tc.wantCalls) {
				t.Fatalf("%d calls, want %d", len(prompts), len(tc.wantCalls))
			}
			for call, placeholders := range tc.wantCalls {
				for placeholder, id := range ids {
					if sent := strings.Contains(prompts[call], "ID: "+id+"\n"); sent != slices.Contains(placeholders, placeholder) {
						t.Errorf("call %d has rule %s: %v", call+1, placeholder, sent)
					}
				}
			}
			if !slices.Equal(kinds, tc.wantKinds) {
				t.Errorf("events = %q, want %q", kinds, tc.wantKinds)
			}
		})
	}
}

func TestPolishStops(t *testing.T) {
	claude := Adviser{Host: "claude", Model: "m", Effort: "low"}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name     string
		adviser  Adviser
		scope    PolishScope
		ctx      context.Context
		start    adviceRunner
		timeout  time.Duration
		wantErr  string
		wantCode string
	}{
		{name: "no rules in the scope", scope: PolishScope{"repository", "falcon-a1b2c3d4e5f6"}, start: streamRunner("", nil), wantErr: "There are no rules of your own to polish here.", wantCode: "nothing_to_polish"},
		{name: "unsupported host", adviser: Adviser{Host: "gemini"}, start: streamRunner("", nil), wantErr: noAdviserSentence, wantCode: "no_adviser"},
		{name: "timeout", start: blockingRunner, timeout: 20 * time.Millisecond, wantErr: "claude took longer than 5 minutes", wantCode: "adviser_timeout"},
		{name: "cancelled before it starts", ctx: cancelled, start: blockingRunner},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := polishStore(t)
			if tc.adviser.Host == "" {
				tc.adviser = claude
			}
			if tc.ctx == nil {
				tc.ctx = context.Background()
			}
			if tc.timeout != 0 {
				previous := adviceTimeout
				adviceTimeout = tc.timeout
				t.Cleanup(func() { adviceTimeout = previous })
			}
			fakeAdvice(t, tc.start)
			result, err := s.Polish(tc.ctx, tc.adviser, tc.scope, nil)
			if len(result.Proposals) != 0 {
				t.Errorf("result = %+v", result)
			}
			if tc.wantErr == "" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("err = %v, want context.Canceled", err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr || curationCode(err) != tc.wantCode {
				t.Fatalf("err = %v (%s), want %q (%s)", err, curationCode(err), tc.wantErr, tc.wantCode)
			}
		})
	}
}

// TestPolishIsCancelledWhileTheCLIRuns cancels a run whose CLI has started
// and is streaming nothing: the run ends with the context's error.
func TestPolishIsCancelledWhileTheCLIRuns(t *testing.T) {
	s, _, _ := polishStore(t)
	started := make(chan struct{})
	fakeAdvice(t, func(ctx context.Context, argv, env []string, dir string, stdin []byte) (io.Reader, func() error, error) {
		close(started)
		return blockingRunner(ctx, argv, env, dir, stdin)
	})
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan error, 1)
	go func() {
		_, err := s.Polish(ctx, Adviser{"claude", "m", "low"}, PolishScope{}, nil)
		finished <- err
	}()
	<-started
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the run did not stop")
	}
}
