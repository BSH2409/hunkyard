package preferences

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

func TestRuleRankStartsFromAuthorOrderAndFollowsEvidence(t *testing.T) {
	file := packFile{Name: "reference/ruby.md", Rules: []string{"first", "second", "third", "fourth"}}
	at := func(position int) packPlacement { return packPlacement{file: file, position: position} }
	scores := ruleScores{}
	if first, last := scores.rank("first", "ruby", at(0), packNow), scores.rank("fourth", "ruby", at(3), packNow); first <= last {
		t.Fatalf("with no evidence the first rule ranks %.3f and the last %.3f", first, last)
	}
	for range 6 {
		scores.record("ruby", map[string]string{"fourth": outcomeNeeded, "first": outcomeNotApplicable}, packNow)
	}
	first, last := scores.rank("first", "ruby", at(0), packNow), scores.rank("fourth", "ruby", at(3), packNow)
	if last <= first {
		t.Fatalf("after evidence the needed rule ranks %.3f and the inapplicable one %.3f", last, first)
	}
	if elsewhere := scores.rank("fourth", "go", at(3), packNow); elsewhere >= last {
		t.Fatalf("ruby evidence moved the go rank: %.3f", elsewhere)
	}
	scores.record(anyBucket, map[string]string{"second": outcomeIgnored}, packNow)
	if scores.rank("second", "go", at(1), packNow) <= (ruleScores{}).rank("second", "go", at(1), packNow) {
		t.Fatal("untied evidence did not count for every bucket")
	}
	muchLater := packNow.Add(10 * scoreHalfLife)
	if faded, fresh := scores.rank("first", "ruby", at(0), muchLater), (ruleScores{}).rank("first", "ruby", at(0), muchLater); faded < fresh-0.02 {
		t.Fatalf("old evidence still weighs: %.3f against %.3f", faded, fresh)
	}
	if scores["second"][anyBucket].Ignored != 1 {
		t.Fatalf("ignored count = %+v", scores["second"])
	}
}

func TestGradedOutcomes(t *testing.T) {
	sample := gradingSample{Fresh: []string{"a", "b", "c", "d"}, Held: []string{"e", "f"}}
	got := gradedOutcomes(sample, map[string]string{"a": "applies_broken", "b": "applies_followed", "c": "not_applicable", "d": "nonsense", "e": "applies_broken", "f": "applies_followed", "x": "applies_broken"})
	want := map[string]string{"a": outcomeNeeded, "b": outcomeUnprompted, "c": outcomeNotApplicable, "e": outcomeIgnored, "f": outcomeFollowed}
	if len(got) != len(want) {
		t.Fatalf("outcomes = %v, want %v", got, want)
	}
	for id, outcome := range want {
		if got[id] != outcome {
			t.Errorf("outcome of %s = %q, want %q", id, got[id], outcome)
		}
	}
}

func TestEditsAreSampledGradedAndReorderTheNextEdit(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "tidy", map[string]string{
		"go": "---\nsurface: formatting\ntier: edit\nlanguages: go\n---\n" +
			"- [r01] Go layout rule one.\n- [r02] Go layout rule two.\n- [r03] Go layout rule three.\n- [r04] Go layout rule four.\n- [r05] Go layout rule five.\n" +
			"- [r06] Go layout rule six.\n- [r07] Go layout rule seven.\n- [r08] Go layout rule eight.\n- [r09] Go layout rule nine.\n- [r10] Go layout rule ten.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	first := textField(record(editContext(t, s, "Edit", map[string]any{"file_path": "/repo/a.go", "new_string": "func (s *Server) Start() {}"})["hookSpecificOutput"])["additionalContext"])
	if !strings.Contains(first, "rule one") || strings.Contains(first, "rule ten") {
		t.Fatalf("first edit = %q", first)
	}
	queue := s.loadGradingQueue()
	if len(queue) != 1 || queue[0].Language != "go" || len(queue[0].Fresh) != editRuleLimit || !strings.Contains(queue[0].Text, "Start") {
		t.Fatalf("queue = %+v", queue)
	}
	tenth, ninth := packRuleID("shared-tidy", "r10"), packRuleID("shared-tidy", "r09")
	ask := func(_ context.Context, prompt string) (string, error) {
		if !strings.Contains(prompt, "func (s *Server) Start()") || !strings.Contains(prompt, "Go layout rule one.") {
			t.Fatalf("prompt = %q", prompt)
		}
		answers := map[string]string{}
		for _, id := range queue[0].Fresh {
			answers[id] = "not_applicable"
		}
		data, _ := json.Marshal(map[string]any{"1": answers})
		return "Looked at the text.\n" + gradingMarker + " " + string(data), nil
	}
	result, err := s.gradeQueue(context.Background(), ask, 5)
	if err != nil || result["graded"] != 1 || result["rules_graded"] != editRuleLimit || len(s.loadGradingQueue()) != 0 {
		t.Fatalf("grade = %v %v", result, err)
	}
	for range 5 {
		if err := s.recordRuleOutcomes("go", map[string]string{tenth: outcomeNeeded}); err != nil {
			t.Fatal(err)
		}
	}
	scores := s.loadRuleScores()
	placed := s.loadPackRegistry().placements()
	if scores.rank(tenth, "go", placed[tenth], s.config.Clock()) <= scores.rank(ninth, "go", placed[ninth], s.config.Clock()) {
		t.Fatal("a rule graded needed five times does not outrank its untried neighbour")
	}
}

func TestGradingKeepsEditsQueuedDuringConsultation(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{"api": {"[x] Return 404 for unknown ids."}})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	id := packRuleID("shared-backend", "x")
	old := gradingSample{Language: "go", Path: "old.go", Text: "x := 1", Fresh: []string{id}}
	if err := s.saveGradingQueue([]gradingSample{old, old}); err != nil {
		t.Fatal(err)
	}
	result, err := s.gradeQueue(context.Background(), func(ctx context.Context, _ string) (string, error) {
		s.queueGradingSample(gradingSample{Language: "go", Path: "new.go", Text: "x := 2", Fresh: []string{id}})
		overlap, err := s.gradeQueue(ctx, func(context.Context, string) (string, error) {
			t.Fatal("a second grader reached the adviser")
			return "", nil
		}, 1)
		if err != nil || overlap["reason"] != "already_grading" {
			t.Fatalf("second grader = %v, error = %v", overlap, err)
		}
		return gradingMarker + ` {"1":{"` + id + `":"applies_broken"}}`, nil
	}, 1)
	if err != nil || result["graded"] != 1 || result["waiting"] != 2 {
		t.Fatalf("grade = %v, error = %v", result, err)
	}
	if queue := s.loadGradingQueue(); len(queue) != 2 || queue[0].Path != "old.go" || queue[1].Path != "new.go" {
		t.Fatalf("grading queue = %+v", queue)
	}
}

