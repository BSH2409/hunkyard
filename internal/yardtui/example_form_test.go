package yardtui

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

var (
	shownExample    = preferences.RuleExample{Prefer: "has_billing_enabled?", Avoid: "billing_enabled?"}
	proposedExample = preferences.RuleExample{Prefer: "can_publish?", Avoid: "publishable?"}
	exampleSizes    = [][2]int{{120, 34}, {80, 24}, {60, 18}}
)

// exampleInventory has, on the Rules tab, r-plain, r-shown (with an
// example and what the developer said) and r-twin, then an imported rule;
// the suggestions are r-shown and r-twin as duplicates, then an observation.
func exampleInventory() preferences.Inventory {
	shown := fixtureRule("r-shown", "active", "global", "", "naming")
	shown.Example = &shownExample
	shown.Examples = []string{"call them has something"}
	imported := fixtureRule("r-imported", "active", "global", "", "security")
	imported.Origin, imported.IsEditable = "team_pack", false
	return preferences.Inventory{
		Rules:        []preferences.InventoryRule{fixtureRule("r-plain", "active", "global", "", "naming"), shown, fixtureRule("r-twin", "active", "global", "", "naming"), imported},
		Observations: []preferences.InventoryObservation{{ID: "obs-1", Source: "claude", Excerpt: "name booleans with has", SuggestedSurfaces: []string{"naming"}}},
		Suggestions: []preferences.Suggestion{
			{Kind: "duplicate", Key: "duplicate:1", RuleIDs: []string{"r-shown", "r-twin"}, RetainID: "r-shown", Reason: "These 2 rules say the same thing."},
			{Kind: "observation", Key: "observation:1", RuleIDs: []string{}, ObservationID: "obs-1", Reason: "A captured observation is waiting."},
		},
		Surfaces: fixtureSurfaces,
	}
}

func backspaces(count int) []termui.Key {
	return slices.Repeat([]termui.Key{{Name: "backspace"}}, count)
}

func exampleEdit(id string, example preferences.RuleExample) *Effect {
	return &Effect{Kind: effectEdit, RuleID: id, Edit: preferences.RuleEdit{Example: &example}}
}

func TestExampleForm(t *testing.T) {
	tests := []struct {
		name               string
		keys               []termui.Key
		wantStep           formStep
		wantInput, message string
		want               *Effect
	}{
		{name: "a rule without one starts on prefer", keys: keys("2 E"), wantStep: stepPrefer},
		{name: "a rule with one asks first", keys: keys("2 j E"), wantStep: stepExampleChoice, wantInput: shownExample.Prefer},
		{name: "changing prefills prefer", keys: keys("2 j E enter"), wantStep: stepPrefer, wantInput: shownExample.Prefer},
		{name: "then avoid", keys: keys("2 j E enter enter"), wantStep: stepAvoid, wantInput: shownExample.Avoid},
		{name: "set", keys: slices.Concat(keys("2 E"), typed("has_x?"), keys("enter"), typed("x?"), keys("enter")), want: exampleEdit("r-plain", preferences.RuleExample{Prefer: "has_x?", Avoid: "x?"})},
		{name: "replace", keys: slices.Concat(keys("2 j E enter"), backspaces(20), typed("can_x?"), keys("enter enter")), want: exampleEdit("r-shown", preferences.RuleExample{Prefer: "can_x?", Avoid: shownExample.Avoid})},
		{name: "remove", keys: keys("2 j E j enter"), want: exampleEdit("r-shown", preferences.RuleExample{})},
		{name: "cancel", keys: keys("2 j E enter esc")},
		{name: "an empty side", keys: keys("2 E enter"), wantStep: stepPrefer, message: "The prefer side cannot be empty."},
		{name: "an empty avoid side", keys: slices.Concat(keys("2 E"), typed("a"), keys("enter enter")), wantStep: stepAvoid, message: "The avoid side cannot be empty."},
		{name: "a side too long", keys: slices.Concat(keys("2 E"), typed(strings.Repeat("x", 161)), keys("enter")), wantStep: stepPrefer, wantInput: strings.Repeat("x", 161), message: "The prefer side can be at most 160 characters."},
		{name: "an imported rule", keys: keys("2 j j j E"), message: readOnlyMessage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, effect := press(NewModel(exampleInventory()), tt.keys)
			if !reflect.DeepEqual(effect, tt.want) {
				t.Fatalf("effect = %+v, want %+v", effect, tt.want)
			}
			wantKind := formExample
			if tt.wantStep == "" {
				wantKind = ""
			}
			if m.form.kind != wantKind || m.form.step != tt.wantStep || m.form.input != tt.wantInput || m.message != tt.message {
				t.Fatalf("form %q step %q input %q message %q; want %q %q %q", m.form.kind, m.form.step, m.form.input, m.message, tt.wantStep, tt.wantInput, tt.message)
			}
		})
	}
}

