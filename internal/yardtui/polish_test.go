package yardtui

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

var (
	globalScope = preferences.PolishScope{ScopeKind: "global"}
	miloScope   = preferences.PolishScope{ScopeKind: "repository", RepoKey: repoA}
)

// polishInventory has the developer's own live rules p-kept, p-twin,
// p-loud and p-core in the global scope, p-milo in milo and p-orion in
// orion, and three rules a polish leaves out: p-imported, p-retired and
// p-merged. It has no suggestions.
func polishInventory() preferences.Inventory {
	core := fixtureRule("p-core", "core", "global", "", "communication")
	core.IsPinned = true
	imported := fixtureRule("p-imported", "active", "global", "", "security")
	imported.Origin, imported.IsEditable = "team_pack", false
	merged := fixtureRule("p-merged", "superseded", "global", "")
	merged.SupersededBy = "p-core"
	return preferences.Inventory{
		GenerationID: "g-1",
		Rules: []preferences.InventoryRule{
			fixtureRule("p-kept", "active", "global", "", "testing"),
			fixtureRule("p-twin", "candidate", "global", "", "testing"),
			fixtureRule("p-loud", "active", "global", "", "naming"),
			core,
			imported,
			fixtureRule("p-retired", "superseded", "global", "", "naming"),
			merged,
			fixtureRule("p-milo", "active", "repository", repoA, "architecture"),
			fixtureRule("p-orion", "candidate", "repository", repoB, "testing"),
		},
		Repositories: []string{repoA, repoB},
		Surfaces:     fixtureSurfaces,
	}
}

// withDirective is inventory with the rule id saying directive.
func withDirective(inventory preferences.Inventory, id, directive string) preferences.Inventory {
	inventory.Rules = slices.Clone(inventory.Rules)
	for i, rule := range inventory.Rules {
		if rule.ID == id {
			inventory.Rules[i].Directive = directive
		}
	}
	return inventory
}

// testPolishAdviser is the adviser the fakes polish with, another than the
// one they auto resolve with.
const testPolishAdviser = "claude · claude-opus-5-6 · high"

// polishModel is a model whose auto resolve and polish advisers are set.
func polishModel(inventory preferences.Inventory) Model {
	m := advisedModel(inventory)
	m.polishAdviserLabel = testPolishAdviser
	return m
}

// Polish proposes nothing; polishingCurator plays a run.
func (f *fakeCurator) Polish(context.Context, preferences.PolishScope, func(preferences.AdviceEvent)) (preferences.PolishResult, error) {
	return preferences.PolishResult{}, nil
}

func (f *fakeCurator) PolishAdviserLabel() (string, error) {
	return testPolishAdviser, f.adviserErr
}

func (f *fakeCurator) AutoPolishLabel() string { return "next in 5h" }

func (f *fakeCurator) AutoPolishTip([]preferences.InventoryRule) string { return "" }

func (f *fakeCurator) MaintenanceLabel(int) string { return "next in 9h" }

func (f *fakeCurator) RunNow(job string) error {
	_, err := f.record("RunNow", job)
	return err
}

type polishingCurator struct {
	loopCurator
	polish func(ctx context.Context, scope preferences.PolishScope, progress func(preferences.AdviceEvent)) (preferences.PolishResult, error)
}

func (c *polishingCurator) Polish(ctx context.Context, scope preferences.PolishScope, progress func(preferences.AdviceEvent)) (preferences.PolishResult, error) {
	return c.polish(ctx, scope, progress)
}

func polishOf(scope preferences.PolishScope) Effect {
	return Effect{Kind: effectPolish, ScopeKind: scope.ScopeKind, RepoKey: scope.RepoKey}
}

func mergeProposal(directive, kept string, merged ...string) preferences.Advice {
	return preferences.Advice{Action: "merge", RuleID: kept, MergedIDs: merged, Directive: directive, Reason: "They say the same."}
}

func rewordProposal(id, directive string) preferences.Advice {
	return preferences.Advice{Action: "reword", RuleID: id, Directive: directive, Reason: "Drops the emphasis."}
}

func proposing(err error, proposals ...preferences.Advice) step {
	return func(m Model) (Model, *Effect) {
		return m.PolishFinished(preferences.PolishResult{Proposals: proposals, Rules: 4}, err)
	}
}

func batchStarted(m Model) (Model, *Effect) {
	return m.AdviceProgress(preferences.AdviceEvent{Kind: "batch"})
}

// retiring is inventory with the rules ids retired, as a merge leaves the
// rules it folded away.
func retiring(inventory preferences.Inventory, ids ...string) preferences.Inventory {
	inventory.Rules = slices.Clone(inventory.Rules)
	for i, rule := range inventory.Rules {
		if slices.Contains(ids, rule.ID) {
			inventory.Rules[i].Status, inventory.Rules[i].SupersededBy = "superseded", "p-kept"
		}
	}
	return inventory
}

func batchSizes(m Model) []int {
	sizes := []int{}
	for _, batch := range m.resolve.polish.batches {
		sizes = append(sizes, len(batch.Rules))
	}
	return sizes
}

