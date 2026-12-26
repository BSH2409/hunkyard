package yardtui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

const (
	repoA = "milo-0123456789ab"
	repoB = "orion-0123456789ab"
)

func fixtureRule(id, status, scopeKind, repoKey string, surfaces ...string) preferences.InventoryRule {
	return preferences.InventoryRule{
		ID:         id,
		Directive:  "Directive of " + id,
		Status:     status,
		Origin:     "user",
		ScopeKind:  scopeKind,
		RepoKey:    repoKey,
		Surfaces:   surfaces,
		IsEditable: true,
	}
}

// fixtureInventory lists the rules in the order the live filter shows them,
// the global ones first: r-cand, r-dormant, r-active, r-core, r-conf1,
// r-conf2, r-imported, then r-dup1 (milo) and r-dup2 (orion); the retired
// filter shows r-retired, r-merged.
func fixtureInventory() preferences.Inventory {
	core := fixtureRule("r-core", "core", "global", "", "communication")
	core.IsPinned = true
	conf1 := fixtureRule("r-conf1", "conflicted", "global", "", "testing")
	conf1.ConflictsWith = []string{"r-conf2"}
	conf2 := fixtureRule("r-conf2", "conflicted", "global", "", "testing")
	conf2.ConflictsWith = []string{"r-conf1"}
	imported := fixtureRule("r-imported", "active", "global", "", "security")
	imported.Origin, imported.IsEditable = "team_pack", false
	merged := fixtureRule("r-merged", "superseded", "global", "")
	merged.SupersededBy = "r-active"
	return preferences.Inventory{
		GenerationID: "g-1",
		Rules: []preferences.InventoryRule{
			fixtureRule("r-cand", "candidate", "global", "", "communication"),
			fixtureRule("r-dormant", "dormant", "global", "", "naming"),
			fixtureRule("r-active", "active", "global", "", "architecture"),
			core,
			conf1,
			conf2,
			imported,
			fixtureRule("r-dup1", "active", "repository", repoA, "testing"),
			fixtureRule("r-dup2", "candidate", "repository", repoB, "testing"),
			fixtureRule("r-retired", "superseded", "global", "", "naming"),
			merged,
		},
		Observations: []preferences.InventoryObservation{
			{ID: "obs-1", Source: "claude", RepoKey: repoA, Excerpt: "tabs", SuggestedSurfaces: []string{"ruby"}},
		},
		Suggestions: []preferences.Suggestion{
			{Kind: "conflict", Key: "conflict:1", RuleIDs: []string{"r-conf1", "r-conf2"}},
			{Kind: "duplicate", Key: "duplicate:1", RuleIDs: []string{"r-dup1", "r-dup2"}, RetainID: "r-dup2", ScopeKind: "global"},
			{Kind: "observation", Key: "observation:1", RuleIDs: []string{}, ObservationID: "obs-1"},
			{Kind: "stale_candidate", Key: "stale_candidate:1", RuleIDs: []string{"r-cand"}, AgeDays: 31},
		},
		Repositories: []string{repoA, repoB},
		Surfaces:     fixtureSurfaces,
	}
}

// fixtureSurfaces is a subset of the canonical list: api is one no rule uses.
var fixtureSurfaces = []string{"api", "architecture", "communication", "naming", "ruby", "security", "testing"}

// keys reads whitespace-separated tokens: a single rune is a printable key,
// "space" is ' ', anything longer is a key name.
func keys(tokens string) []termui.Key {
	result := []termui.Key{}
	for _, token := range strings.Fields(tokens) {
		switch runes := []rune(token); {
		case token == "space":
			result = append(result, termui.Key{Rune: ' '})
		case len(runes) == 1:
			result = append(result, termui.Key{Rune: runes[0]})
		default:
			result = append(result, termui.Key{Name: token})
		}
	}
	return result
}

func typed(text string) []termui.Key {
	result := []termui.Key{}
	for _, r := range text {
		result = append(result, termui.Key{Rune: r})
	}
	return result
}

func pasted(text string) []termui.Key {
	result := []termui.Key{}
	for _, r := range text {
		result = append(result, termui.Key{Rune: r, Pasted: true})
	}
	return result
}

func press(m Model, sequence []termui.Key) (Model, *Effect) {
	var effect *Effect
	for _, key := range sequence {
		m, effect = m.Update(key)
	}
	return m, effect
}