func TestExampleFormView(t *testing.T) {
	tests := []struct {
		name string
		keys []termui.Key
		want []string
	}{
		{"choice", keys("2 j E"), []string{"Example · change or remove?", "▸ Change the example", "Remove the example"}},
		{"prefer with its counter", slices.Concat(keys("2 E"), typed("has_x?")), []string{"Example · the way the rule asks for", "prefer: has_x?█", "6/160"}},
		{"avoid with its counter", keys("2 j E enter enter"), []string{"Example · the way the rule replaces", "avoid: billing_enabled?█", "16/160"}},
	}
	for _, tt := range tests {
		for _, size := range exampleSizes {
			t.Run(fmt.Sprintf("%s %dx%d", tt.name, size[0], size[1]), func(t *testing.T) {
				m, _ := press(NewModel(exampleInventory()), tt.keys)
				assertScreen(t, m, size, tt.want, nil)
			})
		}
	}
}

// assertScreen checks that every line fits and that the screen shows want
// and none of wantNot.
func assertScreen(t *testing.T, m Model, size [2]int, want, wantNot []string) {
	t.Helper()
	screen := plainScreen(m.View(size[0], size[1]))
	for i, ln := range screen {
		if termui.TextWidth(ln) > size[0] {
			t.Errorf("line %d is %d cells wide", i, termui.TextWidth(ln))
		}
	}
	joined := strings.Join(screen, "\n")
	for _, text := range want {
		if !strings.Contains(joined, text) {
			t.Errorf("screen lacks %q:\n%s", text, joined)
		}
	}
	for _, text := range wantNot {
		if strings.Contains(joined, text) {
			t.Errorf("screen has %q:\n%s", text, joined)
		}
	}
}

func TestRuleDetailShowsTheExample(t *testing.T) {
	for _, size := range exampleSizes {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			m, _ := press(NewModel(exampleInventory()), keys("2 j"))
			assertScreen(t, m, size, []string{"prefer    has_billing_enabled?", "avoid     billing_enabled?"}, []string{"example   call them"})
		})
	}
	m, _ := press(NewModel(exampleInventory()), keys("2 j"))
	assertScreen(t, m, [2]int{120, 34}, []string{"said      call them has something"}, nil)
	m, _ = press(NewModel(exampleInventory()), keys("2"))
	assertScreen(t, m, [2]int{120, 34}, nil, []string{"prefer    ", "avoid     "})
}

func TestProposalBlocksShowTheExample(t *testing.T) {
	merge := advice("duplicate:1", "merge", "rule=r-shown")
	merge.Example = &proposedExample
	dropped := advice("duplicate:1", "merge", "rule=r-shown")
	dropped.ExampleDropped = "example dropped: the prefer side of the example must be one line."
	polished := preferences.Advice{Action: "example", RuleID: "r-shown", Example: &proposedExample, Reason: "Shows the pattern."}
	removed := preferences.Advice{Action: "example", RuleID: "r-shown", Example: &preferences.RuleExample{}, Reason: "The rule is plain."}
	tests := []struct {
		name  string
		steps []step
		want  []string
	}{
		{"auto resolve", []step{pressing("1 A"), deciding(merge, nil)}, []string{"PROPOSAL  merge", "prefer    can_publish?", "avoid     publishable?"}},
		{"auto resolve with an example dropped", []step{pressing("1 A"), deciding(dropped, nil)}, []string{"PROPOSAL  merge", "example dropped: the prefer side"}},
		{"polish", []step{pressing("2 P"), proposing(nil, polished)}, []string{"PROPOSAL  example", "prefer    can_publish?", "avoid     publishable?", "e edit first"}},
		{"polish removing", []step{pressing("2 P"), proposing(nil, removed)}, []string{"PROPOSAL  example", "example   removed"}},
	}
	for _, tt := range tests {
		for _, size := range exampleSizes {
			t.Run(fmt.Sprintf("%s %dx%d", tt.name, size[0], size[1]), func(t *testing.T) {
				m, _ := played(polishModel(exampleInventory()), tt.steps...)
				assertScreen(t, m, size, tt.want, nil)
			})
		}
	}
}

