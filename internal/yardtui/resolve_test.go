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

const testAdviser = "claude · claude-haiku-5-5"

func advisedModel(inventory preferences.Inventory) Model {
	m := NewModel(inventory)
	m.adviserLabel = testAdviser
	return m
}

// step is one input to the model: a key, an event from the call, its end,
// or the loop's reload after an effect.
type step func(Model) (Model, *Effect)

func pressing(tokens string) step {
	return func(m Model) (Model, *Effect) { return press(m, keys(tokens)) }
}

func noting(events ...preferences.AdviceEvent) step {
	return func(m Model) (Model, *Effect) { return m.AdviceProgress(events...) }
}

func deciding(advice preferences.Advice, err error) step {
	return func(m Model) (Model, *Effect) { return m.AdviceFinished(advice, err) }
}

// reloading is the loop applying an effect and reading inventory again.
func reloading(inventory preferences.Inventory, status string, err error) step {
	return func(m Model) (Model, *Effect) { return m.Loaded(inventory, status, err) }
}

// played runs steps and returns the model and every effect asked for.
func played(m Model, steps ...step) (Model, []Effect) {
	effects := []Effect{}
	for _, s := range steps {
		var effect *Effect
		if m, effect = s(m); effect != nil {
			effects = append(effects, *effect)
		}
	}
	return m, effects
}

func advice(key, action string, fields ...string) preferences.Advice {
	a := preferences.Advice{SuggestionKey: key, Action: action, Reason: "Because " + action + " fits."}
	for _, field := range fields {
		name, value, _ := strings.Cut(field, "=")
		switch name {
		case "rule":
			a.RuleID = value
		case "directive":
			a.Directive = value
		case "scope":
			a.ScopeKind, a.RepoKey, _ = strings.Cut(value, ":")
		case "surfaces":
			a.Surfaces = strings.Split(value, ",")
		case "reason":
			a.Reason = value
		}
	}
	return a
}

func advise(key string) Effect { return Effect{Kind: effectAdvise, SuggestionKey: key} }

// without is inventory without the suggestion key, as after it is settled.
func without(inventory preferences.Inventory, key string) preferences.Inventory {
	inventory.Suggestions = slices.DeleteFunc(slices.Clone(inventory.Suggestions), func(s preferences.Suggestion) bool { return s.Key == key })
	return inventory
}

