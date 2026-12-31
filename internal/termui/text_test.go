package termui

import (
	"slices"
	"testing"
)

func TestTextWidth(t *testing.T) {
	tests := []struct {
		text string
		want int
	}{
		{"", 0},
		{"abc", 3},
		{"é", 1},
		{"é", 1},
		{"日本", 4},
		{"한글", 4},
		{"ひらがな", 8},
		{"カタ", 4},
		{"ＡＢ", 4},
		{"…█❯", 3},
		{"🐍", 2},
		{"🏛️", 2},
		{"👩🏽‍💻", 2},
		{"🇯🇵", 2},
		{"#️⃣", 2},
		{"a\tb", 3},
	}
	for _, tc := range tests {
		if got := TextWidth(tc.text); got != tc.want {
			t.Errorf("textWidth(%q) = %d, want %d", tc.text, got, tc.want)
		}
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		text  string
		width int
		want  string
	}{
		{"hello", 10, "hello"},
		{"hello", 5, "hello"},
		{"hello", 4, "hel…"},
		{"hello", 1, "…"},
		{"hello", 0, ""},
		{"日本語", 5, "日本…"},
		{"日本語", 4, "日…"},
		{"aé日", 3, "aé…"},
		{"x👩🏽‍💻y", 3, "x…"},
		{"👩🏽‍💻xy", 3, "👩🏽‍💻…"},
		{"#️⃣xy", 3, "#️⃣…"},
	}
	for _, tc := range tests {
		if got := Truncate(tc.text, tc.width); got != tc.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", tc.text, tc.width, got, tc.want)
		}
	}
}

func TestPadRight(t *testing.T) {
	tests := []struct {
		text  string
		width int
		want  string
	}{
		{"ab", 4, "ab  "},
		{"日", 4, "日  "},
		{"abcd", 2, "abcd"},
	}
	for _, tc := range tests {
		if got := PadRight(tc.text, tc.width); got != tc.want {
			t.Errorf("padRight(%q, %d) = %q, want %q", tc.text, tc.width, got, tc.want)
		}
	}
}

func TestWrap(t *testing.T) {
	tests := []struct {
		text  string
		width int
		want  []string
	}{
		{"", 10, nil},
		{"one two three", 20, []string{"one two three"}},
		{"one two three", 7, []string{"one two", "three"}},
		{"one\ntwo", 20, []string{"one two"}},
		{"abcdefgh", 3, []string{"abc", "def", "gh"}},
		{"日本語 x", 4, []string{"日本", "語 x"}},
		{"日本", 1, []string{"日", "本"}},
		{"👩🏽‍💻x", 1, []string{"👩🏽‍💻", "x"}},
	}
	for _, tc := range tests {
		if got := Wrap(tc.text, tc.width); !slices.Equal(got, tc.want) {
			t.Errorf("wrap(%q, %d) = %q, want %q", tc.text, tc.width, got, tc.want)
		}
	}
}

func TestClip(t *testing.T) {
	styled := Line{{Text: "ab"}, {Text: "cdef", Attr: AttrReverse}, {Text: "gh"}}
	tests := []struct {
		name  string
		line  Line
		width int
		want  Line
	}{
		{"fits", styled, 8, styled},
		{"cuts inside a span", styled, 5, Line{{Text: "ab"}, {Text: "cd…", Attr: AttrReverse}}},
		{"cuts at a span edge", styled, 7, Line{{Text: "ab"}, {Text: "cdef", Attr: AttrReverse}, {Text: "…"}}},
		{"wide runes", Plain("日本語"), 4, Line{{Text: "日…"}}},
		{"one cell", styled, 1, Line{{Text: "…"}}},
		{"no cells", styled, 0, Line{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Clip(tc.line, tc.width); !slices.Equal(got, tc.want) {
				t.Fatalf("clip = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestRender(t *testing.T) {
	tests := []struct {
		name  string
		line  Line
		color bool
		want  string
	}{
		{"plain", Plain("abc"), true, "abc"},
		{"attribute last", Line{{Text: "a"}, {Text: "b", Attr: AttrDim}}, true, "a" + AttrDim + "b" + AttrReset},
		{"attribute first", Line{{Text: "a", Attr: AttrReverse}, {Text: "b"}}, true, AttrReverse + "a" + AttrReset + "b" + AttrReset},
		{"a run of one attribute", Line{{Text: "a", Attr: AttrDim}, {Text: "b", Attr: AttrDim}, {Text: "c"}}, true, AttrDim + "ab" + AttrReset + "c" + AttrReset},
		{"the cursor is placed after an emoji", Line{{Text: "日 "}, {Text: "🗄️ b"}}, true, "日   \x1b[4G🗄️\x1b[6G b"},
		{"control characters", Plain("a\x1b[2Jb\tc\n"), true, "a [2Jb c "},
		{"colour on", Line{{Text: "a", Attr: AttrRed + AttrReverse}}, true, AttrRed + AttrReverse + "a" + AttrReset},
		{"colour off keeps the other attributes", Line{{Text: "a", Attr: AttrRed + AttrReverse}, {Text: "b", Attr: AttrBold}}, false, AttrReverse + "a" + AttrReset + AttrBold + "b" + AttrReset},
		{"colour off leaves a colour-only span plain", Line{{Text: "a", Attr: AttrCyan}, {Text: "b", Attr: AttrYellow}}, false, "ab"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Render(tc.line, tc.color); got != tc.want {
				t.Fatalf("render = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCollapsed(t *testing.T) {
	tests := []struct{ text, want string }{
		{"one  two", "one two"},
		{"  line one\n\n  line   two\t", "line one line two"},
		{"", ""},
	}
	for _, tc := range tests {
		if got := Collapsed(tc.text); got != tc.want {
			t.Errorf("collapsed(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestPad(t *testing.T) {
	got := Pad(Line{{Text: "日本", Attr: AttrReverse}}, 6)
	if want := (Line{{Text: "日本", Attr: AttrReverse}, {Text: "  "}}); !slices.Equal(got, want) {
		t.Fatalf("pad = %+v, want %+v", got, want)
	}
	if got := LineWidth(Pad(Plain("abcdefgh"), 4)); got != 4 {
		t.Fatalf("pad of a long line is %d cells, want 4", got)
	}
}
