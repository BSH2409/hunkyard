package preferences

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

var autoPolishStart = time.Date(2026, 8, 20, 9, 0, 0, 0, time.UTC)

// movableClock gives s a clock the test moves by writing through the
// returned pointer.
func movableClock(s *Store, at time.Time) *time.Time {
	now := at
	s.config.Clock = func() time.Time { return now }
	return &now
}

// fakeLookPath makes installed the adviser CLIs on PATH for auto polish.
func fakeLookPath(t *testing.T, installed ...string) {
	t.Helper()
	previous := maintenanceAdviserLookPath
	maintenanceAdviserLookPath = func(name string) (string, error) {
		if slices.Contains(installed, name) {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
	t.Cleanup(func() { maintenanceAdviserLookPath = previous })
}

func setAutoPolishMaxCalls(t *testing.T, calls int) {
	t.Helper()
	previous := autoPolishMaxCalls
	autoPolishMaxCalls = calls
	t.Cleanup(func() { autoPolishMaxCalls = previous })
}

// noModelCall fails the test when a polish call starts.
func noModelCall(t *testing.T) adviceRunner {
	return func(context.Context, []string, []string, string, []byte) (io.Reader, func() error, error) {
		t.Error("a model call was made")
		return strings.NewReader(""), func() error { return errors.New("no call expected") }, nil
	}
}

var (
	autoOn    = true
	polishOn  = config.AutoPolish{Auto: &autoOn}
	claudeSet = config.PreferencesAdviser{Host: "claude"}
)

// autoPolishFixture seeds global, milo and orion rules: m3 is pinned and
// o1 and o2 are kept separate. It returns the rules' IDs by short name.
func autoPolishFixture(t *testing.T) (*Store, map[string]string) {
	t.Helper()
	s := testStore(t)
	rules := map[string]rule{
		"g1": candidateRule("Name boolean helpers with a question prefix.", "global", "", "naming"),
		"g2": candidateRule("Indent with tabs.", "global", "", "architecture"),
		"m1": observedRule(t, "Keep test files out of commits.", polishMilo, "obs_m1", "devops"),
		"m2": observedRule(t, "Never commit test files; leave them local.", polishMilo, "obs_m2", "devops"),
		"m3": observedRule(t, "When you write a commit message, keep the subject under 72 characters.", polishMilo, "obs_m3", "communication"),
		"m4": observedRule(t, "Indent shell scripts with tabs.", polishMilo, "obs_m4", "architecture"),
		"m5": observedRule(t, "please always run the linter before you commit anything", polishMilo, "obs_m5", "devops"),
		"o1": observedRule(t, "Prefer early returns.", polishOrion, "obs_o1", "ruby"),
		"o2": observedRule(t, "Return early from guard clauses.", polishOrion, "obs_o2", "ruby"),
		"o3": observedRule(t, "Name test files after the unit under test.", polishOrion, "obs_o3", "testing"),
	}
	rules["m3"]["pinned_at"] = "2026-08-19T12:00:00Z"
	ids := map[string]string{}
	seeded := []rule{}
	for _, name := range slices.Sorted(maps.Keys(rules)) {
		ids[name] = textField(rules[name]["id"])
		seeded = append(seeded, rules[name])
	}
	seedRules(t, s, seeded...)
	if _, err := s.SeparateRules([]string{ids["o1"], ids["o2"]}); err != nil {
		t.Fatal(err)
	}
	return s, ids
}

func ruleNamed(t *testing.T, s *Store, id string) InventoryRule {
	t.Helper()
	for _, r := range inventoryOf(t, s).Rules {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no rule %s", id)
	return InventoryRule{}
}

func activityKinds(t *testing.T, s *Store, kind string) []ActivityEvent {
	t.Helper()
	events, err := s.readActivity()
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(events)
	return slices.DeleteFunc(events, func(e ActivityEvent) bool { return e.Kind != kind })
}

func TestAutoPolishAppliesWhatItMayAndLeavesTheRest(t *testing.T) {
	s, ids := autoPolishFixture(t)
	movableClock(s, autoPolishStart)
	fakeLookPath(t, "claude")
	answer := polishText(t,
		map[string]any{"action": "reword", "rule_id": ids["g1"], "directive": "Start boolean helper names with is_ or has_."},
		map[string]any{"action": "reword", "rule_id": ids["m5"], "directive": "Run the linter before committing."},
		map[string]any{"action": "merge", "rule_id": ids["m1"], "merged_ids": []string{ids["m2"]}, "directive": "Keep test files out of commits; leave them local."},
		map[string]any{"action": "reword", "rule_id": ids["m3"], "directive": "Keep commit subjects under 72 characters."},
		map[string]any{"action": "merge", "rule_id": ids["o1"], "merged_ids": []string{ids["o2"]}},
		map[string]any{"action": "merge", "rule_id": ids["g2"], "merged_ids": []string{ids["m4"]}, "scope_kind": "global"},
		map[string]any{"action": "example", "rule_id": ids["o3"], "example": map[string]any{"prefer": "user_test.rb", "avoid": "test_user_stuff.rb"}},
	)
	prompts := []string{}
	fakeAdvice(t, answering(t, &prompts, answer))
	evidence := ruleNamed(t, s, ids["m5"])
	report := s.runAutoPolish(context.Background(), polishOn, claudeSet, autoPolishRequest{})
	if report["status"] != "ran" || len(prompts) != 1 {
		t.Fatalf("report %v after %d calls", report, len(prompts))
	}
	want := autoPolishCounts{Scopes: 3, Calls: 1, Reworded: 2, Merged: 1, Examples: 1, Left: 3}
	if report["counts"] != want {
		t.Fatalf("counts %+v, want %+v", report["counts"], want)
	}
	if got := ruleNamed(t, s, ids["g1"]).Directive; got != "Start boolean helper names with is_ or has_." {
		t.Errorf("g1 = %q", got)
	}
	reworded := ruleNamed(t, s, ids["m5"])
	if reworded.Directive != "Run the linter before committing." || reworded.Observations != evidence.Observations || reworded.Sessions != evidence.Sessions || reworded.Explicit != evidence.Explicit {
		t.Errorf("reword changed evidence: %+v, before %+v", reworded, evidence)
	}
	if ruleNamed(t, s, ids["m2"]).Status != "superseded" {
		t.Error("m2 was not merged into m1")
	}
	if got := ruleNamed(t, s, ids["m3"]).Directive; !strings.HasPrefix(got, "When you write") {
		t.Errorf("the pinned rule was reworded: %q", got)
	}
	for _, name := range []string{"o1", "o2", "g2", "m4"} {
		if r := ruleNamed(t, s, ids[name]); r.Status == "superseded" || r.ScopeKind == "global" && name == "m4" {
			t.Errorf("%s changed: %+v", name, r)
		}
	}
	if example := ruleNamed(t, s, ids["o3"]).Example; example == nil || example.Prefer != "user_test.rb" {
		t.Errorf("o3 example %+v", example)
	}
	polished := activityKinds(t, s, activityPolished)
	if len(polished) != 1 || polished[0].Detail != "2 reworded, 1 merged, 1 example changed, 3 left for review" {
		t.Errorf("polished events %+v", polished)
	}
	run := s.lastAutoPolish()
	if run.Outcome != "success" || run.LastPolishAt != "2026-08-20T09:00:00Z" || run.NextPolishAt != "2026-08-21T09:00:00Z" || run.ChangedSince != run.LastPolishAt || len(run.CarriedScopes) != 0 || run.Adviser != "claude · claude-opus-5-5 · high" {
		t.Errorf("run %+v", run)
	}
	if !slices.Equal(slices.Sorted(maps.Keys(run.OwnChanges)), slices.Sorted(slices.Values([]string{ids["g1"], ids["m5"], ids["m1"], ids["o3"]}))) {
		t.Errorf("own changes %v", run.OwnChanges)
	}
	// What this run changed is not a change for the next one.
	if scopes := changedPolishScopes(inventoryOf(t, s), run); len(scopes) != 0 {
		t.Errorf("the run's own changes count as changed: %v", scopes)
	}
}

func TestAutoPolishHold(t *testing.T) {
	pinned := func(id string) bool { return id == "pinned" }
	separated := [][2]string{{"a", "b"}}
	tests := []struct {
		name     string
		proposal Advice
		want     string
	}{
		{name: "a reword", proposal: Advice{Action: "reword", RuleID: "a", Directive: "Say it."}},
		{name: "an example", proposal: Advice{Action: "example", RuleID: "a", Example: &RuleExample{Prefer: "x", Avoid: "y"}}},
		{name: "a merge in one scope", proposal: Advice{Action: "merge", RuleID: "a", MergedIDs: []string{"c"}}},
		{name: "a reword of a pinned rule", proposal: Advice{Action: "reword", RuleID: "pinned", Directive: "Say it."}, want: "pinned"},
		{name: "an example on a pinned rule", proposal: Advice{Action: "example", RuleID: "pinned"}, want: "pinned"},
		{name: "a merge into a pinned rule", proposal: Advice{Action: "merge", RuleID: "pinned", MergedIDs: []string{"a"}}, want: "pinned"},
		{name: "a merge of a pinned rule", proposal: Advice{Action: "merge", RuleID: "a", MergedIDs: []string{"c", "pinned"}}, want: "pinned"},
		{name: "a merge of a separated pair", proposal: Advice{Action: "merge", RuleID: "b", MergedIDs: []string{"a"}}, want: "separated"},
		{name: "a merge holding a separated pair among more", proposal: Advice{Action: "merge", RuleID: "c", MergedIDs: []string{"a", "d", "b"}}, want: "separated"},
		{name: "a merge with one rule of a separated pair", proposal: Advice{Action: "merge", RuleID: "a", MergedIDs: []string{"c"}}},
		{name: "a merge that becomes global", proposal: Advice{Action: "merge", RuleID: "a", MergedIDs: []string{"c"}, ScopeKind: "global"}, want: "scope_change"},
		{name: "a pinned rule wins over the scope", proposal: Advice{Action: "merge", RuleID: "pinned", MergedIDs: []string{"c"}, ScopeKind: "global"}, want: "pinned"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := autoPolishHold(tc.proposal, pinned, separated); got != tc.want {
				t.Fatalf("hold = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestJoinsSeparatedPair(t *testing.T) {
	pairs := [][2]string{{"a", "b"}, {"c", "d"}}
	for _, tc := range []struct {
		ids  []string
		want bool
	}{{[]string{"a", "b"}, true}, {[]string{"d", "x", "c"}, true}, {[]string{"a", "c"}, false}, {[]string{"a"}, false}, {nil, false}} {
		if got := joinsSeparatedPair(tc.ids, pairs); got != tc.want {
			t.Errorf("joinsSeparatedPair(%v) = %v", tc.ids, got)
		}
	}
}

func TestChangedPolishScopes(t *testing.T) {
	stamped := func(r InventoryRule, at string) InventoryRule {
		r.CreatedAt, r.UpdatedAt = "2026-08-01T00:00:00Z", at
		return r
	}
	const before, mark, after = "2026-08-19T08:00:00Z", "2026-08-20T09:00:00Z", "2026-08-20T10:30:00Z"
	imported, retired := stamped(polishRule("imported", "", "api"), after), stamped(polishRule("retired", polishOrion, "api"), after)
	imported.IsEditable, retired.Status = false, "superseded"
	base := []InventoryRule{stamped(polishRule("g1", "", "api"), before), stamped(polishRule("m1", polishMilo, "api"), before), stamped(polishRule("o1", polishOrion, "api"), before)}
	with := func(extra ...InventoryRule) Inventory { return Inventory{Rules: slices.Concat(base, extra)} }
	global, milo, orion := PolishScope{ScopeKind: "global"}, PolishScope{"repository", polishMilo}, PolishScope{"repository", polishOrion}
	tests := []struct {
		name      string
		inventory Inventory
		previous  autoPolishRun
		want      []PolishScope
	}{
		{name: "before any run, every scope", inventory: with(), want: []PolishScope{global, milo, orion}},
		{name: "nothing changed", inventory: with(), previous: autoPolishRun{ChangedSince: mark}, want: []PolishScope{}},
		{name: "a new rule", inventory: with(stamped(polishRule("m2", polishMilo, "api"), after)), previous: autoPolishRun{ChangedSince: mark}, want: []PolishScope{milo}},
		{name: "a rule changed at the mark", inventory: with(stamped(polishRule("o2", polishOrion, "api"), mark)), previous: autoPolishRun{ChangedSince: mark}, want: []PolishScope{orion}},
		{name: "the last run's own change", inventory: with(stamped(polishRule("o2", polishOrion, "api"), after)), previous: autoPolishRun{ChangedSince: mark, OwnChanges: map[string]string{"o2": after}}, want: []PolishScope{}},
		{name: "a rule changed again after the last run changed it", inventory: with(stamped(polishRule("o2", polishOrion, "api"), "2026-08-20T11:00:00Z")), previous: autoPolishRun{ChangedSince: mark, OwnChanges: map[string]string{"o2": after}}, want: []PolishScope{orion}},
		{name: "a carried scope", inventory: with(), previous: autoPolishRun{ChangedSince: mark, CarriedScopes: []PolishScope{orion}}, want: []PolishScope{orion}},
		{name: "a carried scope without rules", inventory: with(), previous: autoPolishRun{ChangedSince: mark, CarriedScopes: []PolishScope{{"repository", "falcon-a1b2c3d4e5f6"}}}, want: []PolishScope{}},
		{name: "imported and retired rules do not count", inventory: with(imported, retired), previous: autoPolishRun{ChangedSince: mark}, want: []PolishScope{}},
		{name: "an unreadable stamp counts as changed", inventory: with(stamped(polishRule("g2", "", "api"), "yesterday")), previous: autoPolishRun{ChangedSince: mark}, want: []PolishScope{global}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := changedPolishScopes(tc.inventory, tc.previous); !slices.Equal(got, tc.want) {
				t.Fatalf("scopes = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAutoPolishBatches(t *testing.T) {
	mixed := slices.Concat(numberedRules("g", "", 1), numberedRules("m", polishMilo, 3), numberedRules("o", polishOrion, 1))
	tests := []struct {
		name       string
		rules      []InventoryRule
		batchRules int
		maxCalls   int
		want       [][]string
		wantDone   []PolishScope
	}{
		{name: "under the cap", rules: mixed, batchRules: 80, maxCalls: 3, want: [][]string{{"g1", "m1", "m2", "m3", "o1"}}, wantDone: []PolishScope{{ScopeKind: "global"}, {"repository", polishMilo}, {"repository", polishOrion}}},
		{name: "the cap", rules: mixed, batchRules: 3, maxCalls: 2, want: [][]string{{"g1"}, {"m1", "m2", "m3"}}, wantDone: []PolishScope{{ScopeKind: "global"}, {"repository", polishMilo}}},
		{name: "past the cap to finish the first scope", rules: numberedRules("m", polishMilo, 5), batchRules: 2, maxCalls: 1, want: [][]string{{"m1", "m2"}, {"m3", "m4"}, {"m5"}}, wantDone: []PolishScope{{"repository", polishMilo}}},
		{name: "a split scope's tail shares a call", rules: slices.Concat(numberedRules("g", "", 3), numberedRules("m", polishMilo, 1)), batchRules: 2, maxCalls: 1, want: [][]string{{"g1", "g2"}, {"g3", "m1"}}, wantDone: []PolishScope{{ScopeKind: "global"}, {"repository", polishMilo}}},
		{name: "no rules", batchRules: 80, maxCalls: 3, want: [][]string{}, wantDone: []PolishScope{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setPolishBatchRules(t, tc.batchRules)
			setAutoPolishMaxCalls(t, tc.maxCalls)
			selected := Inventory{Rules: tc.rules}
			batches := autoPolishBatches(selected)
			if got := batchIDs(batches); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("calls = %v, want %v", got, tc.want)
			}
			if done := polishedScopes(selected, batches); !slices.Equal(done, tc.wantDone) {
				t.Fatalf("done = %v, want %v", done, tc.wantDone)
			}
		})
	}
}

// TestAutoPolishCarriesScopesOverTheCap runs polish day after day with one
// call a run: each run takes the next scope and carries the rest.
func TestAutoPolishCarriesScopesOverTheCap(t *testing.T) {
	s, _, _ := polishStore(t)
	now := movableClock(s, autoPolishStart)
	fakeLookPath(t, "claude")
	setPolishBatchRules(t, 3)
	setAutoPolishMaxCalls(t, 1)
	empty := `PROPOSALS: {"proposals":[]}`
	global, milo, orion := PolishScope{ScopeKind: "global"}, PolishScope{"repository", polishMilo}, PolishScope{"repository", polishOrion}
	for day, want := range []struct {
		scopes  int
		calls   int
		carried []PolishScope
	}{
		{scopes: 3, calls: 1, carried: []PolishScope{milo, orion}},
		{scopes: 2, calls: 1, carried: []PolishScope{orion}},
		{scopes: 1, calls: 1},
		{},
	} {
		prompts := []string{}
		fakeAdvice(t, answering(t, &prompts, empty))
		report := s.runAutoPolish(context.Background(), polishOn, claudeSet, autoPolishRequest{})
		run := s.lastAutoPolish()
		counts := report["counts"].(autoPolishCounts)
		if report["status"] != "ran" || counts.Scopes != want.scopes || counts.Calls != want.calls || len(prompts) != want.calls || !slices.Equal(run.CarriedScopes, want.carried) || counts.Carried != len(want.carried) {
			t.Fatalf("day %d: report %v carried %v, want %+v", day+1, report, run.CarriedScopes, want)
		}
		if day == 0 && !strings.Contains(prompts[0], "### Scope: global") {
			t.Errorf("the first run did not start with %v", global)
		}
		*now = now.Add(25 * time.Hour)
	}
	if polished := activityKinds(t, s, activityPolished); len(polished) != 4 || polished[0].Detail != "no changed rules" || polished[1].Detail != "nothing to change" {
		t.Errorf("activity %+v", polished)
	}
}

func TestAutoPolishSchedule(t *testing.T) {
	s, _, _ := polishStore(t)
	now := movableClock(s, autoPolishStart)
	fakeLookPath(t, "claude")
	every12h := config.AutoPolish{Auto: &autoOn, Interval: "12h"}
	prompts := []string{}
	fakeAdvice(t, answering(t, &prompts, `PROPOSALS: {"proposals":[]}`))
	if report := s.runAutoPolish(context.Background(), every12h, claudeSet, autoPolishRequest{}); report["status"] != "ran" || report["next_polish_at"] != "2026-08-20T21:00:00Z" {
		t.Fatalf("first run %v", report)
	}
	fakeAdvice(t, noModelCall(t))
	*now = now.Add(11 * time.Hour)
	if report := s.runAutoPolish(context.Background(), every12h, claudeSet, autoPolishRequest{}); report["status"] != "skipped" || report["reason"] != "not_due" || report["next_polish_at"] != "2026-08-20T21:00:00Z" {
		t.Fatalf("an early run %v", report)
	}
	off := false
	if report := s.runAutoPolish(context.Background(), config.AutoPolish{Auto: &off}, claudeSet, autoPolishRequest{}); report["status"] != "skipped" || report["reason"] != "off" {
		t.Fatalf("a run while off %v", report)
	}
	*now = now.Add(time.Hour)
	if report := s.runAutoPolish(context.Background(), every12h, claudeSet, autoPolishRequest{}); report["status"] != "ran" || report["next_polish_at"] != "2026-08-21T09:00:00Z" {
		t.Fatalf("a due run %v", report)
	}
}

func TestAutoPolishFailureMovesTheSchedule(t *testing.T) {
	s, _, _ := polishStore(t)
	now := movableClock(s, autoPolishStart)
	fakeLookPath(t, "claude")
	calls := 0
	fakeAdvice(t, func(context.Context, []string, []string, string, []byte) (io.Reader, func() error, error) {
		calls++
		return strings.NewReader(""), func() error { return errors.New("exit status 1: 401 Unauthorized") }, nil
	})
	report := s.runAutoPolish(context.Background(), polishOn, claudeSet, autoPolishRequest{})
	if report["status"] != "failed" || report["error_class"] != "auth_failed" || report["next_polish_at"] != "2026-08-21T09:00:00Z" || calls != 1 {
		t.Fatalf("report %v after %d calls", report, calls)
	}
	run := s.lastAutoPolish()
	if run.Outcome != "failed" || run.ErrorClass != "auth_failed" || len(run.CarriedScopes) != 3 {
		t.Errorf("run %+v", run)
	}
	if failed := activityKinds(t, s, activityPolishFailed); len(failed) != 1 || failed[0].Detail != "auth_failed" || len(activityKinds(t, s, activityPolished)) != 0 {
		t.Errorf("activity %+v", failed)
	}
	*now = now.Add(time.Hour)
	if report := s.runAutoPolish(context.Background(), polishOn, claudeSet, autoPolishRequest{}); report["reason"] != "not_due" || calls != 1 {
		t.Fatalf("a failed run is tried again within the hour: %v", report)
	}
}

func TestAutoPolishErrorClasses(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		ctx  context.Context
		err  error
		want string
	}{
		{context.Background(), &CurationError{Code: "adviser_timeout"}, "timeout"},
		{context.Background(), &CurationError{Code: "not_logged_in"}, "auth_failed"},
		{context.Background(), &CurationError{Code: "adviser_offline"}, "offline"},
		{context.Background(), &CurationError{Code: "adviser_failed"}, "command_failed"},
		{context.Background(), &CurationError{Code: "no_decision"}, "invalid_output"},
		{context.Background(), &CurationError{Code: "no_adviser"}, "no_adviser"},
		{context.Background(), errors.New("broken pipe"), "command_failed"},
		{cancelled, context.Canceled, "cancelled"},
	} {
		if got := autoPolishErrorClass(tc.ctx, tc.err); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestAutoPolishWithoutAnAdviserIsSkipped(t *testing.T) {
	s, _, _ := polishStore(t)
	movableClock(s, autoPolishStart)
	fakeLookPath(t)
	fakeAdvice(t, noModelCall(t))
	report := s.runAutoPolish(context.Background(), polishOn, config.PreferencesAdviser{}, autoPolishRequest{})
	if report["status"] != "skipped" || report["reason"] != "no_adviser" || report["next_polish_at"] != "2026-08-21T09:00:00Z" {
		t.Fatalf("report %v", report)
	}
	run := s.lastAutoPolish()
	if run.Outcome != "skipped" || run.ErrorClass != "no_adviser" || run.ChangedSince != "" {
		t.Errorf("run %+v", run)
	}
	if failed := activityKinds(t, s, activityPolishFailed); len(failed) != 1 || failed[0].Detail != "no_adviser" {
		t.Errorf("activity %+v", failed)
	}
	// A configured host that is not installed is not swapped for another.
	fakeLookPath(t, "claude")
	if report := s.runAutoPolish(context.Background(), polishOn, config.PreferencesAdviser{Host: "codex"}, autoPolishRequest{now: true}); report["reason"] != "no_adviser" {
		t.Fatalf("report %v", report)
	}
}

func TestAutoPolishSkipsRefusedAndVanishedProposals(t *testing.T) {
	s, ids := autoPolishFixture(t)
	movableClock(s, autoPolishStart)
	fakeLookPath(t, "claude")
	answer := polishText(t,
		// The merged wording is m4's, which the engine refuses as a duplicate.
		map[string]any{"action": "merge", "rule_id": ids["m1"], "merged_ids": []string{ids["m2"]}, "directive": "Indent shell scripts with tabs."},
		// o3 is retired while the model runs.
		map[string]any{"action": "reword", "rule_id": ids["o3"], "directive": "Name each test file after its unit."},
		map[string]any{"action": "reword", "rule_id": ids["m5"], "directive": "Run the linter before committing."},
	)
	fakeAdvice(t, func(ctx context.Context, argv, env []string, dir string, stdin []byte) (io.Reader, func() error, error) {
		if err := s.YardRetire(ids["o3"]); err != nil {
			t.Fatal(err)
		}
		return strings.NewReader(claudeStream(t, nil, answer)), func() error { return nil }, nil
	})
	report := s.runAutoPolish(context.Background(), polishOn, claudeSet, autoPolishRequest{})
	if counts := report["counts"].(autoPolishCounts); report["status"] != "ran" || counts.Skipped != 2 || counts.Reworded != 1 || counts.Merged != 0 {
		t.Fatalf("report %v", report)
	}
	if ruleNamed(t, s, ids["m2"]).Status == "superseded" || ruleNamed(t, s, ids["m5"]).Directive != "Run the linter before committing." {
		t.Error("a refusal stopped the run or was applied")
	}
}

func TestMaintainAutoThenPolish(t *testing.T) {
	failing := func(ctx context.Context, argv, env []string, dir string, stdin []byte) ([]byte, error) {
		return nil, errors.New("exit status 1: boom")
	}
	tests := []struct {
		name        string
		store       func(t *testing.T) *Store
		runner      func(t *testing.T, s *Store) maintenanceRunner
		wantStatus  string
		wantPolish  string
		wantReason  string
		wantPrompts int
	}{
		{
			name: "after a successful run", store: storeWithPending,
			runner:     func(t *testing.T, s *Store) maintenanceRunner { calls := 0; return validProposalRunner(t, s, &calls) },
			wantStatus: "success", wantPolish: "ran",
		},
		{
			name:  "with no pending observations",
			store: func(t *testing.T) *Store { s, _, _ := polishStore(t); return s },
			runner: func(t *testing.T, s *Store) maintenanceRunner {
				return func(context.Context, []string, []string, string, []byte) ([]byte, error) {
					t.Error("maintenance called the model with nothing pending")
					return nil, nil
				}
			},
			wantStatus: "no_work", wantPolish: "ran", wantPrompts: 1,
		},
		{
			name: "not after a failed run", store: storeWithPending,
			runner:     func(*testing.T, *Store) maintenanceRunner { return failing },
			wantStatus: "failed", wantPolish: "skipped", wantReason: "maintenance_failed",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.store(t)
			movableClock(s, autoPolishStart)
			fakeLookPath(t, "claude")
			prompts := []string{}
			fakeAdvice(t, answering(t, &prompts, `PROPOSALS: {"proposals":[]}`))
			result, err := s.runMaintenanceAndPolish(context.Background(), config.Config{PreferencesMaintenance: config.PreferencesMaintenance{Host: "claude", Polish: polishOn}, PreferencesAdviser: claudeSet}, false, tc.runner(t, s), autoPolishRequest{})
			if err != nil {
				t.Fatal(err)
			}
			polish, _ := result["polish"].(map[string]any)
			if result["status"] != tc.wantStatus || polish["status"] != tc.wantPolish || tc.wantReason != "" && polish["reason"] != tc.wantReason || len(prompts) != tc.wantPrompts {
				t.Fatalf("result %v, %d polish calls", result, len(prompts))
			}
		})
	}
}

func TestAutoPolishSharesTheMaintenanceLock(t *testing.T) {
	s, _, _ := polishStore(t)
	movableClock(s, autoPolishStart)
	fakeLookPath(t, "claude")
	fakeAdvice(t, noModelCall(t))
	err := withFileLock(s.dataPath(".auto-maintenance.lock"), false, func() error {
		if report := s.runAutoPolish(context.Background(), polishOn, claudeSet, autoPolishRequest{now: true}); report["status"] != "skipped" || report["reason"] != "already_running" {
			t.Errorf("polish ran beside maintenance: %v", report)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if run := s.lastAutoPolish(); run.LastPolishAt != "" {
		t.Errorf("a locked-out run changed the schedule: %+v", run)
	}
	maintenance := ""
	fakeAdvice(t, func(ctx context.Context, argv, env []string, dir string, stdin []byte) (io.Reader, func() error, error) {
		result, err := s.runAutomaticMaintenance(ctx, claudeMaintenance, true, func(context.Context, []string, []string, string, []byte) ([]byte, error) {
			t.Error("maintenance ran while polish held the lock")
			return nil, nil
		})
		if err != nil {
			t.Error(err)
		}
		maintenance = textField(result["status"])
		return strings.NewReader(claudeStream(t, nil, `PROPOSALS: {"proposals":[]}`)), func() error { return nil }, nil
	})
	if report := s.runAutoPolish(context.Background(), polishOn, claudeSet, autoPolishRequest{}); report["status"] != "ran" || maintenance != "already_running" {
		t.Fatalf("report %v, maintenance %q", report, maintenance)
	}
}

func TestAutoPolishStateRoundTrips(t *testing.T) {
	s := testStore(t)
	if run := s.lastAutoPolish(); !reflect.DeepEqual(run, autoPolishRun{}) {
		t.Fatalf("an unwritten schedule is %+v", run)
	}
	want := autoPolishRun{
		NextPolishAt: "2026-08-21T09:00:00Z", LastPolishAt: "2026-08-20T09:00:00Z", ChangedSince: "2026-08-20T09:00:00Z",
		OwnChanges: map[string]string{"a": "2026-08-20T09:00:01Z"}, CarriedScopes: []PolishScope{{"repository", polishMilo}, {ScopeKind: "global"}},
		Outcome: "failed", ErrorClass: "timeout", Adviser: "claude · m · high", Counts: autoPolishCounts{Scopes: 2, Calls: 1, Reworded: 1, Left: 2, Carried: 1},
	}
	if err := s.saveAutoPolish(want); err != nil {
		t.Fatal(err)
	}
	if got := s.lastAutoPolish(); !reflect.DeepEqual(got, want) {
		t.Fatalf("read back %+v, want %+v", got, want)
	}
	data, err := regularFile(s.dataPath(autoPolishStateFile))
	if err != nil || !strings.Contains(string(data), `"next_polish_at":"2026-08-21T09:00:00Z"`) || !strings.Contains(string(data), `"carried_scopes":[{"scope_kind":"repository","repo_key":"`+polishMilo+`"},{"scope_kind":"global"}]`) {
		t.Fatalf("file %s %v", data, err)
	}
}

func TestAutoPolishDueAndNext(t *testing.T) {
	now := autoPolishStart
	on := config.PreferencesMaintenance{Host: "claude", Polish: polishOn}
	off := false
	tests := []struct {
		name     string
		setting  config.PreferencesMaintenance
		next     string
		wantDue  bool
		wantNext string
	}{
		{name: "never run", setting: on, wantDue: true, wantNext: "due now"},
		{name: "past", setting: on, next: "2026-08-20T08:00:00Z", wantDue: true, wantNext: "due now"},
		{name: "exactly now", setting: on, next: "2026-08-20T09:00:00Z", wantDue: true, wantNext: "due now"},
		{name: "in half an hour", setting: on, next: "2026-08-20T09:30:00Z", wantNext: "in 1h"},
		{name: "in a day", setting: on, next: "2026-08-21T09:00:00Z", wantNext: "in 24h"},
		{name: "in a week", setting: on, next: "2026-08-27T09:00:00Z", wantNext: "in 7d"},
		{name: "unreadable", setting: on, next: "soon", wantDue: true, wantNext: "due now"},
		{name: "maintenance off", next: "2026-08-21T09:00:00Z", wantNext: "off"},
		{name: "polish off", setting: config.PreferencesMaintenance{Host: "claude", Polish: config.AutoPolish{Auto: &off}}, wantDue: true, wantNext: "off"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			run := autoPolishRun{NextPolishAt: tc.next}
			if run.due(now) != tc.wantDue || autoPolishNext(tc.setting, run, now) != tc.wantNext {
				t.Fatalf("due %v next %q; want %v %q", run.due(now), autoPolishNext(tc.setting, run, now), tc.wantDue, tc.wantNext)
			}
		})
	}
}

func TestMaintainAutoPolishCLI(t *testing.T) {
	s, _, _ := polishStore(t)
	writeGlobalConfig(t, `{"preferences_maintenance":{"host":"claude","polish":{"auto":true}},"preferences_adviser":{"host":"claude"}}`)
	fakeLookPath(t, "claude")
	// Maintenance has nothing to do here; should it run its CLI anyway, it
	// finds none rather than a real one.
	t.Setenv("PATH", t.TempDir())
	run := func(want int, args ...string) map[string]any {
		t.Helper()
		var out bytes.Buffer
		if exit := Run(append(args, "--root", s.config.Root), strings.NewReader(""), &out, &bytes.Buffer{}); exit != want {
			t.Fatalf("%v: exit %d: %s", args, exit, out.String())
		}
		var result map[string]any
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	polishOf := func(result map[string]any) map[string]any {
		t.Helper()
		polish, ok := result["polish"].(map[string]any)
		if !ok {
			t.Fatalf("no polish object in %v", result)
		}
		return polish
	}
	calls := func(polish map[string]any) any { return record(polish["counts"])["calls"] }
	prompts := []string{}
	fakeAdvice(t, answering(t, &prompts, `PROPOSALS: {"proposals":[]}`, `PROPOSALS: {"proposals":[]}`))

	first := polishOf(run(0, "maintain", "--auto", "--json"))
	if first["status"] != "ran" || calls(first) != float64(1) || first["next_polish_at"] == nil {
		t.Fatalf("first run %v", first)
	}
	if again := polishOf(run(0, "maintain", "--auto", "--json")); again["status"] != "skipped" || again["reason"] != "not_due" || again["next_polish_at"] != first["next_polish_at"] {
		t.Fatalf("second run %v", again)
	}
	if now := polishOf(run(0, "maintain", "--auto", "--json", "--polish-now")); now["status"] != "ran" || calls(now) != float64(0) || len(prompts) != 1 {
		t.Fatalf("--polish-now with nothing changed %v", now)
	}
	if all := polishOf(run(0, "maintain", "--polish-all", "--auto", "--json")); all["status"] != "ran" || calls(all) != float64(1) || len(prompts) != 2 {
		t.Fatalf("--polish-all %v", all)
	}
	for _, args := range [][]string{{"maintain", "--due", "--polish-now"}, {"maintain", "--dry-run", "--polish-all"}} {
		if result := run(2, args...); result["status"] != "usage" {
			t.Errorf("%v: %v", args, result)
		}
	}
	writeGlobalConfig(t, `{}`)
	if off := polishOf(run(0, "maintain", "--auto", "--json", "--polish-now")); off["status"] != "skipped" || off["reason"] != "maintenance_off" {
		t.Fatalf("without maintenance %v", off)
	}
}

func TestAutoPolishInStatusDoctorAndStatusline(t *testing.T) {
	// The status line opens the store itself, on the real clock.
	s, _, _ := polishStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	movableClock(s, now)
	last, next := now.Add(-time.Hour).Format(time.RFC3339), now.Add(23*time.Hour).Format(time.RFC3339)
	maintenance := config.PreferencesMaintenance{Host: "claude", Polish: polishOn}
	check := func(t *testing.T) map[string]any {
		t.Helper()
		for _, c := range s.doctor()["checks"].([]map[string]any) {
			if c["name"] == "auto_polish" {
				return c
			}
		}
		return nil
	}
	statusline := func(t *testing.T) string {
		t.Helper()
		var out bytes.Buffer
		runStatusline([]string{"--root", s.config.Root}, strings.NewReader(""), &out)
		return out.String()
	}
	saved := func(t *testing.T, run autoPolishRun) {
		t.Helper()
		if err := s.saveAutoPolish(run); err != nil {
			t.Fatal(err)
		}
	}

	writeGlobalConfig(t, `{}`)
	if c := check(t); c != nil || strings.Contains(statusline(t), "polish") {
		t.Fatalf("auto polish shown without maintenance: %v %q", c, statusline(t))
	}

	writeGlobalConfig(t, `{"preferences_maintenance":{"host":"claude","polish":{"auto":true}}}`)
	if c := check(t); c["status"] != "ok" || c["detail"] != "every 1d, not run yet, next due now" {
		t.Errorf("not run yet: %v", c)
	}
	if line := statusline(t); !strings.HasSuffix(line, "· maint ok · polish due now\n") {
		t.Errorf("statusline %q", line)
	}

	saved(t, autoPolishRun{LastPolishAt: last, NextPolishAt: next, Outcome: "success", Counts: autoPolishCounts{Scopes: 2, Reworded: 3, Merged: 1, Left: 2}})
	if c := check(t); c["status"] != "ok" || c["detail"] != "every 1d, next in 23h; last run "+last+": 3 reworded, 1 merged, 2 left for review" {
		t.Errorf("after a run: %v", c)
	}
	if line := statusline(t); !strings.HasSuffix(line, "· polish in 23h\n") {
		t.Errorf("statusline %q", line)
	}
	status, err := s.status()
	if err != nil {
		t.Fatal(err)
	}
	if polish := status["auto_polish"].(map[string]any); polish["enabled"] != true || polish["interval"] != "1d" || polish["next"] != "in 23h" || polish["next_polish_at"] != next || polish["outcome"] != "success" {
		t.Errorf("status %v", polish)
	}
	if line := s.healthLine(mustCurrent(t, s), maintenance); line != "" {
		t.Errorf("a successful polish is in the session-start summary: %q", line)
	}

	saved(t, autoPolishRun{LastPolishAt: last, NextPolishAt: next, Outcome: "failed", ErrorClass: "auth_failed"})
	if c := check(t); c["status"] != "warn" || c["detail"] != "last auto polish failed: auth_failed at "+last+"; next in 23h" {
		t.Errorf("after a failure: %v", c)
	}
	if line := statusline(t); !strings.HasSuffix(line, "· polish failed\n") {
		t.Errorf("statusline %q", line)
	}
	if line := s.healthLine(mustCurrent(t, s), maintenance); line != "Hunkyard preferences: auto polish failed (auth_failed), next in 23h." {
		t.Errorf("health line %q", line)
	}
	if summary := s.AutoPolishSummary(maintenance); summary != "next in 23h (last run failed: auth_failed)" {
		t.Errorf("summary %q", summary)
	}

	// Off, by default or by choice: no schedule anywhere, and while there
	// is work the tip, as information rather than a warning.
	for _, body := range []string{`{"preferences_maintenance":{"host":"claude"}}`, `{"preferences_maintenance":{"host":"claude","polish":{"auto":false,"interval":"7d"}}}`} {
		writeGlobalConfig(t, body)
		if c := check(t); c["status"] != "info" || c["detail"] != autoPolishTipText {
			t.Errorf("off (%s): %v", body, c)
		}
		if line := statusline(t); strings.Contains(line, "polish") || strings.Contains(line, "Tip") {
			t.Errorf("statusline %q", line)
		}
		if status, err := s.status(); err != nil || record(status["auto_polish"])["enabled"] != false || record(status["auto_polish"])["next"] != "off" {
			t.Errorf("status %v %v", status["auto_polish"], err)
		}
	}
	saved(t, autoPolishRun{LastPolishAt: last, NextPolishAt: next, ChangedSince: now.Add(time.Hour).Format(time.RFC3339), Outcome: "success"})
	if c := check(t); c["status"] != "ok" || c["detail"] != "auto polish is off" {
		t.Errorf("off with nothing to polish: %v", c)
	}
	if summary := s.AutoPolishSummary(config.PreferencesMaintenance{Host: "claude", Polish: config.AutoPolish{Auto: &[]bool{false}[0]}}); summary != "off" {
		t.Errorf("summary %q", summary)
	}
}

func TestSessionStartStartsMaintenanceWhenPolishIsDue(t *testing.T) {
	tests := []struct {
		name, config string
		next         string
		want         bool
	}{
		{name: "due", config: `{"preferences_maintenance":{"host":"claude","polish":{"auto":true}}}`, want: true},
		{name: "not due", config: `{"preferences_maintenance":{"host":"claude","polish":{"auto":true}}}`, next: "2099-01-01T00:00:00Z"},
		{name: "off", config: `{"preferences_maintenance":{"host":"claude","polish":{"auto":false}}}`},
		{name: "maintenance off", config: `{}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			writeGlobalConfig(t, tc.config)
			if tc.next != "" {
				if err := s.saveAutoPolish(autoPolishRun{NextPolishAt: tc.next}); err != nil {
					t.Fatal(err)
				}
			}
			started := false
			previous := startDetached
			startDetached = func(argv []string, logPath string) error { started = true; return nil }
			t.Cleanup(func() { startDetached = previous })
			sessionStartResponse(t, s, t.TempDir())
			if started != tc.want {
				t.Fatalf("started = %v, want %v", started, tc.want)
			}
		})
	}
}

func TestMaintenancePromptCarriesTheRuleWritingConvention(t *testing.T) {
	prompt, err := maintenancePrompt(map[string]any{"input_digest": "d", "batch": map[string]any{}}, "")
	if err != nil {
		t.Fatal(err)
	}
	text := string(prompt)
	for _, part := range []string{
		ruleWritingConvention(),
		"**One imperative sentence, one behaviour.** Start with a verb",
		"every proposed directive follows the rule-writing convention, How a preference rule is written",
	} {
		if !strings.Contains(text, part) {
			t.Errorf("the maintenance prompt lacks %q", part[:min(len(part), 80)])
		}
	}
	if strings.Contains(text, exampleGuidance) {
		t.Error("the maintenance prompt tells the model to propose examples, which maintenance keeps as they are")
	}
	if count := strings.Count(text, "How a preference rule is written\n"); count != 1 {
		t.Errorf("the convention is in the prompt %d times", count)
	}
	if at, schema := strings.Index(text, "## How a preference rule is written"), strings.Index(text, "## Proposal JSON schema"); at < 0 || at > schema {
		t.Errorf("the convention is at %d, after the schema at %d", at, schema)
	}
}