func TestPolishStart(t *testing.T) {
	inventory := polishInventory()
	globalOnly := polishInventory()
	globalOnly.Rules = slices.DeleteFunc(globalOnly.Rules, func(rule preferences.InventoryRule) bool { return rule.ScopeKind != "global" })
	globalOnly.Repositories = nil
	importedMilo := polishInventory()
	for i, rule := range importedMilo.Rules {
		importedMilo.Rules[i].IsEditable = rule.IsEditable && rule.ID != "p-milo"
	}
	running := func(sizes ...int) func(Model) string {
		return func(m Model) string {
			r := m.resolve
			return complaint(r.phase == resolveRunning && r.polish.active && r.all && slices.Equal(batchSizes(m), sizes) && m.form.kind == "" && !m.showMenu,
				"phase %d active %v calls %v form %q menu %v", r.phase, r.polish.active, batchSizes(m), m.form.kind, m.showMenu)
		}
	}
	asking := func(m Model) string {
		return complaint(m.form.kind == formPolish && m.form.step == stepConfirm && m.form.choice == termui.AnswerNo && m.resolve.phase == resolveOff, "form %q step %q phase %d", m.form.kind, m.form.step, m.resolve.phase)
	}
	saying := func(message string) func(Model) string {
		return func(m Model) string {
			return complaint(m.message == message && m.resolve.phase == resolveOff && m.form.kind == "", "message %q phase %d form %q", m.message, m.resolve.phase, m.form.kind)
		}
	}
	polishRow := func(m Model) (Model, *Effect) {
		m, _ = m.Update(termui.Key{Name: "enter"})
		m.menuCursor = menuIndex(m, "Polish")
		return m.Update(termui.Key{Name: "enter"})
	}
	tests := []struct {
		name       string
		inventory  preferences.Inventory
		noAdviser  bool
		steps      []step
		wantEffect *Effect
		check      func(Model) string
	}{
		{name: "the global scope starts at once", steps: []step{pressing("2 o P")}, wantEffect: new(polishOf(globalScope)), check: running(4)},
		{name: "a repository starts at once", steps: []step{pressing("2 o o P")}, wantEffect: new(polishOf(miloScope)), check: running(1)},
		{name: "the status, surface and search filters do not narrow it", steps: []step{pressing("2 t t t f o / x enter P")}, wantEffect: new(polishOf(globalScope)), check: running(4)},
		{name: "every scope asks first", steps: []step{pressing("2 P")}, check: asking},
		{name: "y starts every scope", steps: []step{pressing("2 P y")}, wantEffect: new(polishOf(preferences.PolishScope{})), check: running(6)},
		{name: "choosing Yes starts every scope", steps: []step{pressing("2 P up enter")}, wantEffect: new(polishOf(preferences.PolishScope{})), check: running(6)},
		{name: "enter on No does not start", steps: []step{pressing("2 P enter")}, check: saying("Polish not started.")},
		{name: "n does not start", steps: []step{pressing("2 P n")}, check: saying("Polish not started.")},
		{name: "esc does not start", steps: []step{pressing("2 P esc")}, check: saying("")},
		{name: "every scope with rules in one scope starts at once", inventory: globalOnly, steps: []step{pressing("2 P")}, wantEffect: new(polishOf(preferences.PolishScope{})), check: running(4)},
		{name: "a scope without rules of the developer's own", inventory: importedMilo, steps: []step{pressing("2 o o P")}, check: saying("No rules of your own to polish in milo.")},
		{name: "no adviser", noAdviser: true, steps: []step{pressing("2 o P")}, check: saying("no claude or codex CLI found")},
		{name: "the menu row starts it as P does", steps: []step{pressing("2 o"), polishRow}, wantEffect: new(polishOf(globalScope)), check: running(4)},
		{name: "the menu row asks as P does", steps: []step{pressing("2"), polishRow}, check: asking},
		{name: "suggestions have no polish", inventory: fixtureInventory(), steps: []step{pressing("1 P")}, check: saying("P does nothing here; press ? for help.")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.inventory.Rules == nil {
				tc.inventory = inventory
			}
			m := polishModel(tc.inventory)
			if tc.noAdviser {
				m.adviserLabel, m.adviserProblem = "", "no claude or codex CLI found"
			}
			var effect *Effect
			for _, s := range tc.steps {
				m, effect = s(m)
			}
			if !reflect.DeepEqual(effect, tc.wantEffect) {
				t.Fatalf("effect = %+v, want %+v", effect, tc.wantEffect)
			}
			if problem := tc.check(m); problem != "" {
				t.Fatal(problem)
			}
		})
	}
}

func TestPolishMenuAndFooterNameTheScope(t *testing.T) {
	for keySequence, want := range map[string]string{"2": "Polish: all scopes [P]", "2 o": "Polish: global [P]", "2 o o": "Polish: milo [P]"} {
		m, _ := press(polishModel(polishInventory()), keys(keySequence+" enter"))
		if rows := menuRows(m); !slices.Contains(rows, want) {
			t.Errorf("after %q the menu lacks %q: %q", keySequence, want, rows)
		}
	}
	m, _ := press(polishModel(polishInventory()), keys("2"))
	f := m.frame(200, 40)
	if r, ok := regionWith(f, termui.Click{Kind: termui.ClickKey, Key: "P"}); !ok || r.Row != 39 {
		t.Fatal("the footer has no P to click")
	}
	m, _ = press(m, keys("?"))
	help := plainScreen(m.View(200, 40))
	if !slices.ContainsFunc(help, func(line string) bool {
		return strings.Contains(line, "Rules tab") && strings.Contains(line, "P polish")
	}) {
		t.Errorf("help does not list P for the Rules tab:\n%s", strings.Join(help, "\n"))
	}
}

func TestPolishProgress(t *testing.T) {
	inventory := polishInventory()
	tests := []struct {
		name  string
		steps []step
		check func(Model) string
	}{
		{
			name: "the first call's scopes show before it starts", steps: []step{pressing("2 P y")},
			check: func(m Model) string {
				return complaint(reflect.DeepEqual(m.resolve.members, []resolveMember{{text: "global, milo, orion · 6 rules"}}), "members %+v", m.resolve.members)
			},
		},
		{
			name: "notes and thinking arrive as in auto resolve", steps: []step{pressing("2 o P"), batchStarted, noting(thinking(40), note("Two rules overlap."))},
			check: func(m Model) string {
				r := m.resolve
				return complaint(r.polish.call == 1 && r.notes == "Two rules overlap." && r.tokens == 40, "call %d notes %q tokens %d", r.polish.call, r.notes, r.tokens)
			},
		},
		{
			name: "the next call starts with clean notes", steps: []step{pressing("2 o P"), batchStarted, noting(thinking(40), note("Two rules overlap.")), batchStarted},
			check: func(m Model) string {
				r := m.resolve
				return complaint(r.polish.call == 2 && r.notes == "" && r.tokens == 0, "call %d notes %q tokens %d", r.polish.call, r.notes, r.tokens)
			},
		},
		{
			name: "esc stops the call", steps: []step{pressing("2 o P"), batchStarted, pressing("esc")},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveOff && m.message == "Polish stopped.", "phase %d message %q", m.resolve.phase, m.message)
			},
		},
		{
			name: "a result after esc changes nothing", steps: []step{pressing("2 o P"), pressing("esc"), proposing(nil, rewordProposal("p-core", "Say it."))},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveOff && m.message == "Polish stopped.", "phase %d message %q", m.resolve.phase, m.message)
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := played(polishModel(inventory), tc.steps...)
			if problem := tc.check(m); problem != "" {
				t.Fatal(problem)
			}
		})
	}
	outside, _ := played(polishModel(fixtureInventory()), pressing("1 A"), batchStarted)
	if before, _ := played(polishModel(fixtureInventory()), pressing("1 A")); !reflect.DeepEqual(outside, before) {
		t.Fatal("a call start changed an auto resolve")
	}
	stopped, effects := played(polishModel(inventory), pressing("2 o P"), pressing("esc"))
	if want := []Effect{polishOf(globalScope), {Kind: effectStopAdvice}}; !reflect.DeepEqual(effects, want) || stopped.resolve.polish.active {
		t.Fatalf("effects = %+v, want %+v", effects, want)
	}
}

