package yardtui

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/termui"
)

// menuIndex is the index of the first menu row whose label starts with
// prefix, or -1.
func menuIndex(m Model, prefix string) int {
	items, _, _ := m.menuItems()
	return slices.IndexFunc(items, func(item menuItem) bool { return strings.HasPrefix(item.label, prefix) })
}

// menuRows is the menu's labels, the read-only note and a "──" for the rule
// between the two groups, in order.
func menuRows(m Model) []string {
	items, viewStart, readOnly := m.menuItems()
	rows := []string{}
	for i, item := range items {
		if i == viewStart {
			if readOnly {
				rows = append(rows, readOnlyMessage)
			}
			if i > 0 || readOnly {
				rows = append(rows, "──")
			}
		}
		rows = append(rows, item.label+" ["+termui.KeyDisplay(item.shortcut)+"]")
	}
	return rows
}

func actionID(a action) string { return fmt.Sprint(a.key, a.on) }

// TestMenuRowsRunLikeTheirShortcuts opens the menu in situations that
// between them show every action with a menu label, and checks that each
// row leaves the same model and effect as pressing its shortcut.
func TestMenuRowsRunLikeTheirShortcuts(t *testing.T) {
	situations := []struct {
		name  string
		keys  []termui.Key
		packs bool // packInventory instead of fixtureInventory
	}{
		{"conflict", keys("1"), false},
		{"duplicate", keys("1 j"), false},
		{"observation", keys("1 j j"), false},
		{"stale candidate", keys("1 end"), false},
		{"candidate rule", keys("2"), false},
		{"pinned rule", keys("2 j j j"), false},
		{"retired rule", keys("2 t t t t"), false},
		{"two marked rules", keys("2 space j space"), false},
		{"marked suggestions", keys("1 space J J J"), false},
		{"marked retired rule", keys("2 t t t t space"), false},
		{"marked pinned rule", keys("2 j j j space"), false},
		{"pack rule", keys("2 j j j j j j"), true},
		{"muted pack rule", keys("2 t t t t end"), true},
		{"pack", keys("3"), true},
		{"disabled pack", keys("3 j"), true},
	}
	covered := map[string]bool{}
	for _, situation := range situations {
		inventory := fixtureInventory()
		if situation.packs {
			inventory = packInventory()
		}
		base, _ := press(NewModel(inventory), situation.keys)
		opened, _ := base.Update(termui.Key{Name: "enter"})
		if !opened.showMenu {
			t.Fatalf("%s: enter did not open the menu", situation.name)
		}
		items, _, _ := opened.menuItems()
		for i, item := range items {
			if item.member >= 0 {
				continue
			}
			if a, ok := opened.actionFor(item.key); ok {
				covered[actionID(a)] = true
			}
			t.Run(situation.name+" "+item.label, func(t *testing.T) {
				viaMenu, menuEffect := press(opened, slices.Concat(slices.Repeat(keys("down"), i), keys("enter")))
				if item.stays {
					after, _, _ := viaMenu.menuItems()
					if !viaMenu.showMenu || after[viaMenu.menuCursor].key != item.key {
						t.Fatalf("filter row closed the menu or left its row: open %v, cursor %d", viaMenu.showMenu, viaMenu.menuCursor)
					}
					viaMenu, _ = viaMenu.Update(termui.Key{Name: "esc"})
				}
				viaKey, keyEffect := base.Update(termui.KeyNamed(item.key))
				if !reflect.DeepEqual(menuEffect, keyEffect) {
					t.Fatalf("menu effect = %+v, shortcut effect = %+v", menuEffect, keyEffect)
				}
				if !reflect.DeepEqual(viaMenu, viaKey) {
					t.Fatalf("menu model = %s\nshortcut model = %s", summary(viaMenu), summary(viaKey))
				}
			})
		}
	}
	for _, a := range actions {
		if a.menu != "" && !covered[actionID(a)] {
			t.Errorf("no situation shows the %q action (%s) in the menu; add one", a.menu, a.key)
		}
	}
}

