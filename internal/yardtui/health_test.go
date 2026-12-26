package yardtui

import (
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

const (
	testWarnTint      = "\033[48;5;58m"
	testAttentionTint = "\033[48;5;52m"
)

// gradedInventory has a rule in each compliance band under one scope, in
// list order: followed, warn, attention, too few edits, no grades.
func gradedInventory() preferences.Inventory {
	grades := []*preferences.RuleGrades{
		{Useful: 9, Followed: 9, Ignored: 1},
		{Useful: 4, Followed: 3, Ignored: 1},
		{Useful: 1.5, Followed: 1, Ignored: 3, NotUseful: 2},
		{Useful: 0.5, Followed: 1},
		nil,
	}
	inventory := preferences.Inventory{}
	for i, name := range []string{"good", "warn", "attention", "few", "none"} {
		rule := fixtureRule("r-"+name, "active", "global", "", "testing")
		rule.Graded = grades[i]
		inventory.Rules = append(inventory.Rules, rule)
	}
	return inventory
}

func gradedModel() Model {
	m := NewModel(gradedInventory())
	m.color, m.tints = true, rowTints{warn: testWarnTint, attention: testAttentionTint}
	m, _ = press(m, keys("2"))
	return m
}

// rowOf is the list row of the rule id in the rendered lines, found by
// its text in plain.
func rowOf(lines, plain []string, id string) string {
	i := slices.IndexFunc(plain, func(line string) bool {
		return strings.Contains(line, "active     ") && strings.Contains(line, "Directive of "+id)
	})
	if i < 0 {
		return ""
	}
	return lines[i]
}

func TestRowsShowUsefulnessAndTintOnlyRulesThatNeedALook(t *testing.T) {
	tests := []struct {
		id, bar, tint string
	}{
		{"r-good", "▮▮▮▮▮", ""},
		{"r-warn", "▮▮▯▯▯", testWarnTint},
		{"r-attention", "▮▯▯▯▯", testAttentionTint},
		{"r-few", "▮▯▯▯▯", ""},
		{"r-none", "▯▯▯▯▯", ""},
	}
	m, _ := press(gradedModel(), keys("end"))
	lines := m.View(120, 30)
	plain := plainScreen(lines)
	column := -1
	for _, tc := range tests {
		row, text := rowOf(lines, plain, tc.id), rowOf(plain, plain, tc.id)
		if !strings.Contains(text, "active     "+tc.bar+" Directive of "+tc.id) {
			t.Errorf("%s row = %q, want bar %s between status and directive", tc.id, text, tc.bar)
		}
		at := termui.TextWidth(text[:max(0, strings.Index(text, "Directive of"))])
		if column >= 0 && at != column {
			t.Errorf("%s directive starts at cell %d, the row above at %d", tc.id, at, column)
		}
		column = at
		for _, tint := range []string{testWarnTint, testAttentionTint} {
			if strings.Contains(row, tint) != (tint == tc.tint) {
				t.Errorf("%s row has tint %q = %v:\n%q", tc.id, tint, !(tint == tc.tint), row)
			}
		}
		if strings.Contains(text, "%") {
			t.Errorf("%s row shows a percentage: %q", tc.id, text)
		}
	}
	if row := rowOf(lines, plain, "r-none"); !strings.Contains(row, termui.AttrReverse) {
		t.Fatalf("the cursor row is not reversed: %q", row)
	}

	cursorOnAttention, _ := press(gradedModel(), keys("j j"))
	attentionLines := cursorOnAttention.View(120, 30)
	if row := rowOf(attentionLines, plainScreen(attentionLines), "r-attention"); strings.Contains(row, testAttentionTint) || !strings.Contains(row, termui.AttrReverse) {
		t.Fatalf("the cursor row kept its tint instead of the reverse: %q", row)
	}
	colorless := gradedModel()
	colorless.color, colorless.tints = false, rowTints{}
	if screen := strings.Join(colorless.View(120, 30), "\n"); strings.Contains(screen, "\033[48;") {
		t.Fatal("colour off still tints rows")
	}
}

func TestRuleDetailShowsCompliance(t *testing.T) {
	tests := []struct {
		keys       string
		want       []string
		wantNot    []string
		colouredBy string
	}{
		{"", []string{"followed  90% · 9 of 10 graded edits", "ignored   1 edit broke it while it was in context", "useful    ▮▮▮▮▮ 9 times"}, []string{"next"}, ""},
		{"j", []string{"followed  75% · 3 of 4 graded edits", "next      Reword it"}, nil, termui.AttrYellow},
		{"j j", []string{"followed  25% · 1 of 4 graded edits", "ignored   3 edits broke it", "useful    ▮▯▯▯▯ 2 times", "unhelpful 2 times", "next      Reword it"}, nil, termui.AttrRed},
		{"j j j", []string{"followed  1 edit graded so far, too few to judge", "useful    ▮▯▯▯▯ 1 time"}, []string{"ignored", "next"}, ""},
		{"j j j j", nil, []string{"followed", "useful"}, ""},
	}
	for _, tc := range tests {
		m, _ := press(gradedModel(), keys(tc.keys))
		lines := m.View(120, 30)
		screen := strings.Join(plainScreen(lines), "\n")
		for _, want := range tc.want {
			if !strings.Contains(screen, want) {
				t.Errorf("after %q: detail lacks %q:\n%s", tc.keys, want, screen)
			}
		}
		for _, unwanted := range tc.wantNot {
			if strings.Contains(screen, "│ "+unwanted) {
				t.Errorf("after %q: detail has %q:\n%s", tc.keys, unwanted, screen)
			}
		}
		if tc.colouredBy != "" && !strings.Contains(strings.Join(lines, "\n"), tc.colouredBy+tc.want[0][len("followed  "):]) {
			t.Errorf("after %q: compliance is not coloured %q", tc.keys, tc.colouredBy)
		}
	}
}

func TestTintsFollowTheTerminal(t *testing.T) {
	tests := []struct {
		colorTerm, fgbg string
		want            rowTints
	}{
		{"", "", rowTints{testWarnTint, testAttentionTint}},
		{"", "0;15", rowTints{"\033[48;5;230m", "\033[48;5;224m"}},
		{"truecolor", "15;0", rowTints{"\033[48;2;58;50;28m", "\033[48;2;64;34;38m"}},
		{"24bit", "0;default;7", rowTints{"\033[48;2;255;243;207m", "\033[48;2;255;228;230m"}},
	}
	for _, tc := range tests {
		env := map[string]string{"COLORTERM": tc.colorTerm, "COLORFGBG": tc.fgbg}
		got := tintsFor(func(name string) (string, bool) { value, ok := env[name]; return value, ok })
		if got != tc.want {
			t.Errorf("COLORTERM %q COLORFGBG %q: tints = %q, want %q", tc.colorTerm, tc.fgbg, got, tc.want)
		}
	}
}

func TestComplianceFilterAndUsefulSort(t *testing.T) {
	order := func(m Model) []string {
		ids := []string{}
		for _, rule := range m.visibleRules() {
			ids = append(ids, rule.ID)
		}
		return ids
	}
	tests := []struct {
		keys    string
		want    []string
		summary string
	}{
		{"C", []string{"r-attention", "r-warn"}, "compliance needs attention"},
		{"C C", []string{"r-good"}, "compliance followed"},
		{"C C C", []string{"r-none", "r-few"}, "compliance ungraded"},
		{"C C C C", []string{"r-none", "r-few", "r-attention", "r-warn", "r-good"}, ""},
		{"U", []string{"r-good", "r-warn", "r-attention", "r-few", "r-none"}, "sort useful"},
		{"j j j U", []string{"r-good", "r-warn", "r-attention", "r-few", "r-none"}, "sort useful"},
	}
	for _, tc := range tests {
		// Reversed, so the useful sort has to reorder them.
		inventory := gradedInventory()
		slices.Reverse(inventory.Rules)
		m, _ := press(NewModel(inventory), keys("2 "+tc.keys))
		if got := order(m); !slices.Equal(got, tc.want) {
			t.Errorf("after %q: rules = %v, want %v", tc.keys, got, tc.want)
		}
		header := plainScreen(m.View(160, 30))[0]
		if tc.summary != "" && !strings.Contains(header, tc.summary) {
			t.Errorf("after %q: filter summary %q lacks %q", tc.keys, header, tc.summary)
		}
		if m.ruleCursor != 0 {
			t.Errorf("after %q: cursor %d, want the first rule", tc.keys, m.ruleCursor)
		}
	}

	ungraded, _ := press(NewModel(fixtureInventory()), keys("2"))
	for _, key := range []string{"C", "U"} {
		after, _ := press(ungraded, keys(key))
		if after.compliance != 0 || after.byUseful || after.message != "No rule has been graded yet." {
			t.Errorf("%s with no grades: compliance %d, by useful %v, message %q", key, after.compliance, after.byUseful, after.message)
		}
	}
}