func TestPolishWalk(t *testing.T) {
	inventory := polishInventory()
	merge := mergeProposal("Merged wording.", "p-kept", "p-twin")
	globalMerge := mergeProposal("", "p-kept", "p-twin")
	globalMerge.ScopeKind = "global"
	reword, second := rewordProposal("p-loud", "Reworded loud."), rewordProposal("p-core", "Reworded core.")
	start := []step{pressing("2 o P"), batchStarted, noting(note("Notes."))}
	walking := func(proposals ...preferences.Advice) []step {
		return append(slices.Clone(start), proposing(nil, proposals...))
	}
	settle := reloading(inventory, "", nil)
	merged := reloading(retiring(inventory, "p-twin"), "Rules merged.", nil)
	pending := func(proposal preferences.Advice, position, total int) func(Model) string {
		return func(m Model) string {
			r := m.resolve
			return complaint(r.phase == resolvePending && reflect.DeepEqual(r.advice, proposal) && r.position == position && r.total == total && r.notes == "" && r.failure == "",
				"phase %d advice %+v position %d of %d notes %q failure %q", r.phase, r.advice, r.position, r.total, r.notes, r.failure)
		}
	}
	ended := func(message string) func(Model) string {
		return func(m Model) string {
			return complaint(m.resolve.phase == resolveOff && !m.resolve.polish.active && m.message == message, "phase %d message %q", m.resolve.phase, m.message)
		}
	}
	both := func(checks ...func(Model) string) func(Model) string {
		return func(m Model) string {
			for _, check := range checks {
				if problem := check(m); problem != "" {
					return problem
				}
			}
			return ""
		}
	}
	tests := []struct {
		name        string
		steps       []step
		more        []step
		wantEffects []Effect // after the polish effect
		check       func(Model) string
	}{
		{
			name: "the first proposal waits with its rules, the kept one first", steps: walking(merge, reword),
			check: both(pending(merge, 1, 2), func(m Model) string {
				selected, _ := m.selectedRule()
				return complaint(reflect.DeepEqual(m.resolve.members, []resolveMember{{"p-kept", "Directive of p-kept"}, {"p-twin", "Directive of p-twin"}}) && selected.ID == "p-kept", "members %+v, selected %s", m.resolve.members, selected.ID)
			}),
		},
		{
			name: "y merges through the merge effect and shows the next", steps: walking(merge, reword), more: []step{pressing("y"), merged},
			wantEffects: []Effect{{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "p-kept", MergedIDs: []string{"p-twin"}, Directive: "Merged wording."}}},
			check: both(pending(reword, 2, 2), func(m Model) string {
				return complaint(slices.Equal(m.resolve.log, []string{"✓ merged · …of p-kept"}), "log %q", m.resolve.log)
			}),
		},
		{
			name: "a merge names a scope only when it changes", steps: walking(globalMerge), more: []step{pressing("y")},
			wantEffects: []Effect{{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "p-kept", MergedIDs: []string{"p-twin"}}}},
		},
		{
			name: "y rewords through the edit effect", steps: walking(reword), more: []step{pressing("y")},
			wantEffects: []Effect{{Kind: effectEdit, RuleID: "p-loud", Edit: preferences.RuleEdit{Directive: "Reworded loud."}}},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveSettling, "phase %d", m.resolve.phase)
			},
		},
		{
			name: "nothing is applied without y", steps: walking(merge, reword), more: []step{pressing("j enter x m A P q space")},
			wantEffects: []Effect{}, check: pending(merge, 1, 2),
		},
		{
			name: "n skips to the next", steps: walking(merge, reword), more: []step{pressing("n"), settle},
			wantEffects: []Effect{{Kind: effectReload}},
			check: both(pending(reword, 2, 2), func(m Model) string {
				return complaint(slices.Equal(m.resolve.log, []string{"✗ discarded · …of p-kept"}), "log %q", m.resolve.log)
			}),
		},
		{
			name: "e opens the merge form on the kept rule", steps: walking(merge), more: []step{pressing("e")},
			wantEffects: []Effect{},
			check: func(m Model) string {
				f := m.form
				return complaint(m.resolve.phase == resolveEditing && f.kind == formMerge && f.step == stepRetained && slices.Equal(f.members, []string{"p-kept", "p-twin"}) && f.choice == 0,
					"phase %d form %q %q members %v choice %d", m.resolve.phase, f.kind, f.step, f.members, f.choice)
			},
		},
		{
			name: "the merge form starts from the proposed wording", steps: walking(merge), more: []step{pressing("e enter")},
			check: func(m Model) string { return complaint(m.form.input == "Merged wording.", "input %q", m.form.input) },
		},
		{
			name: "an edited merge applies what the form says", steps: walking(merge, reword), more: []step{pressing("e down enter backspace ! enter down enter y"), merged},
			wantEffects: []Effect{{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "p-twin", MergedIDs: []string{"p-kept"}, Directive: "Merged wording!", ScopeKind: "repository", RepoKey: repoA}}},
			check:       pending(reword, 2, 2),
		},
		{
			name: "e opens the directive editor on the proposed wording", steps: walking(reword), more: []step{pressing("e")},
			wantEffects: []Effect{},
			check: func(m Model) string {
				f := m.form
				return complaint(m.resolve.phase == resolveEditing && f.kind == formEdit && f.ruleID == "p-loud" && f.input == "Reworded loud.", "phase %d form %q %q %q", m.resolve.phase, f.kind, f.ruleID, f.input)
			},
		},
		{
			name: "an edited rewording applies the edited text", steps: walking(reword), more: []step{pressing("e backspace ? enter")},
			wantEffects: []Effect{{Kind: effectEdit, RuleID: "p-loud", Edit: preferences.RuleEdit{Directive: "Reworded loud?"}}},
		},
		{name: "esc in the form returns to the proposal", steps: walking(reword, second), more: []step{pressing("e x esc")}, wantEffects: []Effect{}, check: pending(reword, 1, 2)},
		{
			name: "esc stops the walk with its tally", steps: walking(merge, reword, second), more: []step{pressing("y"), merged, pressing("esc")},
			check: ended("Polish stopped: 1 applied."),
		},
		{name: "esc on the first proposal stops with nothing done", steps: walking(merge, reword), more: []step{pressing("esc")}, wantEffects: []Effect{}, check: ended("Polish stopped.")},
		{
			// The engine never proposes one rule twice; the store can still
			// change under a walk, as it does here when p-twin is merged away.
			name: "a proposal whose rule vanished after an earlier apply is skipped", steps: walking(merge, rewordProposal("p-twin", "Reworded twin."), second), more: []step{pressing("y"), merged},
			check: pending(second, 3, 3),
		},
		{
			name: "a skipped proposal is counted as dropped", steps: walking(merge, rewordProposal("p-twin", "Reworded twin."), second), more: []step{pressing("y"), merged, pressing("n"), merged},
			check: ended("Polish: 1 applied, 1 discarded, 1 dropped."),
		},
		{
			name: "proposals for rules that are gone, retired or imported are skipped", steps: walking(rewordProposal("p-gone", "A."), rewordProposal("p-retired", "B."), rewordProposal("p-imported", "C."), mergeProposal("D.", "p-core", "p-merged"), second),
			check: both(pending(second, 5, 5), func(m Model) string {
				return complaint(m.resolve.polish.dropped == 4, "dropped %d", m.resolve.polish.dropped)
			}),
		},
		{
			name: "a proposal that cannot be applied is shown and the walk goes on", steps: walking(reword, second), more: []step{pressing("y"), reloading(inventory, "", errors.New("The edit changes nothing."))},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveShown && m.resolve.failure == "The edit changes nothing." && len(m.resolve.polish.proposals) == 1, "phase %d failure %q", m.resolve.phase, m.resolve.failure)
			},
		},
		{
			name: "after a proposal that could not be applied, any key shows the next", steps: walking(reword, second), more: []step{pressing("y"), reloading(inventory, "", errors.New("The edit changes nothing.")), pressing("j")},
			check: pending(second, 2, 2),
		},
		{
			name: "a proposal that could not be applied counts as left as is", steps: walking(reword, second), more: []step{pressing("y"), reloading(inventory, "", errors.New("The edit changes nothing.")), pressing("j n"), settle},
			check: ended("Polish: 1 discarded, 1 left as is."),
		},
		{
			name: "no proposal stays on screen until a key", steps: walking(),
			check: func(m Model) string {
				r := m.resolve
				return complaint(r.phase == resolveShown && r.advice.Action == "leave" && r.advice.Reason == "No change proposed for the 4 rules reviewed." && r.notes == "Notes.", "phase %d advice %+v notes %q", r.phase, r.advice, r.notes)
			},
		},
		{name: "no proposal ends with nothing changed", steps: walking(), more: []step{pressing("j")}, wantEffects: []Effect{}, check: ended("Polish: nothing changed.")},
		{
			name: "only proposals the engine dropped", steps: append(slices.Clone(start), func(m Model) (Model, *Effect) {
				return m.PolishFinished(preferences.PolishResult{Dropped: 2, Rules: 4}, nil)
			}),
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveShown && m.resolve.advice.Reason == "None of the 2 changes proposed can be applied to the rules as they are.", "phase %d advice %+v", m.resolve.phase, m.resolve.advice)
			},
		},
		{
			name: "dropped proposals are in the tally", steps: append(slices.Clone(start), func(m Model) (Model, *Effect) {
				return m.PolishFinished(preferences.PolishResult{Proposals: []preferences.Advice{reword}, Dropped: 2, Rules: 4}, nil)
			}), more: []step{pressing("y"), settle},
			check: ended("Polish: 1 applied, 2 dropped."),
		},
		{
			name: "a failed call is shown", steps: append(slices.Clone(start), proposing(&preferences.CurationError{Code: "adviser_timeout", Message: "claude took longer than 5 minutes"})),
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveShown && m.resolve.failure == "claude took longer than 5 minutes", "phase %d failure %q", m.resolve.phase, m.resolve.failure)
			},
		},
		{
			name: "a failed call ends on any key", steps: append(slices.Clone(start), proposing(&preferences.CurationError{Message: "claude took longer than 5 minutes"})), more: []step{pressing("j")},
			wantEffects: []Effect{}, check: ended("Polish: nothing changed."),
		},
		{
			name: "a call that failed after others finished says what they made", steps: append(slices.Clone(start), proposing(&preferences.CurationError{Message: "claude failed: overloaded"}, reword)),
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveShown && m.resolve.failure == "claude failed: overloaded; the calls that finished made 1 proposal, shown next.", "phase %d failure %q", m.resolve.phase, m.resolve.failure)
			},
		},
		{
			name: "and any key walks them, the failure not counted", steps: append(slices.Clone(start), proposing(&preferences.CurationError{Message: "claude failed: overloaded"}, reword)), more: []step{pressing("j n"), settle},
			check: ended("Polish: 1 discarded."),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := played(polishModel(inventory), tc.steps...)
			m, effects := played(m, tc.more...)
			if tc.wantEffects != nil && !reflect.DeepEqual(effects[:min(len(effects), max(1, len(tc.wantEffects)))], tc.wantEffects) {
				t.Fatalf("effects = %+v, want them to start %+v", effects, tc.wantEffects)
			}
			if tc.check != nil {
				if problem := tc.check(m); problem != "" {
					t.Fatal(problem)
				}
			}
		})
	}
}

