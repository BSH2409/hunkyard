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

func middle(r termui.Region) int { return (r.From + r.To - 1) / 2 }

// regionWith is the first region of f whose click is c.
func regionWith(f termui.Frame, c termui.Click) (termui.Region, bool) {
	index := slices.IndexFunc(f.Regions, func(r termui.Region) bool { return r.Click == c })
	if index < 0 {
		return termui.Region{}, false
	}
	return f.Regions[index], true
}

func plainLine(ln termui.Line) string {
	var b strings.Builder
	for _, s := range ln {
		b.WriteString(s.Text)
	}
	return b.String()
}

// cells is the text of s in cells [from, to).
func cells(s string, from, to int) string {
	return strings.TrimPrefix(termui.CutCells(s, to), termui.CutCells(s, from))
}

func selectedIndex(m Model) int {
	if m.tab == tabRules {
		return m.ruleCursor
	}
	return m.suggestionCursor
}

// claim says what text a region's click stands for, so a test can find it
// on the frame where the region says it is.
func claim(t *testing.T, m Model, r termui.Region, footerRow, listWidth int) string {
	t.Helper()
	switch c := r.Click; {
	case c.Kind == termui.ClickKey && r.Row == footerRow:
		return termui.KeyDisplay(c.Key) + " "
	case c.Kind == termui.ClickKey:
		return map[string]string{"0": " Today ", "1": " Suggestions ", "2": " Rules ", "y": "Yes", "n": "No", "t": "status ", "o": "scope ", "f": "surface ", "/": `"`}[c.Key]
	case c.Kind == termui.ClickRow && r.To <= 2:
		return "" // the cursor column
	case c.Kind == termui.ClickRow:
		rows, _, _ := m.listEntries(listWidth)
		row := slices.IndexFunc(rows, func(r termui.ListEntry) bool { return r.Index == c.Index })
		return termui.CutCells(plainLine(rows[row].Ln), 8)
	case c.Kind == clickMark:
		if m.isMarked(m.rowIDs()[c.Index]) {
			return markGlyph
		}
		return "  "
	case c.Kind == termui.ClickHeader:
		return "── "
	case c.Kind == clickMenu:
		items, _, _ := m.menuItems()
		return termui.CutCells(items[c.Index].label, 5)
	case c.Kind == clickMember:
		return "" // a member's lines are checked together, as a block
	case c.Kind == termui.ClickChoice && m.form.step == stepSurfaces:
		return m.form.options[c.Index]
	case c.Kind == termui.ClickChoice && m.form.step == stepScope:
		return scopeName(m.form.scopes[c.Index])
	case c.Kind == termui.ClickChoice:
		return "Directive of " + m.form.members[c.Index]
	}
	t.Fatalf("region %+v has no click", r)
	return ""
}

// wantClick is what a click on a region must leave: what the key it
// stands for leaves, or for a row, a member or a choice, the selection.
func wantClick(m Model, c termui.Click) (Model, *Effect) {
	m.message = ""
	switch c.Kind {
	case termui.ClickHeader:
	case termui.ClickKey:
		return m.Update(termui.KeyNamed(c.Key))
	case termui.ClickRow:
		if c.Index == selectedIndex(m) {
			m.showMenu = false
			return m.Update(termui.Key{Name: "enter"})
		}
		m.showMenu, m.menuCursor = false, 0
		m = m.droppedAnchors() // selecting a row is a move without shift
		if m.tab == tabRules {
			m.ruleCursor = c.Index
		} else {
			m.suggestionCursor, m.member = c.Index, 0
		}
	case clickMember:
		m.member = c.Index
	case clickMark:
		m.showMenu, m.menuCursor = false, 0
		m = m.toggledMark(c.Index)
	case clickMenu:
		m.menuCursor = c.Index
		return m.Update(termui.Key{Name: "enter"})
	case termui.ClickChoice:
		if m.form.step == stepSurfaces {
			m.form.choice = c.Index
			return m.Update(termui.Key{Rune: ' '})
		}
		if c.Index == m.form.choice {
			return m.Update(termui.Key{Name: "enter"})
		}
		m.form.choice = c.Index
	}
	return m, nil
}

