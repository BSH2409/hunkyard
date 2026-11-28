package yardtui

import (
	"slices"
	"strings"
	"unicode"
)

const (
	ansiDim     = "\033[2m"
	ansiReverse = "\033[7m"
	ansiReset   = "\033[0m"
)

// span is text drawn with one attribute; a line is one screen row.
type span struct{ text, attr string }

type line []span

func plain(text string) line { return line{{text: text}} }

func dim(text string) line { return line{{text: text, attr: ansiDim}} }

func plainLines(texts []string) []line {
	lines := make([]line, 0, len(texts))
	for _, text := range texts {
		lines = append(lines, plain(text))
	}
	return lines
}

// cellWidth is how many terminal cells r takes: two for East Asian wide and
// fullwidth runes, none for combining marks.
func cellWidth(r rune) int {
	switch {
	case unicode.In(r, unicode.Mn, unicode.Me):
		return 0
	case unicode.In(r, unicode.Han, unicode.Hangul, unicode.Hiragana, unicode.Katakana), r >= 0xFF00 && r <= 0xFF60:
		return 2
	}
	return 1
}

func textWidth(s string) int {
	width := 0
	for _, r := range s {
		width += cellWidth(r)
	}
	return width
}

// cutCells is the longest prefix of s that fits in width cells.
func cutCells(s string, width int) string {
	used := 0
	for i, r := range s {
		if used+cellWidth(r) > width {
			return s[:i]
		}
		used += cellWidth(r)
	}
	return s
}

// truncate fits s in width cells, ending a shortened text with "…".
func truncate(s string, width int) string {
	switch {
	case textWidth(s) <= width:
		return s
	case width <= 0:
		return ""
	}
	return cutCells(s, width-1) + "…"
}

// tail fits s in width cells keeping its end, starting a shortened text
// with "…".
func tail(s string, width int) string {
	switch {
	case textWidth(s) <= width:
		return s
	case width <= 0:
		return ""
	}
	runes := []rune(s)
	start, used := len(runes), 0
	for start > 0 && used+cellWidth(runes[start-1]) <= width-1 {
		start--
		used += cellWidth(runes[start])
	}
	return "…" + string(runes[start:])
}

func padRight(s string, width int) string {
	return s + strings.Repeat(" ", max(0, width-textWidth(s)))
}

// wrap breaks s into lines of at most width cells at spaces, and inside
// words longer than a line. A rune wider than the line still gets a line
// of its own.
func wrap(s string, width int) []string {
	var lines []string
	current := ""
	for _, word := range strings.Fields(s) {
		if current != "" && textWidth(current)+1+textWidth(word) <= width {
			current += " " + word
			continue
		}
		if current != "" {
			lines = append(lines, current)
		}
		current = word
		for textWidth(current) > width {
			head := cutCells(current, width)
			if head == "" {
				head = string([]rune(current)[:1])
			}
			lines = append(lines, head)
			current = current[len(head):]
		}
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}

// printable replaces control characters, so text from the store cannot
// move the cursor or send escapes to the terminal.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func lineAt(lines []line, i int) line {
	if i < len(lines) {
		return lines[i]
	}
	return nil
}

func margined(ln line) line {
	return append(line{{text: " "}}, ln...)
}

func lineWidth(ln line) int {
	width := 0
	for _, s := range ln {
		width += textWidth(s.text)
	}
	return width
}

// clip fits ln in width cells, ending a shortened line with "…" in the
// attribute of the span it cuts.
func clip(ln line, width int) line {
	if lineWidth(ln) <= width {
		return ln
	}
	clipped, budget := line{}, width-1
	for _, s := range ln {
		if w := textWidth(s.text); w <= budget {
			clipped, budget = append(clipped, s), budget-w
			continue
		}
		if width > 0 {
			clipped = append(clipped, span{text: cutCells(s.text, budget) + "…", attr: s.attr})
		}
		break
	}
	return clipped
}

func pad(ln line, width int) line {
	clipped := clip(ln, width)
	return append(slices.Clone(clipped), span{text: strings.Repeat(" ", width-lineWidth(clipped))})
}

// render writes the escapes; a line that sets an attribute ends with a reset.
func render(ln line) string {
	var b strings.Builder
	styled := false
	for _, s := range ln {
		if s.attr == "" {
			b.WriteString(printable(s.text))
			continue
		}
		b.WriteString(s.attr + printable(s.text) + ansiReset)
		styled = true
	}
	if styled && !strings.HasSuffix(b.String(), ansiReset) {
		b.WriteString(ansiReset)
	}
	return b.String()
}
