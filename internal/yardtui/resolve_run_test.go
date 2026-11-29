package yardtui

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

// observationInbox has n pending observations, "excerpt 1" to "excerpt n".
func observationInbox(n int) preferences.Inventory {
	inventory := fixtureInventory()
	inventory.Suggestions, inventory.Observations = nil, nil
	for i := 1; i <= n; i++ {
		id := "obs-" + strconv.Itoa(i)
		inventory.Observations = append(inventory.Observations, preferences.InventoryObservation{ID: id, Excerpt: "excerpt " + strconv.Itoa(i)})
		inventory.Suggestions = append(inventory.Suggestions, preferences.Suggestion{Kind: "observation", Key: "observation:" + strconv.Itoa(i), ObservationID: id})
	}
	return inventory
}

func TestResolveAll(t *testing.T) {
	inventory := fixtureInventory()
	settle := reloading(inventory, "", nil)
	resolveConflict := deciding(advice("conflict:1", "resolve", "rule=r-conf1"), nil)
	tests := []struct {
		name        string
		steps       []step
		wantEffects []Effect
		check       func(Model) string
	}{
		{
			name: "the queue is the conflicts, duplicates and observations in inbox order", steps: []step{pressing("1 end *")},
			wantEffects: []Effect{advise("conflict:1")},
			check: func(m Model) string {
				r := m.resolve
				return complaint(r.all && slices.Equal(r.queue, []string{"duplicate:1", "observation:1"}) && r.total == 3 && r.position == 1 && m.inboxCursor == 0,
					"queue %v total %d position %d cursor %d", r.queue, r.total, r.position, m.inboxCursor)
			},
		},
		{
			name: "a vanished item is skipped", steps: []step{pressing("1 *"), deciding(advice("conflict:1", "leave"), nil), reloading(without(without(inventory, "conflict:1"), "duplicate:1"), "", nil)},
			wantEffects: []Effect{advise("conflict:1"), {Kind: effectReload}, advise("observation:1")},
			check: func(m Model) string {
				return complaint(m.resolve.position == 3 && m.inboxCursor == 0, "position %d cursor %d", m.resolve.position, m.inboxCursor)
			},
		},
		{
			name: "a proposal stops the run", steps: []step{pressing("1 *"), resolveConflict},
			wantEffects: []Effect{advise("conflict:1")},
			check:       func(m Model) string { return complaint(m.resolve.phase == resolvePending, "phase %d", m.resolve.phase) },
		},
		{
			name: "y applies and the run goes on", steps: []step{pressing("1 *"), resolveConflict, pressing("y"), reloading(without(inventory, "conflict:1"), "Conflict resolved.", nil)},
			wantEffects: []Effect{advise("conflict:1"), {Kind: effectResolve, RuleID: "r-conf1"}, advise("duplicate:1")},
			check: func(m Model) string {
				return complaint(m.inboxCursor == 0 && m.resolve.position == 2 && slices.Equal(m.resolve.log, []string{"✓ kept one · Directive of r-conf1"}), "cursor %d position %d log %q", m.inboxCursor, m.resolve.position, m.resolve.log)
			},
		},
		{
			name: "n discards and the run goes on", steps: []step{pressing("1 *"), resolveConflict, pressing("n"), settle},
			wantEffects: []Effect{advise("conflict:1"), {Kind: effectReload}, advise("duplicate:1")},
			check: func(m Model) string {
				return complaint(m.inboxCursor == 1 && slices.Equal(m.resolve.log, []string{"✗ discarded · Directive of r-conf1"}), "cursor %d log %q", m.inboxCursor, m.resolve.log)
			},
		},
		{
			name: "an edited proposal applies and the run goes on", steps: []step{pressing("1 j *"), deciding(advice("duplicate:1", "merge", "rule=r-dup1"), nil), pressing("e enter enter enter y"), settle},
			wantEffects: []Effect{advise("conflict:1")},
		},
		{
			name: "an error stops the run and keeps what was done", steps: []step{pressing("1 *"), deciding(advice("conflict:1", "leave"), nil), settle, deciding(preferences.Advice{}, &preferences.CurationError{Message: "claude gave no decision"}), pressing("j")},
			wantEffects: []Effect{advise("conflict:1"), {Kind: effectReload}, advise("duplicate:1")},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveOff && m.message == "Auto resolve: 1 left as is.", "phase %d message %q", m.resolve.phase, m.message)
			},
		},
		{
			name: "esc stops the run with its tally", steps: []step{pressing("1 *"), deciding(advice("conflict:1", "leave"), nil), settle, pressing("esc")},
			wantEffects: []Effect{advise("conflict:1"), {Kind: effectReload}, advise("duplicate:1"), {Kind: effectStopAdvice}},
			check: func(m Model) string {
				return complaint(m.message == "Auto resolve stopped: 1 left as is.", "message %q", m.message)
			},
		},
		{
			name: "an empty queue says so", steps: []step{reloading(without(without(without(inventory, "conflict:1"), "duplicate:1"), "observation:1"), "", nil), pressing("1 *")},
			check: func(m Model) string {
				return complaint(m.resolve.phase == resolveOff && strings.HasPrefix(m.message, "Nothing to resolve"), "message %q", m.message)
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, effects := played(advisedModel(inventory), tc.steps...)
			if tc.wantEffects != nil && !reflect.DeepEqual(effects[:min(len(effects), len(tc.wantEffects))], tc.wantEffects) {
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

func TestResolveAllTally(t *testing.T) {
	inventory := fixtureInventory()
	settle := reloading(inventory, "", nil)
	conflict := func(action string, keys string) []step {
		return []step{deciding(advice("conflict:1", action, "rule=r-conf1"), nil), pressing(keys), settle}
	}
	duplicate := func(action string, keys string) []step {
		return []step{deciding(advice("duplicate:1", action, "rule=r-dup1"), nil), pressing(keys), settle}
	}
	observation := func(action string, keys string) []step {
		return []step{deciding(advice("observation:1", action, "directive=Tabs.", "scope=global", "surfaces=ruby"), nil), pressing(keys), settle}
	}
	tests := []struct {
		steps [][]step
		want  string
	}{
		{[][]step{conflict("leave", ""), duplicate("separate", ""), observation("ignore", "")}, "Auto resolve: 2 applied, 1 left as is."},
		{[][]step{conflict("resolve", "y"), duplicate("separate", ""), observation("create", "n")}, "Auto resolve: 2 applied, 1 discarded."},
		{[][]step{conflict("leave", ""), duplicate("leave", ""), observation("leave", "")}, "Auto resolve: 3 left as is."},
		{[][]step{conflict("resolve", "n"), duplicate("merge", "y"), observation("leave", "")}, "Auto resolve: 1 applied, 1 discarded, 1 left as is."},
		{[][]step{conflict("resolve", "y"), duplicate("merge", "y"), observation("create", "y")}, "Auto resolve: 3 applied."},
	}
	for _, tc := range tests {
		t.Run(tc.want, func(t *testing.T) {
			m, _ := played(advisedModel(inventory), append([]step{pressing("1 *")}, slices.Concat(tc.steps...)...)...)
			if m.resolve.phase != resolveOff || m.message != tc.want {
				t.Fatalf("phase %d message %q, want %q", m.resolve.phase, m.message, tc.want)
			}
		})
	}
}

func TestResolveAllLogsTheLastFour(t *testing.T) {
	inventory := observationInbox(6)
	steps := []step{pressing("1 *")}
	for i := 1; i <= 5; i++ {
		steps = append(steps, deciding(advice("observation:"+strconv.Itoa(i), "ignore"), nil), reloading(inventory, "", nil))
	}
	m, effects := played(advisedModel(inventory), steps...)
	if last := effects[len(effects)-1]; !reflect.DeepEqual(last, advise("observation:6")) || m.inboxCursor != 5 {
		t.Fatalf("last effect %+v cursor %d, want the sixth item started under the cursor", last, m.inboxCursor)
	}
	screen := strings.Join(plainScreen(m.View(120, 34)), "\n")
	for i := 2; i <= 5; i++ {
		if !strings.Contains(screen, `✓ ignored · "excerpt `+strconv.Itoa(i)+`"`) {
			t.Fatalf("log lacks item %d:\n%s", i, screen)
		}
	}
	if strings.Contains(screen, `ignored · "excerpt 1"`) || !strings.Contains(screen, "· 6 of 6") {
		t.Fatalf("log shows more than four items or no position:\n%s", screen)
	}
	m, _ = played(m, deciding(advice("observation:6", "ignore"), nil), reloading(inventory, "", nil))
	if m.message != "Auto resolve: 6 applied." {
		t.Fatalf("message %q", m.message)
	}
}

var longReason = "Both rules ask for the same commit subject format, one with a colon and one without; keeping the stricter one loses nothing."

func TestViewResolve(t *testing.T) {
	inventory := fixtureInventory()
	inventory.Rules[7].Directive = commitDirective
	inventory.Rules[8].Directive = "Prefix commit subjects with the issue reference when one exists, so the log links each change to its ticket."
	withReason := func(a preferences.Advice) preferences.Advice {
		a.Reason = longReason
		return a
	}
	notes := []preferences.AdviceEvent{}
	for i := 1; i <= 80; i++ {
		notes = append(notes, preferences.AdviceEvent{Kind: "note", Text: fmt.Sprintf("note line %d says something about the two rules.\n", i)})
	}
	runAll := observationInbox(6)
	runAllSteps := []step{pressing("1 *")}
	for i := 1; i <= 5; i++ {
		runAllSteps = append(runAllSteps, deciding(advice("observation:"+strconv.Itoa(i), []string{"ignore", "leave"}[i%2]), nil), reloading(runAll, "", nil))
	}
	states := []struct {
		name      string
		inventory preferences.Inventory
		steps     []step
		want      []string // each visible at every size
		wantNot   []string // none visible at any size
	}{
		{"thinking", inventory, []step{pressing("1 j A"), noting(preferences.AdviceEvent{Kind: "thinking", Tokens: 239})}, []string{"Resolving with " + testAdviser, "thinking… 239 tokens", "esc stop"}, nil},
		{"long notes", inventory, []step{pressing("1 j A"), noting(notes...)}, []string{"Resolving with", "note line 80 says"}, nil},
		{"merge proposal", inventory, []step{pressing("1 j A"), noting(notes[:3]...), deciding(withReason(advice("duplicate:1", "merge", "rule=r-dup1", "directive=Format commit subjects as Refs #<n>: <message>.", "scope=global")), nil)}, []string{"Resolving with", "PROPOSAL  merge", "keep", "wording", "scope", "why       Both rules"}, nil},
		{"keep one proposal", inventory, []step{pressing("1 A"), deciding(withReason(advice("conflict:1", "resolve", "rule=r-conf2")), nil)}, []string{"PROPOSAL  keep one", "keep      Directive of r-conf2", "why"}, nil},
		{"new rule proposal", inventory, []step{pressing("1 j j A"), deciding(withReason(advice("observation:1", "create", "directive=Indent with tabs.", "scope=repository:"+repoA, "surfaces=naming,ruby")), nil)}, []string{"PROPOSAL  new rule", "wording", "scope     milo", "surfaces  naming, ruby", "why"}, nil},
		{"retire proposal", inventory, []step{pressing("1 end A"), deciding(withReason(advice("stale_candidate:1", "retire", "rule=r-cand")), nil)}, []string{"PROPOSAL  retire", "why"}, nil},
		{"applied", inventory, []step{pressing("1 j A"), noting(notes...), deciding(withReason(advice("duplicate:1", "separate")), nil), reloading(inventory, "", nil)}, []string{"Resolving with", "APPLIED  keep separate", "why", "any key continues"}, nil},
		{"accepted", inventory, []step{pressing("1 end A"), deciding(withReason(advice("stale_candidate:1", "accept", "rule=r-cand")), nil), reloading(inventory, "", nil)}, []string{"APPLIED  accept"}, nil},
		{"ignored", inventory, []step{pressing("1 j j A"), deciding(withReason(advice("observation:1", "ignore")), nil), reloading(inventory, "", nil)}, []string{"APPLIED  ignore", `"tabs"`}, nil},
		{"left", inventory, []step{pressing("1 j A"), deciding(withReason(advice("duplicate:1", "leave")), nil)}, []string{"LEFT AS IS", "why"}, nil},
		{"error", inventory, []step{pressing("1 j A"), noting(notes...), deciding(preferences.Advice{}, &preferences.CurationError{Message: "claude proposed something the Yard cannot apply: \"tabs\" is not a known surface"})}, []string{"Resolving with", "claude proposed something", "any key continues"}, nil},
		{name: "proposal without a reason", inventory: inventory, steps: []step{pressing("1 j A"), deciding(advice("duplicate:1", "merge", "rule=r-dup1", "reason="), nil)}, want: []string{"PROPOSAL  merge", "keep"}, wantNot: []string{"why"}},
		{name: "applied without a reason", inventory: inventory, steps: []step{pressing("1 j A"), deciding(advice("duplicate:1", "separate", "reason="), nil), reloading(inventory, "", nil)}, want: []string{"APPLIED  keep separate"}, wantNot: []string{"why"}},
		{name: "left without a reason", inventory: inventory, steps: []step{pressing("1 j A"), deciding(advice("duplicate:1", "leave", "reason="), nil)}, want: []string{"LEFT AS IS"}, wantNot: []string{"why", "LEFT AS IS "}},
		{"run-all with a log", runAll, append(slices.Clone(runAllSteps), noting(notes[:2]...)), []string{"✓ ignored · \"excerpt 4\"", "– left as is · \"excerpt 5\"", "Resolving with", "· 6 of 6", "note line 2"}, nil},
	}
	sizes := [][2]int{{120, 34}, {80, 24}, {60, 18}}
	for _, state := range states {
		m, _ := played(advisedModel(state.inventory), state.steps...)
		for _, size := range sizes {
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
						if w := textWidth(line); w > width {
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
					if strings.Count(screen, "❯") != 1 {
						t.Errorf("the list does not mark the item:\n%s", screen)
					}
				})
			}
		}
	}
}

// listRow matches a row of the Rules list.
var listRow = regexp.MustCompile(`^(❯|  ) +(candidate|dormant|active|core|conflicted) `)

func TestViewMenuKeepsTheList(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {80, 16}, {60, 18}} {
		for _, tokens := range []string{"2 enter", "2 enter end"} {
			m, _ := press(NewModel(fixtureInventory()), keys(tokens))
			lines := plainScreen(m.View(size[0], size[1]))
			rows := 0
			for _, line := range lines {
				if listRow.MatchString(line) {
					rows++
				}
			}
			screen := strings.Join(lines, "\n")
			if rows < menuListRows || !strings.Contains(screen, "▸ ") {
				t.Errorf("%v %q: %d list rows, want at least %d and the menu cursor:\n%s", size, tokens, rows, menuListRows, screen)
			}
		}
	}
}
