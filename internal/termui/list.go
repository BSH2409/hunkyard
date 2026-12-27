package termui

const pageStep = 10

func MovedCursor(cursor, count int, name string) int {
	switch name {
	case "j", "down":
		cursor++
	case "k", "up":
		cursor--
	case "pgdn":
		cursor += pageStep
	case "pgup":
		cursor -= pageStep
	case "home":
		cursor = 0
	case "end":
		cursor = count - 1
	}
	return Clamped(cursor, count)
}

func Clamped(cursor, count int) int {
	return max(0, min(cursor, count-1))
}

type ListEntry struct {
	Ln    Line
	Index int
}

func ListWindow(entries []ListEntry, cursor, width, rows int, locked bool, row func(entry ListEntry, selected bool) Line) []Line {
	lines := []Line{}
	start := WindowStart(cursor, len(entries), rows)
	if start > 0 && entries[start-1].Index < 0 && cursor < start-1+rows {
		start--
	}
	for i := start; i < min(len(entries), start+rows); i++ {
		if entries[i].Index >= 0 {
			lines = append(lines, row(entries[i], i == cursor))
			continue
		}
		header := Pad(entries[i].Ln, width)
		if !locked {
			header = Clickable(header, Click{Kind: ClickHeader})
		}
		lines = append(lines, header)
	}
	return lines
}

func WindowStart(cursor, count, rows int) int {
	return max(0, min(cursor-rows/2, count-rows))
}
