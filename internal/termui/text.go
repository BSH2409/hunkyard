package termui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// The colours are the terminal's own 16, so they follow the user's theme.
const (
	AttrBold    = "\033[1m"
	AttrDim     = "\033[2m"
	AttrReverse = "\033[7m"
	AttrRed     = "\033[31m"
	AttrYellow  = "\033[33m"
	AttrCyan    = "\033[36m"
	AttrReset   = "\033[0m"
)

var withoutColor = strings.NewReplacer(AttrRed, "", AttrYellow, "", AttrCyan, "")

type Span struct {
	Text, Attr string
	Click      Click
}

type Line []Span

func Plain(text string) Line { return Line{{Text: text}} }

func Dim(text string) Line { return Line{{Text: text, Attr: AttrDim}} }

func Styled(ln Line, attr string) Line {
	result := make(Line, len(ln))
	for i, s := range ln {
		s.Attr += attr
		result[i] = s
	}
	return result
}

func Clickable(ln Line, c Click) Line {
	result := make(Line, len(ln))
	for i, s := range ln {
		s.Click = c
		result[i] = s
	}
	return result
}

func PlainLines(texts []string) []Line {
	lines := make([]Line, 0, len(texts))
	for _, text := range texts {
		lines = append(lines, Plain(text))
	}
	return lines
}

func TextWidth(s string) int {
	width := 0
	clusters := uniseg.NewGraphemes(s)
	for clusters.Next() {
		width += clusterWidth(clusters.Str(), clusters.Width())
	}
	return width
}

func clusterWidth(cluster string, width int) int {
	if width == 0 {
		return uniseg.StringWidth(Printable(cluster))
	}
	// Keycaps use two cells even though their ASCII base is narrow.
	if width == 1 && strings.HasSuffix(cluster, "\u20e3") && strings.ContainsRune("0123456789#*", rune(cluster[0])) {
		return 2
	}
	return width
}

func CutCells(s string, width int) string {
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

func Truncate(s string, width int) string {
	switch {
	case TextWidth(s) <= width:
		return s
	case width <= 0:
		return ""
	}
	return CutCells(s, width-1) + "…"
}

func PadRight(s string, width int) string {
	return s + strings.Repeat(" ", max(0, width-TextWidth(s)))
}

func Wrap(s string, width int) []string {
	var lines []string
	current := ""
	for _, word := range strings.Fields(s) {
		if current != "" && TextWidth(current)+1+TextWidth(word) <= width {
			current += " " + word
			continue
		}
		if current != "" {
			lines = append(lines, current)
		}
		current = word
		for TextWidth(current) > width {
			head := CutCells(current, width)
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

func Collapsed(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// Printable replaces control characters, so text that others wrote cannot
// move the cursor or send escapes to the terminal.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func lineAt(lines []Line, i int) Line {
	if i < len(lines) {
		return lines[i]
	}
	return nil
}

func margined(ln Line) Line {
	return append(Line{{Text: " "}}, ln...)
}

func LineWidth(ln Line) int {
	width := 0
	for _, s := range ln {
		width += TextWidth(s.Text)
	}
	return width
}

func Clip(ln Line, width int) Line {
	if LineWidth(ln) <= width {
		return ln
	}
	clipped, budget := Line{}, width-1
	for _, s := range ln {
		if w := TextWidth(s.Text); w <= budget {
			clipped, budget = append(clipped, s), budget-w
			continue
		}
		if width > 0 {
			s.Text = CutCells(s.Text, budget) + "…"
			clipped = append(clipped, s)
		}
		break
	}
	return clipped
}

func Pad(ln Line, width int) Line {
	clipped := Clip(ln, width)
	return append(slices.Clone(clipped), Span{Text: strings.Repeat(" ", width-LineWidth(clipped))})
}

// Render expects the line to start in the first column.
func Render(ln Line, color bool) string {
	var b strings.Builder
	open, styled, column := "", false, 0
	for _, s := range ln {
		attr := s.Attr
		if !color {
			attr = withoutColor.Replace(attr)
		}
		if attr != open {
			if open != "" {
				b.WriteString(AttrReset)
			}
			b.WriteString(attr)
			open, styled = attr, styled || attr != ""
		}
		column = writeCells(&b, s.Text, column)
	}
	if styled && !strings.HasSuffix(b.String(), AttrReset) {
		b.WriteString(AttrReset)
	}
	return b.String()
}

// writeCells returns the column after text. Terminals disagree on how far some
// emoji move the cursor (macOS Terminal: one cell for "🗄️"), so the cursor is
// placed after each emoji. The spaces under it carry the style to a cell
// the terminal would skip.
func writeCells(b *strings.Builder, text string, column int) int {
	clusters := uniseg.NewGraphemes(text)
	for clusters.Next() {
		cluster := clusters.Str()
		width := clusterWidth(cluster, clusters.Width())
		first, size := utf8.DecodeRuneInString(cluster)
		if isEmoji := first >= 0x1F000 || size < len(cluster); isEmoji && width > 1 && !unicode.IsControl(first) {
			fmt.Fprintf(b, "%s\033[%dG%s\033[%dG", strings.Repeat(" ", width), column+1, cluster, column+width+1)
		} else {
			b.WriteString(Printable(cluster))
		}
		column += width
	}
	return column
}

func Plural(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(count) + " " + noun + "s"
}

// Heading ends with an empty line.
func Heading(text string, width int) []Line {
	lines := []Line{}
	for _, part := range Wrap(text, width) {
		lines = append(lines, Line{{Text: part, Attr: AttrBold}})
	}
	return append(lines, nil)
}

func Paragraph(text string, width int) []Line { return PlainLines(Wrap(text, width)) }