func TestEditFirstAddsTheExampleSteps(t *testing.T) {
	reword := rewordProposal("r-plain", "Start boolean names with has.")
	reword.Example = &proposedExample
	rewordRemoving := rewordProposal("r-shown", "Start boolean names with has.")
	rewordRemoving.Example = &preferences.RuleExample{}
	exampleOnly := preferences.Advice{Action: "example", RuleID: "r-plain", Example: &proposedExample}
	removal := preferences.Advice{Action: "example", RuleID: "r-shown", Example: &preferences.RuleExample{}}
	merge := advice("duplicate:1", "merge", "rule=r-shown")
	merge.Example = &proposedExample
	create := advice("observation:1", "create", "directive=Name booleans with has.", "scope=global", "surfaces=naming")
	create.Example = &proposedExample
	tests := []struct {
		name  string
		steps []step
		check func(Model) string
		want  *Effect
	}{
		{name: "a reword asks prefer after the wording", steps: []step{pressing("2 P"), proposing(nil, reword), pressing("e enter")},
			check: func(m Model) string {
				return complaint(m.form.kind == formEdit && m.form.step == stepPrefer && m.form.input == proposedExample.Prefer, "form %q step %q input %q", m.form.kind, m.form.step, m.form.input)
			}},
		{name: "a reword with its example", steps: []step{pressing("2 P"), proposing(nil, reword), pressing("e enter enter enter")},
			want: &Effect{Kind: effectEdit, RuleID: "r-plain", Edit: preferences.RuleEdit{Directive: "Start boolean names with has.", Example: &proposedExample}}},
		{name: "a reword removing the example asks nothing more", steps: []step{pressing("2 P"), proposing(nil, rewordRemoving), pressing("e enter")},
			want: &Effect{Kind: effectEdit, RuleID: "r-shown", Edit: preferences.RuleEdit{Directive: "Start boolean names with has.", Example: &preferences.RuleExample{}}}},
		{name: "an example proposal opens on prefer", steps: []step{pressing("2 P"), proposing(nil, exampleOnly), pressing("e")},
			check: func(m Model) string {
				return complaint(m.form.kind == formExample && m.form.step == stepPrefer && m.form.input == proposedExample.Prefer, "form %q step %q input %q", m.form.kind, m.form.step, m.form.input)
			}},
		{name: "an example proposal", steps: []step{pressing("2 P"), proposing(nil, exampleOnly), pressing("e enter enter")}, want: exampleEdit("r-plain", proposedExample)},
		{name: "a removal opens on remove", steps: []step{pressing("2 P"), proposing(nil, removal), pressing("e enter")}, want: exampleEdit("r-shown", preferences.RuleExample{})},
		{name: "a merge shows the example before confirming", steps: []step{pressing("1 A"), deciding(merge, nil), pressing("e enter enter enter enter enter")},
			check: func(m Model) string {
				lines := strings.Join(plainScreen(m.View(120, 34)), "\n")
				return complaint(m.form.step == stepConfirm && strings.Contains(lines, "prefer    can_publish?"), "step %q screen:\n%s", m.form.step, lines)
			}},
		{name: "a merge", steps: []step{pressing("1 A"), deciding(merge, nil), pressing("e enter enter enter enter enter y")},
			want: &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "r-shown", MergedIDs: []string{"r-twin"}, Example: &proposedExample}}},
		{name: "a create", steps: []step{pressing("1 j A"), deciding(create, nil), pressing("e enter enter enter enter enter y")},
			want: &Effect{Kind: effectCreate, ObservationID: "obs-1", NewRule: preferences.ObservationRule{ObservationID: "obs-1", Directive: "Name booleans with has.", ScopeKind: "global", Surfaces: []string{"naming"}, Example: &proposedExample}}},
		{name: "cancelling returns to the proposal", steps: []step{pressing("2 P"), proposing(nil, reword), pressing("e enter esc")},
			check: func(m Model) string {
				return complaint(m.form.kind == "" && m.resolve.phase == resolvePending, "form %q phase %d", m.form.kind, m.resolve.phase)
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, effects := played(polishModel(exampleInventory()), tt.steps...)
			if tt.check != nil {
				if problem := tt.check(m); problem != "" {
					t.Fatal(problem)
				}
				return
			}
			if len(effects) == 0 || !reflect.DeepEqual(&effects[len(effects)-1], tt.want) {
				t.Fatalf("effects = %+v, want last %+v", effects, tt.want)
			}
		})
	}
}

func TestEffectsCarryTheExample(t *testing.T) {
	inventory := exampleInventory()
	merge := advice("duplicate:1", "merge", "rule=r-shown")
	merge.Example = &proposedExample
	create := advice("observation:1", "create", "directive=Name booleans with has.", "scope=global", "surfaces=naming")
	create.Example = &proposedExample
	reword := rewordProposal("r-plain", "Start boolean names with has.")
	reword.Example = &proposedExample
	tests := []struct {
		name   string
		advice preferences.Advice
		want   *Effect
	}{
		{"auto resolve merge", merge, &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "r-shown", MergedIDs: []string{"r-twin"}, Example: &proposedExample}}},
		{"auto resolve create", create, &Effect{Kind: effectCreate, ObservationID: "obs-1", NewRule: preferences.ObservationRule{ObservationID: "obs-1", Directive: "Name booleans with has.", ScopeKind: "global", Surfaces: []string{"naming"}, Example: &proposedExample}}},
		{"polish reword", reword, &Effect{Kind: effectEdit, RuleID: "r-plain", Edit: preferences.RuleEdit{Directive: "Start boolean names with has.", Example: &proposedExample}}},
		{"polish example", preferences.Advice{Action: "example", RuleID: "r-shown", Example: &preferences.RuleExample{}}, exampleEdit("r-shown", preferences.RuleExample{})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := adviceEffect(tt.advice, inventory); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("effect = %+v, want %+v", got, tt.want)
			}
		})
	}
	curator := &fakeCurator{}
	if _, err := Execute(curator, *exampleEdit("r-shown", proposedExample)); err != nil {
		t.Fatal(err)
	}
	if want := []string{"EditRule r-shown{ [] prefer can_publish? / avoid publishable?}"}; !slices.Equal(curator.calls, want) {
		t.Fatalf("calls = %q, want %q", curator.calls, want)
	}
}
