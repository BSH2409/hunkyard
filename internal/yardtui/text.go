package yardtui

import (
	"slices"
	"strings"
	"unicode"

	"github.com/rivo/uniseg"
)

// A span's attribute is one or more of these sequences joined. The colours
// are the terminal's own 16, so they follow the user's theme.
const (
	ansiBold    = "\033[1m"
	ansiDim     = "\033[2m"
	ansiReverse = "\033[7m"
	ansiRed     = "\033[31m"
	ansiGreen   = "\033[32m"
	ansiYellow  = "\033[33m"
	ansiBlue    = "\033[34m"
	ansiMagenta = "\033[35m"
	ansiCyan    = "\033[36m"
	ansiReset   = "\033[0m"
)

var withoutColor = strings.NewReplacer(ansiRed, "", ansiGreen, "", ansiYellow, "", ansiBlue, "", ansiMagenta, "", ansiCyan, "")

// span is text drawn with one attribute, and what a click on it means; a
// line is one screen row.
type span struct {
	text, attr string
	click      click
}

type line []span

func plain(text string) line { return line{{text: text}} }

func dim(text string) line { return line{{text: text, attr: ansiDim}} }

// styled adds attr to every span of ln, padding included.
func styled(ln line, attr string) line {
	result := make(line, len(ln))
	for i, s := range ln {
		s.attr += attr
		result[i] = s
	}
	return result
}

// clickable makes a click anywhere on ln mean c.
func clickable(ln line, c click) line {
	result := make(line, len(ln))
	for i, s := range ln {
		s.click = c
		result[i] = s
	}
	return result
}

func plainLines(texts []string) []line {
	lines := make([]line, 0, len(texts))
	for _, text := range texts {
		lines = append(lines, plain(text))
	}
	return lines
}

func textWidth(s string) int {
	width := 0
	clusters := uniseg.NewGraphemes(s)
	for clusters.Next() {
		width += clusterWidth(clusters.Str(), clusters.Width())
	}
	return width
}

func clusterWidth(cluster string, width int) int {
	if width == 0 {
		return uniseg.StringWidth(printable(cluster))
	}
	// Keycaps use two cells even though their ASCII base is narrow.
	if width == 1 && strings.HasSuffix(cluster, "\u20e3") && strings.ContainsRune("0123456789#*", rune(cluster[0])) {
		return 2
	}
	return width
}

func cutCells(s string, width int) string {
	clusters := uniseg.NewGraphemes(s)
	end := 0
	for clusters.Next() {
		cells := clusterWidth(clusters.Str(), clusters.Width())
		if cells > width {
			break
		}
		width -= cells
		_, end = clusters.Positions()
	}
	return s[:end]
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

func padRight(s string, width int) string {
	return s + strings.Repeat(" ", max(0, width-textWidth(s)))
}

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
				head, _, _, _ = uniseg.FirstGraphemeClusterInString(current, -1)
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

// collapsed puts text on one line with single spaces, as the engine
// normalizes a directive.
func collapsed(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// distinguishing is texts[i] as an excerpt that tells it apart from the
// other texts: when it shares its first words with one of them, it starts
// with "…" one word before the first word that differs; otherwise, or when
// its words never part from another's, it is the whole text. Callers cut
// it to the room they have.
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

// distinctWords is the set of words of text that other lacks; punctuation
// belongs to the word it touches.
func distinctWords(text, other string) map[string]bool {
	distinct, otherWords := map[string]bool{}, strings.Fields(other)
	for _, word := range strings.Fields(text) {
		if !slices.Contains(otherWords, word) {
			distinct[word] = true
		}
	}
	return distinct
}

// boldWords wraps text in width cells, then bolds each word the bold set
// names, the pieces of a word too long for one line included.
func boldWords(text string, width int, bold map[string]bool) []line {
	words := strings.Fields(text)
	next, rest := 0, ""
	lines := []line{}
	for _, wrapped := range wrap(text, width) {
		ln := line{}
		for i, piece := range strings.Split(wrapped, " ") {
			if i > 0 {
				ln = append(ln, span{text: " "})
			}
			if rest == "" && next < len(words) {
				rest, next = words[next], next+1
			}
			attr := ""
			if bold[words[next-1]] {
				attr = ansiBold
			}
			ln = append(ln, span{text: piece, attr: attr})
			rest = strings.TrimPrefix(rest, piece)
		}
		lines = append(lines, ln)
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
			s.text = cutCells(s.text, budget) + "…"
			clipped = append(clipped, s)
		}
		break
	}
	return clipped
}

func pad(ln line, width int) line {
	clipped := clip(ln, width)
	return append(slices.Clone(clipped), span{text: strings.Repeat(" ", width-lineWidth(clipped))})
}

// render writes the escapes, the colours only when color is on, once for
// each run of spans with one attribute; a line that sets an attribute ends
// with a reset.
func render(ln line, color bool) string {
	var b strings.Builder
	open, styled := "", false
	for _, s := range ln {
		attr := s.attr
		if !color {
			attr = withoutColor.Replace(attr)
		}
		if attr != open {
			if open != "" {
				b.WriteString(ansiReset)
			}
			b.WriteString(attr)
			open, styled = attr, styled || attr != ""
		}
		b.WriteString(printable(s.text))
	}
	if styled && !strings.HasSuffix(b.String(), ansiReset) {
		b.WriteString(ansiReset)
	}
	return b.String()
}
