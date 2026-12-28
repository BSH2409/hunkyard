package preferences

import (
	"context"
	"fmt"
	"maps"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func storeRuleIDs(t *testing.T, s *Store) map[string]string {
	t.Helper()
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, r := range current.Rules.rules {
		ids[textField(r["directive"])] = textField(r["id"])
	}
	return ids
}

func judgeRunner(t *testing.T, seen *[]string) maintenanceRunner {
	return func(_ context.Context, argv, _ []string, _ string, stdin []byte) ([]byte, error) {
		text := string(stdin)
		var out strings.Builder
		if !strings.Contains(text, "\nRules:\n") {
			for i := 1; i <= strings.Count(text, "\n=== P"); i++ {
				fmt.Fprintf(&out, `{"id":"P%03d","intent":"operate"}`+"\n", i)
			}
			return []byte(out.String()), nil
		}
		*seen = append(*seen, argv[0]+"\x00"+text)
		for i, item := range strings.Split(text, "\n=== P")[1:] {
			relevant := []string{}
			for _, line := range strings.Split(item, "\n") {
				if number, rest, ok := strings.Cut(line, ". "); ok && strings.HasPrefix(number, "R") && strings.Contains(rest, "backup") {
					relevant = append(relevant, `"`+number+`"`)
				}
			}
			fmt.Fprintf(&out, `{"id":"P%03d","relevant":[%s]}`+"\n", i+1, strings.Join(relevant, ","))
		}
		return []byte(out.String()), nil
	}
}

func TestPromptLogKeepsEveryArmsPicks(t *testing.T) {
	s, _ := vectorArmStore(t, `"intent-model","vector-push"`)
	cwd := t.TempDir()
	hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "s1", "cwd": cwd, "prompt": "the nightly database backup server keeps fourteen days, check it"})
	repo, _ := RepositoryKey(cwd)
	logged := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
	if len(logged) != 1 {
		t.Fatalf("logged %d prompts", len(logged))
	}
	picks := logged[0].Picks
	for _, arm := range []string{ruleJudgeLiveArm, packShadowIntentModel, packShadowVectorPush} {
		if _, ok := picks[arm]; !ok {
			t.Fatalf("no picks for %s in %v", arm, picks)
		}
	}
	if backup := storeRuleIDs(t, s)[backupRule]; !slices.Contains(picks[packShadowVectorPush], backup) {
		t.Fatalf("vector push picks %v miss the backup rule", picks[packShadowVectorPush])
	}
}

