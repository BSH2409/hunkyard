package termui

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/rivo/uniseg"
)

// A span's attribute is one or more of these sequences joined. The colours
// are the terminal's own 16, so they follow the user's theme.
const (
	AttrBold    = "\033[1m"
	AttrDim     = "\033[2m"
	AttrReverse = "\033[7m"
	AttrRed     = "\033[31m"
	AttrGreen   = "\033[32m"
	AttrYellow  = "\033[33m"
	AttrBlue    = "\033[34m"
	AttrMagenta = "\033[35m"
	AttrCyan    = "\033[36m"
	AttrReset   = "\033[0m"
)

var withoutColor = strings.NewReplacer(AttrRed, "", AttrGreen, "", AttrBlue, "", AttrMagenta, "", AttrYellow, "", AttrCyan, "")

// Span is text drawn with one attribute, and what a click on it means; a
// line is one screen row.
type Span struct {
	Text, Attr string
	Click      Click
}

type Line []Span

func Plain(text string) Line { return Line{{Text: text}} }

func Dim(text string) Line { return Line{{Text: text, Attr: AttrDim}} }

// Styled adds attr to every span of ln, padding included.
func Styled(ln Line, attr string) Line {
	result := make(Line, len(ln))
	for i, s := range ln {
		s.Attr += attr
		result[i] = s
	}
	return result
}

// Clickable makes a click anywhere on ln mean c.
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
		return uniseg.StringWidth(printable(cluster))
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

// Truncate fits s in width cells, ending a shortened text with "…".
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

// Collapsed puts text on one line with single spaces, as the engine
// normalizes a directive.
func Collapsed(text string) string {
	return strings.Join(strings.Fields(text), " ")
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

// Clip fits ln in width cells, ending a shortened line with "…" in the
// attribute of the span it cuts.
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

// Render writes the escapes, the colours only when color is on, once for
// each run of spans with one attribute; a line that sets an attribute ends
// with a reset.
func Render(ln Line, color bool) string {
	var b strings.Builder
	open, styled := "", false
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
		b.WriteString(printable(s.Text))
	}
	if styled && !strings.HasSuffix(b.String(), AttrReset) {
		b.WriteString(AttrReset)
	}
	return b.String()
}

func Plural(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(count) + " " + noun + "s"
}
