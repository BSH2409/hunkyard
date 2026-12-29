package toolstui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/webhook"
)

const (
	nameWidth   = 28
	claudeWidth = 16
	// Below this only the column being switched stays, so the tools keep their names.
	bothHostsWidth = 60
)

func (m Model) frame(width, height int) termui.Frame {
	if width <= 0 || height <= 0 {
		return termui.Frame{Lines: make([]termui.Line, max(0, height))}
	}
	if m.isSettingWebhook {
		return m.webhookFrame(width, height)
	}
	area := m.areaLines(max(1, width-2))
	screen := []termui.Line{m.hostLine(width, " Hunkyard tools", m.heading(tools.Claude), m.heading(tools.Codex))}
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

func (m Model) webhookFrame(width, height int) termui.Frame {
	room := max(1, width-2)
	content := []termui.Line{{{Text: "Notify", Attr: termui.AttrBold}}, nil, termui.Plain("In Google Chat:")}
	for i, step := range webhook.GoogleChatSteps {
		number := fmt.Sprintf("%d. ", i+1)
		for _, text := range termui.Wrap(step, max(1, room-len(number))) {
			content = append(content, termui.Plain(number+text))
			number = strings.Repeat(" ", len(number))
		}
	}
	content = append(content, nil)
	content = append(content, termui.EditorLines("Webhook URL", m.webhook, room)...)
	if m.failure != "" {
		content = append(content, nil)
		content = append(content, m.areaLines(room)...)
	}
	// The end, where the user types, stays on a short screen.
	content = content[max(0, len(content)-(height-1)):]
	screen := make([]termui.Line, height-1, height)
	for i, line := range content {
		screen[i] = slices.Concat(termui.Plain(" "), line)
	}
	message := ""
	if m.busy != "" {
		message = "Sending a test message…"
	}
	hints := []termui.KeyHint{{Key: "enter", Label: "send a test and save"}, {Key: "esc", Label: "cancel"}}
	return termui.NewFrame(append(screen, termui.Footer(message, hints, nil, width)), width)
}

func (m Model) hostLine(width int, name string, claude, codex termui.Line) termui.Line {
	line := termui.Plain(termui.PadRight(name, nameWidth))
	switch {
	case width >= bothHostsWidth:
		return slices.Concat(line, termui.Pad(claude, claudeWidth), codex)
	case m.host == tools.Codex:
		return slices.Concat(line, codex)
	}
	return slices.Concat(line, claude)
}

func (m Model) heading(host tools.Host) termui.Line {
	if host == m.host {
		return termui.Line{{Text: host.Name(), Attr: termui.AttrBold}}
	}
	return termui.Dim(host.Name())
}

// hostAt is the host whose column is at x.
func hostAt(x, width int) (host tools.Host, ok bool) {
	switch {
	case width < bothHostsWidth || x < nameWidth:
		return "", false
	case x < nameWidth+claudeWidth:
		return tools.Claude, true
	}
	return tools.Codex, true
}

func (m Model) row(index int, selected bool, width int) termui.Line {
	row := m.rows[index]
	line := termui.Pad(m.hostLine(width, "  "+row.Name, m.cell(row, tools.Claude), m.cell(row, tools.Codex)), width)
	if selected {
		line = termui.Styled(line, termui.AttrReverse)
	}
	return termui.Clickable(line, termui.Click{Kind: termui.ClickRow, Index: index})
}

func (m Model) cell(row Row, host tools.Host) termui.Line {
	state, _ := row.on(host)
	switch {
	case m.busy == row.ID && m.host == host:
		return termui.Dim("…")
	case state.State == On:
		return termui.Line{{Text: string(On), Attr: termui.AttrBold + termui.AttrCyan}}
	case state.State == NeedsApproval:
		return termui.Line{{Text: string(NeedsApproval), Attr: termui.AttrYellow}}
	case state.State == BuiltIn:
		return termui.Dim(state.Detail)
	}
	return termui.Dim(string(state.State))
}

func (m Model) footer(width int) termui.Line {
	message := m.message
	if m.busy != "" {
		message = m.host.Name() + " is updating its plugins…"
	}
	var hints []termui.KeyHint
	if len(m.rows) > 0 {
		if _, hasSwitch := m.rows[m.cursor].on(m.host); hasSwitch {
			hints = append(hints, termui.KeyHint{Key: "enter", Label: "switch"})
		}
		if m.canChangeWebhook() && !m.rows[m.cursor].NeedsWebhook {
			hints = append(hints, termui.KeyHint{Key: "w", Label: "change webhook"})
		}
		hints = append(hints, termui.KeyHint{Key: "tab", Label: "other agent"})
	}
	return termui.Footer(message, hints, []termui.KeyHint{{Key: "q", Label: "quit"}}, width)
}