func TestAdviceEffect(t *testing.T) {
	inventory := fixtureInventory()
	merge := func(fields ...string) preferences.Advice {
		return advice("duplicate:1", "merge", append([]string{"rule=r-dup2"}, fields...)...)
	}
	tests := []struct {
		name   string
		advice preferences.Advice
		want   *Effect
	}{
		{"merge as is", merge(), &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "r-dup2", MergedIDs: []string{"r-dup1"}}}},
		{"merge with the kept wording and scope", merge("directive=Directive of r-dup2", "scope=repository:"+repoB), &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "r-dup2", MergedIDs: []string{"r-dup1"}}}},
		{"merge with new wording", merge("directive=Run the tests."), &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "r-dup2", MergedIDs: []string{"r-dup1"}, Directive: "Run the tests."}}},
		{"merge with a new scope", merge("scope=global"), &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "r-dup2", MergedIDs: []string{"r-dup1"}, ScopeKind: "global"}}},
		{"merge keeping the first", advice("duplicate:1", "merge", "rule=r-dup1"), &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "r-dup1", MergedIDs: []string{"r-dup2"}}}},
		{"separate", advice("duplicate:1", "separate"), &Effect{Kind: effectSeparate, RuleIDs: []string{"r-dup1", "r-dup2"}}},
		{"resolve", advice("conflict:1", "resolve", "rule=r-conf2"), &Effect{Kind: effectResolve, RuleID: "r-conf2"}},
		{"accept", advice("stale_candidate:1", "accept", "rule=r-cand"), &Effect{Kind: effectAccept, RuleID: "r-cand"}},
		{"retire", advice("stale_candidate:1", "retire", "rule=r-cand"), &Effect{Kind: effectRetire, RuleID: "r-cand"}},
		{"ignore", advice("observation:1", "ignore"), &Effect{Kind: effectIgnore, ObservationID: "obs-1"}},
		{
			"create in the repository", advice("observation:1", "create", "directive=Indent with tabs.", "scope=repository:"+repoA, "surfaces=naming,ruby"),
			&Effect{Kind: effectCreate, ObservationID: "obs-1", NewRule: preferences.ObservationRule{ObservationID: "obs-1", Directive: "Indent with tabs.", ScopeKind: "repository", RepoKey: repoA, Surfaces: []string{"naming", "ruby"}}},
		},
		{
			"create global", advice("observation:1", "create", "directive=Indent with tabs.", "scope=global", "surfaces=ruby"),
			&Effect{Kind: effectCreate, ObservationID: "obs-1", NewRule: preferences.ObservationRule{ObservationID: "obs-1", Directive: "Indent with tabs.", ScopeKind: "global", Surfaces: []string{"ruby"}}},
		},
		{"leave", advice("duplicate:1", "leave"), nil},
		{"a vanished item", advice("duplicate:9", "separate"), nil},
		{"a vanished kept rule", advice("duplicate:1", "merge", "rule=r-gone"), nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := adviceEffect(tc.advice, inventory); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("effect = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestResolve(t *testing.T) {
	inventory := fixtureInventory()
	mergeAdvice := advice("duplicate:1", "merge", "rule=r-dup2", "directive=Run the whole suite.", "scope=repository:"+repoA)
	createAdvice := advice("observation:1", "create", "directive=Indent with tabs.", "scope=global", "surfaces=naming,testing")
	onDuplicate := pressing("1 j A")
	tests := []struct {
		name        string
		noAdviser   bool
		steps       []step
		wantEffects []Effect
		check       func(Model) string // a complaint, or ""
	}{
		{
			name: "A starts a call on the selected item", steps: []step{onDuplicate},
			wantEffects: []Effect{advise("duplicate:1")},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveRunning && m.suggestionCursor == 1 && !m.resolve.all, "phase %d cursor %d", m.resolve.phase, m.suggestionCursor)
			},
		},
		{
			name: "without an adviser A says why and starts nothing", noAdviser: true, steps: []step{onDuplicate},
			check: func(m Model) string {
				footer := stripANSI(m.View(120, 34)[33])
				return complaint(m.resolve.phase == resolveOff && strings.Contains(footer, "no claude or codex CLI found"), "phase %d footer %q", m.resolve.phase, footer)
			},
		},
		{
			name: "notes and thinking totals accumulate in order",
			steps: []step{onDuplicate, noting(preferences.AdviceEvent{Kind: "thinking", Tokens: 12}), noting(preferences.AdviceEvent{Kind: "thinking", Tokens: 239}),
				noting(preferences.AdviceEvent{Kind: "note", Text: "Rule one says "}, preferences.AdviceEvent{Kind: "note", Text: "tests.\nRule two"}), noting(preferences.AdviceEvent{Kind: "note", Text: " agrees."})},
			wantEffects: []Effect{advise("duplicate:1")},
			check: func(m Model) string {
				return complaint(m.resolve.notes == "Rule one says tests.\nRule two agrees." && m.resolve.tokens == 239, "notes %q tokens %d", m.resolve.notes, m.resolve.tokens)
			},
		},
		{
			name: "the title counts the seconds", steps: []step{onDuplicate, func(m Model) (Model, *Effect) { return m.Elapsed(12) }},
			wantEffects: []Effect{advise("duplicate:1")},
			check: func(m Model) string {
				title := plainScreen(m.View(120, 34))[2]
				return complaint(strings.HasSuffix(strings.TrimSpace(title), "Resolving with "+testAdviser+" · 12s"), "title %q", title)
			},
		},
		{
			name: "an auto-apply decision applies at once and stays on screen", steps: []step{onDuplicate, deciding(advice("duplicate:1", "separate"), nil), reloading(without(inventory, "duplicate:1"), "Rules kept separate.", nil)},
			wantEffects: []Effect{advise("duplicate:1"), {Kind: effectSeparate, RuleIDs: []string{"r-dup1", "r-dup2"}}},
			check: func(m Model) string {
				screen := strings.Join(plainScreen(m.View(120, 34)), "\n")
				return complaint(m.resolve.phase == resolveShown && strings.Contains(screen, "APPLIED  keep separate") && strings.Contains(screen, "any key continues") && !strings.Contains(screen, "✓"), "phase %d:\n%s", m.resolve.phase, screen)
			},
		},
		{
			name: "the next key only dismisses an applied result", steps: []step{onDuplicate, deciding(advice("duplicate:1", "separate"), nil), reloading(inventory, "", nil), pressing("j")},
			wantEffects: []Effect{advise("duplicate:1"), {Kind: effectSeparate, RuleIDs: []string{"r-dup1", "r-dup2"}}},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveOff && m.suggestionCursor == 1 && m.message == "", "phase %d cursor %d message %q", m.resolve.phase, m.suggestionCursor, m.message)
			},
		},
		{
			name: "a merge waits", steps: []step{onDuplicate, deciding(mergeAdvice, nil)},
			wantEffects: []Effect{advise("duplicate:1")},
			check: func(m Model) string {
				footer := stripANSI(m.View(120, 34)[33])
				return complaint(m.resolve.phase == resolvePending && strings.HasPrefix(footer, " y apply   e edit first   n discard   esc stop"), "phase %d footer %q", m.resolve.phase, footer)
			},
		},
		{
			name: "y applies the proposal", steps: []step{onDuplicate, deciding(mergeAdvice, nil), pressing("y"), reloading(without(inventory, "duplicate:1"), "Rules merged.", nil)},
			wantEffects: []Effect{advise("duplicate:1"), {Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "r-dup2", MergedIDs: []string{"r-dup1"}, Directive: "Run the whole suite.", ScopeKind: "repository", RepoKey: repoA}}},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveOff && m.message == "Rules merged.", "phase %d message %q", m.resolve.phase, m.message)
			},
		},
		{
			name: "n discards", steps: []step{onDuplicate, deciding(mergeAdvice, nil), pressing("n")},
			wantEffects: []Effect{advise("duplicate:1")},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveOff && m.message == "Proposal discarded.", "phase %d message %q", m.resolve.phase, m.message)
			},
		},
		{
			name: "e opens the merge form at the proposed rule", steps: []step{onDuplicate, deciding(mergeAdvice, nil), pressing("e")},
			wantEffects: []Effect{advise("duplicate:1")},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveEditing && m.form.kind == formMerge && m.form.step == stepRetained && m.form.members[m.form.choice] == "r-dup2", "phase %d form %+v", m.resolve.phase, m.form)
			},
		},
		{
			name: "the merge form has the proposed wording and scope", steps: []step{onDuplicate, deciding(mergeAdvice, nil), pressing("e enter")},
			wantEffects: []Effect{advise("duplicate:1")},
			check: func(m Model) string {
				return complaint(m.form.step == stepText && m.form.input == "Run the whole suite." && m.form.scope == scope{"repository", repoA}, "form %+v", m.form)
			},
		},
		{
			name: "the merge form selects the proposed scope", steps: []step{onDuplicate, deciding(mergeAdvice, nil), pressing("e enter enter")},
			wantEffects: []Effect{advise("duplicate:1")},
			check: func(m Model) string {
				return complaint(m.form.step == stepScope && m.form.scopes[m.form.choice] == scope{"repository", repoA}, "form %+v", m.form)
			},
		},
		{
			name: "finishing the edited merge applies it", steps: []step{onDuplicate, deciding(mergeAdvice, nil), pressing("e enter backspace backspace backspace backspace backspace backspace"), pressing("enter enter y"), reloading(inventory, "Rules merged.", nil)},
			wantEffects: []Effect{advise("duplicate:1"), {Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "r-dup2", MergedIDs: []string{"r-dup1"}, Directive: "Run the whole", ScopeKind: "repository", RepoKey: repoA}}},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveOff && m.message == "Rules merged.", "phase %d message %q", m.resolve.phase, m.message)
			},
		},
		{
			name: "cancelling the form returns to the proposal", steps: []step{onDuplicate, deciding(mergeAdvice, nil), pressing("e enter esc")},
			wantEffects: []Effect{advise("duplicate:1")},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolvePending && m.form.kind == "" && m.resolve.advice.Action == "merge", "phase %d form %q", m.resolve.phase, m.form.kind)
			},
		},
		{
			name: "declining the form returns to the proposal", steps: []step{onDuplicate, deciding(mergeAdvice, nil), pressing("e enter enter enter n")},
			wantEffects: []Effect{advise("duplicate:1")},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolvePending && m.form.kind == "" && m.message == "", "phase %d form %q message %q", m.resolve.phase, m.form.kind, m.message)
			},
		},
		{
			name: "e opens the create form with the proposal", steps: []step{pressing("1 j j A"), deciding(createAdvice, nil), pressing("e")},
			wantEffects: []Effect{advise("observation:1")},
			check: func(m Model) string {
				return complaint(m.form.kind == formCreate && m.form.input == "Indent with tabs." && m.form.scopes[m.form.choice] == scope{kind: "global"} && slices.Equal(m.form.checked, []string{"naming", "testing"}), "form %+v", m.form)
			},
		},
		{
			name: "e is not offered on a keep one", steps: []step{pressing("1 A"), deciding(advice("conflict:1", "resolve", "rule=r-conf1"), nil), pressing("e")},
			wantEffects: []Effect{advise("conflict:1")},
			check: func(m Model) string {
				footer := stripANSI(m.View(120, 34)[33])
				return complaint(m.resolve.phase == resolvePending && m.form.kind == "" && !strings.Contains(footer, "edit first"), "phase %d footer %q", m.resolve.phase, footer)
			},
		},
		{
			name: "leave applies nothing and stays on screen", steps: []step{onDuplicate, deciding(advice("duplicate:1", "leave"), nil)},
			wantEffects: []Effect{advise("duplicate:1")},
			check: func(m Model) string {
				screen := strings.Join(plainScreen(m.View(120, 34)), "\n")
				return complaint(m.resolve.phase == resolveShown && strings.Contains(screen, "LEFT AS IS") && strings.Contains(screen, "Because leave fits."), "phase %d:\n%s", m.resolve.phase, screen)
			},
		},
		{
			name: "an engine error shows its sentence", steps: []step{onDuplicate, deciding(preferences.Advice{}, &preferences.CurationError{Code: "not_logged_in", Message: "claude is not logged in or its login expired; log in with `claude auth login`"})},
			wantEffects: []Effect{advise("duplicate:1")},
			check: func(m Model) string {
				screen := strings.Join(plainScreen(m.View(120, 34)), "\n")
				return complaint(m.resolve.phase == resolveShown && strings.Contains(screen, "claude is not logged in or its login expired") && strings.Contains(screen, "log in with"), "phase %d:\n%s", m.resolve.phase, screen)
			},
		},
		{
			name: "a refused apply shows the refusal", steps: []step{onDuplicate, deciding(advice("duplicate:1", "separate"), nil), reloading(inventory, "", &preferences.CurationError{Message: "These rules changed; reload."})},
			wantEffects: []Effect{advise("duplicate:1"), {Kind: effectSeparate, RuleIDs: []string{"r-dup1", "r-dup2"}}},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveShown && m.resolve.failure == "These rules changed; reload.", "phase %d failure %q", m.resolve.phase, m.resolve.failure)
			},
		},
		{
			name: "esc during a call stops it", steps: []step{onDuplicate, pressing("esc")},
			wantEffects: []Effect{advise("duplicate:1"), {Kind: effectStopAdvice}},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveOff && m.message == stoppedMessage, "phase %d message %q", m.resolve.phase, m.message)
			},
		},
		{
			name: "a decision after esc is ignored", steps: []step{onDuplicate, pressing("esc"), deciding(advice("duplicate:1", "separate"), nil)},
			wantEffects: []Effect{advise("duplicate:1"), {Kind: effectStopAdvice}},
		},
		{
			name: "A on the Rules tab does nothing", steps: []step{pressing("2 A")},
			check: func(m Model) string {
				return complaint(m.message == "A does nothing here; press ? for help.", "message %q", m.message)
			},
		},
		{
			name: "* on the Rules tab does nothing", steps: []step{pressing("2 *")},
			check: func(m Model) string {
				return complaint(m.message == "* does nothing here; press ? for help.", "message %q", m.message)
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := advisedModel(inventory)
			if tc.noAdviser {
				m.adviserLabel, m.adviserProblem = "", "no claude or codex CLI found; install one or set preferences_maintenance in ~/.hunkyard.config.json"
			}
			m, effects := played(m, tc.steps...)
			if want := append([]Effect{}, tc.wantEffects...); !reflect.DeepEqual(effects, want) {
				t.Fatalf("effects = %+v, want %+v", effects, tc.wantEffects)
			}
			if tc.check != nil {
				if problem := tc.check(m); problem != "" {
					t.Fatal(problem)
				}
			}
		})
	}
}