func TestRuleJudgeScoresTheUnionOfPicksWithoutNamingArms(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude", "codex")
	s := testStore(t)
	captureRule(t, s, predicateRule, "naming")
	captureRule(t, s, backupRule, "devops")
	ids := storeRuleIDs(t, s)
	predicate, backup := ids[predicateRule], ids[backupRule]
	repo := "/work/ops"
	s.hostKind = "claude"
	promptsAt := time.Date(2026, 8, 19, 12, 1, 0, 0, time.UTC)
	s.config.Clock = func() time.Time { return promptsAt }
	s.logIntentPrompt(repo, "", "session", "check the nightly backup", "", "", nil, map[string][]string{ruleJudgeLiveArm: {predicate}, packShadowVectorPush: {backup, predicate}, packShadowIntent: nil}, nil)
	s.logIntentPrompt(repo, "", "session", "a prompt nobody picked a rule for", "", "", nil, map[string][]string{ruleJudgeLiveArm: nil}, nil)
	s.logIntentPrompt(repo, "", "session", "a prompt logged before picks were kept", "", "", nil, nil, nil)
	s.hostKind = "codex"
	s.logIntentPrompt(repo, "", "session", "a codex prompt about the backup", "", "", nil, map[string][]string{ruleJudgeLiveArm: {backup}}, nil)
	var seen []string
	global := config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}
	report := s.runIntentModelJob(context.Background(), global, true, judgeRunner(t, &seen))
	counts, _ := report["counts"].(intentModelCounts)
	if report["status"] != "success" || counts.Judged != 2 || counts.JudgeCalls != 2 {
		t.Fatalf("report = %v", report)
	}
	for _, call := range seen {
		host, text, _ := strings.Cut(call, "\x00")
		for _, leak := range []string{ruleJudgeLiveArm + ":", packShadowVectorPush, packShadowIntent, "nobody picked", "before picks"} {
			if strings.Contains(text, leak) {
				t.Fatalf("judge prompt holds %q: %s", leak, text)
			}
		}
		if other := map[string]string{"claude": "codex prompt", "codex": "nightly backup"}[host]; strings.Contains(text, other) {
			t.Fatalf("%s judge saw another family's prompt: %s", host, text)
		}
	}
	judgements := readJSONLines[ruleJudgement](s.intentProjectPath(intentProjectKey(repo), "rule_labels.jsonl"))
	want := map[string]ruleJudgement{}
	for _, prompt := range readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl")) {
		switch prompt.Prompt {
		case "check the nightly backup":
			want[prompt.ID] = ruleJudgement{ID: prompt.ID, Judged: sortedIDs(backup, predicate), Relevant: []string{backup}, Sample: &ruleSample{Rules: map[string]sampledRule{}}}
		case "a codex prompt about the backup":
			want[prompt.ID] = ruleJudgement{ID: prompt.ID, Judged: sortedIDs(backup, predicate), Relevant: []string{backup}, Sample: &ruleSample{PersonalPool: 1, Rules: map[string]sampledRule{predicate: {Chance: 1}}}}
		}
	}
	if len(judgements) != len(want) {
		t.Fatalf("judgements %+v, want %+v", judgements, want)
	}
	for _, got := range judgements {
		if w := want[got.ID]; !slices.Equal(got.Judged, w.Judged) || !slices.Equal(got.Relevant, w.Relevant) || !reflect.DeepEqual(got.Sample, w.Sample) {
			t.Fatalf("judgement %+v, want %+v", got, w)
		}
	}
	again := s.runIntentModelJob(context.Background(), global, true, judgeRunner(t, &seen))
	if counts, _ := again["counts"].(intentModelCounts); counts.JudgeCalls != 0 || len(seen) != 2 {
		t.Fatalf("a second run judged again: %v", again)
	}
}

func sortedIDs(ids ...string) []string {
	slices.Sort(ids)
	return ids
}

func TestRuleJudgeStopsAtTheRunLimit(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	captureRule(t, s, backupRule, "devops")
	backup := storeRuleIDs(t, s)[backupRule]
	for project := range 2 {
		for i := range ruleJudgeRunLimit/2 + 3 {
			s.logIntentPrompt(fmt.Sprintf("/work/project-%d", project), "", "session", fmt.Sprintf("check the backup %d", i), "", "", nil, map[string][]string{ruleJudgeLiveArm: {backup}}, nil)
		}
	}
	for i := range 3 {
		s.logShadowEdit("/work/project-1", "session", []editedFile{{name: "backup.sh", inside: true}}, fmt.Sprintf("pg_dump nightly %d", i), map[string][]string{ruleJudgeLiveArm: {backup}})
	}
	var seen []string
	report := s.runIntentModelJob(context.Background(), config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}, true, judgeRunner(t, &seen))
	counts, _ := report["counts"].(intentModelCounts)
	prompts := ruleJudgeRunLimit - editJudgeReserve
	if counts.Judged > prompts || counts.Judged < prompts-3 || counts.EditsJudged != 3 || counts.JudgeCalls > ruleJudgeRunLimit/ruleJudgeBatch+2 {
		t.Fatalf("judged %d prompts and %d edits in %d calls", counts.Judged, counts.EditsJudged, counts.JudgeCalls)
	}
}

