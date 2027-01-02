package toolstui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/statusline"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/webhook"
)

const (
	nameWidth = 23
	hostWidth = 13
	// listWidth is what termui.NewLayout gives the narrowest list beside an area.
	listWidth = nameWidth + 2*hostWidth
	// Below this only the column being switched stays, so the tools keep their names.
	bothHostsWidth = 60
	// Longer lines are hard to read on a wide screen.
	textWidth = 90
)

func (m Model) frame(width, height int) termui.Frame {
	if width <= 0 || height <= 0 {
		return termui.Frame{Lines: make([]termui.Line, max(0, height))}
	}
	layout := termui.NewLayout(width).WithMaxListWidth(listWidth)
	preview, previewLabel := m.previewLines(width), "preview"
	// The tools and their options need the room on a short screen.
	const roomForBoth = 16
	if height-len(preview) < roomForBoth {
		preview = nil
	}
	if len(preview) == 0 {
		previewLabel = ""
	}
	bodyRows := max(0, height-2-len(preview))
	area := m.areaLines(layout, bodyRows)
	if m.showHelp && !layout.Side {
		layout.ListRows = bodyRows
	} else {
		need := 0
		if m.focus != onTools {
			need = len(area)
		}
		layout = layout.Allocate(bodyRows, max(1, len(m.rows)), len(area), need, 1)
	}
	screen := []termui.Line{m.header(width)}
	if layout.Rules {
		screen = append(screen, layout.RuleLine(width, "┬", ""))
	}
	screen = append(screen, layout.Body(width, m.listLines(layout), func(_, rows int) []termui.Line { return m.areaLines(layout, rows) })...)
	if layout.Rules {
		screen = append(screen, layout.RuleLine(width, "┴", previewLabel))
	}
	screen = append(screen, preview...)
	if height > 1 {
		screen = append(screen, m.footer(width))
	}
	return termui.NewFrame(screen, width)
}

func (m Model) header(width int) termui.Line {
	heading := func(host tools.Host) termui.Line {
		if host == m.host {
			return termui.Line{{Text: host.Name(), Attr: termui.AttrBold}}
		}
		return termui.Dim(host.Name())
	}
	return m.columns(width, termui.Plain(" Hunkyard tools"), heading(tools.Claude), heading(tools.Codex))
}

func (m Model) columns(width int, name, claude, codex termui.Line) termui.Line {
	name = termui.Pad(name, nameWidth)
	switch {
	case width >= bothHostsWidth:
		return slices.Concat(name, termui.Pad(claude, hostWidth), termui.Pad(codex, hostWidth))
	case m.host == tools.Codex:
		return slices.Concat(name, termui.Pad(codex, hostWidth))
	}
	return slices.Concat(name, termui.Pad(claude, hostWidth))
}

// hostAt is the host whose column is at x.
func (m Model) hostAt(x, width int) (host tools.Host, ok bool) {
	column := (x - nameWidth) / hostWidth
	switch {
	case x < nameWidth:
		return "", false
	case width < bothHostsWidth:
		return m.host, column == 0
	case column == 0:
		return tools.Claude, true
	}
	return tools.Codex, column == 1
}

func (m Model) listLines(layout termui.Layout) []termui.Line {
	if m.showHelp {
		return helpLines(layout.ListWidth)
	}
	if len(m.rows) == 0 {
		return nil
	}
	entries := make([]termui.ListEntry, len(m.rows))
	for i := range m.rows {
		entries[i].Index = i
	}
	return termui.ListWindow(entries, m.cursor, layout.ListWidth, layout.ListRows, m.isTyping(), func(entry termui.ListEntry, selected bool) termui.Line {
		return m.row(layout, m.rows[entry.Index], entry.Index, selected)
	})
}