func TestModelUpdate(t *testing.T) {
	pinned := fixtureInventory()
	pinned.Rules[2].IsPinned = true
	fresh := preferences.Inventory{
		Observations: []preferences.InventoryObservation{{ID: "obs-1", Source: "claude"}},
		Suggestions:  []preferences.Suggestion{{Kind: "observation", Key: "observation:1", RuleIDs: []string{}, ObservationID: "obs-1"}},
		Surfaces:     fixtureSurfaces,
	}
	type testCase struct {
		name               string
		inventory          *preferences.Inventory
		keys               []termui.Key
		wantEffect         *Effect
		wantStatusContains string
		wantForm           formKind // checked with wantInput when set
		wantInput          string
		unchangedAfter     []termui.Key // when set, the model must equal the one these keys give
	}
	tests := []testCase{
		{name: "accept a candidate", keys: keys("2 a"), wantEffect: &Effect{Kind: effectAccept, RuleID: "r-cand"}},
		{name: "accept a dormant rule", keys: keys("2 j a"), wantEffect: &Effect{Kind: effectAccept, RuleID: "r-dormant"}},
		{name: "accept on an active rule", keys: keys("2 j j a"), wantStatusContains: "candidate or dormant"},
		{name: "retire confirmed", keys: keys("2 j j x y"), wantEffect: &Effect{Kind: effectRetire, RuleID: "r-active"}},
		{name: "retire declined", keys: keys("2 j j x n"), wantStatusContains: "not retired"},
		{name: "retire waits for an answer", keys: keys("2 j j x z")},
		{name: "enter on the chooser's first answer declines", keys: keys("2 j j x enter"), wantStatusContains: "not retired"},
		{name: "up then enter confirms", keys: keys("2 j j x up enter"), wantEffect: &Effect{Kind: effectRetire, RuleID: "r-active"}},
		{name: "left moves to yes", keys: keys("2 j j x left enter"), wantEffect: &Effect{Kind: effectRetire, RuleID: "r-active"}},
		{name: "right moves back to no", keys: keys("2 j j x left right enter"), wantStatusContains: "not retired"},
		{name: "y answers whatever is selected", keys: keys("2 j j x down y"), wantEffect: &Effect{Kind: effectRetire, RuleID: "r-active"}},
		{name: "n answers whatever is selected", keys: keys("2 j j x up n"), wantStatusContains: "not retired"},
		{name: "a merge confirms with the chooser", keys: keys("1 j m enter enter enter k enter"), wantEffect: &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{RetainedID: "r-dup2", MergedIDs: []string{"r-dup1"}, ScopeKind: "global"}}},
		{name: "a create declines on enter", keys: keys("1 j j n enter enter enter enter"), wantStatusContains: "not created"},
		{name: "right switches to the rules", keys: keys("right"), unchangedAfter: keys("2")},
		{name: "l switches to the rules", keys: keys("l"), unchangedAfter: keys("2")},
		{name: "left switches to the suggestions", keys: keys("2 left"), unchangedAfter: keys("2 1")},
		{name: "h switches to the suggestions", keys: keys("2 h"), unchangedAfter: keys("2 1")},
		{name: "right stays on the last tab", keys: keys("4 right"), unchangedAfter: keys("4")},
		{name: "h and l type in a text field", keys: keys("2 e h l"), wantForm: formEdit, wantInput: "Directive of r-candhl"},
		{name: "left and right do nothing in a text field", keys: keys("2 e left right"), wantForm: formEdit, wantInput: "Directive of r-cand"},
		{name: "pin an unpinned rule", keys: keys("2 j j p"), wantEffect: &Effect{Kind: effectPin, RuleID: "r-active"}},
		{name: "unpin a pinned rule", keys: keys("2 j j j p"), wantEffect: &Effect{Kind: effectUnpin, RuleID: "r-core"}},
		{name: "unpin follows the inventory", inventory: &pinned, keys: keys("2 j j p"), wantEffect: &Effect{Kind: effectUnpin, RuleID: "r-active"}},
		{
			name:       "edit the directive",
			keys:       slices.Concat(keys("2 e backspace"), typed("E!"), keys("enter")),
			wantEffect: &Effect{Kind: effectEdit, RuleID: "r-cand", Edit: preferences.RuleEdit{Directive: "Directive of r-canE!"}},
		},
		{name: "edit cancelled", keys: slices.Concat(keys("2 e"), typed("more"), keys("esc"))},
		{name: "edit refuses an empty directive", keys: slices.Concat(keys("2 e"), slices.Repeat(keys("backspace"), 30), keys("enter")), wantStatusContains: "empty"},
		{
			name:       "edit surfaces",
			keys:       keys("2 s j space enter"),
			wantEffect: &Effect{Kind: effectEdit, RuleID: "r-cand", Edit: preferences.RuleEdit{Surfaces: []string{"architecture", "communication"}}},
		},
		{
			name:       "s offers a surface no rule uses",
			keys:       keys("2 s space enter"),
			wantEffect: &Effect{Kind: effectEdit, RuleID: "r-cand", Edit: preferences.RuleEdit{Surfaces: []string{"api", "communication"}}},
		},
		{name: "rescope to the second repository", keys: keys("2 j j g j j enter"), wantEffect: &Effect{Kind: effectRescope, RuleID: "r-active", ScopeKind: "repository", RepoKey: repoB}},
		{name: "rescope to global", keys: keys("2 end k g home enter"), wantEffect: &Effect{Kind: effectRescope, RuleID: "r-dup1", ScopeKind: "global"}},
		{name: "restore a retired rule", keys: keys("2 t t t t u"), wantEffect: &Effect{Kind: effectRestore, RuleID: "r-retired"}},
		{name: "restore a merged rule", keys: keys("2 t t t t j u"), wantStatusContains: "you retired"},
		{name: "restore a live rule", keys: keys("2 u"), wantStatusContains: "you retired"},
		{name: "edit a retired rule", keys: keys("2 t t t t e"), wantStatusContains: "retired"},
		{name: "pin a retired rule", keys: keys("2 t t t t p"), wantStatusContains: "retired"},
		{name: "retire a retired rule", keys: keys("2 t t t t x"), wantStatusContains: "retired"},
		{
			name: "merge two marked rules",
			keys: keys("2 space j space m j enter enter down enter y"),
			wantEffect: &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{
				RetainedID: "r-dormant", MergedIDs: []string{"r-cand"}, ScopeKind: "repository", RepoKey: repoA,
			}},
		},
		{
			name: "merge with a new directive",
			keys: slices.Concat(keys("2 space j space m enter backspace"), typed("X"), keys("enter enter y")),
			wantEffect: &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{
				RetainedID: "r-cand", MergedIDs: []string{"r-dormant"}, Directive: "Directive of r-canX",
			}},
		},
		{name: "merge declined", keys: keys("2 space j space m enter enter enter n")},
		{name: "merge cancelled mid-flow", keys: keys("2 space j space m enter esc")},
		{name: "merge needs two marks", keys: keys("2 space m"), wantStatusContains: "two"},
		{name: "unmarking leaves one mark", keys: keys("2 space j space space m"), wantStatusContains: "two"},
		{
			name: "merge a duplicate suggestion",
			keys: keys("1 j m enter enter enter y"),
			wantEffect: &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{
				RetainedID: "r-dup2", MergedIDs: []string{"r-dup1"}, ScopeKind: "global",
			}},
		},
		{
			name: "merge a duplicate keeping the other rule",
			keys: keys("1 j m k enter enter enter y"),
			wantEffect: &Effect{Kind: effectMerge, Merge: preferences.RuleMerge{
				RetainedID: "r-dup1", MergedIDs: []string{"r-dup2"}, ScopeKind: "global",
			}},
		},
		{name: "separate a duplicate", keys: keys("1 j d"), wantEffect: &Effect{Kind: effectSeparate, RuleIDs: []string{"r-dup1", "r-dup2"}}},
		{name: "resolve the first conflict member", keys: keys("1 c"), wantEffect: &Effect{Kind: effectResolve, RuleID: "r-conf1"}},
		{name: "resolve the second conflict member", keys: keys("1 tab c"), wantEffect: &Effect{Kind: effectResolve, RuleID: "r-conf2"}},
		{name: "tab wraps around the members", keys: keys("1 tab tab c"), wantEffect: &Effect{Kind: effectResolve, RuleID: "r-conf1"}},
		{name: "ignore an observation", keys: keys("1 j j i"), wantEffect: &Effect{Kind: effectIgnore, ObservationID: "obs-1"}},
		{
			name: "create a rule from an observation",
			keys: slices.Concat(keys("1 j j n backspace backspace backspace backspace"), typed("Indent"), keys("space"), typed("with"), keys("enter enter j space j j j space enter y")),
			wantEffect: &Effect{Kind: effectCreate, ObservationID: "obs-1", NewRule: preferences.ObservationRule{
				ObservationID: "obs-1", Directive: "Indent with", ScopeKind: "repository", RepoKey: repoA, Surfaces: []string{"architecture"},
			}},
		},
		{
			name: "create a global rule with the excerpt",
			keys: keys("1 j j n enter k enter enter y"),
			wantEffect: &Effect{Kind: effectCreate, ObservationID: "obs-1", NewRule: preferences.ObservationRule{
				ObservationID: "obs-1", Directive: "tabs", ScopeKind: "global", Surfaces: []string{"ruby"},
			}},
		},
		{name: "create refuses no surfaces", keys: keys("1 j j n enter enter j j j j space enter"), wantStatusContains: "at least one"},
		{
			name:      "new rule on a fresh store",
			inventory: &fresh,
			keys:      slices.Concat(keys("1 n"), typed("Use tabs"), keys("enter enter space enter y")),
			wantEffect: &Effect{Kind: effectCreate, ObservationID: "obs-1", NewRule: preferences.ObservationRule{
				ObservationID: "obs-1", Directive: "Use tabs", ScopeKind: "global", Surfaces: []string{"api"},
			}},
		},
		{
			name: "add a rule by hand",
			keys: slices.Concat(keys("2 n"), typed("Use tabs"), keys("enter j enter space j space enter y")),
			wantEffect: &Effect{Kind: effectCreate, NewRule: preferences.ObservationRule{
				Directive: "Use tabs", ScopeKind: "repository", RepoKey: repoA, Surfaces: []string{"api", "architecture"},
			}},
		},
		{name: "a rule by hand starts empty", keys: keys("2 n"), wantForm: formCreate, wantInput: ""},
		{name: "a rule by hand declined", keys: slices.Concat(keys("2 n"), typed("X"), keys("enter enter space enter n")), wantStatusContains: "Rule not created."},
		{name: "a rule by hand cancelled", keys: slices.Concat(keys("2 n"), typed("X"), keys("enter esc")), unchangedAfter: keys("2")},
		{name: "a rule by hand refuses an empty directive", keys: keys("2 n enter"), wantStatusContains: "empty", wantForm: formCreate, wantInput: ""},
		{name: "a rule by hand refuses no surfaces", keys: slices.Concat(keys("2 n"), typed("X"), keys("enter enter enter")), wantStatusContains: "at least one", wantForm: formCreate, wantInput: "X"},
		{
			name: "a directive past the limit is refused", keys: slices.Concat(keys("2 n"), typed(strings.Repeat("x", 241)), keys("enter")),
			wantStatusContains: "at most 240", wantForm: formCreate, wantInput: strings.Repeat("x", 241),
		},
		{
			name:       "a rule by hand in the scope the filter shows",
			keys:       slices.Concat(keys("2 o o o n"), typed("X"), keys("enter enter space enter y")),
			wantEffect: &Effect{Kind: effectCreate, NewRule: preferences.ObservationRule{Directive: "X", ScopeKind: "repository", RepoKey: repoB, Surfaces: []string{"api"}}},
		},
		{
			name:       "a rule by hand with the global filter",
			keys:       slices.Concat(keys("2 o n"), typed("X"), keys("enter enter space enter y")),
			wantEffect: &Effect{Kind: effectCreate, NewRule: preferences.ObservationRule{Directive: "X", ScopeKind: "global", Surfaces: []string{"api"}}},
		},
		{name: "accept a stale candidate", keys: keys("1 end a"), wantEffect: &Effect{Kind: effectAccept, RuleID: "r-cand"}},
		{name: "retire a stale candidate", keys: keys("1 end x y"), wantEffect: &Effect{Kind: effectRetire, RuleID: "r-cand"}},
		{name: "a key that does not fit the item", keys: keys("1 a"), wantStatusContains: "does nothing"},
		{name: "reload", keys: keys("r"), wantEffect: &Effect{Kind: effectReload}},
		{name: "quit", keys: keys("q"), wantEffect: &Effect{Kind: effectQuit}},
		{name: "ctrl+c quits", keys: keys("ctrl+c"), wantEffect: &Effect{Kind: effectQuit}},
		{name: "ctrl+c quits from a form", keys: keys("2 e ctrl+c"), wantEffect: &Effect{Kind: effectQuit}},
		{name: "q types inside the editor", keys: keys("2 e q")},
		{name: "help swallows the next key", keys: keys("? a")},
		{name: "paste into the editor", keys: slices.Concat(keys("2 e"), pasted("a b")), wantForm: formEdit, wantInput: "Directive of r-canda b"},
		{name: "paste without a form", keys: slices.Concat(keys("2"), pasted("xq")), unchangedAfter: keys("2")},
		{name: "paste keeps the footer message", keys: slices.Concat(keys("2 j j a"), pasted("x")), wantStatusContains: "candidate or dormant", unchangedAfter: keys("2 j j a")},
		{name: "paste does not confirm a retire", keys: slices.Concat(keys("2 j j x"), pasted("y")), wantForm: formRetire, unchangedAfter: keys("2 j j x")},
	}
	for _, key := range strings.Fields("a g e s p x u m") {
		tests = append(tests, testCase{
			name:               "imported rule " + key,
			keys:               slices.Concat(keys("2 j j j j j j"), keys(key)),
			wantStatusContains: "imported rules are read-only",
		})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inventory := fixtureInventory()
			if tc.inventory != nil {
				inventory = *tc.inventory
			}
			m, effect := press(NewModel(inventory), tc.keys)
			if !reflect.DeepEqual(effect, tc.wantEffect) {
				t.Fatalf("effect = %+v, want %+v", effect, tc.wantEffect)
			}
			if !strings.Contains(m.message, tc.wantStatusContains) {
				t.Fatalf("message = %q, want it to contain %q", m.message, tc.wantStatusContains)
			}
			if tc.wantForm != "" && (m.form.kind != tc.wantForm || m.form.input != tc.wantInput) {
				t.Fatalf("form = %q with input %q, want %q with %q", m.form.kind, m.form.input, tc.wantForm, tc.wantInput)
			}
			if tc.unchangedAfter != nil {
				if before, _ := press(NewModel(inventory), tc.unchangedAfter); !reflect.DeepEqual(m, before) {
					t.Fatalf("model = %+v, want it unchanged from %+v", m, before)
				}
			}
		})
	}
}