func TestParseRuleJudgements(t *testing.T) {
	batch := []ruleJudgeItem{
		{id: "a", rules: []rule{{"id": "r1"}, {"id": "r2"}}},
		{id: "b", rules: []rule{{"id": "r3"}}},
	}
	cases := []struct {
		name   string
		output string
		want   map[string][]string
	}{
		{name: "both answered", output: `{"id":"P001","relevant":["R2"]}` + "\n" + `{"id":"P002","relevant":[]}`, want: map[string][]string{"a": {"r2"}, "b": {}}},
		{name: "a rule out of range drops the answer", output: `{"id":"P001","relevant":["R3"]}`, want: map[string][]string{}},
		{name: "first answer wins", output: `{"id":"P002","relevant":["R1"]}{"id":"P002","relevant":[]}`, want: map[string][]string{"b": {"r3"}}},
		{name: "a missing list is no answer", output: `{"id":"P001"}`, want: map[string][]string{}},
		{name: "an unknown prompt is ignored", output: `{"id":"P009","relevant":["R1"]}`, want: map[string][]string{}},
		{name: "an id with trailing text is ignored", output: `{"id":"P001garbage","relevant":["R1"]}`, want: map[string][]string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := map[string][]string{}
			for _, j := range parseRuleJudgements([]byte(tc.output), batch) {
				got[j.ID] = j.Relevant
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRuleJudgementsFollowThePromptPrune(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	key := intentProjectKey("/work/ops")
	s.logIntentPrompt("/work/ops", "", "session", "check the backup", "", "", nil, nil, nil)
	if err := writeJSONLines(s.intentProjectPath(key, "rule_labels.jsonl"), []ruleJudgement{{ID: "gone", Judged: []string{"r1"}, Relevant: []string{}}}); err != nil {
		t.Fatal(err)
	}
	var seen []string
	s.runIntentModelJob(context.Background(), config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}, true, judgeRunner(t, &seen))
	data, err := os.ReadFile(s.intentProjectPath(key, "rule_labels.jsonl"))
	if err != nil || strings.Contains(string(data), "gone") {
		t.Fatalf("judgements after the prune: %q, %v", data, err)
	}
}

func TestIntentModelJobRunsOncePerHalfDay(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	t.Setenv("TZ", "Asia/Kolkata")
	zone, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Skip("no time zone data")
	}
	previous := time.Local
	time.Local = zone
	t.Cleanup(func() { time.Local = previous })
	global := config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, zone) }
	cases := []struct {
		name     string
		ran, now time.Time
		due      bool
		next     time.Time
	}{
		{name: "morning run, still morning", ran: at(17, 9), now: at(17, 11), next: at(17, 12)},
		{name: "morning run, afternoon", ran: at(17, 9), now: at(17, 13), due: true},
		{name: "afternoon run, still evening", ran: at(17, 13), now: at(17, 23), next: at(18, 0)},
		{name: "afternoon run, next morning", ran: at(17, 13), now: at(18, 1), due: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			s.config.Clock = func() time.Time { return tc.ran }
			runner := func(context.Context, []string, []string, string, []byte) ([]byte, error) { return nil, nil }
			if report := s.runIntentModelJob(context.Background(), global, false, runner); report["status"] != "success" {
				t.Fatalf("first run = %v", report)
			}
			s.config.Clock = func() time.Time { return tc.now }
			timing := s.intentModelTiming()
			if s.intentModelJobDue(global) != tc.due || tc.due != (timing.State == timingDue) {
				t.Fatalf("due = %v, timing %+v; want due %v", s.intentModelJobDue(global), timing, tc.due)
			}
			if !tc.due && timing.At != tc.next.Format(time.RFC3339) {
				t.Fatalf("next run at %s, want %s", timing.At, tc.next.Format(time.RFC3339))
			}
		})
	}
}