func TestMenuRows(t *testing.T) {
	tests := []struct {
		name string
		keys []termui.Key
		want []string
	}{
		{
			name: "conflict",
			keys: keys("1 enter"),
			want: []string{"Keep: …of r-conf1 []", "Keep: …of r-conf2 []", "Mark [space]", "Auto resolve [A]", "──", "Resolve all [*]", "AI and model [M]", "Maintain now [N]", "Auto polish now [O]", "Setup and settings [D]", "Reload [r]", "Help [?]", "Quit [q]"},
		},
		{
			name: "duplicate",
			keys: keys("1 j enter"),
			want: []string{"Merge [m]", "Keep separate [d]", "Mark [space]", "Auto resolve [A]", "──", "Resolve all [*]", "AI and model [M]", "Maintain now [N]", "Auto polish now [O]", "Setup and settings [D]", "Reload [r]", "Help [?]", "Quit [q]"},
		},
		{name: "observation", keys: keys("1 j j enter"), want: []string{"New rule [n]", "Ignore [i]", "Mark [space]", "Auto resolve [A]", "──", "Resolve all [*]", "AI and model [M]", "Maintain now [N]", "Auto polish now [O]", "Setup and settings [D]", "Reload [r]", "Help [?]", "Quit [q]"}},
		{name: "stale candidate", keys: keys("1 end enter"), want: []string{"Accept [a]", "Retire [x]", "Mark [space]", "Auto resolve [A]", "──", "Resolve all [*]", "AI and model [M]", "Maintain now [N]", "Auto polish now [O]", "Setup and settings [D]", "Reload [r]", "Help [?]", "Quit [q]"}},
		{
			name: "candidate rule",
			keys: keys("2 enter"),
			want: []string{
				"Accept [a]", "Rescope [g]", "Edit directive [e]", "Example [E]", "Surfaces [s]", "Pin [p]", "Retire [x]", "Mark [space]", "──",
				"New rule [n]", "Polish: all scopes [P]", "Status: live [t]", "Scope: all [o]", "Surface: all [f]", "Search [/]", "AI and model [M]", "Maintain now [N]", "Auto polish now [O]", "Setup and settings [D]", "Reload [r]", "Help [?]", "Quit [q]",
			},
		},
		{
			name: "pinned marked rule with two marks",
			keys: keys("2 space j j j space enter"),
			want: []string{
				"Accept 1 marked [a]", "Rescope 2 marked [g]", "Pin 1 marked [p]", "Retire 2 marked [x]", "Merge 2 marked [m]", "Clear marks [esc]", "──",
				"New rule [n]", "Polish: all scopes [P]", "Status: live [t]", "Scope: all [o]", "Surface: all [f]", "Search [/]", "AI and model [M]", "Maintain now [N]", "Auto polish now [O]", "Setup and settings [D]", "Reload [r]", "Help [?]", "Quit [q]",
			},
		},
		{
			name: "retired rule",
			keys: keys("2 t t t t enter"),
			want: []string{"Restore [u]", "Mark [space]", "──", "New rule [n]", "Polish: all scopes [P]", "Status: retired [t]", "Scope: all [o]", "Surface: all [f]", "Search [/]", "AI and model [M]", "Maintain now [N]", "Auto polish now [O]", "Setup and settings [D]", "Reload [r]", "Help [?]", "Quit [q]"},
		},
		{
			name: "imported rule",
			keys: keys("2 j j j j j j enter"),
			want: []string{"Write a check [W]", "Mark [space]", readOnlyMessage, "──", "New rule [n]", "Polish: all scopes [P]", "Status: live [t]", "Scope: all [o]", "Surface: all [f]", "Search [/]", "AI and model [M]", "Maintain now [N]", "Auto polish now [O]", "Setup and settings [D]", "Reload [r]", "Help [?]", "Quit [q]"},
		},
		{
			name: "every suggestion marked",
			keys: keys("1 space J J J enter"),
			want: []string{
				"Keep separate 1 marked [d]", "Ignore 1 marked [i]", "Accept 1 marked [a]", "Retire 1 marked [x]", "Auto resolve 4 marked [A]", "Clear marks [esc]", "──",
				"Resolve all [*]", "AI and model [M]", "Maintain now [N]", "Auto polish now [O]", "Setup and settings [D]", "Reload [r]", "Help [?]", "Quit [q]",
			},
		},
		{
			name: "only imported and retired rules marked",
			keys: keys("2 j j j j j j space t t t t space enter"),
			want: []string{"Restore 1 marked [u]", "Clear marks [esc]", "──", "New rule [n]", "Polish: all scopes [P]", "Status: retired [t]", "Scope: all [o]", "Surface: all [f]", "Search [/]", "AI and model [M]", "Maintain now [N]", "Auto polish now [O]", "Setup and settings [D]", "Reload [r]", "Help [?]", "Quit [q]"},
		},
		{
			name: "every marked rule pinned",
			keys: keys("2 j j j space enter"),
			want: []string{"Rescope 1 marked [g]", "Unpin 1 marked [p]", "Retire 1 marked [x]", "Clear marks [esc]", "──", "New rule [n]", "Polish: all scopes [P]", "Status: live [t]", "Scope: all [o]", "Surface: all [f]", "Search [/]", "AI and model [M]", "Maintain now [N]", "Auto polish now [O]", "Setup and settings [D]", "Reload [r]", "Help [?]", "Quit [q]"},
		},
		{
			name: "no rule shown",
			keys: keys("2 t t t o o enter"),
			want: []string{"New rule [n]", "Polish: milo [P]", "Status: core [t]", "Scope: milo [o]", "Surface: all [f]", "Search [/]", "AI and model [M]", "Maintain now [N]", "Auto polish now [O]", "Setup and settings [D]", "Reload [r]", "Help [?]", "Quit [q]"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(NewModel(fixtureInventory()), tc.keys)
			if got := menuRows(m); !slices.Equal(got, tc.want) {
				t.Fatalf("menu:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

func TestMenu(t *testing.T) {
	tests := []struct {
		name       string
		keys       []termui.Key
		wantEffect *Effect
		wantOpen   bool
		check      func(Model) string // a complaint, or ""
	}{
		{name: "keep the first member", keys: keys("1 enter enter"), wantEffect: &Effect{Kind: effectResolve, RuleID: "r-conf1"}},
		{name: "keep the second member", keys: keys("1 enter down enter"), wantEffect: &Effect{Kind: effectResolve, RuleID: "r-conf2"}},
		{name: "keep the second member after tab", keys: keys("1 tab enter enter"), wantEffect: &Effect{Kind: effectResolve, RuleID: "r-conf1"}},
		{
			name: "a filter row cycles and stays open", keys: keys("2 enter end up up up up up up up up up up enter enter"), wantOpen: true,
			check: func(m Model) string {
				if m.statusFilter != 2 || menuIndex(m, "Status: active") != m.menuCursor {
					return fmt.Sprintf("status filter %d, cursor %d", m.statusFilter, m.menuCursor)
				}
				return ""
			},
		},
		{name: "esc closes", keys: keys("2 enter down esc"), check: unchangedFrom(keys("2"))},
		{name: "j and k move", keys: keys("2 enter j j k"), wantOpen: true, check: func(m Model) string { return cursorAt(m, 1) }},
		{name: "home and end", keys: keys("2 enter end"), wantOpen: true, check: func(m Model) string { return cursorAt(m, menuIndex(m, "Quit")) }},
		{name: "end then home", keys: keys("2 enter end home"), wantOpen: true, check: func(m Model) string { return cursorAt(m, 0) }},
		{name: "a shortcut runs and closes the menu", keys: keys("2 enter down down a"), wantEffect: &Effect{Kind: effectAccept, RuleID: "r-cand"}},
		{name: "a refused shortcut closes the menu with the reason", keys: keys("2 j j enter a"), check: func(m Model) string {
			if !strings.Contains(m.message, "candidate or dormant") {
				return "message " + m.message
			}
			return ""
		}},
		{name: "a filter shortcut closes the menu", keys: keys("2 enter t"), check: unchangedFrom(keys("2 t"))},
		{name: "h switches tabs from the menu", keys: keys("2 enter h"), check: unchangedFrom(keys("2 1"))},
		{name: "a key that does nothing keeps the menu", keys: keys("2 enter down w"), wantOpen: true, check: func(m Model) string { return cursorAt(m, 1) }},
		{name: "space marks from the menu", keys: keys("2 enter space"), check: unchangedFrom(keys("2 space"))},
		{name: "help from the menu", keys: keys("2 enter end up enter"), check: unchangedFrom(keys("2 ?"))},
		{name: "quit from the menu", keys: keys("1 enter end enter"), wantEffect: &Effect{Kind: effectQuit}},
		{name: "setup", keys: keys("D"), wantEffect: &Effect{Kind: effectDoctor}},
		{name: "maintain now", keys: keys("N"), wantEffect: &Effect{Kind: effectMaintainNow}},
		{name: "auto polish now from the rules tab", keys: keys("2 O"), wantEffect: &Effect{Kind: effectPolishNow}},
		{name: "a new rule form from the menu", keys: keys("1 j j enter enter"), check: func(m Model) string {
			if m.form.kind != formCreate || m.form.input != "tabs" {
				return fmt.Sprintf("form %q %q", m.form.kind, m.form.input)
			}
			return ""
		}},
		{name: "paste does not run the menu", keys: append(keys("2 enter"), pasted("q")...), wantOpen: true},
		{name: "enter opens the menu", keys: keys("2 enter"), wantOpen: true, check: func(m Model) string { return cursorAt(m, 0) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, effect := press(NewModel(fixtureInventory()), tc.keys)
			if !reflect.DeepEqual(effect, tc.wantEffect) {
				t.Fatalf("effect = %+v, want %+v", effect, tc.wantEffect)
			}
			if m.showMenu != tc.wantOpen {
				t.Fatalf("menu open = %v, want %v", m.showMenu, tc.wantOpen)
			}
			if tc.check != nil {
				if complaint := tc.check(m); complaint != "" {
					t.Fatal(complaint)
				}
			}
		})
	}
}

// summary is the part of a model a key changes, for failure messages.
func summary(m Model) string {
	return fmt.Sprintf("tab %d suggestion %d rule %d member %d filters %d %q %q %q marks %v form %+v message %q help %v menu %v at %d",
		m.tab, m.suggestionCursor, m.ruleCursor, m.member, m.statusFilter, m.scopeFilter, m.surfaceFilter, m.search, m.selections,
		m.form, m.message, m.showHelp, m.showMenu, m.menuCursor)
}

func unchangedFrom(sequence []termui.Key) func(Model) string {
	return func(m Model) string {
		if want, _ := press(NewModel(fixtureInventory()), sequence); !reflect.DeepEqual(m, want) {
			return fmt.Sprintf("model = %s\nwant    %s", summary(m), summary(want))
		}
		return ""
	}
}

func cursorAt(m Model, index int) string {
	if m.menuCursor != index {
		return fmt.Sprintf("menu cursor = %d, want %d", m.menuCursor, index)
	}
	return ""
}

func TestLoadedClosesTheMenu(t *testing.T) {
	m, _ := press(NewModel(fixtureInventory()), keys("2 enter down"))
	if m, _ = m.Loaded(fixtureInventory(), "", nil); m.showMenu || m.menuCursor != 0 {
		t.Fatalf("menu open %v, cursor %d after a reload", m.showMenu, m.menuCursor)
	}
}

func TestViewMenu(t *testing.T) {
	tests := []struct {
		name          string
		keys          []termui.Key
		width, height int
		want          []string // each on some line, in this order
		wantNot       []string
	}{
		{
			name: "duplicate beside the list", keys: keys("1 j enter"), width: 120, height: 34,
			want: []string{"These 2 rules say the same thing.", "▸ Merge", "m", "  Keep separate", "d", "─────", "  Reload", "r", "  Quit", "q"},
		},
		{
			name: "imported rule", keys: keys("2 j j j j j j enter"), width: 120, height: 34,
			want: []string{"Directive of r-imported", "▸ Write a check", "Mark", readOnlyMessage, "  New rule", "Status: live"}, wantNot: []string{"Accept", "Retire"},
		},
		{name: "stacked", keys: keys("2 enter"), width: 80, height: 24, want: []string{"Directive of r-cand", "▸ Accept", "Mark"}},
		{name: "stacked scrolls to the cursor", keys: keys("2 enter end"), width: 80, height: 24, want: []string{"▸ Quit"}, wantNot: []string{"Accept"}},
		{name: "short screen scrolls to the cursor", keys: keys("2 enter end"), width: 80, height: 12, want: []string{"Directive of r-cand", "▸ Quit"}, wantNot: []string{"Accept"}},
		{name: "footer", keys: keys("2 enter"), width: 120, height: 34, want: []string{"↑↓ move   enter run   esc close"}},
		{name: "browse footer offers the menu first", keys: keys("2"), width: 120, height: 34, want: []string{" enter actions   a accept"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inventory := fixtureInventory()
			inventory.Suggestions[1].Reason = "These 2 rules say the same thing."
			m, _ := press(NewModel(inventory), tc.keys)
			lines := plainScreen(m.View(tc.width, tc.height))
			screen := strings.Join(lines, "\n")
			at := 0
			for _, want := range tc.want {
				found := slices.IndexFunc(lines[at:], func(line string) bool { return strings.Contains(line, want) })
				if found < 0 {
					t.Fatalf("missing %q after line %d:\n%s", want, at, screen)
				}
				at += found
			}
			for _, unwanted := range tc.wantNot {
				if strings.Contains(screen, unwanted) {
					t.Fatalf("unexpected %q:\n%s", unwanted, screen)
				}
			}
		})
	}
}
