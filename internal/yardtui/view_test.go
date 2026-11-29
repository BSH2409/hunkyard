package yardtui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

var foregroundColor = regexp.MustCompile("\x1b\\[3[0-7]m")

const commitDirective = "Format repository commit subjects as Refs #<issue_number>: <message> when an issue number exists."

// inboxFixture has three suggestions (a duplicate first) and five rules.
func inboxFixture() preferences.Inventory {
	commit := fixtureRule("r-commit", "active", "repository", repoB, "architecture", "communication")
	commit.Directive = commitDirective
	prefix := fixtureRule("r-prefix", "candidate", "repository", repoA, "communication")
	prefix.Directive = "Prefix commit subjects with the issue reference."
	conf1 := fixtureRule("r-conf1", "conflicted", "global", "", "testing")
	conf1.ConflictsWith = []string{"r-conf2"}
	conf2 := fixtureRule("r-conf2", "conflicted", "global", "", "testing")
	conf2.ConflictsWith = []string{"r-conf1"}
	return preferences.Inventory{
		GenerationID: "g-20261128-abcdef",
		Rules:        []preferences.InventoryRule{commit, prefix, conf1, conf2, fixtureRule("r-cand", "candidate", "global", "", "naming")},
		Observations: []preferences.InventoryObservation{{ID: "obs-1", Source: "claude", Excerpt: "did we run it actually on the server"}},
		Suggestions: []preferences.Suggestion{
			{Kind: "duplicate", Key: "duplicate:1", RuleIDs: []string{"r-commit", "r-prefix"}, RetainID: "r-commit", Reason: "These 2 rules say the same thing."},
			{Kind: "conflict", Key: "conflict:1", RuleIDs: []string{"r-conf1", "r-conf2"}, Reason: "These 2 rules conflict: keep one of them."},
			{Kind: "observation", Key: "observation:1", RuleIDs: []string{}, ObservationID: "obs-1", Reason: "A captured observation is waiting."},
		},
		Repositories: []string{repoA, repoB},
		Surfaces:     fixtureSurfaces,
	}
}

func plainScreen(lines []string) []string {
	plain := make([]string, len(lines))
	for i, line := range lines {
		plain[i] = stripANSI(line)
	}
	return plain
}

func linesContaining(lines []string, text string) int {
	count := 0
	for _, line := range lines {
		if strings.Contains(line, text) {
			count++
		}
	}
	return count
}

func TestViewInbox(t *testing.T) {
	lines := plainScreen(NewModel(inboxFixture()).View(120, 30))
	if len(lines) != 30 {
		t.Fatalf("got %d lines, want 30", len(lines))
	}
	screen := strings.Join(lines, "\n")
	if !strings.Contains(lines[0], "Inbox 3") || !strings.Contains(lines[0], "Rules 5") {
		t.Fatalf("header = %q", lines[0])
	}
	if n := linesContaining(lines, "❯"); n != 1 {
		t.Fatalf("%d lines contain ❯, want 1:\n%s", n, screen)
	}
	if linesContaining(lines, "│") == 0 {
		t.Fatalf("no detail column:\n%s", screen)
	}
	if !slices.ContainsFunc(lines, func(line string) bool {
		_, detail, _ := strings.Cut(line, "│")
		return strings.HasPrefix(strings.TrimSpace(detail), "▸ Format repository")
	}) {
		t.Fatalf("detail does not show the selected rule's directive:\n%s", screen)
	}
	if footer := lines[len(lines)-1]; !strings.Contains(footer, "m merge") {
		t.Fatalf("footer = %q", footer)
	}
}

func TestViewNarrowStacksDetail(t *testing.T) {
	lines := plainScreen(NewModel(inboxFixture()).View(80, 30))
	screen := strings.Join(lines, "\n")
	if strings.Contains(screen, "│") {
		t.Fatalf("an 80-column screen has a detail column:\n%s", screen)
	}
	if !strings.Contains(screen, " Format repository commit") {
		t.Fatalf("stacked detail does not show the directive:\n%s", screen)
	}
}

