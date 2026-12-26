package yardtui

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// staleInventory is the fixture with three more stale candidates: on a
// dormant rule, an active one and an imported one. Marked from the top,
// "1 space shift+end" marks all seven items.
func staleInventory() preferences.Inventory {
	inventory := fixtureInventory()
	for i, id := range []string{"r-dormant", "r-active", "r-imported"} {
		inventory.Suggestions = append(inventory.Suggestions, preferences.Suggestion{Kind: "stale_candidate", Key: "stale_candidate:" + string(rune('2'+i)), RuleIDs: []string{id}, AgeDays: 40})
	}
	return inventory
}

// batched runs the batch effect began through to its end as the loop
// would: each item's curation fails with refusals[its rule or observation]
// and the inventory read at the end is the same.
func batched(m Model, effect *Effect, refusals map[string]error) (Model, []Effect) {
	effects := []Effect{}
	for effect != nil && m.batching() {
		if effect.Kind == effectReload {
			m, effect = m.Loaded(m.inventory, "", nil)
			continue
		}
		effects = append(effects, *effect)
		m = m.batchItemDone(refusals[effect.RuleID+effect.ObservationID])
		m, effect = m.batchStep()
	}
	return m, effects
}

func accept(id string) Effect { return Effect{Kind: effectAccept, RuleID: id} }

func TestBatches(t *testing.T) {
	stale := staleInventory()
	refusal := &preferences.CurationError{Code: "not_candidate", Message: "Only candidate or dormant rules can be accepted; this rule is active."}
	tests := []struct {
		name        string
		inventory   *preferences.Inventory
		keys        string
		refusals    map[string]error
		wantEffects []Effect
		wantMessage string
		wantMarks   []string // the tab's marks after the batch
	}{
		{
			name: "suggestions accept takes the stale candidates it can accept", inventory: &stale, keys: "1 space shift+end a",
			wantEffects: []Effect{accept("r-cand"), accept("r-dormant")},
			wantMessage: "Accepted 2, skipped 5.",
			wantMarks:   []string{"conflict:1", "duplicate:1", "observation:1", "stale_candidate:3", "stale_candidate:4"},
		},
		{
			name: "suggestions ignore takes the pending observations", inventory: &stale, keys: "1 space shift+end i",
			wantEffects: []Effect{{Kind: effectIgnore, ObservationID: "obs-1"}},
			wantMessage: "Ignored 1, skipped 6.",
			wantMarks:   []string{"conflict:1", "duplicate:1", "stale_candidate:1", "stale_candidate:2", "stale_candidate:3", "stale_candidate:4"},
		},
		{
			name: "suggestions keep separate takes the duplicates", keys: "1 space J d",
			wantEffects: []Effect{{Kind: effectSeparate, RuleIDs: []string{"r-dup1", "r-dup2"}}},
			wantMessage: "Kept 1 separate, skipped 1.",
			wantMarks:   []string{"conflict:1"},
		},
		{
			name: "suggestions retire asks once for the stale candidates it can retire", inventory: &stale, keys: "1 space shift+end x y",
			wantEffects: []Effect{{Kind: effectRetire, RuleID: "r-cand"}, {Kind: effectRetire, RuleID: "r-dormant"}, {Kind: effectRetire, RuleID: "r-active"}},
			wantMessage: "Retired 3, skipped 4.",
			wantMarks:   []string{"conflict:1", "duplicate:1", "observation:1", "stale_candidate:4"},
		},
		{
			name: "rules accept skips what it cannot accept", keys: "2 space J J a",
			wantEffects: []Effect{accept("r-cand"), accept("r-dormant")},
			wantMessage: "Accepted 2, skipped 1.",
			wantMarks:   []string{"r-active"},
		},
		{
			name: "a refusal does not stop the rest and keeps its mark", keys: "2 space J J J a",
			refusals:    map[string]error{"r-cand": refusal},
			wantEffects: []Effect{accept("r-cand"), accept("r-dormant")},
			wantMessage: "Accepted 1, skipped 2; 1 refused: Only candidate or dormant rules can be accepted; this rule is active.",
			wantMarks:   []string{"r-active", "r-cand", "r-core"},
		},
		{
			name: "pin pins the unpinned rules", keys: "2 space J J J p",
			wantEffects: []Effect{{Kind: effectPin, RuleID: "r-cand"}, {Kind: effectPin, RuleID: "r-dormant"}, {Kind: effectPin, RuleID: "r-active"}},
			wantMessage: "Pinned 3, skipped 1.",
			wantMarks:   []string{"r-core"},
		},
		{
			name: "pin unpins when every rule it can change is pinned", keys: "2 j j j space j j j space p",
			wantEffects: []Effect{{Kind: effectUnpin, RuleID: "r-core"}},
			wantMessage: "Unpinned 1, skipped 1.",
			wantMarks:   []string{"r-imported"},
		},
		{
			name: "restore takes the rules the user retired", keys: "2 t t t t space J u",
			wantEffects: []Effect{{Kind: effectRestore, RuleID: "r-retired"}},
			wantMessage: "Restored 1, skipped 1.",
			wantMarks:   []string{"r-merged"},
		},
		{
			name: "rescope moves every marked rule to the scope chosen once", keys: "2 space end k space j space g home j enter",
			wantEffects: []Effect{{Kind: effectRescope, RuleID: "r-cand", ScopeKind: "repository", RepoKey: repoA}, {Kind: effectRescope, RuleID: "r-dup2", ScopeKind: "repository", RepoKey: repoA}},
			wantMessage: "Rescoped 2, skipped 1.",
			wantMarks:   []string{"r-dup1"},
		},
		{
			name: "rescope to where every rule is already", keys: "2 space J g home enter",
			wantMessage: "Every marked rule is global already.",
			wantMarks:   []string{"r-cand", "r-dormant"},
		},
		{
			name: "retire declined changes nothing", keys: "2 space J x n",
			wantMessage: "Rules not retired.",
			wantMarks:   []string{"r-cand", "r-dormant"},
		},
		{
			name: "retire cancelled changes nothing", keys: "2 space J x esc",
			wantMarks: []string{"r-cand", "r-dormant"},
		},
		{
			name: "a merge of one rule and one it cannot change says which is missing", keys: "2 space j j j j j j space m",
			wantMessage: "Only 1 of the 2 marked can be merged; pack rules and retired rules cannot.",
			wantMarks:   []string{"r-cand", "r-imported"},
		},
		{
			name: "a merge of one mark asks for another", keys: "2 space m",
			wantMessage: "A merge needs at least two rules; mark them with space.",
			wantMarks:   []string{"r-cand"},
		},
		{
			name: "an action that fits no mark says so", keys: "2 j j j j j j space a",
			wantMessage: "Accept fits none of the 1 marked.",
			wantMarks:   []string{"r-imported"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inventory := fixtureInventory()
			if tc.inventory != nil {
				inventory = *tc.inventory
			}
			m, effect := press(NewModel(inventory), keys(tc.keys))
			m, effects := batched(m, effect, tc.refusals)
			if !reflect.DeepEqual(effects, append([]Effect{}, tc.wantEffects...)) {
				t.Fatalf("effects = %+v, want %+v", effects, tc.wantEffects)
			}
			if m.message != tc.wantMessage || !slices.Equal(append([]string{}, m.marks()...), tc.wantMarks) || m.batching() || m.form.kind != "" {
				t.Fatalf("message %q marks %v batching %v form %q; want %q and %v", m.message, m.marks(), m.batching(), m.form.kind, tc.wantMessage, tc.wantMarks)
			}
		})
	}
}