func TestClickRegions(t *testing.T) {
	situations := []struct {
		name  string
		keys  []termui.Key
		kinds []termui.ClickKind // each must have a region
	}{
		{"suggestions", nil, []termui.ClickKind{termui.ClickKey, termui.ClickRow, clickMember, clickMark}},
		{"marked suggestions", keys("space J"), []termui.ClickKind{termui.ClickKey, termui.ClickRow, clickMark}},
		{"marked rules", keys("2 space J"), []termui.ClickKind{termui.ClickKey, termui.ClickRow, termui.ClickHeader, clickMark}},
		{"menu over marks", keys("2 space J enter"), []termui.ClickKind{termui.ClickKey, termui.ClickRow, clickMark, clickMenu}},
		{"second conflict member", keys("tab"), []termui.ClickKind{termui.ClickKey, termui.ClickRow, clickMember}},
		{"rules", keys("2"), []termui.ClickKind{termui.ClickKey, termui.ClickRow, termui.ClickHeader, clickMark}},
		{"rules with a search", slices.Concat(keys("2 t /"), typed("d"), keys("enter")), []termui.ClickKind{termui.ClickKey, termui.ClickRow, termui.ClickHeader}},
		{"menu on a duplicate", keys("j enter"), []termui.ClickKind{termui.ClickKey, termui.ClickRow, clickMenu}},
		{"menu on a conflict", keys("enter"), []termui.ClickKind{termui.ClickKey, termui.ClickRow, clickMenu}},
		{"menu on a rule", keys("2 enter"), []termui.ClickKind{termui.ClickKey, termui.ClickRow, clickMenu}},
		{"rescope chooser", keys("2 j j g"), []termui.ClickKind{termui.ClickKey, termui.ClickChoice}},
		{"merge chooser", keys("2 space j space m"), []termui.ClickKind{termui.ClickKey, termui.ClickChoice}},
		{"surfaces checklist", keys("2 s"), []termui.ClickKind{termui.ClickKey, termui.ClickChoice}},
		{"yes and no", keys("2 j j x"), []termui.ClickKind{termui.ClickKey}},
		{"text field", keys("2 e"), []termui.ClickKind{termui.ClickKey}},
	}
	for _, situation := range situations {
		for _, size := range [][2]int{{120, 34}, {80, 24}, {60, 18}} {
			width, height := size[0], size[1]
			t.Run(fmt.Sprintf("%s %dx%d", situation.name, width, height), func(t *testing.T) {
				m, _ := press(NewModel(fixtureInventory()), situation.keys)
				f := m.frame(width, height)
				if len(f.Lines) != height {
					t.Fatalf("frame has %d lines, want %d", len(f.Lines), height)
				}
				for _, kind := range situation.kinds {
					if !slices.ContainsFunc(f.Regions, func(r termui.Region) bool { return r.Click.Kind == kind }) {
						t.Fatalf("no region of kind %d in %+v", kind, f.Regions)
					}
				}
				memberText := map[int]string{}
				for _, r := range f.Regions {
					if r.Row < 0 || r.Row >= height || r.From < 0 || r.To > width || r.From >= r.To {
						t.Fatalf("region %+v lies outside the %dx%d frame", r, width, height)
					}
					text := cells(plainLine(f.Lines[r.Row]), r.From, r.To)
					if r.Click.Kind == clickMember {
						memberText[r.Click.Index] += text
					}
					if want := claim(t, m, r, height-1, termui.NewLayout(width).ListWidth); !strings.Contains(text, want) {
						t.Fatalf("region %+v covers %q, want it to show %q", r, text, want)
					}
					clicked, effect := m.Clicked(middle(r), r.Row, width, height)
					want, wantEffect := wantClick(m, r.Click)
					if !reflect.DeepEqual(clicked, want) || !reflect.DeepEqual(effect, wantEffect) {
						t.Fatalf("click on %+v (%q):\nmodel %s effect %+v\nwant  %s effect %+v", r, text, summary(clicked), effect, summary(want), wantEffect)
					}
					if r.Click.Kind == termui.ClickChoice && m.form.step != stepSurfaces && r.Click.Index != m.form.choice {
						again, againEffect := clicked.Clicked(middle(r), r.Row, width, height)
						confirmed, confirmedEffect := clicked.Update(termui.Key{Name: "enter"})
						if !reflect.DeepEqual(again, confirmed) || !reflect.DeepEqual(againEffect, confirmedEffect) {
							t.Fatalf("a second click on %+v did not confirm", r)
						}
					}
				}
				suggestion, _ := m.selectedSuggestion()
				for index, text := range memberText {
					// Over the menu a short pane may cut a block after its directive.
					if rule, _ := m.rule(suggestion.RuleIDs[index]); !strings.Contains(text, "Directive of "+rule.ID) || !m.showMenu && !strings.Contains(text, "conflicted") {
						t.Fatalf("member %d's regions cover %q, want its directive and meta line", index, text)
					}
				}
			})
		}
	}
}