// row marks the name and the cell that enter switches, so that it is plain which
// agent is about to change.
func (m Model) row(layout termui.Layout, row Row, index int, selected bool) termui.Line {
	name, cell := termui.Plain("  "+row.Name), map[tools.Host]termui.Line{}
	for _, host := range []tools.Host{tools.Claude, tools.Codex} {
		cell[host] = m.cell(row, host)
	}
	if selected {
		name = termui.Pad(termui.Plain("❯ "+row.Name), nameWidth-1)
		if m.focus == onTools {
			name = termui.Styled(name, termui.AttrReverse)
			cell[m.host] = termui.Styled(termui.Pad(cell[m.host], hostWidth-1), termui.AttrReverse)
		}
	}
	width := layout.ListWidth
	if layout.Side {
		width = bothHostsWidth
	}
	line := termui.Pad(m.columns(width, name, cell[tools.Claude], cell[tools.Codex]), layout.ListWidth)
	if m.isTyping() {
		return line
	}
	return termui.Clickable(line, termui.Click{Kind: termui.ClickRow, Index: index})
}

func (m Model) cell(row Row, host tools.Host) termui.Line {
	state, _ := row.forHost(host)
	switch {
	case m.running != nil && m.running.switches && m.running.id == row.ID && m.running.host == host:
		return termui.Dim("…")
	case state.NeedsSetup || state.State == NeedsApproval:
		return termui.Line{{Text: "needs setup", Attr: termui.AttrYellow}}
	case state.State == On:
		return termui.Line{{Text: string(On), Attr: termui.AttrBold + termui.AttrCyan}}
	case state.State == NotAvailable:
		return termui.Dim("–")
	}
	return termui.Dim(string(state.State))
}

func (m Model) areaLines(layout termui.Layout, rows int) []termui.Line {
	if len(m.rows) == 0 || m.showHelp && !layout.Side {
		return colored(m.failure, termui.AttrRed, layout.AreaWidth)
	}
	width := min(textWidth, layout.AreaWidth)
	row := m.selected()
	var head []termui.Line
	if layout.Side {
		// Under the list, the selected row is the heading.
		head = termui.Heading(row.Name, width)
	}
	if m.focus == onEditor {
		return m.editorLines(head, width, rows)
	}
	if m.focus == onPicker {
		return m.pickerLines(head, width, rows)
	}
	about := slices.Concat(head, termui.Paragraph(row.Summary, width), m.hostLines(row, width))
	options := m.optionLines(width, rows)
	if m.focus == onTools {
		if len(options) > 0 {
			about = append(about, nil)
		}
		return append(about, options...)
	}
	help := termui.Paragraph(m.selectedOption().Help, width)
	if m.failure != "" {
		help = colored(m.failure, termui.AttrRed, width)
	}
	if len(help)+1 < rows {
		help = append([]termui.Line{nil}, help...)
	}
	if len(about)+1+len(options)+len(help) <= rows {
		return slices.Concat(about, []termui.Line{nil}, options, help)
	}
	return append(m.optionLines(width, max(1, rows-len(help))), help...)
}

// previewLines is the status line as what is set, or about to be, makes it.
func (m Model) previewLines(width int) []termui.Line {
	row := m.selected()
	if row.ID != tools.Statusline || len(row.Options) == 0 || m.showHelp {
		return nil
	}
	settings, option, p := row.settings(), m.selectedOption(), m.picker
	switch {
	case m.focus == onEditor:
		settings.Options[option.Key] = m.input
	case m.focus != onPicker || p.colors == itemsToColor:
	case option.Key == tools.StatuslinePreset:
		settings = settings.WithStatuslinePreset(p.chosen())
	case p.colors == colorsOfItem:
		settings.Options[option.Key] = settings.WithItemColor(p.item, p.chosen())
	case p.colors == allColors:
		// Hunkyard's text stands in for the light that crosses it.
		settings.Options[tools.StatuslineColors] = settings.WithItemColor("hunkyard", p.chosen())
	case p.takesOne:
		settings.Options[option.Key] = p.chosen()
	default:
		settings.Options[option.Key] = strings.Join(p.values(), ", ")
	}
	terminal := m.terminal
	terminal.Width = width - 2
	lines := statusline.Preview(settings, terminal)
	for i, line := range lines {
		lines[i] = append(termui.Plain(" "), line...)
	}
	return lines
}