func TestModelSurfacesRefuseEmptySelection(t *testing.T) {
	m, effect := press(NewModel(fixtureInventory()), keys("2 s j j space enter"))
	if effect != nil || !strings.Contains(m.message, "at least one") || m.form.kind != formSurfaces {
		t.Fatalf("effect = %+v, message = %q, form = %q; want the checklist to stay open", effect, m.message, m.form.kind)
	}
}

func TestModelFilters(t *testing.T) {
	tests := []struct {
		name        string
		keys        []termui.Key
		wantVisible []string
	}{
		{name: "live", keys: keys("2"), wantVisible: []string{"r-cand", "r-dormant", "r-active", "r-core", "r-conf1", "r-conf2", "r-imported", "r-dup1", "r-dup2"}},
		{name: "candidate", keys: keys("2 t"), wantVisible: []string{"r-cand", "r-dormant", "r-dup2"}},
		{name: "active", keys: keys("2 t t"), wantVisible: []string{"r-active", "r-imported", "r-dup1"}},
		{name: "core", keys: keys("2 t t t"), wantVisible: []string{"r-core"}},
		{name: "retired", keys: keys("2 t t t t"), wantVisible: []string{"r-retired", "r-merged"}},
		{name: "all", keys: keys("2 t t t t t"), wantVisible: []string{"r-cand", "r-dormant", "r-active", "r-core", "r-conf1", "r-conf2", "r-imported", "r-retired", "r-merged", "r-dup1", "r-dup2"}},
		{name: "new", keys: keys("2 t t t t t t"), wantVisible: []string{}},
		{name: "status wraps to live", keys: keys("2 t t t t t t t"), wantVisible: []string{"r-cand", "r-dormant", "r-active", "r-core", "r-conf1", "r-conf2", "r-imported", "r-dup1", "r-dup2"}},
		{name: "global scope", keys: keys("2 o"), wantVisible: []string{"r-cand", "r-dormant", "r-active", "r-core", "r-conf1", "r-conf2", "r-imported"}},
		{name: "first repository", keys: keys("2 o o"), wantVisible: []string{"r-dup1"}},
		{name: "second repository", keys: keys("2 o o o"), wantVisible: []string{"r-dup2"}},
		{name: "scope wraps to all", keys: keys("2 o o o o"), wantVisible: []string{"r-cand", "r-dormant", "r-active", "r-core", "r-conf1", "r-conf2", "r-imported", "r-dup1", "r-dup2"}},
		{name: "first surface", keys: keys("2 f"), wantVisible: []string{"r-active"}},
		{name: "second surface", keys: keys("2 f f"), wantVisible: []string{"r-cand", "r-core"}},
		{name: "testing surface", keys: keys("2 f f f f f"), wantVisible: []string{"r-conf1", "r-conf2", "r-dup1", "r-dup2"}},
		{name: "surface wraps to all", keys: keys("2 f f f f f f"), wantVisible: []string{"r-cand", "r-dormant", "r-active", "r-core", "r-conf1", "r-conf2", "r-imported", "r-dup1", "r-dup2"}},
		{name: "search narrows", keys: slices.Concat(keys("2 /"), typed("DUP"), keys("enter")), wantVisible: []string{"r-dup1", "r-dup2"}},
		{name: "search cancelled", keys: slices.Concat(keys("2 /"), typed("dup"), keys("esc")), wantVisible: []string{"r-cand", "r-dormant", "r-active", "r-core", "r-conf1", "r-conf2", "r-imported", "r-dup1", "r-dup2"}},
		{name: "search cleared", keys: slices.Concat(keys("2 /"), typed("dup"), keys("enter /"), keys("backspace backspace backspace enter")), wantVisible: []string{"r-cand", "r-dormant", "r-active", "r-core", "r-conf1", "r-conf2", "r-imported", "r-dup1", "r-dup2"}},
		{name: "filters combine", keys: slices.Concat(keys("2 t o /"), typed("d"), keys("enter")), wantVisible: []string{"r-cand", "r-dormant"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, effect := press(NewModel(fixtureInventory()), tc.keys)
			if effect != nil {
				t.Fatalf("effect = %+v, want none", effect)
			}
			got := []string{}
			for _, r := range m.visibleRules() {
				got = append(got, r.ID)
			}
			if !slices.Equal(got, tc.wantVisible) {
				t.Fatalf("visible = %v, want %v", got, tc.wantVisible)
			}
		})
	}
}

