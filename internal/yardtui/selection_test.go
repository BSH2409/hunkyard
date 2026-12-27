package yardtui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// pagedRules has 25 global rules, r-00 to r-24.
func pagedRules() preferences.Inventory {
	inventory := preferences.Inventory{Surfaces: fixtureSurfaces}
	for i := range 25 {
		inventory.Rules = append(inventory.Rules, fixtureRule(fmt.Sprintf("r-%02d", i), "active", "global", "", "naming"))
	}
	return inventory
}

func ruleRange(from, to int) []string {
	ids := []string{}
	for i := from; i <= to; i++ {
		ids = append(ids, fmt.Sprintf("r-%02d", i))
	}
	return ids
}

func TestMarkingRows(t *testing.T) {
	paged := pagedRules()
	tests := []struct {
		name       string
		inventory  *preferences.Inventory
		keys       string
		wantMarks  []string
		wantCursor int
	}{
		{name: "shift+down marks the row left and the row arrived at", keys: "1 shift+down", wantMarks: []string{"conflict:1", "duplicate:1"}, wantCursor: 1},
		{name: "holding shift marks a run", keys: "1 shift+down shift+down", wantMarks: []string{"conflict:1", "duplicate:1", "observation:1"}, wantCursor: 2},
		{name: "shift+up marks upwards", keys: "1 end shift+up shift+up", wantMarks: []string{"duplicate:1", "observation:1", "stale_candidate:1"}, wantCursor: 1},
		{name: "moving back shrinks the run", keys: "1 shift+down shift+down shift+up", wantMarks: []string{"conflict:1", "duplicate:1"}, wantCursor: 1},
		{name: "moving back to the anchor keeps only it", keys: "1 shift+down shift+down shift+up shift+up", wantMarks: []string{"conflict:1"}, wantCursor: 0},
		{name: "moving past the anchor turns the run round", keys: "1 j shift+down shift+up shift+up", wantMarks: []string{"conflict:1", "duplicate:1"}, wantCursor: 0},
		{name: "J and K mark as shifted arrows do", keys: "1 J J K", wantMarks: []string{"conflict:1", "duplicate:1"}, wantCursor: 1},
		{name: "plain movement drops the anchor and keeps the marks", keys: "1 shift+down j shift+down", wantMarks: []string{"conflict:1", "duplicate:1", "observation:1", "stale_candidate:1"}, wantCursor: 3},
		{name: "a new run shrinks back to its own anchor", keys: "1 shift+down j shift+down shift+up", wantMarks: []string{"conflict:1", "duplicate:1", "observation:1"}, wantCursor: 2},
		{name: "a run passing back keeps a mark made with space", keys: "1 j j space k k shift+down shift+up", wantMarks: []string{"conflict:1", "observation:1"}, wantCursor: 0},
		{name: "space ends a run", keys: "1 shift+down shift+down space shift+up", wantMarks: []string{"conflict:1", "duplicate:1", "observation:1"}, wantCursor: 1},
		{name: "a run stops at the last row", keys: "1 end shift+down", wantMarks: []string{"stale_candidate:1"}, wantCursor: 3},
		{name: "rules: a run crosses group headers", keys: "2 end k k shift+down shift+down", wantMarks: []string{"r-dup1", "r-dup2", "r-imported"}, wantCursor: 8},
		{name: "rules: shift+pgdn marks a page", inventory: &paged, keys: "2 shift+pgdn", wantMarks: ruleRange(0, 10), wantCursor: 10},
		{name: "rules: shift+pgup takes the page back", inventory: &paged, keys: "2 shift+pgdn shift+pgup", wantMarks: ruleRange(0, 0), wantCursor: 0},
		{name: "rules: shift+end marks to the last", inventory: &paged, keys: "2 j j shift+end", wantMarks: ruleRange(2, 24), wantCursor: 24},
		{name: "rules: shift+home marks to the first", inventory: &paged, keys: "2 end shift+home", wantMarks: ruleRange(0, 24), wantCursor: 0},
		{name: "space marks the selected item", keys: "1 j space", wantMarks: []string{"duplicate:1"}, wantCursor: 1},
		{name: "space again unmarks it", keys: "1 j space space", wantMarks: []string{}, wantCursor: 1},
		{name: "space marks a rule", keys: "2 j space", wantMarks: []string{"r-dormant"}, wantCursor: 1},
		{name: "space marks an imported rule", keys: "2 j j j j j j space", wantMarks: []string{"r-imported"}, wantCursor: 6},
		{name: "space marks a retired rule", keys: "2 t t t t space", wantMarks: []string{"r-retired"}, wantCursor: 0},
		{name: "esc clears the marks", keys: "1 space J esc", wantMarks: []string{}, wantCursor: 1},
		{name: "esc clears the rules' marks", keys: "2 space J esc", wantMarks: []string{}, wantCursor: 1},
		{name: "marks belong to their tab", keys: "1 space J 2", wantMarks: []string{}, wantCursor: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inventory := fixtureInventory()
			if tc.inventory != nil {
				inventory = *tc.inventory
			}
			m, effect := press(NewModel(inventory), keys(tc.keys))
			if effect != nil {
				t.Fatalf("effect = %+v, want none", effect)
			}
			if got := m.marks(); !slices.Equal(append([]string{}, got...), tc.wantMarks) || m.cursor() != tc.wantCursor {
				t.Fatalf("marks %v cursor %d, want %v and %d", got, m.cursor(), tc.wantMarks, tc.wantCursor)
			}
		})
	}
}