func TestViewFitsAnyTerminal(t *testing.T) {
	modes := []struct {
		name string
		keys []Key
	}{
		{"browse inbox", nil},
		{"browse rules", keys("2")},
		{"edit form", slices.Concat(keys("2 e"), typed(strings.Repeat("long input ", 30)))},
		{"merge confirm", keys("2 space j space m enter enter enter")},
		{"merge chooser", keys("2 space j space m")},
		{"rescope chooser", keys("2 j j g")},
		{"surfaces checklist", keys("2 s end")},
		{"retire confirm", keys("2 j j x")},
		{"search", slices.Concat(keys("2 /"), typed("dup"))},
		{"help", keys("?")},
		{"conflict member", keys("1 tab")},
		{"menu on a conflict", keys("1 enter")},
		{"menu on a rule", keys("2 enter end")},
		{"menu on an imported rule", keys("2 j j j j j j enter")},
		{"menu with nothing selected", keys("2 t t t o o enter")},
		{"duplicate detail", keys("1 j")},
		{"stale detail", keys("1 end")},
		{"status message", keys("2 j j a")},
		{"inbox message", keys("1 z")},
		{"create directive", slices.Concat(keys("1 j j n"), typed(strings.Repeat(" over the limit", 20)))},
		{"rules filtered to nothing", slices.Concat(keys("2 /"), typed("no such rule"), keys("enter"))},
	}
	sizes := [][2]int{{0, 0}, {0, 5}, {5, 0}, {-1, -1}, {1, 1}, {10, 3}, {20, 5}, {60, 18}, {80, 24}, {99, 30}, {100, 30}, {120, 34}, {300, 100}}
	for _, mode := range modes {
		m, _ := press(NewModel(fixtureInventory()), mode.keys)
		for _, size := range sizes {
			width, height := size[0], size[1]
			for _, color := range []bool{false, true} {
				m.color = color
				t.Run(fmt.Sprintf("%s %dx%d color %v", mode.name, width, height, color), func(t *testing.T) {
					lines := m.View(width, height)
					if len(lines) != max(0, height) {
						t.Fatalf("got %d lines, want %d", len(lines), max(0, height))
					}
					for i, line := range lines {
						if w := textWidth(stripANSI(line)); w > max(0, width) {
							t.Errorf("line %d is %d cells wide: %q", i, w, stripANSI(line))
						}
						if strings.Contains(line, "\x1b[") && !strings.HasSuffix(line, ansiReset) {
							t.Errorf("line %d leaves an attribute on: %q", i, line)
						}
					}
				})
			}
		}
	}
	for _, inventory := range []preferences.Inventory{{}, inboxFixture()} {
		for _, size := range sizes {
			if lines := NewModel(inventory).View(size[0], size[1]); len(lines) != max(0, size[1]) {
				t.Errorf("%v: got %d lines", size, len(lines))
			}
		}
	}
}

func TestViewKeepsOneCursorRow(t *testing.T) {
	for _, tabKey := range []string{"1", "2"} {
		m, _ := press(NewModel(fixtureInventory()), keys(tabKey+" end"))
		for _, size := range [][2]int{{10, 3}, {20, 5}, {80, 24}, {120, 30}} {
			lines := plainScreen(m.View(size[0], size[1]))
			if n := linesContaining(lines, "❯"); n != 1 {
				t.Errorf("tab %s at %v: %d lines contain ❯\n%s", tabKey, size, n, strings.Join(lines, "\n"))
			}
		}
	}
}

func TestViewTruncatesWideText(t *testing.T) {
	directive := []rune(strings.Repeat("café 日本 word ", 40))[:400]
	inventory := preferences.Inventory{Rules: []preferences.InventoryRule{fixtureRule("r-wide", "active", "global", "", "naming")}}
	inventory.Rules[0].Directive = string(directive)
	m, _ := press(NewModel(inventory), keys("2"))
	for _, width := range []int{80, 120} {
		lines := plainScreen(m.View(width, 24))
		for i, line := range lines {
			if textWidth(line) > width {
				t.Errorf("width %d: line %d is %d cells: %q", width, i, textWidth(line), line)
			}
		}
		row := lines[slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, "❯") })]
		row, _, _ = strings.Cut(row, "│")
		if !strings.HasSuffix(strings.TrimRight(row, " "), "…") {
			t.Errorf("width %d: list row does not end with …: %q", width, row)
		}
		if linesContaining(lines, "日本") < 3 {
			t.Errorf("width %d: the detail does not wrap the whole directive:\n%s", width, strings.Join(lines, "\n"))
		}
	}
}