func TestModelUpdateLeavesReceiverUnchanged(t *testing.T) {
	m, _ := press(NewModel(fixtureInventory()), keys("2 space s"))
	before := fmt.Sprintf("%+v", m)
	press(m, keys("j space j space enter"))
	press(m, keys("esc space"))
	if after := fmt.Sprintf("%+v", m); after != before {
		t.Fatalf("receiver changed:\n%s\n%s", before, after)
	}
}

func TestModelSurvivesEmptyInventory(t *testing.T) {
	all := keys("1 2 j k up down pgup pgdn home end J K shift+down shift+up shift+pgdn shift+pgup shift+home shift+end t o f / a g e s p x u space m d c tab n i y enter esc backspace r ? 1 m d c n i a x A")
	allowed := func(effect *Effect) bool {
		return effect == nil || effect.Kind == effectQuit || effect.Kind == effectReload
	}
	for _, tab := range keys("1 2 4") {
		for _, key := range append(slices.Clone(all), keys("q ctrl+c")...) {
			m, _ := NewModel(preferences.Inventory{}).Update(tab)
			if _, effect := m.Update(key); !allowed(effect) {
				t.Fatalf("tab %q key %+v: effect %+v", tab.Rune, key, effect)
			}
		}
		m, _ := NewModel(preferences.Inventory{}).Update(tab)
		for _, key := range all {
			var effect *Effect
			if m, effect = m.Update(key); !allowed(effect) {
				t.Fatalf("tab %q sequence at %+v: effect %+v", tab.Rune, key, effect)
			}
		}
		m.Loaded(preferences.Inventory{}, "", nil)
	}
}