func TestAutomaticMaintenanceGradesWithoutPendingObservations(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "backend", map[string]string{
		"go": "---\nsurface: api\ntier: edit\nlanguages: go\n---\n- [x] Return 404 for unknown ids.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	id := packRuleID("shared-backend", "x")
	s.queueGradingSample(gradingSample{Language: "go", Path: "handler.go", Text: "return 500", Fresh: []string{id}})
	prompts := []string{}
	fakeLookPath(t, "claude")
	fakeAdvice(t, answering(t, &prompts, gradingMarker+` {"1":{"`+id+`":"applies_broken"}}`))
	runner := func(context.Context, []string, []string, string, []byte) ([]byte, error) {
		t.Fatal("maintenance consulted the adviser with no pending observations")
		return nil, nil
	}
	result, err := s.runAutoJobs(context.Background(), autoJobRequest{global: config.Config{
		PreferencesMaintenance: config.PreferencesMaintenance{Host: "claude"}, PreferencesAdviser: claudeSet,
	}, runner: runner})
	grading, _ := result["grading"].(map[string]any)
	if err != nil || result["status"] != "no_work" || grading["graded"] != 1 || len(prompts) != 1 {
		t.Fatalf("maintenance = %v, error = %v, adviser calls = %d", result, err, len(prompts))
	}
	inventory, err := s.Inventory("")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range inventory.Rules {
		if item.ID == id {
			if item.Graded == nil || item.Graded.Useful != 1 {
				t.Fatalf("graded rule = %+v", item.Graded)
			}
			placement := s.loadPackRegistry().placements()[id]
			want := s.loadRuleScores().rank(id, "go", placement, s.config.Clock())
			if ranks := item.Graded.Ranks; len(ranks) != 1 || ranks[0] != (RuleRank{Language: "go", Score: want}) {
				t.Fatalf("ranking scores = %+v, want go %v", ranks, want)
			}
			return
		}
	}
	t.Fatal("graded rule is missing from the inventory")
}

func TestFailedGradingKeepsTheSample(t *testing.T) {
	s := testStore(t)
	sample := gradingSample{Language: "go", Path: "a.go", Text: "x := 1", Fresh: []string{"rule_x"}}
	queueEdit := func(sample gradingSample, turn int) {
		if sample, ok := s.prepareGradingSample(sample, turn); ok {
			s.queueGradingSample(sample)
		}
	}
	queueEdit(sample, 0)
	queueEdit(sample, 1)
	if len(s.loadGradingQueue()) != 1 {
		t.Fatalf("queue after one sampled and one skipped edit = %d", len(s.loadGradingQueue()))
	}
	queueEdit(gradingSample{Language: "go", Text: "password = \"hunter2hunter2\"", Fresh: []string{"rule_x"}}, 0)
	if queue := s.loadGradingQueue(); len(queue) != 1 {
		t.Fatalf("text with a secret was queued: %+v", queue)
	}
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{"api": {"[x] Return 404 for unknown ids."}})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	later := s.config.Clock().Add(time.Minute)
	s.config.Clock = func() time.Time { return later }
	_ = s.withScoresLock(func() error {
		return s.saveGradingQueue([]gradingSample{{Language: "go", Path: "a.go", Text: "x := 1", Fresh: []string{packRuleID("shared-backend", "x")}}})
	})
	result, err := s.gradeQueue(context.Background(), func(context.Context, string) (string, error) { return "", errors.New("model unavailable") }, 5)
	if err == nil || result["graded"] != 0 || len(s.loadGradingQueue()) != 1 {
		t.Fatalf("failed grading = %v %v, queue %d", result, err, len(s.loadGradingQueue()))
	}
}