func TestClickRowThenMenu(t *testing.T) {
	m := NewModel(fixtureInventory())
	f := m.frame(120, 34)
	second, _ := regionWith(f, termui.Click{Kind: termui.ClickRow, Index: 1})
	m, _ = m.Clicked(middle(second), second.Row, 120, 34)
	if m.suggestionCursor != 1 || m.showMenu {
		t.Fatalf("first click: cursor %d, menu %v; want 1 and closed", m.suggestionCursor, m.showMenu)
	}
	m, _ = m.Clicked(middle(second), second.Row, 120, 34)
	if !m.showMenu {
		t.Fatal("a click on the selected row did not open the menu")
	}
	keep, ok := regionWith(m.frame(120, 34), termui.Click{Kind: clickMenu, Index: 1})
	if !ok {
		t.Fatal("no second menu row")
	}
	if _, effect := m.Clicked(middle(keep), keep.Row, 120, 34); !reflect.DeepEqual(effect, &Effect{Kind: effectSeparate, RuleIDs: []string{"r-dup1", "r-dup2"}}) {
		t.Fatalf("menu click effect = %+v, want keep separate", effect)
	}
}

func TestClickDoesNothing(t *testing.T) {
	tests := []struct {
		name string
		keys []termui.Key
		x, y func(f termui.Frame, l termui.Layout) int
	}{
		{name: "header gap", x: func(termui.Frame, termui.Layout) int { return 73 }, y: func(termui.Frame, termui.Layout) int { return 0 }},
		{name: "divider", x: func(_ termui.Frame, l termui.Layout) int { return l.ListWidth }, y: func(termui.Frame, termui.Layout) int { return 5 }},
		{name: "rule line", x: func(termui.Frame, termui.Layout) int { return 3 }, y: func(termui.Frame, termui.Layout) int { return 1 }},
		{name: "detail text", keys: keys("2"), x: func(_ termui.Frame, l termui.Layout) int { return l.ListWidth + 3 }, y: func(termui.Frame, termui.Layout) int { return 2 }},
		{name: "outside the frame", x: func(termui.Frame, termui.Layout) int { return 500 }, y: func(termui.Frame, termui.Layout) int { return 500 }},
		{name: "tab with a text field open", keys: slices.Concat(keys("2 e"), typed(" draft")), x: func(termui.Frame, termui.Layout) int { return 26 }, y: func(termui.Frame, termui.Layout) int { return 0 }},
		{name: "list row with a text field open", keys: slices.Concat(keys("2 e"), typed(" draft")), x: func(termui.Frame, termui.Layout) int { return 10 }, y: func(termui.Frame, termui.Layout) int { return 4 }},
		{name: "detail with a text field open", keys: slices.Concat(keys("2 e"), typed(" draft")), x: func(_ termui.Frame, l termui.Layout) int { return l.ListWidth + 8 }, y: func(termui.Frame, termui.Layout) int { return 4 }},
		{name: "list row with a chooser open", keys: keys("2 s"), x: func(termui.Frame, termui.Layout) int { return 10 }, y: func(termui.Frame, termui.Layout) int { return 4 }},
		{name: "group header", keys: keys("2 j"), x: func(f termui.Frame, _ termui.Layout) int { return middle(headerRegion(f)) }, y: func(f termui.Frame, _ termui.Layout) int { return headerRegion(f).Row }},
		{name: "group header in a menu", keys: keys("2 enter"), x: func(f termui.Frame, _ termui.Layout) int { return middle(headerRegion(f)) }, y: func(f termui.Frame, _ termui.Layout) int { return headerRegion(f).Row }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(NewModel(fixtureInventory()), tc.keys)
			f, l := m.frame(120, 34), termui.NewLayout(120)
			x, y := tc.x(f, l), tc.y(f, l)
			clicked, effect := m.Clicked(x, y, 120, 34)
			if effect != nil || !reflect.DeepEqual(clicked, m) {
				t.Fatalf("click at %d,%d changed the model or made %+v:\n%s\n%s", x, y, effect, summary(clicked), summary(m))
			}
		})
	}
}