func TestModelLoadedClampsCursor(t *testing.T) {
	five := preferences.Inventory{}
	for _, id := range []string{"r1", "r2", "r3", "r4", "r5"} {
		five.Rules = append(five.Rules, fixtureRule(id, "active", "global", "", "naming"))
	}
	m, _ := press(NewModel(five), keys("2 space end space e"))
	two := five
	two.Rules = five.Rules[:2]
	m, _ = m.Loaded(two, "Rule edited.", nil)
	rule, ok := m.selectedRule()
	if !ok || rule.ID != "r2" {
		t.Fatalf("selected = %+v, %v; want r2", rule, ok)
	}
	if !m.isMarked("r1") || m.isMarked("r5") || len(m.marks()) != 1 {
		t.Fatalf("marks = %v, want only r1", m.marks())
	}
	if m.form.kind != "" || m.message != "Rule edited." || m.tab != tabRules {
		t.Fatalf("form = %q, message = %q, tab = %v", m.form.kind, m.message, m.tab)
	}
	m, _ = m.Loaded(preferences.Inventory{}, "", nil)
	if _, ok := m.selectedRule(); ok || m.ruleCursor != 0 {
		t.Fatalf("cursor = %d on an empty inventory", m.ruleCursor)
	}
}

func TestModelLoadedClampsSuggestions(t *testing.T) {
	inventory := fixtureInventory()
	shorter := inventory
	shorter.Suggestions = inventory.Suggestions[:1]
	m, _ := press(NewModel(inventory), keys("1 end"))
	if m, _ = m.Loaded(shorter, "", nil); m.suggestionCursor != 0 {
		t.Fatalf("suggestion cursor = %d, want 0", m.suggestionCursor)
	}
	m, _ = press(NewModel(inventory), keys("1 tab"))
	if m, _ = m.Loaded(inventory, "", nil); m.member != 0 {
		t.Fatalf("member = %d, want 0 after a reload", m.member)
	}
}