func TestViewShowsStatusMessage(t *testing.T) {
	m, _ := press(NewModel(fixtureInventory()), keys("2 j j a"))
	lines := plainScreen(m.View(80, 24))
	if footer := lines[len(lines)-1]; !strings.Contains(footer, "Only candidate or dormant rules can be accepted.") {
		t.Fatalf("footer = %q", footer)
	}
	m, _ = m.Loaded(fixtureInventory(), "Rule accepted.", nil)
	if footer := plainScreen(m.View(80, 24))[23]; !strings.Contains(footer, "Rule accepted.") {
		t.Fatalf("footer after a reload = %q", footer)
	}
}

func TestViewEmptyState(t *testing.T) {
	tests := []struct {
		name      string
		inventory preferences.Inventory
		keys      []Key
		want      string
	}{
		{"empty inbox", preferences.Inventory{}, nil, "Inbox clear."},
		{"empty inbox teaches the next step", preferences.Inventory{}, nil, "2 browses the rules."},
		{"empty store", preferences.Inventory{}, keys("2"), "No rules yet"},
		{"search hides every rule", fixtureInventory(), slices.Concat(keys("2 /"), typed("no such rule"), keys("enter")), `No rules match search "no such rule"; t, o, f or / change the filters.`},
		{"filters hide every rule", fixtureInventory(), keys("2 t t t o o"), "No rules match status core, scope milo; t, o, f or / change the filters."},
		{"the default filter hides every rule", retiredOnly(), keys("2"), "No rules match status live; t, o, f or / change the filters."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(NewModel(tc.inventory), tc.keys)
			for _, size := range [][2]int{{80, 24}, {120, 30}} {
				lines := plainScreen(m.View(size[0], size[1]))
				if size[0] < sideBySideWidth && linesContaining(lines, tc.want) != 1 || linesContaining(lines, "❯") != 0 {
					t.Fatalf("%v: want %q on one line and no cursor row:\n%s", size, tc.want, strings.Join(lines, "\n"))
				}
				list := []string{}
				for _, line := range lines {
					left, _, _ := strings.Cut(line, "│")
					list = append(list, strings.TrimSpace(left))
				}
				if !strings.Contains(strings.Join(list, " "), tc.want) {
					t.Fatalf("%v: the list does not say %q:\n%s", size, tc.want, strings.Join(lines, "\n"))
				}
			}
		})
	}
}

func retiredOnly() preferences.Inventory {
	return preferences.Inventory{Rules: []preferences.InventoryRule{fixtureRule("r-retired", "superseded", "global", "", "naming")}}
}

func TestViewHeaderMarksActiveTab(t *testing.T) {
	m := NewModel(inboxFixture())
	header := m.View(120, 30)[0]
	if !strings.Contains(header, ansiBold+ansiReverse+" Inbox 3 ") || strings.Contains(header, ansiReverse+" Rules 5 ") {
		t.Fatalf("inbox header = %q", header)
	}
	m, _ = press(m, keys("2"))
	if header := m.View(120, 30)[0]; !strings.Contains(header, ansiBold+ansiReverse+" Rules 5 ") {
		t.Fatalf("rules header = %q", header)
	}
	if header := stripANSI(NewModel(fixtureInventory()).View(120, 30)[0]); !strings.Contains(header, "Rules 9 ") {
		t.Fatalf("header = %q, want the 9 live rules of 11", header)
	}
}