func headerRegion(f termui.Frame) termui.Region {
	r, _ := regionWith(f, termui.Click{Kind: termui.ClickHeader})
	return r
}

func TestClickHeaderFilters(t *testing.T) {
	searched := slices.Concat(keys("2 /"), typed("dup"), keys("enter"))
	for _, size := range [][2]int{{160, 34}, {120, 30}} {
		for _, key := range []string{"t", "o", "f", "/"} {
			t.Run(fmt.Sprintf("%s %v", key, size), func(t *testing.T) {
				m, _ := press(NewModel(fixtureInventory()), searched)
				r, ok := regionWith(m.frame(size[0], size[1]), termui.Click{Kind: termui.ClickKey, Key: key})
				if !ok || r.Row != 0 {
					t.Fatalf("no header region for %q", key)
				}
				clicked, effect := m.Clicked(middle(r), r.Row, size[0], size[1])
				want, wantEffect := m.Update(termui.KeyNamed(key))
				if !reflect.DeepEqual(clicked, want) || effect != nil || wantEffect != nil {
					t.Fatalf("click on %q: %s\nwant %s", key, summary(clicked), summary(want))
				}
			})
		}
	}
	m, _ := press(NewModel(fixtureInventory()), keys("2 e"))
	if _, ok := regionWith(m.frame(120, 34), termui.Click{Kind: termui.ClickKey, Key: "t"}); ok {
		t.Fatal("the filters are clickable with a form open")
	}
}

func TestClickGroupedRules(t *testing.T) {
	for _, size := range [][2]int{{120, 34}, {80, 24}, {60, 18}} {
		m, _ := press(NewModel(groupedInventory()), keys("2"))
		f := m.frame(size[0], size[1])
		row, ok := regionWith(f, termui.Click{Kind: termui.ClickRow, Index: 3})
		if !ok || !strings.Contains(plainLine(f.Lines[row.Row]), "Directive of m1") {
			t.Fatalf("%v: no region selects m1", size)
		}
		if m, _ = m.Clicked(middle(row), row.Row, size[0], size[1]); m.ruleCursor != 3 {
			t.Fatalf("%v: a click on m1 left the cursor at %d", size, m.ruleCursor)
		}
		header := headerRegion(m.frame(size[0], size[1]))
		if m, _ = m.Scrolled(middle(header), header.Row, 1, size[0], size[1]); m.ruleCursor != 5 {
			t.Fatalf("%v: a wheel notch over a header left the cursor at %d, want 5", size, m.ruleCursor)
		}
	}
}

func TestClickClosesHelp(t *testing.T) {
	m, _ := press(NewModel(fixtureInventory()), keys("2 ?"))
	for _, point := range [][2]int{{0, 0}, {10, 5}, {119, 33}, {500, 500}} {
		clicked, effect := m.Clicked(point[0], point[1], 120, 34)
		if want := unchangedFrom(keys("2"))(clicked); effect != nil || want != "" {
			t.Fatalf("click at %v on help: %s, effect %+v", point, want, effect)
		}
	}
}

