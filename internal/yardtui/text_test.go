package yardtui

import (
	"maps"
	"regexp"
	"slices"
	"testing"

	"github.com/BSH2409/hunkyard/internal/termui"
)

var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")

// placedEmoji is an emoji drawn over two spaces, with the cursor placed around it.
var placedEmoji = regexp.MustCompile("  \x1b\\[\\d+G([^\x1b]+)\x1b\\[\\d+G")

func stripANSI(s string) string {
	return ansiEscape.ReplaceAllString(placedEmoji.ReplaceAllString(s, "$1"), "")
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
		{"one line", "aa bb cc", 20, []string{"bb"}, []string{"aa " + termui.AttrBold + "bb" + termui.AttrReset + " cc" + termui.AttrReset}},
		{"after wrapping", "aa bb cc dd", 5, []string{"cc"}, []string{"aa bb", termui.AttrBold + "cc" + termui.AttrReset + " dd" + termui.AttrReset}},
		{"a broken word stays bold", "abcdefgh xy", 3, []string{"abcdefgh"}, []string{termui.AttrBold + "abc" + termui.AttrReset, termui.AttrBold + "def" + termui.AttrReset, termui.AttrBold + "gh" + termui.AttrReset, "xy"}},
		{"nothing bold", "aa bb", 20, nil, []string{"aa bb"}},
		{"collapses whitespace", "aa\n  bb", 20, []string{"bb"}, []string{"aa " + termui.AttrBold + "bb" + termui.AttrReset}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bold := map[string]bool{}
			for _, word := range tc.bold {
				bold[word] = true
			}
			got := []string{}
			for _, ln := range boldWords(tc.text, tc.width, bold) {
				got = append(got, termui.Render(ln, true))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("boldWords = %q, want %q", got, tc.want)
			}
		})
	}
}
