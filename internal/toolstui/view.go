package toolstui

import (
	"slices"

	"github.com/BSH2409/hunkyard/internal/termui"
)

const (
	nameWidth   = 26
	claudeWidth = 16
	// Below this the Codex column goes, so the switches keep their names.
	bothHostsWidth = 60
)

func (m Model) frame(width, height int) termui.Frame {
	if width <= 0 || height <= 0 {
		return termui.Frame{Lines: make([]termui.Line, max(0, height))}
	}
	area := m.areaLines(max(1, width-2))
	screen := []termui.Line{hostLine(width, " Hunkyard tools", termui.Plain("Claude Code"), "Codex")}
	if height > 6 {
		screen = append(screen, nil)
	}
	const footerRows = 1
	listRows := min(len(m.rows), max(1, height-len(screen)-footerRows-min(len(area)+1, height/2)))
	entries := make([]termui.ListEntry, len(m.rows))
	for i := range m.rows {
		entries[i].Index = i
	}
	screen = append(screen, termui.ListWindow(entries, m.cursor, width, listRows, true, func(entry termui.ListEntry, selected bool) termui.Line {
		return m.row(entry.Index, selected, width)
	})...)
	if len(area) > 0 && len(screen)+footerRows+len(area) < height {
		screen = append(screen, nil)
	}
	for _, line := range area {
		screen = append(screen, slices.Concat(termui.Plain(" "), line))
	}
	screen = screen[:min(len(screen), height-footerRows)]
	for len(screen) < height-footerRows {
		screen = append(screen, nil)
	}
	return termui.NewFrame(append(screen, m.footer(width)), width)
}

func hostLine(width int, name string, claude termui.Line, codex string) termui.Line {
	line := slices.Concat(termui.Plain(termui.PadRight(name, nameWidth)), termui.Pad(claude, claudeWidth))
	if width >= bothHostsWidth {
		line = slices.Concat(line, termui.Dim(codex))
	}
	return line
}

func (m Model) row(index int, selected bool, width int) termui.Line {
	row := m.rows[index]
	claude := termui.Dim(string(row.Claude.State))
	if row.Claude.State == On {
		claude = termui.Line{{Text: string(On), Attr: termui.AttrBold + termui.AttrCyan}}
	}
	if m.busy == row.ID {
		claude = termui.Dim("…")
	}
	codex := row.Codex.Detail
	if codex == "" {
		codex = string(row.Codex.State)
	}
	line := termui.Pad(hostLine(width, "  "+row.Name, claude, codex), width)
	if selected {
		line = termui.Styled(line, termui.AttrReverse)
	}
	return termui.Clickable(line, termui.Click{Kind: termui.ClickRow, Index: index})
}

func (m Model) footer(width int) termui.Line {
	message := m.message
	if m.busy != "" {
		message = "Claude Code is updating its plugins…"
	}
	var hints []termui.KeyHint
	if len(m.rows) > 0 && m.rows[m.cursor].IsOptional {
		hints = []termui.KeyHint{{Key: "enter", Label: "switch"}}
	}
	return termui.Footer(message, hints, []termui.KeyHint{{Key: "q", Label: "quit"}}, width)
}
