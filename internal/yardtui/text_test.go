package yardtui

import (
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
	}
	for _, tc := range tests {
		if got := truncate(tc.text, tc.width); got != tc.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", tc.text, tc.width, got, tc.want)
		}
	}
}

func TestTail(t *testing.T) {
	tests := []struct {
		text  string
		width int
		want  string
	}{
		{"hello", 10, "hello"},
		{"hello", 4, "…llo"},
		{"日本語", 4, "…語"},
		{"hello", 1, "…"},
		{"hello", 0, ""},
	}
	for _, tc := range tests {
		if got := tail(tc.text, tc.width); got != tc.want {
			t.Errorf("tail(%q, %d) = %q, want %q", tc.text, tc.width, got, tc.want)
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
				t.Fatalf("clip = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRender(t *testing.T) {
	tests := []struct {
		name string
		line line
		want string
	}{
		{"plain", plain("abc"), "abc"},
		{"attribute last", line{{text: "a"}, {text: "b", attr: ansiDim}}, "a" + ansiDim + "b" + ansiReset},
		{"attribute first", line{{text: "a", attr: ansiReverse}, {text: "b"}}, ansiReverse + "a" + ansiReset + "b" + ansiReset},
		{"control characters", plain("a\x1b[2Jb\tc\n"), "a [2Jb c "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := render(tc.line); got != tc.want {
				t.Fatalf("render = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPad(t *testing.T) {
	got := pad(line{{text: "日本", attr: ansiReverse}}, 6)
	if want := (line{{text: "日本", attr: ansiReverse}, {text: "  "}}); !slices.Equal(got, want) {
		t.Fatalf("pad = %q, want %q", got, want)
	}
	if got := lineWidth(pad(plain("abcdefgh"), 4)); got != 4 {
		t.Fatalf("pad of a long line is %d cells, want 4", got)
	}
}