func TestRuleJudgeSamplesRulesNoArmOfferedFromThoseThatCouldReachTheRepository(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude", "codex")
	s := testStore(t)
	repo := "atlas-0123456789ab"
	work := t.TempDir()
	installTopicPacks(t, s, work)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "muting", map[string]string{
		"topic":   "---\nsurface: reviews\ntier: prompt\n---\n- [muted-rule] Name feature flags after the behaviour they gate.\n- [kept-rule] Remove a feature flag once its rollout ends.\n- [extra-rule] Log each flag evaluation at debug level.\n",
		"always":  "---\nsurface: reviews\ntier: core\n---\n- [core-rule] State which checks ran before handing off.\n",
		"editing": "---\nsurface: reviews\ntier: edit\n---\n- [edit-rule] Wrap each new error with its call site.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MutePackRule("shared-muting", "muted-rule", true); err != nil {
		t.Fatal(err)
	}
	for _, directive := range []string{predicateRule, backupRule, "Prefer table-driven tests for parameter variations.", "Name branches after the issue they fix.", "Keep commit subjects under 72 characters.", "Answer in the language of the question."} {
		captureRule(t, s, directive, "naming")
	}
	for _, r := range []struct{ directive, repo string }{{"Keep this repository's migrations reversible.", repo}, {"Pin another repository's base image by digest.", "orion-0123456789ab"}} {
		if _, err := s.Capture(CaptureInput{Feedback: r.directive, Directive: r.directive, Scope: "repository", RepoKey: r.repo, Surfaces: []string{"devops"}, Explicit: true, Source: "cli", SessionID: "seed", TurnID: r.directive}); err != nil {
			t.Fatal(err)
		}
	}
	ids := storeRuleIDs(t, s)
	if _, err := s.PinRule(ids["Answer in the language of the question."]); err != nil {
		t.Fatal(err)
	}
	personal := []string{ids[backupRule], ids["Prefer table-driven tests for parameter variations."], ids["Name branches after the issue they fix."], ids["Keep commit subjects under 72 characters."], ids["Keep this repository's migrations reversible."]}
	packs := map[string]string{ids["Keep fourteen days of database backups."]: "shared-ops", ids["Remove a feature flag once its rollout ends."]: "shared-muting", ids["Log each flag evaluation at debug level."]: "shared-muting"}
	offered, offeredPack := ids[predicateRule], ids["Read the run's logs before proposing a cause when diagnosing a failure."]
	s.hostKind = "claude"
	promptsAt := time.Date(2026, 8, 19, 12, 1, 0, 0, time.UTC)
	s.config.Clock = func() time.Time { return promptsAt }
	for n := range 40 {
		s.logIntentPrompt(repo, work, fmt.Sprintf("session %d", n), fmt.Sprintf("go ahead %d", n), "I can check the nightly backup next.", "", nil, map[string][]string{ruleJudgeLiveArm: {offered}, packShadowIntentModel: {offeredPack}}, nil)
	}
	later := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	s.config.Clock = func() time.Time { return later }
	captureRule(t, s, "Keep each backup job's schedule in its own file.", "devops")
	var seen []string
	report := s.runIntentModelJob(context.Background(), config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}, true, judgeRunner(t, &seen))
	if counts, _ := report["counts"].(intentModelCounts); counts.Judged != 40 {
		t.Fatalf("report = %v", report)
	}
	judgements := readJSONLines[ruleJudgement](s.intentProjectPath(intentProjectKey(repo), "rule_labels.jsonl"))
	if len(judgements) != 40 {
		t.Fatalf("%d judgements", len(judgements))
	}
	backups := ids["Keep fourteen days of database backups."]
	drawn := map[string]int{}
	for _, j := range judgements {
		if j.Sample == nil || j.Sample.PersonalPool != len(personal) || j.Sample.PackPool != len(packs) {
			t.Fatalf("sample %+v", j.Sample)
		}
		for id, got := range j.Sample.Rules {
			want := sampledRule{Chance: 2.0 / 5}
			if pack, ok := packs[id]; ok {
				want = sampledRule{Chance: map[bool]float64{true: 1, false: 0.5}[id == backups], Pack: pack}
			} else if !slices.Contains(personal, id) {
				t.Fatalf("sampled %s, which could not be offered: %+v", id, j)
			}
			if math.Abs(got.Chance-want.Chance) > 1e-9 || got.Pack != want.Pack || !slices.Contains(j.Judged, id) {
				t.Fatalf("sampled %s as %+v, want %+v: %+v", id, got, want, j)
			}
			drawn[id]++
		}
		if !slices.Contains(j.Judged, offered) || !slices.Contains(j.Judged, offeredPack) || len(j.Judged) != 2+len(j.Sample.Rules) {
			t.Fatalf("judgement %+v", j)
		}
		if _, ok := j.Sample.Rules[ids[backupRule]]; ok && !slices.Contains(j.Relevant, ids[backupRule]) {
			t.Fatalf("the judge's verdict on a sampled rule was dropped: %+v", j)
		}
	}
	for _, id := range personal {
		if drawn[id] == 0 {
			t.Fatalf("personal rule %s never drawn: %v", id, drawn)
		}
	}
	for id := range packs {
		if want := map[bool]bool{true: drawn[id] == 40, false: drawn[id] > 0 && drawn[id] < 40}[id == backups]; !want {
			t.Fatalf("pack rule %s drawn %d times in 40 prompts", id, drawn[id])
		}
	}
	growth := &intentModelGrowth{store: s, demand: &packDemand{prompts: map[string]int{}, hits: map[[2]string]int{}}}
	pool := growth.samplePool(repo)
	prompts := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
	for _, j := range judgements[:3] {
		at := slices.IndexFunc(prompts, func(p loggedPrompt) bool { return p.ID == j.ID })
		if got := pool.draw(prompts[at], []rule{growth.ruleByID()[offered], growth.ruleByID()[offeredPack]}); !reflect.DeepEqual(got, j.Sample) {
			t.Fatalf("drawing again for %s gave %+v, first %+v", j.ID, got, j.Sample)
		}
	}
}