func complaint(ok bool, format string, args ...any) string {
	if ok {
		return ""
	}
	return fmt.Sprintf(format, args...)
}

func TestResolveIgnoresStrayInput(t *testing.T) {
	stray := keys("j k up down home end pgdn 1 2 left right r q m d c i a x tab enter ? * A / space z")
	for _, state := range []struct {
		name  string
		steps []step
	}{
		{"running", []step{pressing("1 j A")}},
		{"pending", []step{pressing("1 j A"), deciding(advice("duplicate:1", "merge", "rule=r-dup2"), nil)}},
		{"pending keep one", []step{pressing("1 A"), deciding(advice("conflict:1", "resolve", "rule=r-conf1"), nil), pressing("e")}},
	} {
		base, _ := played(advisedModel(fixtureInventory()), state.steps...)
		for _, key := range append(stray, pasted("y")...) {
			t.Run(fmt.Sprintf("%s %q", state.name, termui.KeyName(key)), func(t *testing.T) {
				if m, effect := base.Update(key); effect != nil || !reflect.DeepEqual(m, base) {
					t.Fatalf("key changed the run: effect %+v, model %s", effect, summary(m))
				}
			})
		}
		t.Run(state.name+" clicks", func(t *testing.T) {
			f := base.frame(120, 34)
			for _, r := range f.Regions {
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
			if m, effect := base.Scrolled(5, 3, 1, 120, 34); effect != nil || !reflect.DeepEqual(m, base) {
				t.Fatal("the wheel changed the run")
			}
		})
	}
}

func TestResolveFooterHintsAreClickable(t *testing.T) {
	m, _ := played(advisedModel(fixtureInventory()), pressing("1 j A"), deciding(advice("duplicate:1", "merge", "rule=r-dup2"), nil))
	f := m.frame(120, 34)
	for _, key := range []string{"y", "e", "n", "esc"} {
		r, ok := regionWith(f, termui.Click{Kind: termui.ClickKey, Key: key})
		if !ok || r.Row != 33 {
			t.Fatalf("no footer region for %q", key)
		}
	}
	shown, _ := played(m, pressing("n"))
	if shown.resolve.phase != resolveOff {
		t.Fatalf("phase %d after n", shown.resolve.phase)
	}
	applied, _ := played(advisedModel(fixtureInventory()), pressing("1 j A"), deciding(advice("duplicate:1", "separate"), nil), reloading(fixtureInventory(), "", nil))
	if m, effect := applied.Clicked(0, 0, 120, 34); effect != nil || m.resolve.phase != resolveOff || m.tab != tabSuggestions {
		t.Fatalf("a click on a shown result did more than dismiss it: phase %d tab %d", m.resolve.phase, m.tab)
	}
}
