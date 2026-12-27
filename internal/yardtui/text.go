package yardtui

import (
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/termui"
)

func distinguishing(texts []string, i int) string {
	words := strings.Fields(texts[i])
	shared := 0
	for j, other := range texts {
		if j == i {
			continue
		}
		otherWords := strings.Fields(other)
		n := 0
		for n < len(words) && n < len(otherWords) && words[n] == otherWords[n] {
			n++
		}
		shared = max(shared, n)
	}
	if shared <= 1 || shared >= len(words) {
		return strings.Join(words, " ")
	}
	return "…" + strings.Join(words[shared-1:], " ")
}

func distinctWords(text, other string) map[string]bool {
	distinct, otherWords := map[string]bool{}, strings.Fields(other)
	for _, word := range strings.Fields(text) {
		if !slices.Contains(otherWords, word) {
			distinct[word] = true
		}
	}
	return distinct
}

func boldWords(text string, width int, bold map[string]bool) []termui.Line {
	words := strings.Fields(text)
	next, rest := 0, ""
	lines := []termui.Line{}
	for _, wrapped := range termui.Wrap(text, width) {
		ln := termui.Line{}
		for i, piece := range strings.Split(wrapped, " ") {
			if i > 0 {
				ln = append(ln, termui.Span{Text: " "})
			}
			if rest == "" && next < len(words) {
				rest, next = words[next], next+1
			}
			attr := ""
			if bold[words[next-1]] {
				attr = termui.AttrBold
			}
			ln = append(ln, termui.Span{Text: piece, Attr: attr})
			rest = strings.TrimPrefix(rest, piece)
		}
		lines = append(lines, ln)
	}
	return lines
}