func TestViewHeaderSummary(t *testing.T) {
	twoConflicts := fixtureInventory()
	twoConflicts.Suggestions = append(twoConflicts.Suggestions, twoConflicts.Suggestions[0])
	twoConflicts.Suggestions = slices.Delete(twoConflicts.Suggestions, 1, 3)
	tests := []struct {
		name      string
		inventory preferences.Inventory
		keys      []Key
		width     int
		want      string // right side of the header; "" when it shows nothing
	}{
		{"every kind", fixtureInventory(), nil, 120, "1 conflict · 1 duplicate · 1 pending · 1 stale"},
		{"plurals and zero groups", twoConflicts, nil, 120, "2 conflicts · 1 stale"},
		{"too narrow drops it whole", fixtureInventory(), nil, 70, ""},
		{"empty inbox", preferences.Inventory{GenerationID: "g-1"}, nil, 120, ""},
		{"rules with default filters", fixtureInventory(), keys("2"), 120, ""},
		{"rules narrowed by scope", fixtureInventory(), keys("2 o o"), 120, "1 of 9 shown"},
		{"rules narrowed by search", fixtureInventory(), slices.Concat(keys("2 /"), typed("dup"), keys("enter")), 120, "2 of 9 shown"},
		{"retired rules count in the total", fixtureInventory(), keys("2 t t t t"), 120, "2 of 11 shown"},
		{"candidates out of the live rules", fixtureInventory(), keys("2 t"), 120, "3 of 9 shown"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(NewModel(tc.inventory), tc.keys)
			raw := m.View(tc.width, 30)[0]
			header := stripANSI(raw)
			if strings.Contains(header, "generation") || strings.Contains(header, "…") {
				t.Fatalf("header = %q", header)
			}
			_, right, _ := strings.Cut(header, fmt.Sprintf("Rules %d ", m.liveRuleCount()))
			if got := strings.TrimSpace(right); got != tc.want {
				t.Fatalf("header right side = %q, want %q (header %q)", got, tc.want, header)
			}
			if tc.want != "" && (!strings.HasSuffix(header, tc.want+" ") || !strings.Contains(raw, ansiDim+tc.want)) {
				t.Fatalf("summary is not dim and right-aligned: %q", raw)
			}
		})
	}
}

func TestViewHelpEndsWithGeneration(t *testing.T) {
	m, _ := press(NewModel(inboxFixture()), keys("?"))
	lines := m.View(120, 40)
	at := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, ansiDim+" generation g-20261128-abcdef") })
	end := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, "┴") })
	if at < 0 || strings.Contains(stripANSI(lines[0]), "generation") {
		t.Fatalf("help lacks the dim generation line:\n%s", strings.Join(plainScreen(lines), "\n"))
	}
	for _, line := range lines[at+1 : end] {
		if left, _, _ := strings.Cut(stripANSI(line), "│"); strings.TrimSpace(left) != "" {
			t.Fatalf("help goes on after the generation line: %q", left)
		}
	}
}

func TestViewSelectedRowReversesListColumnOnly(t *testing.T) {
	m := NewModel(fixtureInventory())
	m.color = true
	row := m.View(120, 30)[2]
	left, right, found := strings.Cut(row, "│")
	if !found {
		t.Fatalf("no divider in %q", row)
	}
	listWidth := newLayout(120).listWidth
	if !strings.HasPrefix(left, ansiReverse+"❯ ") {
		t.Fatalf("row does not start reversed: %q", left)
	}
	reversed := 0
	for _, part := range strings.Split(left, ansiReset) {
		if strings.Contains(part, ansiReverse) {
			reversed += textWidth(stripANSI(part))
		}
	}
	if reversed != listWidth || strings.Contains(right, ansiReverse) {
		t.Fatalf("reverse covers %d cells, want %d, and nothing right of the divider: %q", reversed, listWidth, row)
	}
}