type fakeCurator struct {
	calls []string
	err   error
	// advise plays an Advise call; nil answers leave.
	advise       func(ctx context.Context, key string, progress func(preferences.AdviceEvent)) (preferences.Advice, error)
	adviserLabel string
	adviserErr   error
	captured     preferences.CaptureResult // what YardCreateRule answers; zero means the rule was created
}

func (f *fakeCurator) Advise(ctx context.Context, key string, progress func(preferences.AdviceEvent)) (preferences.Advice, error) {
	if f.advise == nil {
		return preferences.Advice{SuggestionKey: key, Action: "leave", Reason: "unsure"}, nil
	}
	return f.advise(ctx, key, progress)
}

func (f *fakeCurator) AdviserLabel() (string, error) {
	return f.adviserLabel, f.adviserErr
}

func (f *fakeCurator) AdviserSetup() (preferences.Adviser, preferences.Adviser, []string) {
	return preferences.Adviser{}, preferences.Adviser{}, nil
}

func (f *fakeCurator) SwitchAdviser(use config.AdviserUse, adviser preferences.Adviser) error {
	_, err := f.record("SwitchAdviser", use, adviser)
	return err
}

func (f *fakeCurator) record(call string, args ...any) (preferences.CurationResult, error) {
	f.calls = append(f.calls, call+" "+fmt.Sprint(args...))
	return preferences.CurationResult{Status: "ok"}, f.err
}

