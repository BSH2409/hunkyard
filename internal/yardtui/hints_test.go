package yardtui

import (
	"strings"
	"testing"
)

func TestFitHints(t *testing.T) {
	leading := []keyHint{{"a", "accept"}, {"e", "edit"}, {"x", "retire"}}
	trailing := []keyHint{{"1", "inbox"}, {"r", "reload"}, {"?", "help"}, {"q", "quit"}}
	tests := []struct {
		width       int
		left, right string
	}{
		{100, "a accept   e edit   x retire", "1 inbox   r reload   ? help   q quit"},
		{60, "a accept   e edit   x retire", "1 inbox   ? help   q quit"},
		{50, "a accept   e edit   x retire", "? help   q quit"},
		{46, "a accept   e edit   x retire", "? help   q quit"},
		{45, "a accept   e edit   …", "? help   q quit"},
		{30, "a accept   …", "? help   q quit"},
		{29, "…", "? help   q quit"},
		{5, "…", "? help   q quit"},
	}
	for _, tc := range tests {
		left, right := fitHints(leading, trailing, tc.width)
		if got := joinHints(left); got != tc.left {
			t.Errorf("fitHints(width %d) left = %q, want %q", tc.width, got, tc.left)
		}
		if got := joinHints(right); got != tc.right {
			t.Errorf("fitHints(width %d) right = %q, want %q", tc.width, got, tc.right)
		}
	}
	if left, right := fitHints([]keyHint{{"enter", "confirm"}, {"esc", "cancel"}}, nil, 10); joinHints(left) != "…" || len(right) != 0 {
		t.Errorf("fitHints without pinned hints = %q, %q; want …", joinHints(left), joinHints(right))
	}
}

func TestViewFooter(t *testing.T) {
	tests := []struct {
		name       string
		keys       []Key
		width      int
		prefix     string // the plain footer starts with it
		suffix     string // and ends with it
		bold, dim  []string
		notContain []string
	}{
		{
			name: "item keys left, global keys right", keys: keys("2"), width: 212,
			prefix: " enter actions   a accept   g rescope", suffix: "n new rule   P polish   M model   1 inbox   ? help   q quit ",
			bold: []string{"enter", "a", "space", "/"}, dim: []string{"n new rule   P polish   M model   1 inbox"},
		},
		{
			name: "a message replaces the item keys", keys: keys("2 j j a"), width: 120,
			prefix: " Only candidate or dormant rules can be accepted.", suffix: "? help   q quit ",
			notContain: []string{"g rescope"},
		},
		{
			name: "a narrow message keeps help and quit", keys: keys("2 j j a"), width: 40,
			prefix: " Only candidate", suffix: "? help   q quit ",
		},
		{
			name: "a form shows only its keys", keys: keys("2 e"), width: 120,
			prefix: " enter confirm   esc cancel", bold: []string{"enter", "esc"}, notContain: []string{"q quit"},
		},
		{name: "help", keys: keys("?"), width: 120, prefix: " any key closes help"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(NewModel(fixtureInventory()), tc.keys)
			raw := m.View(tc.width, 30)[29]
			footer := stripANSI(raw)
			if !strings.HasPrefix(footer, tc.prefix) || !strings.HasSuffix(footer, tc.suffix) || textWidth(footer) > tc.width {
				t.Errorf("footer = %q, want prefix %q and suffix %q", footer, tc.prefix, tc.suffix)
			}
			for _, key := range tc.bold {
				if !strings.Contains(raw, ansiBold+key+ansiReset) {
					t.Errorf("key %q is not bold: %q", key, raw)
				}
			}
			for _, text := range tc.dim {
				if !strings.Contains(raw, ansiDim+text) {
					t.Errorf("%q is not dim: %q", text, raw)
				}
			}
			for _, text := range tc.notContain {
				if strings.Contains(footer, text) {
					t.Errorf("footer has %q: %q", text, footer)
				}
			}
		})
	}
}

func TestViewFooterKeepsHelpAndQuit(t *testing.T) {
	m, _ := press(NewModel(fixtureInventory()), keys("2"))
	tests := []struct {
		width int
		want  []string
	}{
		{80, []string{"a accept", "…", "? help", "q quit"}},
		{30, []string{"q quit"}},
	}
	for _, tc := range tests {
		lines := plainScreen(m.View(tc.width, 24))
		footer := lines[len(lines)-1]
		for _, want := range tc.want {
			if !strings.Contains(footer, want) {
				t.Errorf("width %d: footer %q lacks %q", tc.width, footer, want)
			}
		}
	}
}