func TestViewColor(t *testing.T) {
	tests := []struct {
		name    string
		keys    []Key
		colored []string // present only with colour on
		always  []string // present with colour on and off
	}{
		{"inbox kinds", keys("1 end"), []string{ansiRed + "CONFLICT", ansiYellow + "DUPLICATE", ansiCyan + "PENDING"}, []string{ansiDim + ansiReverse + "STALE 31d", ansiBold + "a" + ansiReset}},
		{"rule statuses", keys("2 j"), []string{ansiYellow + "candidate", ansiYellow + ansiReverse + "dormant", ansiRed + "conflicted"}, []string{ansiBold + "core"}},
		{"retired rules", keys("2 t t t t"), nil, []string{ansiDim + ansiReverse + "retired", ansiDim + "merged"}},
		{"counter within the limit", keys("2 e"), nil, []string{ansiDim + "19/240"}},
		{"counter past the limit", slices.Concat(keys("2 e"), typed(strings.Repeat(" word", 50))), []string{ansiRed + "269/240"}, []string{"269/240"}},
		{"form title", keys("2 e"), nil, []string{ansiBold + "Edit directive"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(NewModel(fixtureInventory()), tc.keys)
			for _, color := range []bool{true, false} {
				m.color = color
				screen := strings.Join(m.View(200, 40), "\n")
				for _, want := range tc.colored {
					if strings.Contains(screen, want) != color {
						t.Errorf("color %v: has %q = %v", color, want, !color)
					}
				}
				for _, want := range tc.always {
					if !strings.Contains(screen, want) {
						t.Errorf("color %v: missing %q", color, want)
					}
				}
				if !color && foregroundColor.MatchString(screen) {
					t.Errorf("colour off still colours:\n%q", screen)
				}
				if t.Failed() {
					t.Logf("screen:\n%s", strings.Join(plainScreen(m.View(200, 40)), "\n"))
					return
				}
			}
		})
	}
}

func TestViewScrollsToCursor(t *testing.T) {
	inventory := preferences.Inventory{}
	for i := range 302 {
		inventory.Rules = append(inventory.Rules, fixtureRule(fmt.Sprintf("r-%03d", i), "active", "global", "", "naming"))
	}
	for _, tc := range []struct {
		keys     []Key
		position string
		selected string
	}{
		{keys("2"), "1/302", "r-000"},
		{slices.Concat(keys("2"), slices.Repeat(keys("j"), 11)), "12/302", "r-011"},
		{keys("2 end"), "302/302", "r-301"},
	} {
		m, _ := press(NewModel(inventory), tc.keys)
		for _, size := range [][2]int{{80, 24}, {120, 30}} {
			lines := plainScreen(m.View(size[0], size[1]))
			screen := strings.Join(lines, "\n")
			if !strings.Contains(screen, tc.position) {
				t.Errorf("%v: position %q missing:\n%s", size, tc.position, screen)
			}
			row := lines[slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, "❯") })]
			if !strings.Contains(row, "Directive of "+tc.selected) {
				t.Errorf("%v: cursor row = %q, want %s", size, row, tc.selected)
			}
		}
	}
}