func (f *fakeCurator) Inventory(string) (preferences.Inventory, error) {
	_, err := f.record("Inventory")
	return preferences.Inventory{}, err
}
func (f *fakeCurator) AcceptRule(id string) (preferences.CurationResult, error) {
	return f.record("AcceptRule", id)
}
func (f *fakeCurator) PinRule(id string) (preferences.CurationResult, error) {
	return f.record("PinRule", id)
}
func (f *fakeCurator) UnpinRule(id string) (preferences.CurationResult, error) {
	return f.record("UnpinRule", id)
}
func (f *fakeCurator) RestoreRule(id string) (preferences.CurationResult, error) {
	return f.record("RestoreRule", id)
}
func (f *fakeCurator) YardRetire(id string) error {
	_, err := f.record("YardRetire", id)
	return err
}
func (f *fakeCurator) EditRule(id string, edit preferences.RuleEdit) (preferences.CurationResult, error) {
	return f.record("EditRule", id, edit)
}
func (f *fakeCurator) RescopeRule(id, scopeKind, repoKey string) (preferences.CurationResult, error) {
	return f.record("RescopeRule", id, " ", scopeKind, " ", repoKey)
}
func (f *fakeCurator) MergeRules(merge preferences.RuleMerge) (preferences.CurationResult, error) {
	return f.record("MergeRules", merge)
}
func (f *fakeCurator) ResolveConflict(keptID string) (preferences.CurationResult, error) {
	return f.record("ResolveConflict", keptID)
}
func (f *fakeCurator) SeparateRules(ids []string) (preferences.CurationResult, error) {
	return f.record("SeparateRules", ids)
}
func (f *fakeCurator) IgnoreObservation(id string) (preferences.CurationResult, error) {
	return f.record("IgnoreObservation", id)
}
func (f *fakeCurator) CreateRuleFromObservation(input preferences.ObservationRule) (preferences.CurationResult, error) {
	return f.record("CreateRuleFromObservation", input)
}
func (f *fakeCurator) YardCreateRule(directive, scope, repoKey, cwd string, surfaces []string, feedback string) (preferences.CaptureResult, error) {
	_, err := f.record("YardCreateRule", fmt.Sprintf("%q %q %q %q %q %q", directive, scope, repoKey, cwd, surfaces, feedback))
	return cmp.Or(f.captured, preferences.CaptureResult{Status: "success", Action: "activated"}), err
}

func (f *fakeCurator) MutePackRule(pack, key string, mute bool) (map[string]any, error) {
	_, err := f.record("MutePackRule", pack, " ", key, " ", mute)
	return map[string]any{"status": "ok"}, err
}
func (f *fakeCurator) SetPackEnabled(name string, enabled bool) (map[string]any, error) {
	_, err := f.record("SetPackEnabled", name, " ", enabled)
	return map[string]any{"status": "ok"}, err
}