func TestPolishTally(t *testing.T) {
	inventory := polishInventory()
	proposals := []preferences.Advice{rewordProposal("p-loud", "A."), rewordProposal("p-core", "B."), rewordProposal("p-kept", "C.")}
	settle := reloading(inventory, "", nil)
	tests := []struct {
		answers string // one key per proposal
		want    string
	}{
		{"yyy", "Polish: 3 applied."},
		{"yny", "Polish: 2 applied, 1 discarded."},
		{"nnn", "Polish: 3 discarded."},
		{"ny", "Polish stopped: 1 applied, 1 discarded."},
		{"", "Polish stopped."},
	}
	for _, tc := range tests {
		t.Run(tc.want, func(t *testing.T) {
			steps := []step{pressing("2 o P"), proposing(nil, proposals...)}
			for _, answer := range tc.answers {
				steps = append(steps, pressing(string(answer)), settle)
			}
			m, _ := played(polishModel(inventory), steps...)
			if len(tc.answers) < len(proposals) {
				m, _ = m.Update(termui.Key{Name: "esc"})
			}
			if m.resolve.phase != resolveOff || m.message != tc.want {
				t.Fatalf("phase %d message %q, want %q", m.resolve.phase, m.message, tc.want)
			}
		})
	}
}

func TestPolishEffect(t *testing.T) {
	inventory := polishInventory()
	scoped := mergeProposal("One wording.", "p-milo", "p-orion")
	scoped.ScopeKind = "global"
	tests := []struct {
		name     string
		proposal preferences.Advice
		want     *Effect
	}{
		{"merge with new wording", mergeProposal("One wording.", "p-kept", "p-twin", "p-loud"), &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "p-kept", MergedIDs: []string{"p-twin", "p-loud"}, Directive: "One wording."}}},
		{"merge keeping the wording", mergeProposal("", "p-kept", "p-twin"), &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "p-kept", MergedIDs: []string{"p-twin"}}}},
		{"merge into a global rule", scoped, &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "p-milo", MergedIDs: []string{"p-orion"}, Directive: "One wording.", ScopeKind: "global"}}},
		{"merge whose kept rule is gone", mergeProposal("One wording.", "p-gone", "p-twin"), nil},
		{"reword", rewordProposal("p-core", "Say it."), &Effect{Kind: effectEdit, RuleID: "p-core", Edit: preferences.RuleEdit{Directive: "Say it."}}},
		{"reword of a rule that is gone", rewordProposal("p-gone", "Say it."), nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := adviceEffect(tc.proposal, inventory); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("effect = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestViewRewordShowsTheWholeRuleAndWhatItDrops(t *testing.T) {
	inventory := withDirective(polishInventory(), "p-loud", "In Milo you must always make sure that every boolean helper is named with a question prefix, as we agreed in the review of the scanner last spring, so that a reader of the call site can tell at once that it answers yes or no.")
	m, _ := played(polishModel(inventory), pressing("2 o P"), proposing(nil, rewordProposal("p-loud", "Name every boolean helper with a question prefix so that the call site reads as a question.")))
	m.color = true
	raw := strings.Join(m.View(120, 34), "\n")
	screen := stripANSI(raw)
	for _, part := range []string{"▸ In Milo you must always", "last spring", "tell at once that it answers", "PROPOSAL  reword"} {
		if !strings.Contains(screen, part) {
			t.Errorf("the screen lacks %q:\n%s", part, screen)
		}
	}
	for word, wantBold := range map[string]bool{"always": true, "spring,": true, "boolean": false, "prefix": false} {
		if isBold := strings.Contains(raw, termui.AttrBold+word+termui.AttrReset); isBold != wantBold {
			t.Errorf("%q bold = %v, want %v", word, isBold, wantBold)
		}
	}
}

func TestPolishIgnoresStrayInput(t *testing.T) {
	stray := keys("j k up down home end pgdn 1 2 left right r q m d c i a x tab enter ? * A P / space z")
	for _, state := range []struct {
		name  string
		steps []step
	}{
		{"running", []step{pressing("2 o P"), batchStarted}},
		{"pending", []step{pressing("2 o P"), proposing(nil, rewordProposal("p-core", "Say it."))}},
	} {
		base, _ := played(polishModel(polishInventory()), state.steps...)
		for _, key := range append(stray, pasted("y")...) {
			t.Run(fmt.Sprintf("%s %q", state.name, termui.KeyName(key)), func(t *testing.T) {
				if m, effect := base.Update(key); effect != nil || !reflect.DeepEqual(m, base) {
					t.Fatalf("key changed the run: effect %+v, model %s", effect, summary(m))
				}
			})
		}
		t.Run(state.name+" clicks", func(t *testing.T) {
			for _, r := range base.frame(120, 34).Regions {
				m, effect := base.Clicked(middle(r), r.Row, 120, 34)
				if r.Row == 33 {
					want, wantEffect := base.Update(termui.KeyNamed(r.Click.Key))
					if !reflect.DeepEqual(m, want) || !reflect.DeepEqual(effect, wantEffect) {
						t.Fatalf("footer click on %q did not press its key", r.Click.Key)
					}
					continue
				}
				if effect != nil || !reflect.DeepEqual(m, base) {
					t.Fatalf("click on %+v changed the run", r)
				}
			}
		})
	}
}

func TestViewPolish(t *testing.T) {
	inventory := withDirective(polishInventory(), "p-kept", commitDirective)
	inventory = withDirective(inventory, "p-twin", "Prefix commit subjects with the issue reference when one exists, so the log links each change to its ticket.")
	notes := []preferences.AdviceEvent{}
	for i := 1; i <= 80; i++ {
		notes = append(notes, note(fmt.Sprintf("note line %d says something about the rules.\n", i)))
	}
	merge := mergeProposal("Format commit subjects as Refs #<n>: <message> when an issue exists.", "p-kept", "p-twin")
	merge.ScopeKind, merge.Reason = "global", longReason
	reword := rewordProposal("p-loud", "Name boolean helpers with a question prefix.")
	states := []struct {
		name    string
		steps   []step
		want    []string // each visible at every size
		wantNot []string // none visible at any size
	}{
		{"asking", []step{pressing("2 P")}, []string{"Polish rules", "Polish every scope?", "6 rules in 3 scopes", "claude-opus-5-6", "Yes", "No", "y yes"}, []string{"Polishing with"}},
		{"thinking", []step{pressing("2 o P"), batchStarted, noting(thinking(239))}, []string{"Polishing with " + testPolishAdviser, "global · 4 rules", "thinking… 239 tokens", "esc stop"}, []string{"call 1 of"}},
		{"long notes", []step{pressing("2 o P"), batchStarted, noting(notes...)}, []string{"Polishing with", "note line 80 says"}, nil},
		{"merge proposal", []step{pressing("2 o P"), noting(notes[:3]...), proposing(nil, merge, reword)}, []string{"Polished with " + testPolishAdviser, "· 1 of 2", "PROPOSAL  merge", "keep", "wording", "scope     global", "why       Both rules", "y apply", "e edit first", "n discard", "esc stop"}, []string{"note line", "Polishing with"}},
		{"reword proposal", []step{pressing("2 o P"), proposing(nil, merge, reword), pressing("n"), reloading(inventory, "", nil)}, []string{"✗ discarded", "· 2 of 2", "PROPOSAL  reword", "wording   Name boolean", "why       Drops the emphasis."}, []string{"keep  ", "scope  "}},
		{"nothing proposed", []step{pressing("2 o P"), noting(notes[:2]...), proposing(nil)}, []string{"Polishing with", "LEFT AS IS", "No change proposed for the 4", "any key continues"}, nil},
		{"failed call", []step{pressing("2 o P"), proposing(&preferences.CurationError{Message: "claude took longer than 5 minutes"})}, []string{"Polishing with", "claude took longer than 5 minutes", "any key continues"}, nil},
		{"finished", []step{pressing("2 o P"), proposing(nil, reword), pressing("y"), reloading(inventory, "Rule edited.", nil)}, []string{"Polish: 1 applied."}, []string{"PROPOSAL", "Polished with"}},
	}
	for _, state := range states {
		m, _ := played(polishModel(inventory), state.steps...)
		for _, size := range [][2]int{{120, 34}, {80, 24}, {60, 18}} {
			for _, color := range []bool{false, true} {
				width, height := size[0], size[1]
				t.Run(fmt.Sprintf("%s %dx%d color %v", state.name, width, height, color), func(t *testing.T) {
					m.color = color
					raw := m.View(width, height)
					lines := plainScreen(raw)
					if len(lines) != height {
						t.Fatalf("got %d lines, want %d", len(lines), height)
					}
					for i, line := range lines {
						if w := termui.TextWidth(line); w > width {
							t.Errorf("line %d is %d cells wide: %q", i, w, line)
						}
					}
					screen := strings.Join(lines, "\n")
					for _, want := range state.want {
						if !strings.Contains(screen, want) {
							t.Errorf("missing %q:\n%s", want, screen)
						}
					}
					for _, unwanted := range state.wantNot {
						if strings.Contains(screen, unwanted) {
							t.Errorf("unexpected %q:\n%s", unwanted, screen)
						}
					}
					if !color && foregroundColor.MatchString(strings.Join(raw, "")) {
						t.Errorf("colour codes with colour off")
					}
				})
			}
		}
	}
}

func TestViewPolishShowsTheCallOfSeveral(t *testing.T) {
	m, _ := played(polishModel(polishInventory()), pressing("2 o P"))
	m.resolve.polish.batches = append(m.resolve.polish.batches, m.resolve.polish.batches[0], m.resolve.polish.batches[0])
	m, _ = played(m, batchStarted, batchStarted)
	if screen := strings.Join(plainScreen(m.View(160, 34)), "\n"); !strings.Contains(screen, "Polishing with "+testPolishAdviser+" · 0s · call 2 of 3") {
		t.Fatalf("the title does not count the calls:\n%s", screen)
	}
}

func TestLoopPolishStreamsThenWalks(t *testing.T) {
	release := make(chan struct{})
	scopes := make(chan preferences.PolishScope, 1)
	curator := &polishingCurator{loopCurator: loopCurator{inventories: []preferences.Inventory{polishInventory()}}}
	curator.adviserLabel = testAdviser
	curator.polish = func(_ context.Context, scope preferences.PolishScope, progress func(preferences.AdviceEvent)) (preferences.PolishResult, error) {
		scopes <- scope
		progress(preferences.AdviceEvent{Kind: "batch"})
		progress(note("The loud rule shouts."))
		<-release
		return preferences.PolishResult{Proposals: []preferences.Advice{rewordProposal("p-loud", "Reworded loud.")}, Rules: 4}, nil
	}
	var out screenLog
	keyInput, result := running(curator, nil, &out)
	for _, key := range keys("2 o P") {
		keyInput <- key
	}
	out.waitFor(t, "The loud rule shouts.")
	out.waitFor(t, "Polishing with "+testPolishAdviser)
	if scope := <-scopes; scope != globalScope {
		t.Fatalf("polished %+v, want the scope the tab shows", scope)
	}
	close(release)
	out.waitFor(t, "PROPOSAL  reword")
	keyInput <- termui.Key{Rune: 'y'}
	out.waitFor(t, "Polish: 1 applied.")
	close(keyInput)
	finishedLoop(t, result)
	if want := []string{"EditRule p-loud{Reworded loud. [] <nil>}"}; !slices.Equal(curator.calls, want) {
		t.Fatalf("calls = %q, want %q", curator.calls, want)
	}
}

func TestLoopStopsThePolish(t *testing.T) {
	cancelled := make(chan error, 1)
	curator := &polishingCurator{loopCurator: loopCurator{inventories: []preferences.Inventory{polishInventory()}}}
	curator.adviserLabel = testAdviser
	curator.polish = func(ctx context.Context, _ preferences.PolishScope, progress func(preferences.AdviceEvent)) (preferences.PolishResult, error) {
		progress(preferences.AdviceEvent{Kind: "batch"})
		progress(thinking(7))
		<-ctx.Done()
		cancelled <- ctx.Err()
		return preferences.PolishResult{}, ctx.Err()
	}
	var out screenLog
	keyInput, result := running(curator, nil, &out)
	for _, key := range keys("2 o P") {
		keyInput <- key
	}
	out.waitFor(t, "thinking… 7 tokens")
	keyInput <- termui.Key{Name: "esc"}
	select {
	case err := <-cancelled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ctx err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("esc did not cancel the polish")
	}
	out.waitFor(t, "Polish stopped.")
	close(keyInput)
	finishedLoop(t, result)
	if len(curator.calls) != 0 {
		t.Fatalf("calls = %q", curator.calls)
	}
}

func TestAdvisingStorePolishAdviser(t *testing.T) {
	opusHigh := preferences.Adviser{Host: "claude", Model: "claude-opus-5-6", Effort: "high"}
	tests := []struct {
		name      string
		installed []string
		setting   config.PreferencesAdviser
		switched  *preferences.Adviser // M chooses it before the polish
		want      preferences.Adviser
		wantErr   string
	}{
		{name: "the polish defaults of the first CLI installed", installed: []string{"claude", "codex"}, want: opusHigh},
		{name: "the polish defaults of the only CLI installed", installed: []string{"codex"}, want: preferences.Adviser{Host: "codex", Model: "gpt-6.2-sol", Effort: "high"}},
		{
			name: "the setting's host, not its auto-resolve model", installed: []string{"claude", "codex"},
			setting: config.PreferencesAdviser{Host: "codex", Model: "gpt-6.1-sol", Effort: "low"}, want: preferences.Adviser{Host: "codex", Model: "gpt-6.2-sol", Effort: "high"},
		},
		{
			name: "the setting's polish model and effort", installed: []string{"claude"},
			setting: config.PreferencesAdviser{Host: "claude", Polish: config.AdviserModel{Model: "claude-fable-5-2", Effort: "medium"}}, want: preferences.Adviser{Host: "claude", Model: "claude-fable-5-2", Effort: "medium"},
		},
		{
			name: "after M switches the AI, the new AI's polish default and the effort that was set", installed: []string{"claude", "codex"},
			setting: config.PreferencesAdviser{Host: "claude", Polish: config.AdviserModel{Model: "claude-fable-5-2", Effort: "medium"}}, switched: &codexDefault,
			want: preferences.Adviser{Host: "codex", Model: "gpt-6.2-sol", Effort: "medium"},
		},
		{
			name: "after M switches the model only, the polish choice stays", installed: []string{"claude", "codex"},
			setting: config.PreferencesAdviser{Host: "claude", Polish: config.AdviserModel{Model: "claude-fable-5-2"}}, switched: &sonnetMedium,
			want: preferences.Adviser{Host: "claude", Model: "claude-fable-5-2", Effort: "high"},
		},
		{name: "after M on an unset setting", installed: []string{"claude", "codex"}, switched: &codexDefault, want: preferences.Adviser{Host: "codex", Model: "gpt-6.2-sol", Effort: "high"}},
		{name: "no CLI installed", wantErr: "no claude or codex CLI found"},
		{name: "the setting's CLI is not installed", installed: []string{"codex"}, setting: config.PreferencesAdviser{Host: "claude"}, wantErr: "claude is set in preferences_adviser but is not installed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var ran preferences.Adviser
			var scope preferences.PolishScope
			store := &advisingStore{
				installed: tc.installed, setting: tc.setting,
				save: func(config.AdviserUse, string, string, string) error { return nil },
				polish: func(_ context.Context, adviser preferences.Adviser, polished preferences.PolishScope, _ func(preferences.AdviceEvent)) (preferences.PolishResult, error) {
					ran, scope = adviser, polished
					return preferences.PolishResult{Rules: 3}, nil
				},
			}
			if tc.switched != nil {
				if err := store.SwitchAdviser(config.AdviserForResolve, *tc.switched); err != nil {
					t.Fatal(err)
				}
			}
			label, labelErr := store.PolishAdviserLabel()
			result, err := store.Polish(context.Background(), miloScope, nil)
			if tc.wantErr != "" {
				if err == nil || !strings.HasPrefix(err.Error(), tc.wantErr) || labelErr == nil || label != "" || ran != (preferences.Adviser{}) {
					t.Fatalf("err = %v, label %q %v, ran %+v; want %q and no run", err, label, labelErr, ran, tc.wantErr)
				}
				return
			}
			if err != nil || labelErr != nil || ran != tc.want || label != tc.want.Label() || scope != miloScope || result.Rules != 3 {
				t.Fatalf("ran %+v on %+v, label %q, err %v %v; want %+v", ran, scope, label, err, labelErr, tc.want)
			}
		})
	}
}

