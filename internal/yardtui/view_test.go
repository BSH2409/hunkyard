package yardtui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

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
		return strings.HasPrefix(strings.TrimSpace(detail), "Format repository")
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
		{"status message", keys("2 j j a")},
	}
	sizes := [][2]int{{0, 0}, {0, 5}, {5, 0}, {-1, -1}, {1, 1}, {10, 3}, {20, 5}, {80, 24}, {99, 30}, {100, 30}, {300, 100}}
	for _, mode := range modes {
		m, _ := press(NewModel(fixtureInventory()), mode.keys)
		for _, size := range sizes {
			width, height := size[0], size[1]
			t.Run(fmt.Sprintf("%s %dx%d", mode.name, width, height), func(t *testing.T) {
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
	m = m.Loaded(fixtureInventory(), "Rule accepted.")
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
		{"empty inbox", preferences.Inventory{}, nil, "Nothing to review"},
		{"empty store", preferences.Inventory{}, keys("2"), "No rules yet"},
		{"filters hide every rule", fixtureInventory(), slices.Concat(keys("2 /"), typed("no such rule"), keys("enter")), "No rules match the filters"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(NewModel(tc.inventory), tc.keys)
			for _, size := range [][2]int{{80, 24}, {120, 30}} {
				lines := plainScreen(m.View(size[0], size[1]))
				if linesContaining(lines, tc.want) != 1 || linesContaining(lines, "❯") != 0 {
					t.Fatalf("%v: want %q and no cursor row:\n%s", size, tc.want, strings.Join(lines, "\n"))
				}
			}
		})
	}
}

func TestViewHeaderMarksActiveTab(t *testing.T) {
	m := NewModel(inboxFixture())
	header := m.View(120, 30)[0]
	if !strings.Contains(header, ansiReverse+" Inbox 3 ") || strings.Contains(header, ansiReverse+" Rules 5 ") {
		t.Fatalf("inbox header = %q", header)
	}
	if !strings.Contains(stripANSI(header), "generation g-20261128-abcdef") {
		t.Fatalf("header lacks the generation: %q", stripANSI(header))
	}
	if narrow := stripANSI(m.View(48, 30)[0]); !strings.Contains(narrow, "g-2026") || !strings.Contains(narrow, "…") {
		t.Fatalf("narrow header does not truncate the generation: %q", narrow)
	}
	m, _ = press(m, keys("2"))
	if header := m.View(120, 30)[0]; !strings.Contains(header, ansiReverse+" Rules 5 ") {
		t.Fatalf("rules header = %q", header)
	}
	if header := stripANSI(NewModel(fixtureInventory()).View(120, 30)[0]); !strings.Contains(header, "Rules 9 ") {
		t.Fatalf("header = %q, want the 9 live rules of 11", header)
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
		{name: "rules list columns", keys: keys("2 space"), want: []string{"❯* candidate  global", "  active     milo   Directive of r-active", "  candidate  orion  Directive of r-dup2"}},
		{name: "retired and merged tags", keys: keys("2 t t t t"), want: []string{"retired", "merged"}},
		{
			name: "filter line",
			keys: slices.Concat(keys("2 t o o f /"), typed("dir"), keys("enter")),
			want: []string{`status: candidate  scope: milo  surface: architecture  search: "dir"`},
		},
		{name: "default filter line", keys: keys("2"), want: []string{"status: live  scope: all  surface: all"}, wantNot: []string{"search:"}},
		{name: "inbox rows", want: []string{"CONFLICT   2 rules · global", "DUPLICATE  2 rules · global, orion", `PENDING    "tabs"`, "STALE      31d · global"}},
		{name: "stale age", inventory: &stale, want: []string{"STALE      87d · milo"}},
		{name: "conflict detail marks the member", keys: keys("1 tab"), want: []string{"▸ Directive of r-conf2", "  Directive of r-conf1"}},
		{name: "observation detail", keys: keys("1 j j"), want: []string{`"tabs"`}},
		{name: "edit form", keys: keys("2 e"), want: []string{"Edit directive", "directive: Directive of r-cand█"}},
		{name: "edit form scrolls to the end", keys: slices.Concat(keys("2 e"), typed(strings.Repeat("x", 200)+"END")), want: []string{"directive: …xxx", "xxxEND█"}},
		{name: "surfaces checklist", keys: keys("2 s"), want: []string{"▸ [ ] api", "  [x] communication"}},
		{name: "rescope chooser", keys: keys("2 j j g"), want: []string{"  global", "▸ milo", "  orion"}},
		{name: "merge chooser", keys: keys("2 space j space m"), want: []string{"Merge rules · keep which rule?", "▸ Directive of r-cand"}},
		{name: "merge confirm", keys: keys("2 space j space m enter enter enter"), want: []string{"Merge 2 rules into this one:", "y / n"}},
		{name: "retire confirm", keys: keys("2 j j x"), want: []string{"Retire this rule?", "Directive of r-active", "y / n"}},
		{name: "create confirm", keys: keys("1 j j n enter enter enter"), want: []string{"Create this rule:", "tabs", "y / n"}},
		{name: "help", keys: keys("?"), want: []string{"keep separate", "leave a form"}, wantFooter: []string{"any key"}},
		{
			name:       "rule keys",
			keys:       keys("2"),
			wantFooter: []string{"a accept", "e edit", "p pin", "x retire", "space mark", "t status", "/ search", "q quit"},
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