func TestExecute(t *testing.T) {
	merge := preferences.RuleMerge{RetainedID: "r1", MergedIDs: []string{"r2"}, Directive: "D"}
	newRule := preferences.ObservationRule{ObservationID: "o1", Directive: "D", ScopeKind: "global", Surfaces: []string{"naming"}}
	tests := []struct {
		effect     Effect
		wantCall   string
		wantStatus string
	}{
		{effect: Effect{Kind: effectQuit}},
		{effect: Effect{Kind: effectReload}},
		{effect: Effect{Kind: effectAccept, RuleID: "r1"}, wantCall: "AcceptRule r1", wantStatus: "Rule accepted."},
		{effect: Effect{Kind: effectPin, RuleID: "r1"}, wantCall: "PinRule r1", wantStatus: "Rule pinned."},
		{effect: Effect{Kind: effectUnpin, RuleID: "r1"}, wantCall: "UnpinRule r1", wantStatus: "Rule unpinned."},
		{effect: Effect{Kind: effectRetire, RuleID: "r1"}, wantCall: "YardRetire r1", wantStatus: "Rule retired."},
		{effect: Effect{Kind: effectRestore, RuleID: "r1"}, wantCall: "RestoreRule r1", wantStatus: "Rule restored."},
		{effect: Effect{Kind: effectEdit, RuleID: "r1", Edit: preferences.RuleEdit{Directive: "D"}}, wantCall: "EditRule r1{D [] <nil>}", wantStatus: "Rule edited."},
		{effect: Effect{Kind: effectRescope, RuleID: "r1", ScopeKind: "repository", RepoKey: repoA}, wantCall: "RescopeRule r1 repository " + repoA, wantStatus: "Rule rescoped."},
		{effect: Effect{Kind: effectMerge, Merge: merge}, wantCall: "MergeRules {r1 [r2] D   [] <nil>}", wantStatus: "Rules merged."},
		{effect: Effect{Kind: effectResolve, RuleID: "r1"}, wantCall: "ResolveConflict r1", wantStatus: "Conflict resolved."},
		{effect: Effect{Kind: effectSeparate, RuleIDs: []string{"r1", "r2"}}, wantCall: "SeparateRules [r1 r2]", wantStatus: "Rules kept separate."},
		{effect: Effect{Kind: effectIgnore, ObservationID: "o1"}, wantCall: "IgnoreObservation o1", wantStatus: "Observation ignored."},
		{effect: Effect{Kind: effectCreate, ObservationID: "o1", NewRule: newRule}, wantCall: "CreateRuleFromObservation {o1 D global  [naming] <nil>}", wantStatus: "Rule created."},
		{
			effect:     Effect{Kind: effectCreate, NewRule: preferences.ObservationRule{Directive: "D", ScopeKind: "repository", RepoKey: repoA, Surfaces: []string{"naming", "ruby"}}},
			wantCall:   `YardCreateRule "D" "repository" "` + repoA + `" "" ["naming" "ruby"] "D"`,
			wantStatus: "Rule created.",
		},
		{effect: Effect{Kind: effectMute, Pack: "shared-tidy", RuleID: "r1"}, wantCall: "MutePackRule shared-tidy r1 true", wantStatus: "Pack rule muted."},
		{effect: Effect{Kind: effectUnmute, Pack: "shared-tidy", RuleID: "r1"}, wantCall: "MutePackRule shared-tidy r1 false", wantStatus: "Pack rule unmuted."},
		{effect: Effect{Kind: effectEnablePack, Pack: "shared-tidy"}, wantCall: "SetPackEnabled shared-tidy true", wantStatus: "Pack enabled."},
		{effect: Effect{Kind: effectDisablePack, Pack: "shared-tidy"}, wantCall: "SetPackEnabled shared-tidy false", wantStatus: "Pack disabled."},
		{effect: Effect{Kind: effectMaintainNow}, wantCall: "RunNow maintenance", wantStatus: "Maintenance started in the background."},
		{effect: Effect{Kind: effectPolishNow}, wantCall: "RunNow polish", wantStatus: "Auto polish started in the background."},
	}
	for _, tc := range tests {
		t.Run(string(tc.effect.Kind), func(t *testing.T) {
			curator := &fakeCurator{}
			status, err := Execute(curator, tc.effect)
			if err != nil {
				t.Fatal(err)
			}
			wantCalls := []string{}
			if tc.wantCall != "" {
				wantCalls = append(wantCalls, tc.wantCall)
			}
			if !slices.Equal(curator.calls, wantCalls) || status != tc.wantStatus {
				t.Fatalf("calls = %q, status = %q; want %q, %q", curator.calls, status, wantCalls, tc.wantStatus)
			}
		})
	}
}

func TestExecuteReturnsRefusal(t *testing.T) {
	refusal := &preferences.CurationError{Code: "not_candidate", Message: "Only candidate or dormant rules can be accepted; this rule is active.", RuleID: "r1"}
	for _, effect := range []Effect{{Kind: effectAccept, RuleID: "r1"}, {Kind: effectRetire, RuleID: "r1"}} {
		status, err := Execute(&fakeCurator{err: refusal}, effect)
		var got *preferences.CurationError
		if !errors.As(err, &got) || got != refusal || err.Error() != refusal.Message || status != "" {
			t.Fatalf("%s: status = %q, err = %v", effect.Kind, status, err)
		}
	}
	ignored := &fakeCurator{captured: preferences.CaptureResult{Status: "no_work", Action: "ignored", Reason: "sensitive_content"}}
	if status, err := Execute(ignored, Effect{Kind: effectCreate, NewRule: preferences.ObservationRule{Directive: "D", ScopeKind: "global", Surfaces: []string{"naming"}}}); err == nil || err.Error() != "The rule was not created: sensitive content." || status != "" {
		t.Fatalf("an ignored rule: status = %q, err = %v", status, err)
	}
	if _, err := Execute(&fakeCurator{}, Effect{Kind: "bogus"}); err == nil {
		t.Fatal("unknown effect kind: want an error")
	}
}