func TestViewShows(t *testing.T) {
	detailed := fixtureRule("r-detailed", "active", "repository", repoA, "architecture", "communication")
	detailed.IsPinned, detailed.IsAccepted = true, true
	detailed.Observations, detailed.Sessions, detailed.Explicit = 3, 2, 1
	detailed.GuardIDs = []string{"g1", "g2"}
	detailed.ConflictsWith = []string{"r-other"}
	detailed.Examples = []string{"first example", "second example", "third example"}
	detail := preferences.Inventory{Rules: []preferences.InventoryRule{detailed}, Surfaces: fixtureSurfaces}

	stale := fixtureInventory()
	stale.Rules[0].RepoKey, stale.Rules[0].ScopeKind = repoA, "repository"
	stale.Suggestions[3].AgeDays = 87

	tests := []struct {
		name       string
		inventory  *preferences.Inventory
		keys       []Key
		want       []string
		wantNot    []string
		wantFooter []string
		notFooter  []string
	}{
		{
			name:      "rule detail",
			inventory: &detail,
			keys:      keys("2"),
			want: []string{
				"scope     repository · milo", "load      architecture, communication, always",
				"seen      3 times · 2 sessions · 1 explicit", "status    active, accepted",
				"guards    2", "conflicts 1", "example   first example", "example   second example",
			},
			wantNot: []string{"third example"},
		},
		{name: "imported rule detail", keys: keys("2 j j j j j j"), want: []string{"status    active, imported"}, wantNot: []string{"guards", "conflicts"}},
		{name: "rules list columns", keys: keys("2 space"), want: []string{"❯ * candidate  global       Directive of r-cand", "  active     milo         Directive of r-active", "  candidate  orion        Directive of r-dup2"}},
		{name: "retired and merged tags", keys: keys("2 t t t t"), want: []string{"retired", "merged"}},
		{
			name: "filter line",
			keys: slices.Concat(keys("2 t o o f /"), typed("dir"), keys("enter")),
			want: []string{`status: candidate  scope: milo  surface: architecture  search: "dir"`},
		},
		{name: "default filter line", keys: keys("2"), want: []string{"status: live  scope: all  surface: all"}, wantNot: []string{"search:"}},
		{name: "stale age", inventory: &stale, want: []string{"STALE 87d  milo         Directive of r-cand"}},
		{name: "conflict detail marks the member", keys: keys("1 tab"), want: []string{"▸ Directive of r-conf2", "  Directive of r-conf1", "  global · conflicted"}},
		{name: "duplicate detail marks the proposed keep", keys: keys("1 j"), want: []string{"▸ Directive of r-dup2", "  orion · candidate", "suggested: keep the ▸ rule, scope global"}},
		{name: "observation detail", keys: keys("1 j j"), want: []string{`"tabs"`}},
		{name: "edit form", keys: keys("2 e"), want: []string{"Edit directive", "directive: Directive of r-cand█", "19/240"}},
		{
			name: "edit form wraps the whole text",
			keys: slices.Concat(keys("2 e"), typed(strings.Repeat(" word", 60)+" END")),
			want: []string{"directive: Directive of r-cand word word", "word END█", "323/240"},
		},
		{name: "edit form shows a trailing space", keys: slices.Concat(keys("2 e"), typed(" ")), want: []string{"directive: Directive of r-cand █", "19/240"}},
		{name: "search has no counter", keys: slices.Concat(keys("2 /"), typed("dup")), want: []string{"search: dup█"}, wantNot: []string{"/240"}},
		{name: "new rule directive counter", keys: keys("1 j j n"), want: []string{"New rule", `directive: tabs█`, "4/240"}},
		{name: "merge wording counter", keys: keys("1 j m enter"), want: []string{"directive: Directive of r-dup2█", "19/240"}},
		{name: "surfaces checklist", keys: keys("2 s"), want: []string{"▸ [ ] api", "  [x] communication"}},
		{name: "rescope chooser", keys: keys("2 j j g"), want: []string{"  global", "▸ milo", "  orion"}},
		{name: "merge chooser", keys: keys("2 space j space m"), want: []string{"Merge rules · keep which rule?", "▸ Directive of r-cand"}},
		{name: "merge confirm", keys: keys("2 space j space m enter enter enter"), want: []string{"Merge 2 rules into this one:", "  Yes", "▸ No"}},
		{name: "retire confirm", keys: keys("2 j j x"), want: []string{"Retire this rule?", "Directive of r-active", "  Yes", "▸ No"}, wantFooter: []string{"↑↓ move", "enter choose", "y yes", "n no", "esc cancel"}},
		{name: "create confirm", keys: keys("1 j j n enter enter enter"), want: []string{"Create this rule:", "tabs", "  Yes", "▸ No"}},
		{name: "yes selected", keys: keys("2 j j x up"), want: []string{"▸ Yes", "  No"}},
		{name: "help", keys: keys("?"), want: []string{"keep separate", "enter actions", "←→ h l tabs", "leave a form", "generation g-1"}, wantFooter: []string{"any key"}},
		{
			name:       "rule keys",
			keys:       keys("2"),
			wantFooter: []string{"enter actions", "a accept", "e edit", "p pin", "x retire", "space mark", "t status", "/ search", "q quit"},
			notFooter:  []string{"u restore", "m merge"},
		},
		{name: "unpin and unmark", keys: keys("2 j j j space j space k"), wantFooter: []string{"p unpin", "space unmark", "m merge"}},
		{name: "imported rule keys", keys: keys("2 j j j j j j"), wantFooter: []string{"q quit"}, notFooter: []string{"accept", "edit", "retire", "pin", "mark"}},
		{name: "retired rule keys", keys: keys("2 t t t t"), wantFooter: []string{"u restore"}, notFooter: []string{"edit", "retire"}},
		{name: "conflict keys", wantFooter: []string{"c keep selected", "tab next member"}, notFooter: []string{"t status"}},
		{name: "stale keys", keys: keys("1 end"), wantFooter: []string{"a accept", "x retire"}},
		{name: "form keys", keys: keys("2 e"), wantFooter: []string{"enter", "esc"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inventory := fixtureInventory()
			if tc.inventory != nil {
				inventory = *tc.inventory
			}
			m, _ := press(NewModel(inventory), tc.keys)
			lines := plainScreen(m.View(200, 40))
			screen := strings.Join(lines, "\n")
			footer := lines[len(lines)-1]
			for _, want := range tc.want {
				if !strings.Contains(screen, want) {
					t.Errorf("missing %q", want)
				}
			}
			for _, unwanted := range tc.wantNot {
				if strings.Contains(screen, unwanted) {
					t.Errorf("unexpected %q", unwanted)
				}
			}
			for _, want := range tc.wantFooter {
				if !strings.Contains(footer, want) {
					t.Errorf("footer lacks %q", want)
				}
			}
			for _, unwanted := range tc.notFooter {
				if strings.Contains(footer, unwanted) {
					t.Errorf("footer has %q", unwanted)
				}
			}
			if t.Failed() {
				t.Logf("screen:\n%s", screen)
			}
		})
	}
}

