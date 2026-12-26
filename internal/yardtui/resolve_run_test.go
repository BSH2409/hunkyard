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
	"github.com/BSH2409/hunkyard/internal/termui"
)

// pendingInventory has n pending observations, "excerpt 1" to "excerpt n".
func pendingInventory(n int) preferences.Inventory {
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
			name: "the queue is the conflicts, duplicates and observations in list order", steps: []step{pressing("1 end *")},
			wantEffects: []Effect{advise("conflict:1")},
			check: func(m Model) string {
				r := m.resolve
				return complaint(r.all && slices.Equal(r.queue, []string{"duplicate:1", "observation:1"}) && r.total == 3 && r.position == 1 && m.suggestionCursor == 0,
					"queue %v total %d position %d cursor %d", r.queue, r.total, r.position, m.suggestionCursor)
			},
		},
		{
			name: "a vanished item is skipped", steps: []step{pressing("1 *"), deciding(advice("conflict:1", "leave"), nil), reloading(without(without(inventory, "conflict:1"), "duplicate:1"), "", nil)},
			wantEffects: []Effect{advise("conflict:1"), {Kind: effectReload}, advise("observation:1")},
			check: func(m Model) string {
				return complaint(m.resolve.position == 3 && m.suggestionCursor == 0, "position %d cursor %d", m.resolve.position, m.suggestionCursor)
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
				return complaint(m.suggestionCursor == 0 && m.resolve.position == 2 && slices.Equal(m.resolve.log, []string{"✓ kept one · …of r-conf1"}), "cursor %d position %d log %q", m.suggestionCursor, m.resolve.position, m.resolve.log)
			},
		},
		{
			name: "n discards and the run goes on", steps: []step{pressing("1 *"), resolveConflict, pressing("n"), settle},
			wantEffects: []Effect{advise("conflict:1"), {Kind: effectReload}, advise("duplicate:1")},
			check: func(m Model) string {
				return complaint(m.suggestionCursor == 1 && slices.Equal(m.resolve.log, []string{"✗ discarded · …of r-conf1"}), "cursor %d log %q", m.suggestionCursor, m.resolve.log)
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
	inventory := pendingInventory(6)
	steps := []step{pressing("1 *")}
	for i := 1; i <= 5; i++ {
		steps = append(steps, deciding(advice("observation:"+strconv.Itoa(i), "ignore"), nil), reloading(inventory, "", nil))
	}
	m, effects := played(advisedModel(inventory), steps...)
	if last := effects[len(effects)-1]; !reflect.DeepEqual(last, advise("observation:6")) || m.suggestionCursor != 5 {
		t.Fatalf("last effect %+v cursor %d, want the sixth item started under the cursor", last, m.suggestionCursor)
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
	runAll := pendingInventory(6)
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
		{"keep one proposal", inventory, []step{pressing("1 A"), deciding(withReason(advice("conflict:1", "resolve", "rule=r-conf2")), nil)}, []string{"PROPOSAL  keep one", "keep      …of r-conf2", "why"}, nil},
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
					if strings.Count(screen, "❯") != 1 {
						t.Errorf("the list does not mark the item:\n%s", screen)
					}
				})
			}
		}
	}
}

// listRow matches a row of the Rules list: a rule or a group header.
var listRow = regexp.MustCompile(`^((❯|  ) +(candidate|dormant|active|core|conflicted) |── .+ · \d+ ─)`)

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

func TestDistinguishing(t *testing.T) {
	tests := []struct {
		name  string
		texts []string
		want  []string
	}{
		{"a shared start of several words", []string{"Format commit subjects as Refs #<n>: <message>.", "Format commit subjects as Refs #<n> : <message>."}, []string{"…Refs #<n>: <message>.", "…Refs #<n> : <message>."}},
		{"the first word differs", []string{"Use tabs in Ruby.", "Prefer tabs in Ruby."}, []string{"Use tabs in Ruby.", "Prefer tabs in Ruby."}},
		{"only the first word is shared", []string{"Use tabs.", "Use spaces."}, []string{"Use tabs.", "Use spaces."}},
		{"identical texts", []string{"Keep tests local.", "Keep  tests local."}, []string{"Keep tests local.", "Keep tests local."}},
		{"one text starts the other", []string{"Keep tests local.", "Keep tests local unless asked."}, []string{"…tests local.", "…tests local unless asked."}},
		{"three members, the most alike decides", []string{"Run the unit tests first.", "Run the unit checks first.", "Run linters first."}, []string{"…unit tests first.", "…unit checks first.", "Run linters first."}},
		{"one-word texts", []string{"Tabs.", "Spaces."}, []string{"Tabs.", "Spaces."}},
		{"a single text", []string{"Keep tests local."}, []string{"Keep tests local."}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for i := range tc.texts {
				if got := distinguishing(tc.texts, i); got != tc.want[i] {
					t.Errorf("text %d = %q, want %q", i, got, tc.want[i])
				}
			}
		})
	}
}

