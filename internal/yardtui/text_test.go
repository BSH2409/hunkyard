package yardtui

import (
	"maps"
	"regexp"
	"slices"
	"testing"
)

var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")

func stripANSI(s string) string {
	return ansiEscape.ReplaceAllString(s, "")
}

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
		if got := textWidth(tc.text); got != tc.want {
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
		if got := truncate(tc.text, tc.width); got != tc.want {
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
		if got := padRight(tc.text, tc.width); got != tc.want {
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
		if got := wrap(tc.text, tc.width); !slices.Equal(got, tc.want) {
			t.Errorf("wrap(%q, %d) = %q, want %q", tc.text, tc.width, got, tc.want)
		}
	}
}

func TestClip(t *testing.T) {
	styled := line{{text: "ab"}, {text: "cdef", attr: ansiReverse}, {text: "gh"}}
	tests := []struct {
		name  string
		line  line
		width int
		want  line
	}{
		{"fits", styled, 8, styled},
		{"cuts inside a span", styled, 5, line{{text: "ab"}, {text: "cd…", attr: ansiReverse}}},
		{"cuts at a span edge", styled, 7, line{{text: "ab"}, {text: "cdef", attr: ansiReverse}, {text: "…"}}},
		{"wide runes", plain("日本語"), 4, line{{text: "日…"}}},
		{"one cell", styled, 1, line{{text: "…"}}},
		{"no cells", styled, 0, line{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := clip(tc.line, tc.width); !slices.Equal(got, tc.want) {
				t.Fatalf("clip = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestRender(t *testing.T) {
	tests := []struct {
		name  string
		line  line
		color bool
		want  string
	}{
		{"plain", plain("abc"), true, "abc"},
		{"attribute last", line{{text: "a"}, {text: "b", attr: ansiDim}}, true, "a" + ansiDim + "b" + ansiReset},
		{"attribute first", line{{text: "a", attr: ansiReverse}, {text: "b"}}, true, ansiReverse + "a" + ansiReset + "b" + ansiReset},
		{"a run of one attribute", line{{text: "a", attr: ansiDim}, {text: "b", attr: ansiDim}, {text: "c"}}, true, ansiDim + "ab" + ansiReset + "c" + ansiReset},
		{"control characters", plain("a\x1b[2Jb\tc\n"), true, "a [2Jb c "},
		{"colour on", line{{text: "a", attr: ansiRed + ansiReverse}}, true, ansiRed + ansiReverse + "a" + ansiReset},
		{"colour off keeps the other attributes", line{{text: "a", attr: ansiRed + ansiReverse}, {text: "b", attr: ansiBold}}, false, ansiReverse + "a" + ansiReset + ansiBold + "b" + ansiReset},
		{"colour off leaves a colour-only span plain", line{{text: "a", attr: ansiCyan}, {text: "b", attr: ansiYellow}}, false, "ab"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := render(tc.line, tc.color); got != tc.want {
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
		if got := collapsed(tc.text); got != tc.want {
			t.Errorf("collapsed(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestDistinctWords(t *testing.T) {
	tests := []struct {
		text, other string
		want        []string
	}{
		{"Refs #<n>: <m> when", "Refs #<n> : <m> when", []string{"#<n>:"}},
		{"Refs #<n> : <m> when", "Refs #<n>: <m> when", []string{"#<n>", ":"}},
		{"same words here", "here same words", nil},
		{"Use tabs.", "Use tabs", []string{"tabs."}},
	}
	for _, tc := range tests {
		got := slices.Sorted(maps.Keys(distinctWords(tc.text, tc.other)))
		if !slices.Equal(got, tc.want) {
			t.Errorf("distinctWords(%q, %q) = %q, want %q", tc.text, tc.other, got, tc.want)
		}
	}
}

func TestBoldWords(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		width int
		bold  []string
		want  []string
	}{
		{"one line", "aa bb cc", 20, []string{"bb"}, []string{"aa " + ansiBold + "bb" + ansiReset + " cc" + ansiReset}},
		{"after wrapping", "aa bb cc dd", 5, []string{"cc"}, []string{"aa bb", ansiBold + "cc" + ansiReset + " dd" + ansiReset}},
		{"a broken word stays bold", "abcdefgh xy", 3, []string{"abcdefgh"}, []string{ansiBold + "abc" + ansiReset, ansiBold + "def" + ansiReset, ansiBold + "gh" + ansiReset, "xy"}},
		{"nothing bold", "aa bb", 20, nil, []string{"aa bb"}},
		{"collapses whitespace", "aa\n  bb", 20, []string{"bb"}, []string{"aa " + ansiBold + "bb" + ansiReset}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bold := map[string]bool{}
			for _, word := range tc.bold {
				bold[word] = true
			}
			got := []string{}
			for _, ln := range boldWords(tc.text, tc.width, bold) {
				got = append(got, render(ln, true))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("boldWords = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPad(t *testing.T) {
	got := pad(line{{text: "日本", attr: ansiReverse}}, 6)
	if want := (line{{text: "日本", attr: ansiReverse}, {text: "  "}}); !slices.Equal(got, want) {
		t.Fatalf("pad = %+v, want %+v", got, want)
	}
	if got := lineWidth(pad(plain("abcdefgh"), 4)); got != 4 {
		t.Fatalf("pad of a long line is %d cells, want 4", got)
	}
}