// hostLines has what to know about the selected agent, and why a change failed.
func (m Model) hostLines(row Row, width int) []termui.Line {
	state, _ := row.forHost(m.host)
	var lines []termui.Line
	switch {
	case m.failure != "" && m.focus == onTools:
		lines = colored(m.failure, termui.AttrRed, width)
	case state.State == BuiltIn:
		lines = termui.Paragraph("In "+m.host.Name()+": "+state.Detail, width)
	case state.NeedsSetup:
		// The option says that it is not set.
	case state.Detail != "":
		lines = colored(state.Detail, termui.AttrYellow, width)
	case state.State == NotAvailable:
		lines = termui.Paragraph("Not available in "+m.host.Name()+".", width)
	}
	if len(lines) == 0 {
		return nil
	}
	return append([]termui.Line{nil}, lines...)
}

func colored(text, attr string, width int) []termui.Line {
	lines := termui.Paragraph(text, width)
	for i, line := range lines {
		lines[i] = termui.Styled(line, attr)
	}
	return lines
}

func (m Model) optionLines(width, rows int) []termui.Line {
	options, labelWidth := m.options(), 0
	var entries []termui.ListEntry
	cursor, section := 0, ""
	for i, option := range options {
		labelWidth = max(labelWidth, termui.TextWidth(option.Label))
		if option.Section != section {
			section = option.Section
			entries = append(entries, termui.ListEntry{Ln: termui.Line{{Text: section, Attr: termui.AttrBold}}, Index: -1})
		}
		if m.focus == onOptions && i == m.option {
			cursor = len(entries)
		}
		entries = append(entries, termui.ListEntry{Index: i})
	}
	return termui.ListWindow(entries, cursor, width, rows, true, func(entry termui.ListEntry, isAtCursor bool) termui.Line {
		return m.optionLine(options[entry.Index], entry.Index, m.focus == onOptions && isAtCursor, labelWidth, width)
	})
}

func (m Model) optionLine(option OptionValue, index int, isSelected bool, labelWidth, width int) termui.Line {
	text, attr := option.Shown(), termui.AttrDim
	switch {
	case m.running != nil && (m.running.option == option.Key || m.running.choicesFor == option.Key):
		text = "…"
	case option.IsRequired && !option.IsSet:
		attr = termui.AttrYellow
	case option.IsSet:
		attr = termui.AttrBold
	}
	marker := "  "
	if isSelected {
		marker = "▸ "
	}
	value := termui.Line{{Text: text, Attr: attr}}
	switch {
	case option.Kind == tools.ChoiceOption && text != "…":
		value = choiceLine(option, width-labelWidth-4)
	case option.IsColor:
		value = append(m.painted(option.Value), value...)
	}
	line := append(termui.Line{{Text: marker + termui.PadRight(option.Label, labelWidth) + "  "}}, value...)
	if isSelected {
		line = termui.Styled(line, termui.AttrReverse)
	}
	return termui.Clickable(termui.Clip(line, width), termui.Click{Kind: termui.ClickChoice, Index: index})
}

// choiceLine shows every value, or only the chosen one when they do not fit.
func choiceLine(option OptionValue, width int) termui.Line {
	var line termui.Line
	for i, choice := range option.Choices {
		gap := "  "
		if i == 0 {
			gap = ""
		}
		if choice == option.Value {
			line = append(line, termui.Line{{Text: gap}, {Text: "● " + choice, Attr: termui.AttrBold}}...)
		} else {
			line = append(line, termui.Dim(gap+"○ "+choice)...)
		}
	}
	if termui.LineWidth(line) > width {
		return termui.Line{{Text: "● " + option.Value, Attr: termui.AttrBold}}
	}
	return line
}

func (m Model) editorLines(head []termui.Line, width, rows int) []termui.Line {
	option := m.selectedOption()
	lines := slices.Concat(head, termui.Paragraph(option.Help, width))
	if option.Key == tools.NotifyWebhook {
		lines = append(lines, nil, termui.Plain("In Google Chat:"))
		for i, step := range webhook.GoogleChatSteps {
			number := fmt.Sprintf("%d. ", i+1)
			for _, text := range termui.Wrap(step, max(1, width-len(number))) {
				lines = append(lines, termui.Plain(number+text))
				number = strings.Repeat(" ", len(number))
			}
		}
	}
	lines = append(lines, nil)
	lines = append(lines, termui.EditorLines(option.Label, m.input, width)...)
	lines = append(lines, colored(m.failure, termui.AttrRed, width)...)
	// The end, where the user types, stays on a short screen.
	return lines[max(0, len(lines)-rows):]
}