// commitConflict has the two commit-subject rules that differ only in the
// space before a colon, as a conflict.
func commitConflict() preferences.Inventory {
	inventory := suggestionsFixture()
	colon := fixtureRule("r-colon", "conflicted", "repository", repoB, "communication")
	colon.Directive = commitDirective
	spaced := fixtureRule("r-spaced", "conflicted", "repository", repoB, "communication")
	spaced.Directive = strings.Replace(commitDirective, "#<issue_number>:", "#<issue_number> :", 1)
	inventory.Rules = append(inventory.Rules, colon, spaced)
	inventory.Suggestions = []preferences.Suggestion{{Kind: "conflict", Key: "conflict:commit", RuleIDs: []string{"r-colon", "r-spaced"}, Reason: "These 2 rules conflict: keep one of them."}}
	return inventory
}

func TestAlikeRulesAreToldApart(t *testing.T) {
	inventory := commitConflict()
	menu := menuRows(func() Model { m, _ := press(NewModel(inventory), keys("1 enter")); return m }())
	if menu[0] == menu[1] || !strings.HasPrefix(menu[0], "Keep: …Refs #<issue_number>: <message>") || !strings.HasPrefix(menu[1], "Keep: …Refs #<issue_number> : <message>") {
		t.Fatalf("Keep rows do not differ: %q", menu[:2])
	}
	keepRows := []string{}
	for _, kept := range []string{"r-colon", "r-spaced"} {
		m, _ := played(advisedModel(inventory), pressing("1 A"), deciding(advice("conflict:commit", "resolve", "rule="+kept), nil))
		lines := plainScreen(m.View(120, 34))
		index := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, "keep      ") })
		if index < 0 {
			t.Fatalf("no keep row:\n%s", strings.Join(lines, "\n"))
		}
		_, row, _ := strings.Cut(lines[index], "keep      ")
		keepRows = append(keepRows, row)
		if raw := strings.Join(m.View(120, 34), "\n"); !strings.Contains(raw, termui.AttrBold+"#<issue_number>"+termui.AttrReset) || !strings.Contains(raw, termui.AttrBold+"#<issue_number>:"+termui.AttrReset) {
			t.Errorf("the words that differ are not bold in the item lines")
		}
	}
	if keepRows[0] == keepRows[1] || !strings.HasPrefix(keepRows[0], "…Refs #<issue_number>:") {
		t.Fatalf("keep rows = %q, want them told apart", keepRows)
	}
}

func TestHelpListsTheMovementKeys(t *testing.T) {
	want := []string{"Move", "↑↓ j k move", "pgup pgdn page", "home end first and last", "←→ h l 0-4 tabs", "enter actions, or open on Today", "A auto resolve", "* resolve all", "ctrl+c quit"}
	for _, size := range [][2]int{{120, 34}, {80, 24}, {60, 22}} {
		m, _ := press(NewModel(fixtureInventory()), keys("?"))
		lines := plainScreen(m.View(size[0], size[1]))
		screen := strings.Join(lines, "\n")
		if at := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, " Move ") }); at < 1 || at > 2 {
			t.Errorf("%v: help does not start with the movement keys:\n%s", size, screen)
		}
		for _, text := range want {
			if !strings.Contains(screen, text) {
				t.Errorf("%v: help lacks %q:\n%s", size, text, screen)
			}
		}
	}
}

// suggestionRow matches a row of the suggestions list.
var suggestionRow = regexp.MustCompile(`^(❯ |  )(\* |  )(CONFLICT|DUPLICATE|PENDING|STALE)`)

func TestViewMenuKeepsTheItem(t *testing.T) {
	inventory := fixtureInventory()
	inventory.Rules[0].Directive = "Name boolean helpers with a question prefix so that readers know at a glance that the helper answers yes or no."
	inventory.Observations[0].Excerpt = "please always indent the ruby files in this repository with tabs and never with spaces, even in generated files"
	for i, id := range []string{"r-dormant", "r-active", "r-core", "r-dup1"} {
		inventory.Suggestions = append(inventory.Suggestions, preferences.Suggestion{Kind: "stale_candidate", Key: "stale_candidate:" + strconv.Itoa(i+2), RuleIDs: []string{id}, AgeDays: 40})
	}
	inventory.Suggestions[0].Reason = "These 2 rules conflict: keep one of them."
	tests := []struct {
		name     string
		keys     string
		headline string
		listRow  *regexp.Regexp
	}{
		{"conflict", "1 enter", inventory.Suggestions[0].Reason, suggestionRow},
		{"observation", "1 j j enter", `"` + inventory.Observations[0].Excerpt + `"`, suggestionRow},
		{"stale candidate", "1 j j j enter", inventory.Rules[0].Directive, suggestionRow},
		{"rule", "2 enter", inventory.Rules[0].Directive, listRow},
	}
	for _, tc := range tests {
		for _, size := range [][2]int{{80, 24}, {60, 18}} {
			t.Run(fmt.Sprintf("%s %dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				m, _ := press(NewModel(inventory), keys(tc.keys))
				lines := plainScreen(m.View(size[0], size[1]))
				screen := strings.Join(lines, "\n")
				wrapped := termui.Wrap(tc.headline, size[0]-1)
				for _, text := range wrapped[:min(2, len(wrapped))] {
					if !slices.Contains(lines, " "+text) {
						t.Errorf("missing the item line %q:\n%s", text, screen)
					}
				}
				rows := 0
				for _, line := range lines {
					if tc.listRow.MatchString(line) {
						rows++
					}
				}
				if rows < menuListRows || !strings.Contains(screen, "▸ ") {
					t.Errorf("%d list rows, want %d, and the menu cursor:\n%s", rows, menuListRows, screen)
				}
			})
		}
	}
}