// polishStoreCurator is adviserCurator with the store's own Polish too.
type polishStoreCurator struct{ adviserCurator }

func (c polishStoreCurator) Polish(ctx context.Context, scope preferences.PolishScope, progress func(preferences.AdviceEvent)) (preferences.PolishResult, error) {
	return c.store.Polish(ctx, scope, progress)
}

func (c polishStoreCurator) PolishAdviserLabel() (string, error) { return c.store.PolishAdviserLabel() }

func TestLoopPolishesWithThePolishAdviserAfterASwitch(t *testing.T) {
	ran := make(chan preferences.Adviser, 2)
	store := &advisingStore{
		installed: []string{"claude", "codex"},
		adviser:   sonnetMedium,
		setting:   config.PreferencesAdviser{Host: "claude", Model: "claude-sonnet-5-6", Effort: "medium"},
		save:      func(config.AdviserUse, string, string, string) error { return nil },
		polish: func(_ context.Context, adviser preferences.Adviser, _ preferences.PolishScope, _ func(preferences.AdviceEvent)) (preferences.PolishResult, error) {
			ran <- adviser
			return preferences.PolishResult{Rules: 4}, nil
		},
	}
	curator := polishStoreCurator{adviserCurator{&loopCurator{inventories: []preferences.Inventory{polishInventory()}}, store}}
	var out screenLog
	keyInput, result := running(curator, nil, &out)
	out.waitFor(t, "M model")
	for _, key := range keys("2 o P") {
		keyInput <- key
	}
	out.waitFor(t, "Polishing with claude · claude-opus-5-6 · high")
	out.waitFor(t, "LEFT AS IS")
	for _, key := range keys("j M down enter down enter enter enter") {
		keyInput <- key
	}
	out.waitFor(t, "Auto resolve now uses codex · gpt-6.2-sol · medium; Polish uses codex · gpt-6.2-sol · high.")
	keyInput <- termui.Key{Rune: 'P'}
	out.waitFor(t, "Polishing with codex · gpt-6.2-sol · high")
	out.waitFor(t, "LEFT AS IS")
	close(keyInput)
	finishedLoop(t, result)
	if first, second := <-ran, <-ran; first.Label() != "claude · claude-opus-5-6 · high" || second.Label() != "codex · gpt-6.2-sol · high" {
		t.Fatalf("polished with %+v, then %+v", first, second)
	}
}