func TestBatchConfirmations(t *testing.T) {
	tests := []struct {
		name, keys, wantTitle string
		want                  []string
	}{
		{name: "retire names the count", keys: "2 space J x", wantTitle: "Retire 2 marked", want: []string{"Retire 2 marked rules?", "· Directive of r-cand", "· Directive of r-dormant", "▸ No"}},
		{name: "retire names what it skips", keys: "2 space shift+end x", wantTitle: "Retire 8 marked", want: []string{"Retire 8 of the 9 marked rules?", "The others cannot be"}},
		{name: "rescope opens one chooser", keys: "2 space J g", wantTitle: "Rescope 2 marked · which scope?", want: []string{"▸ global", "  milo", "  orion"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, effect := press(NewModel(fixtureInventory()), keys(tc.keys))
			screen := strings.Join(plainScreen(m.View(120, 34)), "\n")
			if effect != nil || !strings.Contains(screen, tc.wantTitle) {
				t.Fatalf("effect %+v; screen lacks %q:\n%s", effect, tc.wantTitle, screen)
			}
			for _, want := range tc.want {
				if !strings.Contains(screen, want) {
					t.Errorf("screen lacks %q:\n%s", want, screen)
				}
			}
		})
	}
}

func TestSingleItemActionsRefuseWithMarks(t *testing.T) {
	tests := []struct{ keys, want string }{
		{"1 j space k c", "Keep selected works on one item at a time; esc clears the marks."},
		{"1 space j m", "Merge works on one item at a time; esc clears the marks."},
		{"1 space j j n", "New rule works on one item at a time; esc clears the marks."},
		{"2 space e", "Edit directive works on one item at a time; esc clears the marks."},
		{"2 space s", "Surfaces works on one item at a time; esc clears the marks."},
		{"2 space E", "Example works on one item at a time; esc clears the marks."},
	}
	for _, tc := range tests {
		t.Run(tc.keys, func(t *testing.T) {
			m, effect := press(NewModel(fixtureInventory()), keys(tc.keys))
			if effect != nil || m.form.kind != "" || m.message != tc.want {
				t.Fatalf("effect %+v form %q message %q, want %q", effect, m.form.kind, m.message, tc.want)
			}
		})
	}
}