func TestSamplePoolOutsideARepositoryHoldsRulesThatApplyEverywhere(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	installTopicPacks(t, s, t.TempDir())
	captureRule(t, s, backupRule, "devops")
	if _, err := s.Capture(CaptureInput{Feedback: predicateRule, Directive: predicateRule, Scope: "repository", RepoKey: "atlas-0123456789ab", Surfaces: []string{"naming"}, Explicit: true, Source: "cli", SessionID: "seed", TurnID: "t"}); err != nil {
		t.Fatal(err)
	}
	pool := (&intentModelGrowth{store: s, demand: &packDemand{}}).samplePool("")
	directives := func(rules []rule) []string {
		var out []string
		for _, r := range rules {
			out = append(out, textField(r["directive"]))
		}
		slices.Sort(out)
		return out
	}
	if got := directives(pool.personal); !slices.Equal(got, []string{backupRule}) {
		t.Fatalf("personal pool %v", got)
	}
	if got := directives(pool.packs); !slices.Equal(got, []string{"Keep fourteen days of database backups.", "Read the run's logs before proposing a cause when diagnosing a failure."}) {
		t.Fatalf("pack pool %v", got)
	}
}

func TestSampleDrawsEachRuleAsOftenAsItsChance(t *testing.T) {
	pool := samplePool{packSizes: map[string]int{"shared-ops": 1, "shared-flags": 3}, demand: packDemand{prompts: map[string]int{}, hits: map[[2]string]int{}}}
	for n := range 5 {
		pool.personal = append(pool.personal, rule{"id": fmt.Sprintf("personal-%d", n), "directive": "a personal rule"})
	}
	for _, r := range []struct{ id, pack, directive string }{
		{"r-backups", "shared-ops", "Keep fourteen days of database backups."},
		{"r-remove", "shared-flags", "Remove a feature flag once its rollout ends."},
		{"r-name", "shared-flags", "Name feature flags after the behaviour they gate."},
		{"r-log", "shared-flags", "Log each flag evaluation at debug level."},
	} {
		pool.packs = append(pool.packs, rule{"id": r.id, "pack": r.pack, "directive": r.directive})
		pool.packTerms = append(pool.packTerms, termSet(r.directive))
	}
	const prompts = 4000
	counts, chances, noPack := map[string]int{}, map[string]float64{}, 0
	for n := range prompts {
		sample := pool.draw(loggedPrompt{ID: fmt.Sprintf("%016x", n*7919), Prompt: "why is the release late"}, nil)
		personal := 0
		for id, drawn := range sample.Rules {
			counts[id]++
			chances[id] = drawn.Chance
			if drawn.Pack == "" {
				personal++
			}
		}
		if sample.PersonalPool != 5 || sample.PackPool != 4 || personal != ruleSampleDraws {
			t.Fatalf("sample %+v", sample)
		}
		if personal == len(sample.Rules) {
			noPack++
		}
	}
	if noPack == 0 {
		t.Fatal("no prompt drew zero pack rules")
	}
	for id, chance := range chances {
		spread := 4 * math.Sqrt(chance*(1-chance)/prompts)
		if got := float64(counts[id]) / prompts; math.Abs(got-chance) > spread+1e-9 {
			t.Fatalf("%s drawn in %.3f of prompts, its chance is %.3f", id, got, chance)
		}
	}
	if len(chances) != 9 || math.Abs(chances["personal-0"]-0.4) > 1e-9 {
		t.Fatalf("chances %v", chances)
	}
}