func TestPolishOffersLoginAsAutoResolveDoes(t *testing.T) {
	loginFailure := &preferences.CurationError{Code: "not_logged_in", Message: "claude is not logged in or its login expired; log in with `claude auth login`"}
	kept := rewordProposal("p-loud", "Reworded loud.")
	tests := []struct {
		name        string
		steps       []step
		wantLogin   bool
		wantMessage string // after l and a login that worked
		wantPending bool   // the walk of earlier proposals goes on
	}{
		{name: "a polish that is not logged in", steps: []step{pressing("2 o P"), proposing(loginFailure)}, wantLogin: true, wantMessage: "Logged in. Press P to polish again."},
		{name: "a login lost after some calls finished", steps: []step{pressing("2 o P"), proposing(loginFailure, kept)}, wantLogin: true, wantMessage: "Logged in. Press P to polish again.", wantPending: true},
		{name: "another failure", steps: []step{pressing("2 o P"), proposing(&preferences.CurationError{Code: "adviser_timeout", Message: "claude took longer than 5 minutes"})}},
		{name: "a proposal that could not be applied", steps: []step{pressing("2 o P"), proposing(nil, kept), pressing("y"), reloading(polishInventory(), "", loginFailure)}},
		{
			name: "auto resolve keeps its own hint", steps: []step{func(Model) (Model, *Effect) { return polishModel(fixtureInventory()), nil }, pressing("1 A"), deciding(preferences.Advice{}, loginFailure)},
			wantLogin: true, wantMessage: "Logged in. Press A to resolve the item again.",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := played(polishModel(polishInventory()), tc.steps...)
			footer := plainScreen(m.View(120, 34))[33]
			if hasHint := strings.Contains(footer, "l log in here"); hasHint != tc.wantLogin || m.resolve.canLogIn != tc.wantLogin {
				t.Fatalf("footer %q offers login = %v, want %v", footer, hasHint, tc.wantLogin)
			}
			next, effect := m.Update(termui.Key{Rune: 'l'})
			if gotLogin := effect != nil && effect.Kind == effectLogin; gotLogin != tc.wantLogin {
				t.Fatalf("l gave %+v, want login %v", effect, tc.wantLogin)
			}
			if !tc.wantLogin {
				return
			}
			next, _ = next.LoggedIn(nil)
			if next.message != tc.wantMessage || next.afterLogin != "" || (next.resolve.phase == resolvePending) != tc.wantPending {
				t.Fatalf("message %q, phase %d; want %q, pending %v", next.message, next.resolve.phase, tc.wantMessage, tc.wantPending)
			}
		})
	}
}