func TestScrolled(t *testing.T) {
	inventory := preferences.Inventory{}
	for i := range 20 {
		inventory.Rules = append(inventory.Rules, fixtureRule(fmt.Sprintf("r-%02d", i), "active", "global", "", "naming"))
	}
	tests := []struct {
		name       string
		keys       []termui.Key
		notches    []int
		overDetail bool
		want       int
	}{
		{name: "down one notch", keys: keys("2"), notches: []int{1}, want: 3},
		{name: "down two notches", keys: keys("2"), notches: []int{1, 1}, want: 6},
		{name: "up clamps at the top", keys: keys("2 j"), notches: []int{-1}, want: 0},
		{name: "down clamps at the bottom", keys: keys("2 end k"), notches: []int{1}, want: 19},
		{name: "over the detail nothing moves", keys: keys("2"), notches: []int{1}, overDetail: true, want: 0},
	}
	for _, tc := range tests {
		for _, size := range [][2]int{{120, 34}, {80, 24}} {
			t.Run(fmt.Sprintf("%s %dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				m, _ := press(NewModel(inventory), tc.keys)
				before := m
				for _, notch := range tc.notches {
					f := m.frame(size[0], size[1])
					target, _ := regionWith(f, termui.Click{Kind: termui.ClickRow, Index: m.ruleCursor})
					x, y := middle(target), target.Row
					if tc.overDetail {
						x, y = size[0]-2, size[1]-3
					}
					var effect *Effect
					if m, effect = m.Scrolled(x, y, notch, size[0], size[1]); effect != nil {
						t.Fatalf("wheel made %+v", effect)
					}
				}
				if m.ruleCursor != tc.want {
					t.Fatalf("cursor = %d, want %d", m.ruleCursor, tc.want)
				}
				if tc.overDetail && !reflect.DeepEqual(m, before) {
					t.Fatalf("a wheel over the detail changed the model")
				}
			})
		}
	}
	m, _ := press(NewModel(fixtureInventory()), keys("1 tab"))
	row, _ := regionWith(m.frame(120, 34), termui.Click{Kind: termui.ClickRow, Index: 0})
	if m, _ = m.Scrolled(middle(row), row.Row, 1, 120, 34); m.suggestionCursor != 3 || m.member != 0 {
		t.Fatalf("suggestions wheel: cursor %d, member %d; want 3 and 0", m.suggestionCursor, m.member)
	}
}

func TestFooterHintsAreClickable(t *testing.T) {
	tests := []struct {
		name string
		keys []termui.Key
		want []string // keys with a region on the footer
		not  []string
	}{
		{name: "rules", keys: keys("2"), want: []string{"enter", "a", "g", "e", "s", "p", "x", " ", "n", "P", "t", "o", "f", "/", "M", "?", "q"}},
		{name: "conflict", want: []string{"enter", "c", "tab", "*", "q"}},
		{name: "checklist", keys: keys("2 s"), want: []string{" ", "enter", "esc"}},
		{name: "yes and no", keys: keys("2 j j x"), want: []string{"enter", "y", "n", "esc"}, not: []string{"↑↓"}},
		{name: "menu", keys: keys("2 enter"), want: []string{"enter", "esc"}, not: []string{"↑↓"}},
		{name: "help", keys: keys("?"), not: []string{"any key"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(NewModel(fixtureInventory()), tc.keys)
			f := m.frame(240, 40)
			footer := map[string]bool{}
			for _, r := range f.Regions {
				if r.Row == 39 && r.Click.Kind == termui.ClickKey {
					footer[r.Click.Key] = true
				}
			}
			for _, key := range tc.want {
				if !footer[key] {
					t.Errorf("no footer region for %q in %v", key, footer)
				}
			}
			for _, key := range tc.not {
				if footer[key] {
					t.Errorf("footer region for %q", key)
				}
			}
		})
	}
}
