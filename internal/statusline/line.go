package statusline

import (
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

// Terminal is where the line goes.
type Terminal struct {
	// Width is zero when it is not known.
	Width        int
	HasTrueColor bool
}

// TerminalOf reads what Claude Code says about the terminal. It keeps two columns
// free on each side and cuts what is longer.
func TerminalOf(lookupEnv func(string) (string, bool)) Terminal {
	columns, _ := lookupEnv("COLUMNS")
	width, _ := strconv.Atoi(columns)
	depth, _ := lookupEnv("COLORTERM")
	return Terminal{Width: max(0, width-4), HasTrueColor: depth == "truecolor" || depth == "24bit"}
}

const (
	hunkyardItem = "hunkyard"
	arrowHead    = "\ue0b0"
	// arrowOutline stands between blocks of one colour.
	arrowOutline = "\ue0b1"
	// narrowestGap is the least space before the right edge. The plugin takes what
	// is above it for the text it adds (integrations/claude-code-tools/hooks/line.ts).
	narrowestGap = 2
)

var separators = map[string]string{"bar": " │ ", "dot": " · ", "slash": " / ", "arrow": " › ", "space": "  "}

// block is an item with the colours it is drawn in.
type block struct {
	line  termui.Line
	color string
}

// row is one line of blocks, those after split at the right edge.
type row struct {
	blocks []block
	split  int
}

type painter struct {
	figures
	terminal Terminal
	palette  palette
	own      map[string]string
}

// Draw has no line for a row whose items have nothing to say.
func Draw(settings tools.Switches, session Session, around Surroundings, terminal Terminal) []termui.Line {
	p := painter{figures: figures{session, around, settings}, terminal: terminal, palette: palettes[settings.Option(tools.StatuslineTheme)], own: map[string]string{}}
	for _, own := range settings.List(tools.StatuslineColors) {
		name, color, _ := strings.Cut(own, "=")
		p.own[name] = color
	}
	rows := []row{{split: -1}}
	for _, name := range settings.List(tools.StatuslineItems) {
		last := &rows[len(rows)-1]
		switch name {
		case tools.SecondLine, tools.ThirdLine:
			rows = append(rows, row{split: -1})
		case tools.RightEdge:
			last.split = len(last.blocks)
		default:
			if block := p.block(name); len(block.line) > 0 {
				last.blocks = append(last.blocks, block)
			}
		}
	}
	var lines []termui.Line
	for _, row := range rows {
		if len(row.blocks) > 0 {
			lines = append(lines, p.fitted(row))
		}
	}
	return lines
}

func (p painter) block(name string) block {
	color, hasOwn := p.own[name]
	if name == hunkyardItem {
		if !hasOwn {
			color = p.palette[aboutHunkyard]
		}
		return block{p.Hunkyard, color}
	}
	shown := items[name]
	now := shown.draw(p.figures)
	// Others chose the names of branches, folders and sessions.
	text := strings.TrimSpace(termui.Printable(now.text))
	if text == "" {
		return block{}
	}
	switch {
	case now.tone != 0:
		color = p.palette[now.tone]
	case !hasOwn:
		color = p.palette[shown.about]
	}
	switch p.settings.Option(tools.StatuslineIcons) {
	case "emoji":
		text = shown.emoji + " " + text
	case "nerd-font":
		text = shown.glyph + " " + text
	}
	return block{termui.Plain(text), color}
}

// fitted leaves out the last items until the row fits, but never the only one.
func (p painter) fitted(row row) termui.Line {
	for {
		left, right := row.blocks, []block(nil)
		if row.split >= 0 && row.split < len(row.blocks) {
			left, right = row.blocks[:row.split], row.blocks[row.split:]
		}
		line, end := p.joined(left), p.joined(right)
		width := termui.LineWidth(line) + termui.LineWidth(end)
		gap := 0
		if len(end) > 0 {
			gap = max(narrowestGap, p.terminal.Width-width)
		}
		if p.terminal.Width <= 0 || width+gap <= p.terminal.Width || len(row.blocks) == 1 {
			if gap > 0 {
				line = append(line, termui.Span{Text: strings.Repeat(" ", gap)})
			}
			return append(line, end...)
		}
		row.blocks = row.blocks[:len(row.blocks)-1]
	}
}

func (p painter) joined(blocks []block) termui.Line {
	var line termui.Line
	codes := colors{p.terminal.HasTrueColor}
	style := p.settings.Option(tools.StatuslineStyle)
	for i, block := range blocks {
		if style == "plain" {
			if i > 0 {
				line = append(line, termui.Dim(separators[p.settings.Option(tools.StatuslineSeparator)])...)
			}
			line = append(line, colored(block.line, codes.code(block.color, foreground))...)
			continue
		}
		fill, text := fillOf(block), p.palette[ink]
		if block.color == "" {
			text = plainInk
		}
		look := codes.code(text, foreground) + codes.code(fill, background)
		line = append(line, termui.Span{Text: " ", Attr: look})
		line = append(line, colored(block.line, look)...)
		line = append(line, termui.Span{Text: " ", Attr: look})
		switch {
		case style == "pills" && i < len(blocks)-1:
			line = append(line, termui.Span{Text: " "})
		case style == "powerline" && i == len(blocks)-1:
			line = append(line, termui.Span{Text: arrowHead, Attr: codes.code(fill, foreground)})
		case style == "powerline" && fillOf(blocks[i+1]) == fill:
			line = append(line, termui.Span{Text: arrowOutline, Attr: look})
		case style == "powerline":
			line = append(line, termui.Span{Text: arrowHead, Attr: codes.code(fill, foreground) + codes.code(fillOf(blocks[i+1]), background)})
		}
	}
	return line
}

func fillOf(block block) string {
	if block.color == "" {
		return plainBlock
	}
	return block.color
}

// colored keeps the colours a span has of its own.
func colored(line termui.Line, attr string) termui.Line {
	line = slices.Clone(line)
	for i := range line {
		line[i].Attr = attr + line[i].Attr
	}
	return line
}

// Printed is the line as Claude Code takes it, which drops all escapes but colours.
func Printed(line termui.Line) string {
	var text strings.Builder
	for _, span := range line {
		text.WriteString(span.Attr + span.Text)
		if span.Attr != "" {
			text.WriteString("\x1b[22;39m")
		}
		if strings.Contains(span.Attr, "\x1b[4") || strings.Contains(span.Attr, "\x1b[10") {
			text.WriteString("\x1b[49m")
		}
	}
	return text.String()
}