// The tab's own actions sit on the footer's global side, which gives way
// first: help and quit stay, and what is dropped is still in help and in
// the actions menu.
func TestRulesTabActionsStayReachableWhenTheFooterDropsThem(t *testing.T) {
	m, _ := press(polishModel(polishInventory()), keys("2"))
	tabWide := []struct{ hint, menu string }{{"n new rule", "New rule [n]"}, {"P polish", "Polish: all scopes [P]"}, {"M model", "AI and model [M]"}}
	opened, _ := press(m, keys("enter"))
	rows := menuRows(opened)
	asked, _ := press(m, keys("?"))
	help := strings.Join(plainScreen(asked.View(120, 40)), "\n")
	for _, action := range tabWide {
		if !slices.Contains(rows, action.menu) || !strings.Contains(help, action.hint) {
			t.Errorf("%q is in the menu %v, in help %v", action.hint, slices.Contains(rows, action.menu), strings.Contains(help, action.hint))
		}
	}
	for _, tc := range []struct {
		width   int
		want    []string
		dropped bool // the tab's actions do not fit
	}{
		{240, []string{"n new rule   P polish   M model   ←→ tabs   N maintain now", "? help   q quit"}, false},
		{120, []string{"enter actions", "? help   q quit"}, true},
		{80, []string{"enter actions", "? help   q quit"}, true},
		{60, []string{"enter actions", "? help   q quit"}, true},
		{30, []string{"q quit"}, true},
	} {
		lines := plainScreen(m.View(tc.width, 24))
		footer := lines[len(lines)-1]
		for _, want := range tc.want {
			if !strings.Contains(footer, want) {
				t.Errorf("width %d: footer %q lacks %q", tc.width, footer, want)
			}
		}
		if dropped := !strings.Contains(footer, "P polish"); dropped != tc.dropped {
			t.Errorf("width %d: footer %q drops polish = %v, want %v", tc.width, footer, dropped, tc.dropped)
		}
	}
}