func TestReviewVerdictsAndCorrectionsFeedScores(t *testing.T) {
	s := testStore(t)
	for kind, want := range map[string]ruleScore{activityViolated: {Useful: 1, Ignored: 1}, activityRuleDismissed: {NotUseful: 1}} {
		id := "rule_" + kind
		if err := s.recordActivity(ActivityEvent{Kind: kind, RuleID: id}); err != nil {
			t.Fatal(err)
		}
		got := s.loadRuleScores()[id][anyBucket]
		if got.Useful != want.Useful || got.NotUseful != want.NotUseful || got.Ignored != want.Ignored {
			t.Errorf("%s score = %+v, want %+v", kind, got, want)
		}
	}
	if err := s.recordActivity(ActivityEvent{Kind: activityLearned, RuleID: "rule_learned"}); err != nil {
		t.Fatal(err)
	}
	if _, scored := s.loadRuleScores()["rule_learned"]; scored {
		t.Fatal("a learned event changed a score")
	}
}

func TestEditedText(t *testing.T) {
	cases := []struct {
		input map[string]any
		want  string
	}{
		{map[string]any{"new_string": "x := 1"}, "x := 1"},
		{map[string]any{"content": "package main"}, "package main"},
		{map[string]any{"edits": []any{map[string]any{"new_string": "a"}, map[string]any{"new_string": "b"}}}, "a\nb"},
		{map[string]any{"input": "*** Begin Patch\n*** Add File: a.rb\n+class A\n+end\n-old\n context\n*** End Patch"}, "class A\nend"},
		{map[string]any{"command": "ls"}, ""},
	}
	for _, c := range cases {
		if got := editedText(c.input); got != c.want {
			t.Errorf("editedText(%v) = %q, want %q", c.input, got, c.want)
		}
	}
}

func TestRankBorrowsFromTheOtherRulesOfTheFile(t *testing.T) {
	seldom := packFile{Name: "reference/metaprogramming.md", Rules: []string{"m1", "m2", "m3", "untried"}}
	often := packFile{Name: "reference/layout.md", Rules: []string{"l1", "l2", "l3", "fresh"}}
	scores := ruleScores{}
	for range 5 {
		scores.record("ruby", map[string]string{"m1": outcomeNotApplicable, "m2": outcomeNotApplicable, "m3": outcomeNotApplicable, "l1": outcomeNeeded, "l2": outcomeNeeded, "l3": outcomeUnprompted}, packNow)
	}
	untried := scores.rank("untried", "ruby", packPlacement{file: seldom, position: 3}, packNow)
	fresh := scores.rank("fresh", "ruby", packPlacement{file: often, position: 3}, packNow)
	alone := ruleScores{}.rank("untried", "ruby", packPlacement{file: seldom, position: 3}, packNow)
	if untried >= alone || fresh <= alone {
		t.Fatalf("untried rule in a file that seldom applies ranks %.3f, in one that often applies %.3f, with no evidence %.3f", untried, fresh, alone)
	}
}

func TestGradingPromptShowsNearbyCodeForStyleRules(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "order.rb")
	if err := os.WriteFile(existing, []byte("class Order\n  def total\n  end\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := nearbyCode(filepath.Join(dir, "invoice.rb")); !strings.Contains(got, "class Order") {
		t.Fatalf("nearby code for a new file = %q", got)
	}
	if got := nearbyCode(filepath.Join(dir, "main.go")); got != "" {
		t.Fatalf("nearby code with no file of that kind = %q", got)
	}
	prompt := gradingPrompt([]gradingSample{{Path: "invoice.rb", Language: "ruby", Text: "class Invoice\nend", Nearby: "class Order\n  def total", Fresh: []string{"r"}}}, map[string]string{"r": "Indent Ruby with tabs unless the repository uses a different style."})
	if !strings.Contains(prompt, "class Order") || !strings.Contains(prompt, "you do not grade") {
		t.Fatalf("prompt = %q", prompt)
	}
}

func TestComplianceCountsFollowedAgainstIgnoredEdits(t *testing.T) {
	scores := ruleScores{}
	for _, bucket := range []string{"go", "ruby", anyBucket} {
		scores.record(bucket, map[string]string{"rule": outcomeFollowed}, packNow)
	}
	scores.record("go", map[string]string{"rule": outcomeIgnored}, packNow)
	grades := scores.grades("rule", nil, packNow)
	share, edits, ok := grades.Compliance()
	if !ok || edits != 4 || share != 0.75 {
		t.Fatalf("compliance = %.2f over %d edits (ok %v), want 0.75 over 4; grades %+v", share, edits, ok, grades)
	}
	if _, edits, ok := (RuleGrades{Followed: 1, Ignored: 1}).Compliance(); ok || edits != 2 {
		t.Fatalf("two graded edits gave a compliance (edits %d, ok %v)", edits, ok)
	}
}