func helpLines(width int) []termui.Line {
	return slices.Concat(
		termui.HelpSection("Tools", []termui.KeyHint{{Key: "↑↓ j k", Label: "move"}, {Key: "←→ h l tab", Label: "the agent to change"}, {Key: "enter", Label: "turn on or off"}, {Key: "e", Label: "options"}}, width),
		termui.HelpSection("Options", []termui.KeyHint{{Key: "enter", Label: "change"}, {Key: "+ -", Label: "change a number"}, {Key: "space", Label: "pick in a list"}, {Key: "←→", Label: "move what you picked"}, {Key: "u", Label: "back to the default"}, {Key: "esc", Label: "back to the tools"}}, width),
		termui.HelpSection("Leave", []termui.KeyHint{{Key: "q", Label: "quit"}, {Key: "ctrl+c", Label: "quit"}}, width))
}

func (m Model) progress() string {
	switch {
	case m.running == nil:
		return ""
	case m.running.option == tools.NotifyWebhook && m.running.text != "":
		return "Sending a test message…"
	case m.running.choicesFor == tools.ReviewRepositories:
		return "Reading your repositories from GitHub…"
	case m.running.choicesFor == tools.ReviewModel || m.running.choicesFor == tools.ReviewHelperModel:
		return "Reading the models of the agent…"
	case m.running.choicesFor != "":
		return "Reading your accounts from gh…"
	case m.running.switches && m.selected().RunsAlone:
		return "Checking your logins and the cron job…"
	case m.running.switches:
		return m.running.host.Name() + " is updating its plugins…"
	}
	return "Saving…"
}

// changeLabel says what enter does with the option.
func (v OptionValue) changeLabel() string {
	switch v.Kind {
	case tools.SwitchOption:
		return map[string]string{"on": "turn off", "off": "turn on"}[v.Value]
	case tools.ChoiceOption:
		return "use " + v.nextChoice()
	case tools.NumberOption:
		return "type a number"
	}
	return "change"
}

func (v OptionValue) hints() []termui.KeyHint {
	hints := []termui.KeyHint{{Key: "enter", Label: v.changeLabel()}}
	if v.Step > 0 {
		hints = append(hints, termui.KeyHint{Key: "+", Label: "more"}, termui.KeyHint{Key: "-", Label: "less"})
	}
	if v.IsSet {
		hints = append(hints, termui.KeyHint{Key: "u", Label: "default"})
	}
	return hints
}

func (m Model) footer(width int) termui.Line {
	var hints, trailing []termui.KeyHint
	add := func(key, label string) { hints = append(hints, termui.KeyHint{Key: key, Label: label}) }
	message := m.message
	row, option := m.selected(), m.selectedOption()
	state, hasSwitch := row.forHost(m.host)
	switch {
	case m.running != nil:
		message = m.progress()
	case m.showHelp:
		add("any key", "closes help")
	case m.focus == onEditor:
		save := "save"
		if option.Key == tools.NotifyWebhook {
			save = "send a test and save"
		}
		add("enter", save)
		add("esc", "cancel")
	case m.focus == onPicker:
		hints, trailing = m.picker.hints(), []termui.KeyHint{{Key: "↑↓", Label: "move"}}
	case m.focus == onOptions:
		hints = option.hints()
		add("esc", "back")
	default:
		if hasSwitch && state.State != NotAvailable {
			verb := "turn off"
			if state.State == Off {
				verb = "turn on"
			}
			if !row.RunsAlone {
				verb += " in " + m.host.Name()
			}
			add("enter", verb)
		}
		switch {
		case row.hasOnlyOptions():
			add("enter", "customise")
		case row.missingOption() >= 0:
			add("e", "set up")
		case len(row.Options) > 0:
			add("e", "options")
		}
		trailing = []termui.KeyHint{{Key: "←→", Label: "agent"}, {Key: "?", Label: "help"}, {Key: "q", Label: "quit"}}
	}
	return termui.Footer(message, hints, trailing, width)
}
