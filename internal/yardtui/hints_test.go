package yardtui

import (
	"strings"
	"testing"
)

func TestFitHints(t *testing.T) {
	leading := []keyHint{{"a", "accept"}, {"e", "edit"}, {"x", "retire"}}
	trailing := []keyHint{{"1", "inbox"}, {"r", "reload"}, {"?", "help"}, {"q", "quit"}}
	tests := []struct {
		width int
		want  string
	}{
		{100, "a accept   e edit   x retire   1 inbox   r reload   ? help   q quit"},
		{60, "a accept   e edit   …   1 inbox   r reload   ? help   q quit"},
		{45, "…   1 inbox   r reload   ? help   q quit"},
		{36, "…   1 inbox   …   ? help   q quit"},
		{30, "…   ? help   q quit"},
		{20, "…   ? help   q quit"},
		{5, "…   ? help   q quit"},
	}
	for _, tc := range tests {
		if got := fitHints(leading, trailing, tc.width); got != tc.want {
			t.Errorf("fitHints(width %d) = %q, want %q", tc.width, got, tc.want)
		}
	}
	if got := fitHints([]keyHint{{"enter", "confirm"}, {"esc", "cancel"}}, nil, 10); got != "…" {
		t.Errorf("fitHints without pinned hints = %q, want …", got)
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