func TestPackChancesFollowEachPacksDemandForTheRequestType(t *testing.T) {
	pool := samplePool{packSizes: map[string]int{"shared-ops": 1, "shared-flags": 3}}
	for _, r := range []struct{ id, pack, directive string }{
		{"r-backups", "shared-ops", "Keep fourteen days of database backups."},
		{"r-remove", "shared-flags", "Remove a feature flag once its rollout ends."},
		{"r-name", "shared-flags", "Name feature flags after the behaviour they gate."},
		{"r-log", "shared-flags", "Log each flag evaluation at debug level."},
	} {
		pool.packs = append(pool.packs, rule{"id": r.id, "pack": r.pack, "directive": r.directive})
		pool.packTerms = append(pool.packTerms, termSet(r.directive))
	}
	chancesOf := func(demand packDemand, prompt loggedPrompt, offered ...rule) map[string]float64 {
		pool.demand = demand
		packs, chances := pool.packChances(prompt, func(r rule) bool { return !isOffered(r, offered) })
		got, total := map[string]float64{}, 0.0
		for at, r := range packs {
			got[textField(r["id"])], total = chances[at], total+chances[at]
		}
		if math.Abs(total-ruleSampleDraws) > 1e-9 && !slices.Contains(chances, 1) {
			t.Fatalf("chances %v sum to %v", got, total)
		}
		return got
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	none := packDemand{prompts: map[string]int{}, hits: map[[2]string]int{}}
	got := chancesOf(none, loggedPrompt{Prompt: "why is the release late"})
	if !near(got["r-backups"], 0.75) || !near(got["r-remove"], 0.25+1.0/6) || !near(got["r-log"], got["r-remove"]) {
		t.Fatalf("with no verdicts each pack shares its weight among its rules: %v", got)
	}
	if again := chancesOf(none, loggedPrompt{Prompt: "why is the release late"}, pool.packs[0]); len(again) != 3 || !near(again["r-remove"], 2.0/3) {
		t.Fatalf("an offered rule is drawn from: %v", again)
	}
	if worded := chancesOf(none, loggedPrompt{Prompt: "go ahead", Reply: "I can remove the flag after the rollout"}); worded["r-remove"] <= got["r-remove"] || worded["r-remove"] <= worded["r-name"] || worded["r-backups"] >= got["r-backups"] {
		t.Fatalf("shared words did not favour a rule: %v, before %v", worded, got)
	}
	found := packDemand{prompts: map[string]int{"": 10, "operate": 5}, hits: map[[2]string]int{{"shared-flags", ""}: 5, {"shared-flags", "operate"}: 5}}
	operate := chancesOf(found, loggedPrompt{Prompt: "why is the release late", Kind: "operate"})
	investigate := chancesOf(found, loggedPrompt{Prompt: "why is the release late", Kind: "investigate"})
	if operate["r-log"] <= investigate["r-log"] || investigate["r-log"] <= got["r-log"] || operate["r-backups"] < rulePackSampleFloor*0.5 || operate["r-backups"] >= investigate["r-backups"] {
		t.Fatalf("operate %v, investigate %v, no verdicts %v", operate, investigate, got)
	}
	ops := packDemand{prompts: map[string]int{"": 50, "operate": 50}, hits: map[[2]string]int{{"shared-ops", ""}: 50, {"shared-ops", "operate"}: 50}}
	if capped := chancesOf(ops, loggedPrompt{Prompt: "rotate the database backups", Kind: "operate"}); capped["r-backups"] != 1 {
		t.Fatalf("a chance passed 1: %v", capped)
	}
}

func TestPackDemandCountsEveryProjectsVerdictsByRequestType(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	g := &intentModelGrowth{store: s, rules: map[string]rule{"r-flag": {"id": "r-flag", "pack": "shared-flags"}, "r-ops": {"id": "r-ops", "pack": "shared-ops"}, "r-mine": {"id": "r-mine"}}}
	for project, rows := range map[string][]struct{ id, kind, sampled, restored string }{
		"atlas": {{"p1", "operate", "", ""}, {"p2", "operate", "", ""}, {"p5", "", "", ""}},
		"orion": {{"p3", "investigate", "", ""}, {"p4", "operate", "r-ops", ""}, {"p6", "operate", "", "r-flag"}},
	} {
		key := intentProjectKey(project)
		var prompts []loggedPrompt
		var verdicts []ruleJudgement
		for _, row := range rows {
			prompts = append(prompts, loggedPrompt{ID: row.id, Kind: row.kind, Picks: map[string][]string{"restored": {row.restored}}})
			verdict := ruleJudgement{ID: row.id, Relevant: []string{"r-flag", "r-mine"}}
			if row.sampled != "" {
				verdict.Relevant = append(verdict.Relevant, row.sampled)
				verdict.Sample = &ruleSample{PackPool: 1, Rules: map[string]sampledRule{row.sampled: {Chance: 0.5, Pack: "shared-ops"}}}
			}
			verdicts = append(verdicts, verdict)
		}
		verdicts = append(verdicts, ruleJudgement{ID: "pruned", Relevant: []string{"r-flag"}})
		if err := ensureDirectory(s.intentProjectPath(key)); err != nil {
			t.Fatal(err)
		}
		if err := writeJSONLines(s.intentProjectPath(key, "prompts.jsonl"), prompts); err != nil {
			t.Fatal(err)
		}
		if err := writeJSONLines(s.intentProjectPath(key, "rule_labels.jsonl"), verdicts); err != nil {
			t.Fatal(err)
		}
	}
	want := packDemand{
		prompts: map[string]int{"": 6, "operate": 4, "investigate": 1},
		hits:    map[[2]string]int{{"shared-flags", ""}: 5, {"shared-flags", "operate"}: 3, {"shared-flags", "investigate"}: 1, {"shared-ops", ""}: 1, {"shared-ops", "operate"}: 1},
	}
	if got := g.packDemand(); !maps.Equal(got.prompts, want.prompts) || !maps.Equal(got.hits, want.hits) {
		t.Fatalf("demand %+v, want %+v", got, want)
	}
}

func TestSampleDrawsOnlyRulesThePromptCouldHaveBeenOffered(t *testing.T) {
	before, logged, after := "2026-08-19T11:00:00Z", "2026-08-19T12:00:00Z", "2026-08-19T13:00:00Z"
	pool := samplePool{packSizes: map[string]int{"shared-ops": 1, "shared-flags": 1}, packState: "installed", demand: packDemand{prompts: map[string]int{}, hits: map[[2]string]int{}}}
	for _, r := range []struct{ id, pack, created string }{
		{"personal-old", "", before},
		{"personal-same-second", "", logged},
		{"personal-late", "", after},
		{"pack-old", "shared-ops", before},
		{"pack-out-of-reach", "shared-flags", before},
	} {
		value := rule{"id": r.id, "pack": r.pack, "directive": "a rule", "created_at": r.created}
		if r.pack == "" {
			pool.personal = append(pool.personal, value)
		} else {
			pool.packs = append(pool.packs, value)
			pool.packTerms = append(pool.packTerms, termSet("a rule"))
		}
	}
	for _, tc := range []struct {
		name  string
		state string
		want  ruleSample
	}{
		{"packs unchanged", "installed", ruleSample{PersonalPool: 1, PackPool: 1, Rules: map[string]sampledRule{"personal-old": {Chance: 1}, "pack-old": {Chance: 1, Pack: "shared-ops"}}}},
		{"packs changed since", "earlier", ruleSample{PersonalPool: 1, PacksChanged: true, Rules: map[string]sampledRule{"personal-old": {Chance: 1}}}},
		{"logged before packs were fingerprinted", "", ruleSample{PersonalPool: 1, PacksChanged: true, Rules: map[string]sampledRule{"personal-old": {Chance: 1}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := pool.draw(loggedPrompt{ID: "0001", At: logged, PackState: tc.state, OutOfReach: []string{"shared-flags"}}, nil)
			if !reflect.DeepEqual(*got, tc.want) {
				t.Fatalf("sample %+v, want %+v", *got, tc.want)
			}
		})
	}
}

func TestLoggedPromptsRecordWhichPacksTheyCouldBeOffered(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	tick := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	s.config.Clock = func() time.Time { tick = tick.Add(time.Second); return tick }
	s.hostKind = "claude"
	dir := t.TempDir()
	install := func(tier string) {
		writeHeaderedPack(t, s, dir, "flags", map[string]string{"topic": "---\nsurface: reviews\ntier: " + tier + "\n---\n- [remove-flag] Remove a feature flag once its rollout ends.\n"})
		if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
			t.Fatal(err)
		}
	}
	cwd, elsewhere := t.TempDir(), t.TempDir()
	repo := "atlas-0123456789ab"
	var logged []loggedPrompt
	logPrompt := func(change func()) loggedPrompt {
		change()
		s.logIntentPrompt(repo, cwd, "session", fmt.Sprintf("go ahead %d", len(logged)), "", "", nil, nil, nil)
		all := readJSONLines[loggedPrompt](s.intentProjectPath(intentProjectKey(repo), "prompts.jsonl"))
		logged = append(logged, all[len(all)-1])
		return all[len(all)-1]
	}
	setReach := func(reach []packReach) func() {
		return func() {
			if _, err := s.setPackReach("shared-flags", reach); err != nil {
				t.Fatal(err)
			}
		}
	}
	mute := func(muted bool) func() {
		return func() {
			if _, err := s.MutePackRule("shared-flags", "remove-flag", muted); err != nil {
				t.Fatal(err)
			}
		}
	}
	onEdits := logPrompt(func() { install("edit") })
	onPrompts := logPrompt(func() { install("prompt") })
	whileMuted := logPrompt(mute(true))
	outOfReach := logPrompt(func() { mute(false)(); setReach([]packReach{{PathPrefix: elsewhere}})() })
	setReach(nil)()
	if onPrompts.PackState == onEdits.PackState || whileMuted.PackState == onPrompts.PackState || !slices.Equal(outOfReach.OutOfReach, []string{"shared-flags"}) || onPrompts.OutOfReach != nil {
		t.Fatalf("logged %+v", logged)
	}
	pool := (&intentModelGrowth{store: s, demand: &packDemand{}}).samplePool(repo)
	for _, tc := range []struct {
		prompt loggedPrompt
		pool   int
	}{{onEdits, 0}, {onPrompts, 1}, {whileMuted, 0}, {outOfReach, 0}} {
		tc.prompt.At = "2100-01-01T00:00:00Z"
		if got := pool.draw(tc.prompt, nil); got.PackPool != tc.pool || got.PacksChanged != (tc.prompt.PackState != onPrompts.PackState) {
			t.Fatalf("%s drew %+v", tc.prompt.Prompt, got)
		}
	}
}

func TestSamplePoolLeavesOutRulesOfAPackMissingFromTheRegistry(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := testStore(t)
	installTopicPacks(t, s, t.TempDir())
	registry := s.loadPackRegistry()
	delete(registry.Packs, "shared-billing")
	if err := s.savePackRegistry(registry); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"", "atlas-0123456789ab"} {
		for _, r := range (&intentModelGrowth{store: s, demand: &packDemand{}}).samplePool(repo).packs {
			if r["pack"] == "shared-billing" {
				t.Fatalf("pool for %q holds %v", repo, r)
			}
		}
	}
}