func TestEscClearsOnlyTheCurrentTab(t *testing.T) {
	m, _ := press(NewModel(fixtureInventory()), keys("1 space 2 space esc 1"))
	if !slices.Equal(m.marks(), []string{"conflict:1"}) || len(m.selections[tabRules].marked) != 0 {
		t.Fatalf("suggestion marks %v, rules marks %v; want conflict:1 and none", m.marks(), m.selections[tabRules].marked)
	}
	if m, _ = press(m, keys("esc esc")); !strings.Contains(m.message, "esc does nothing here") {
		t.Fatalf("esc without marks: message %q, want it to do nothing as before", m.message)
	}
}

func TestMarksSurviveReload(t *testing.T) {
	m, _ := press(NewModel(fixtureInventory()), keys("1 space end space 2 space end k space shift+down"))
	reloaded := without(fixtureInventory(), "conflict:1")
	reloaded.Rules = slices.DeleteFunc(slices.Clone(reloaded.Rules), func(rule preferences.InventoryRule) bool { return rule.ID == "r-dup1" })
	m, _ = m.Loaded(reloaded, "", nil)
	if suggestions, rules := m.selections[tabSuggestions], m.selections[tabRules]; !slices.Equal(suggestions.marked, []string{"stale_candidate:1"}) || !slices.Equal(rules.marked, []string{"r-cand", "r-dup2"}) || rules.ranging {
		t.Fatalf("suggestions %+v rules %+v; want the vanished items unmarked and the run ended", suggestions, rules)
	}
}

func TestClickingTheMarkerColumn(t *testing.T) {
	for _, size := range [][2]int{{120, 34}, {80, 24}, {60, 18}} {
		for _, tc := range []struct {
			tab   string
			index int
			id    string
		}{{"1", 2, "observation:1"}, {"2", 1, "r-dormant"}} {
			t.Run(fmt.Sprintf("tab %s %v", tc.tab, size), func(t *testing.T) {
				m, _ := press(NewModel(fixtureInventory()), keys(tc.tab))
				f := m.frame(size[0], size[1])
				marker, ok := regionWith(f, termui.Click{Kind: clickMark, Index: tc.index})
				if !ok || marker.From != 2 || marker.To != 4 {
					t.Fatalf("marker region %+v (found %v), want cells 2 to 4", marker, ok)
				}
				clicked, effect := m.Clicked(marker.From, marker.Row, size[0], size[1])
				if effect != nil || !slices.Equal(clicked.marks(), []string{tc.id}) || clicked.cursor() != m.cursor() {
					t.Fatalf("click marked %v, cursor %d, effect %+v; want %s marked and the cursor kept", clicked.marks(), clicked.cursor(), effect, tc.id)
				}
				f = clicked.frame(size[0], size[1])
				if row := plainLine(f.Lines[marker.Row]); cells(row, 2, 4) != markGlyph+" " {
					t.Fatalf("marked row %q lacks the glyph in its marker column", row)
				}
				if again, _ := clicked.Clicked(marker.From+1, marker.Row, size[0], size[1]); len(again.marks()) != 0 {
					t.Fatalf("a second click left marks %v", again.marks())
				}
			})
		}
	}
}

func TestViewWithMarks(t *testing.T) {
	tests := []struct {
		name   string
		keys   string
		rows   []string // rows of the list, each on some line
		footer string   // the footer starts with it at 120 columns
	}{
		{name: "suggestions", keys: "1 space J", rows: []string{"  * CONFLICT", "❯ * DUPLICATE", "    PENDING"}, footer: " d keep separate   A auto resolve   enter actions   space unmark   esc clear marks"},
		{name: "rules", keys: "2 space J J", rows: []string{"  * candidate", "❯ * active", "    core"}, footer: " a accept   g rescope   p pin   x retire   m merge   enter actions"},
	}
	for _, tc := range tests {
		for _, size := range [][2]int{{120, 34}, {80, 24}, {60, 18}} {
			t.Run(fmt.Sprintf("%s %dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				m, _ := press(NewModel(fixtureInventory()), keys(tc.keys))
				lines := plainScreen(m.View(size[0], size[1]))
				screen := strings.Join(lines, "\n")
				if len(lines) != size[1] {
					t.Fatalf("%d lines, want %d", len(lines), size[1])
				}
				for _, line := range lines {
					if termui.TextWidth(line) > size[0] {
						t.Fatalf("line %q is wider than %d:\n%s", line, size[0], screen)
					}
				}
				if want := fmt.Sprintf("%d marked", len(m.marks())); !strings.Contains(lines[1], want) {
					t.Errorf("the rule line %q lacks %q", lines[1], want)
				}
				for _, row := range tc.rows {
					if !slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, row) }) {
						t.Errorf("no row starts %q:\n%s", row, screen)
					}
				}
				if footer := lines[len(lines)-1]; size[0] == 120 && !strings.HasPrefix(footer, tc.footer) {
					t.Errorf("footer %q, want it to start %q", footer, tc.footer)
				}
			})
		}
	}
}

func TestHelpListsTheSelectionKeys(t *testing.T) {
	m, _ := press(NewModel(fixtureInventory()), keys("?"))
	screen := strings.Join(plainScreen(m.View(200, 60)), "\n")
	for _, want := range []string{"Select", "space mark", "shift+↑↓ J K mark a run", "shift+pgup pgdn mark a page", "shift+home end mark to the first or last", "esc clear marks", "Marked", "d keep separate", "i ignore", "a accept", "g rescope", "p pin", "x retire", "u restore", "m merge", "A auto resolve"} {
		if !strings.Contains(screen, want) {
			t.Errorf("help lacks %q:\n%s", want, screen)
		}
	}
}