func TestViewInboxRows(t *testing.T) {
	const longRepo = "averyveryverylongname-0123456789ab"
	tests := []struct {
		name   string
		change func(*preferences.Inventory)
		width  int
		want   []string // the list rows, trailing spaces trimmed
	}{
		{
			name:  "every kind",
			width: 200,
			want: []string{
				"❯ CONFLICT   global       Directive of r-conf1",
				"  DUPLICATE  global +1    Directive of r-dup1",
				`  PENDING    milo         "tabs"`,
				"  STALE 31d  global       Directive of r-cand",
			},
		},
		{
			name: "long scopes are cut and keep their count",
			change: func(inventory *preferences.Inventory) {
				inventory.Rules[4].ScopeKind, inventory.Rules[4].RepoKey = "repository", longRepo
				inventory.Rules[0].ScopeKind, inventory.Rules[0].RepoKey = "repository", longRepo
				inventory.Suggestions[3].AgeDays = 999
			},
			width: 200,
			want: []string{
				"❯ CONFLICT   averyver… +1 Directive of r-conf1",
				"  DUPLICATE  global +1    Directive of r-dup1",
				`  PENDING    milo         "tabs"`,
				"  STALE 999d averyveryve… Directive of r-cand",
			},
		},
		{
			name: "line breaks and runs of spaces collapse",
			change: func(inventory *preferences.Inventory) {
				inventory.Rules[4].Directive = "Line one\n\n  line   two"
				inventory.Observations[0].Excerpt = "said\nthis   twice"
				inventory.Observations[0].RepoKey = ""
			},
			width: 200,
			want: []string{
				"❯ CONFLICT   global       Line one line two",
				"  DUPLICATE  global +1    Directive of r-dup1",
				`  PENDING    global       "said this twice"`,
				"  STALE 31d  global       Directive of r-cand",
			},
		},
		{
			name: "subjects are cut at the list edge",
			change: func(inventory *preferences.Inventory) {
				inventory.Rules[4].Directive = strings.Repeat("long directive ", 10)
			},
			width: 60,
			want: []string{
				"❯ CONFLICT   global       long directive long directive lon…",
				"  DUPLICATE  global +1    Directive of r-dup1",
				`  PENDING    milo         "tabs"`,
				"  STALE 31d  global       Directive of r-cand",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inventory := fixtureInventory()
			if tc.change != nil {
				tc.change(&inventory)
			}
			lines := plainScreen(NewModel(inventory).View(tc.width, 30))
			got := []string{}
			for _, line := range lines[2:6] {
				row, _, _ := strings.Cut(line, "│")
				got = append(got, strings.TrimRight(row, " "))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

func TestSuggestionDetail(t *testing.T) {
	counted := fixtureInventory()
	counted.Rules[4].Observations, counted.Rules[4].Sessions, counted.Rules[4].Explicit = 3, 2, 1
	counted.Rules[5].Observations, counted.Rules[5].Sessions = 1, 1
	counted.Suggestions[0].Reason = "These 2 rules conflict: keep one of them."
	tests := []struct {
		name string
		keys []Key
		want []string
	}{
		{
			name: "conflict",
			keys: keys("tab"),
			want: []string{
				"These 2 rules conflict: keep one of them.", "",
				"  Directive of r-conf1", "  global · conflicted · seen 3× in 2 sessions · 1 explicit", "",
				"▸ Directive of r-conf2", "  global · conflicted · seen 1× in 1 session",
			},
		},
		{
			name: "duplicate",
			keys: keys("j"),
			want: []string{
				"  Directive of r-dup1", "  global · active", "",
				"▸ Directive of r-dup2", "  orion · candidate", "",
				"suggested: keep the ▸ rule, scope global",
			},
		},
		{name: "observation", keys: keys("j j"), want: []string{`"tabs"`}},
		{name: "stale candidate", keys: keys("end"), want: []string{"  Directive of r-cand", "  global · candidate"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(NewModel(counted), tc.keys)
			suggestion, _ := m.selectedSuggestion()
			got := []string{}
			for _, ln := range m.suggestionDetail(suggestion, 60) {
				got = append(got, strings.TrimRight(stripANSI(render(ln, true)), " "))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("detail:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

func TestViewEmphasisesDifferingWords(t *testing.T) {
	three := inboxFixture()
	three.Suggestions[0].RuleIDs = append(three.Suggestions[0].RuleIDs, "r-cand")
	tests := []struct {
		name      string
		inventory preferences.Inventory
		bold      []string
		notBold   []string
	}{
		{"two members", inboxFixture(), []string{ansiBold + "Format", ansiBold + "#<issue_number>:", ansiBold + "Prefix", ansiBold + "reference."}, []string{ansiBold + "commit", ansiBold + "subjects"}},
		{"three members", three, nil, []string{ansiBold + "Format", ansiBold + "Prefix"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, width := range []int{120, 80, 60} {
				screen := strings.Join(NewModel(tc.inventory).View(width, 34), "\n")
				for _, want := range tc.bold {
					if !strings.Contains(screen, want) {
						t.Errorf("width %d: %q is not bold", width, strings.TrimPrefix(want, ansiBold))
					}
				}
				for _, unwanted := range tc.notBold {
					if strings.Contains(screen, unwanted) {
						t.Errorf("width %d: %q is bold", width, strings.TrimPrefix(unwanted, ansiBold))
					}
				}
			}
		})
	}
}

func TestViewDegradesInOrder(t *testing.T) {
	tests := []struct {
		name          string
		keys          []Key
		height        int
		wantDetail    bool
		wantRuleLines int
		wantText      string
	}{
		{name: "room for everything", keys: keys("2"), height: 12, wantDetail: true, wantRuleLines: 3},
		{name: "detail dropped first", keys: keys("2"), height: 8, wantRuleLines: 2},
		{name: "then the rule lines", keys: keys("2"), height: 5, wantText: "status: live"},
		{name: "a form keeps its editor", keys: keys("2 e"), height: 5, wantRuleLines: 1, wantText: "█"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(NewModel(fixtureInventory()), tc.keys)
			lines := plainScreen(m.View(80, tc.height))
			screen := strings.Join(lines, "\n")
			if got := strings.Contains(screen, "scope     global"); got != tc.wantDetail {
				t.Errorf("detail shown = %v, want %v", got, tc.wantDetail)
			}
			ruleLines := 0
			for _, line := range lines {
				if strings.HasPrefix(line, "─") {
					ruleLines++
				}
			}
			if ruleLines != tc.wantRuleLines {
				t.Errorf("%d rule lines, want %d", ruleLines, tc.wantRuleLines)
			}
			if !strings.Contains(screen, tc.wantText) {
				t.Errorf("missing %q", tc.wantText)
			}
			if t.Failed() {
				t.Logf("screen:\n%s", screen)
			}
		})
	}
}
