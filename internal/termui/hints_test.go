package termui

import "testing"

func TestFooterFillsItsWidthWithoutLeadingHints(t *testing.T) {
	trailing := []KeyHint{{"?", "help"}, {"q", "quit"}}
	for _, width := range []int{17, 18, 40} {
		if got := LineWidth(Footer("", nil, trailing, width)); got != width {
			t.Errorf("footer is %d cells wide, want %d", got, width)
		}
	}
}

func TestFitHints(t *testing.T) {
	leading := []KeyHint{{"a", "accept"}, {"e", "edit"}, {"x", "retire"}}
	trailing := []KeyHint{{"1", "rules"}, {"r", "reload"}, {"?", "help"}, {"q", "quit"}}
	tests := []struct {
		width       int
		left, right string
	}{
		{100, "a accept   e edit   x retire", "1 rules   r reload   ? help   q quit"},
		{60, "a accept   e edit   x retire", "1 rules   ? help   q quit"},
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
	if left, right := fitHints([]KeyHint{{"enter", "confirm"}, {"esc", "cancel"}}, nil, 10); joinHints(left) != "…" || len(right) != 0 {
		t.Errorf("fitHints without pinned hints = %q, %q; want …", joinHints(left), joinHints(right))
	}
}