func TestBatchProgressAndStop(t *testing.T) {
	m, effect := press(NewModel(fixtureInventory()), keys("2 space J J J p"))
	if !reflect.DeepEqual(effect, &Effect{Kind: effectPin, RuleID: "r-cand"}) || m.message != "Pinning 1 of 3…" {
		t.Fatalf("first item %+v, message %q", effect, m.message)
	}
	if footer := plainScreen(m.View(120, 34))[33]; !strings.HasPrefix(footer, " Pinning 1 of 3…") || !strings.HasSuffix(footer, "esc stop ") {
		t.Fatalf("footer %q, want the progress and esc stop", footer)
	}
	for _, ignored := range keys("q a enter j space") {
		if again, effect := m.Update(ignored); effect != nil || !reflect.DeepEqual(again, m) {
			t.Fatalf("%+v changed a running batch", ignored)
		}
	}
	if _, effect := m.Update(termui.Key{Name: "ctrl+c"}); effect == nil || effect.Kind != effectQuit {
		t.Fatalf("ctrl+c during a batch: %+v", effect)
	}
	m, _ = m.Update(termui.Key{Name: "esc"})
	if m.message != stoppingMessage {
		t.Fatalf("esc: message %q", m.message)
	}
	m = m.batchItemDone(nil)
	m, effect = m.batchStep()
	if !reflect.DeepEqual(effect, &Effect{Kind: effectReload}) {
		t.Fatalf("after esc the next step is %+v, want the closing reload", effect)
	}
	m, _ = m.Loaded(m.inventory, "", nil)
	if m.message != "Stopped. Pinned 1, skipped 1." || !slices.Equal(m.marks(), []string{"r-active", "r-core", "r-dormant"}) {
		t.Fatalf("message %q marks %v", m.message, m.marks())
	}
}

func TestAutoResolveMarked(t *testing.T) {
	m, effect := press(advisedModel(fixtureInventory()), keys("1 end space k k space A"))
	if !reflect.DeepEqual(effect, &Effect{Kind: effectAdvise, SuggestionKey: "duplicate:1"}) {
		t.Fatalf("effect %+v, want the first marked item in list order", effect)
	}
	if r := m.resolve; !r.all || r.total != 2 || !slices.Equal(r.queue, []string{"stale_candidate:1"}) {
		t.Fatalf("run all %v total %d queue %v; want the two marked items", r.all, r.total, r.queue)
	}
}

func TestLoopRunsABatchItemByItem(t *testing.T) {
	refusal := &preferences.CurationError{Code: "not_candidate", Message: "Only candidate or dormant rules can be accepted."}
	tests := []struct {
		name        string
		keys        string
		acceptErr   error
		wantCalls   []string
		wantFrames  []string // in this order
		wantMessage string
	}{
		{
			name: "every item", keys: "2 space J a",
			wantCalls:   []string{"AcceptRule r-cand", "AcceptRule r-dormant"},
			wantFrames:  []string{"Accepting 1 of 2…", "Accepting 2 of 2…", "Accepted 2."},
			wantMessage: "Accepted 2.",
		},
		{
			name: "esc stops after the item running", keys: "2 space J a esc",
			wantCalls:   []string{"AcceptRule r-cand"},
			wantFrames:  []string{"Accepting 1 of 2…", stoppingMessage, "Stopped. Accepted 1."},
			wantMessage: "Stopped. Accepted 1.",
		},
		{
			name: "refusals", keys: "2 space J a", acceptErr: refusal,
			wantCalls:   []string{"AcceptRule r-cand", "AcceptRule r-dormant"},
			wantFrames:  []string{"Accepting 2 of 2…"},
			wantMessage: "Accepted 0; 2 refused: Only candidate or dormant rules can be accepted.",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}, acceptErr: tc.acceptErr}
			var out bytes.Buffer
			if err := loop(curator, nil, tabSuggestions, &termui.Screen{Keys: bufferedKeys(keys(tc.keys)), Size: fixedSize(120, 34), Out: &out}, false, nil, nil); err != nil {
				t.Fatal(err)
			}
			drawn := frames(out.String())
			at := 0
			for _, want := range tc.wantFrames {
				found := slices.IndexFunc(drawn[at:], func(frame string) bool { return strings.Contains(frame, want) })
				if found < 0 {
					t.Fatalf("no frame after %d shows %q", at, want)
				}
				at += found
			}
			if last := drawn[len(drawn)-1]; !strings.Contains(last, tc.wantMessage) {
				t.Fatalf("last frame lacks %q", tc.wantMessage)
			}
			// One read to start and one when the batch ends: items read nothing.
			if !slices.Equal(curator.calls, tc.wantCalls) || curator.reads != 2 {
				t.Fatalf("calls %q reads %d; want %q and 2", curator.calls, curator.reads, tc.wantCalls)
			}
		})
	}
}
