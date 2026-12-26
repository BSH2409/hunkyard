package doctortui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/termui"
)

const title = "Hunkyard doctor"

const configFile = "~/.hunkyard.config.json"

// stateMarks is a check's sign, the colour it is drawn in and the word the
// Agents tab shows for it.
var stateMarks = map[State]struct{ sign, attr, word string }{
	Working:  {"✓", termui.AttrDim, "installed"},
	Broken:   {"✗", termui.AttrRed, "needs attention"},
	Reminder: {"•", termui.AttrYellow, "check this yourself"},
	NotAdded: {"·", termui.AttrDim, "not added"},
}

var sourceWords = map[config.SettingSource]string{config.FromDefault: "the default", config.FromGlobal: "your config", config.FromProject: "this project's config"}

// sourceText names where a setting's value comes from.
func sourceText(setting config.SettingValue) string {
	return cmp.Or(sourceWords[setting.Source], setting.Environment)
}

// shownValue is a setting's value in words.
func shownValue(setting config.SettingValue) string {
	return withUnit(setting, setting.Value)
}

func withUnit(setting config.SettingValue, value string) string {
	switch {
	case value == "":
		return cmp.Or(setting.WhenEmpty, "not set")
	case value == "0" && setting.WhenZero != "":
		return setting.WhenZero
	case setting.Unit != "":
		return value + " " + setting.Unit
	}
	return value
}

// View draws the model as exactly height lines of at most width cells.
func (m Model) View(width, height int) []string {
	return m.frame(width, height).Rendered(m.color)
}

func (m Model) frame(width, height int) termui.Frame {
	if height <= 0 {
		return termui.Frame{Lines: []termui.Line{}}
	}
	if width <= 0 {
		return termui.Frame{Lines: make([]termui.Line, height)}
	}
	layout := termui.NewLayout(width)
	entries, cursor := m.listEntries(layout.ListWidth)
	area, listLength := m.areaLines(layout.AreaWidth, height), max(1, len(entries))
	if m.showHelp && !layout.Side {
		layout.ListRows = max(0, height-2)
	} else {
		need := 0
		if m.form.kind != formNone {
			need = len(area)
		}
		layout = layout.Allocate(max(0, height-2), listLength, len(area), need, 1)
	}
	position := ""
	if rows := len(m.rows()); !m.showHelp && len(entries) > layout.ListRows {
		position = fmt.Sprintf("%d/%d", m.cursors[m.tab]+1, rows)
	}
	screen := []termui.Line{m.header(width)}
	if layout.Rules {
		screen = append(screen, layout.RuleLine(width, "┬", position))
	}
	screen = append(screen, layout.Body(width, m.listLines(entries, cursor, layout.ListWidth, layout.ListRows), m.areaLines)...)
	if layout.Rules {
		screen = append(screen, layout.RuleLine(width, "┴", ""))
	}
	if height > 1 {
		screen = append(screen, m.footer(width))
	}
	return termui.NewFrame(screen, width)
}

// header is the tabs and, right-aligned, what runs beside the screen. Short
// of room the title goes, then the count.
func (m Model) header(width int) termui.Line {
	tabs := make([]termui.Tab, tabCount)
	for i, name := range tabNames {
		tabs[i] = termui.Tab{Key: strconv.Itoa(i + 1), Name: name}
	}
	if problems := m.report.Problems(); problems > 0 {
		tabs[tabHealth].Count = strconv.Itoa(problems)
	}
	locked := m.form.kind != formNone
	line := termui.TabsLine(title, tabs, int(m.tab), locked)
	if termui.LineWidth(line) > width {
		line = termui.TabsLine("", tabs, int(m.tab), locked)
	}
	if termui.LineWidth(line) > width {
		tabs[tabHealth].Count = ""
		line = termui.TabsLine("", tabs, int(m.tab), locked)
	}
	return termui.HeaderLine(line, termui.Dim(m.progress()), width)
}

// progress is what runs beside the screen and for how long.
func (m Model) progress() string {
	switch {
	case m.busy == "":
		return ""
	case m.seconds == 0:
		return m.busy + "…"
	}
	return fmt.Sprintf("%s… %ds", m.busy, m.seconds)
}

// listEntries is every line of the list, headings included, and the line
// the cursor is on.
func (m Model) listEntries(width int) (entries []termui.ListEntry, cursor int) {
	index := 0
	sections := m.sections()
	labelWidth := m.labelWidth(width)
	for _, s := range sections {
		if s.heading != "" {
			entries = append(entries, termui.ListEntry{Ln: termui.HeadingLine(s.heading, width), Index: -1})
		}
		for _, r := range s.rows {
			if index == m.cursors[m.tab] {
				cursor = len(entries)
			}
			entries = append(entries, termui.ListEntry{Ln: m.rowLine(r, labelWidth), Index: index})
			index++
		}
	}
	return entries, cursor
}

// labelWidth is the column the values of a settings tab start after: the
// longest label shown, in at most half the list.
func (m Model) labelWidth(width int) int {
	longest := 0
	for _, r := range m.rows() {
		switch {
		case r.setting != nil:
			longest = max(longest, termui.TextWidth(r.setting.Label))
		case r.check != nil:
			longest = max(longest, termui.TextWidth(m.checkLabel(*r.check)))
		}
	}
	return min(longest, width*3/5)
}

// checkLabel names a check in the list; on Agents the heading says whose it is.
func (m Model) checkLabel(check Check) string {
	if m.tab == tabAgents {
		return check.Title
	}
	return check.Name()
}

func (m Model) rowLine(r row, labelWidth int) termui.Line {
	label := func(text string) termui.Span {
		return termui.Span{Text: termui.PadRight(termui.Truncate(text, labelWidth), labelWidth) + "  "}
	}
	switch {
	case r.advanced:
		if m.showsAdvanced[m.tab] {
			return termui.Dim("Hide the settings below")
		}
		return termui.Dim("Show the settings few people change")
	case r.fileOnly != nil:
		return termui.Plain(r.fileOnly.Key)
	case r.setting != nil:
		value := termui.Span{Text: shownValue(*r.setting), Attr: termui.AttrBold}
		switch {
		case r.setting.Problem != "":
			value = termui.Span{Text: "not usable; using " + shownValue(*r.setting), Attr: termui.AttrRed}
		case r.setting.Source == config.FromDefault:
			value.Attr = termui.AttrDim
		}
		return termui.Line{label(r.setting.Label), value}
	}
	mark := stateMarks[r.check.State]
	note := r.check.Detail
	if m.tab == tabAgents {
		note = mark.word
	}
	noteAttr := termui.AttrDim
	if m.failures[r.check.ID] != "" {
		note, noteAttr = "the fix failed", termui.AttrRed
	}
	return termui.Line{{Text: mark.sign + " ", Attr: mark.attr}, label(m.checkLabel(*r.check)), {Text: note, Attr: noteAttr}}
}

func (m Model) listLines(entries []termui.ListEntry, cursor, width, rows int) []termui.Line {
	switch {
	case m.showHelp:
		return helpLines(width)
	case len(entries) == 0:
		return m.emptyLines(width)
	}
	locked := m.form.kind != formNone
	return termui.ListWindow(entries, cursor, width, rows, locked, func(entry termui.ListEntry, selected bool) termui.Line {
		marker := "  "
		if selected {
			marker = "❯ "
		}
		line := termui.Pad(append(termui.Line{{Text: marker}}, entry.Ln...), width)
		if !locked {
			line = termui.Clickable(line, termui.Click{Kind: termui.ClickRow, Index: entry.Index})
		}
		if selected {
			line = termui.Styled(line, termui.AttrReverse)
		}
		return line
	})
}

func (m Model) emptyLines(width int) []termui.Line {
	switch {
	case settingGroups[m.tab] != "" && m.settingsProblem != "":
		lines := []termui.Line{}
		for _, text := range termui.Wrap(m.settingsProblem, max(1, width-2)) {
			lines = append(lines, termui.Line{{Text: " " + text, Attr: termui.AttrRed}})
		}
		return append(lines, nil, termui.Dim(" Correct the file, then press r. Doctor does not change it."))
	case !m.checked:
		return []termui.Line{termui.Dim(" Checking your setup…")}
	}
	return []termui.Line{termui.Plain(" Nothing to show.")}
}

func (m Model) areaLines(width, rows int) []termui.Line {
	if m.form.kind != formNone {
		return m.formLines(width, rows)
	}
	r, ok := m.selected()
	switch {
	case m.showHelp || !ok:
		return nil
	case r.advanced:
		return paragraph("Settings most people never need to change.", width)
	case r.fileOnly != nil:
		return slices.Concat(heading(r.fileOnly.Key, width), paragraph(r.fileOnly.Help, width), []termui.Line{nil}, termui.Labelled("file", configFile, width))
	case r.setting != nil:
		return settingDetail(*r.setting, width)
	}
	return m.checkDetail(*r.check, width)
}

func heading(text string, width int) []termui.Line {
	lines := []termui.Line{}
	for _, part := range termui.Wrap(text, width) {
		lines = append(lines, termui.Line{{Text: part, Attr: termui.AttrBold}})
	}
	return append(lines, nil)
}

func paragraph(text string, width int) []termui.Line {
	return termui.PlainLines(termui.Wrap(text, width))
}

func (m Model) checkDetail(check Check, width int) []termui.Line {
	lines := slices.Concat(heading(check.Name(), width), paragraph(check.Detail, width))
	if problem := m.failures[check.ID]; problem != "" {
		lines = append(lines, nil)
		for _, text := range termui.Wrap("The fix failed: "+problem, width) {
			lines = append(lines, termui.Line{{Text: text, Attr: termui.AttrRed}})
		}
	}
	if check.Fix != nil {
		lines = slices.Concat(lines, []termui.Line{nil}, termui.Labelled("enter", check.Fix.Action, width), changeLines(check.Fix.Changes, width))
	}
	return lines
}

// changeLines lists what a fix changes, the label on the first.
func changeLines(changes []string, width int) []termui.Line {
	lines := []termui.Line{}
	label := "changes"
	for _, change := range changes {
		lines = append(lines, termui.Labelled(label, change, width)...)
		label = ""
	}
	return lines
}

func settingDetail(setting config.SettingValue, width int) []termui.Line {
	lines := slices.Concat(heading(setting.Label, width), paragraph(setting.Help, width), []termui.Line{nil})
	add := func(label, value string) { lines = append(lines, termui.Labelled(label, value, width)...) }
	add("now", shownValue(setting)+optionNote(setting))
	add("default", withUnit(setting, setting.Default))
	if setting.Source != config.FromDefault {
		add("set by", sourceText(setting))
	}
	add("project", setting.Added)
	note := func(text, attr string) {
		lines = append(lines, nil)
		for _, part := range termui.Wrap(text, width) {
			lines = append(lines, termui.Line{{Text: part, Attr: attr}})
		}
	}
	if setting.Problem != "" {
		note("The value in your config is not usable: "+setting.Problem+". u removes it.", termui.AttrRed)
	}
	if setting.IsOverridden() {
		note("Changing your config has no effect here, because "+sourceText(setting)+" decides.", termui.AttrYellow)
	}
	if setting.IsRestart {
		note("A change applies from the next review.", termui.AttrDim)
	}
	return lines
}

// optionNote explains a choice's current value.
func optionNote(setting config.SettingValue) string {
	for _, option := range setting.Options {
		if option.Value == setting.Value && option.Label != "" {
			return " (" + option.Label + ")"
		}
	}
	return ""
}

const otherValue = "Other…"

func (m Model) formLines(width, rows int) []termui.Line {
	head, body := m.formParts(width)
	if m.form.kind == formChoice {
		choices := []termui.ChoiceRow{}
		for _, option := range m.form.setting.Options {
			choices = append(choices, termui.ChoiceRow{Text: option.Value, Note: option.Label})
		}
		if m.form.setting.AllowsOther {
			choices = append(choices, termui.ChoiceRow{Text: otherValue})
		}
		body = termui.ChooserLines(choices, m.form.choice, max(1, min(rows, len(choices))))
	}
	// Short of rows the explanation goes before what is typed or chosen.
	room := max(0, rows-len(body))
	if len(head) > room {
		head = head[:room]
	}
	lines := append(slices.Clone(head), body...)
	return lines[max(0, len(lines)-rows):]
}

// formParts is a form's explanation and what the user answers it with; a
// chooser's rows depend on the room, so formLines draws those.
func (m Model) formParts(width int) (head, body []termui.Line) {
	if m.form.kind != formFix {
		setting := m.form.setting
		head = slices.Concat(heading(setting.Label, width), paragraph(setting.Help, width), []termui.Line{nil})
		if m.form.kind != formEditor {
			return head, nil
		}
		label := cmp.Or(setting.Unit, map[config.SettingKind]string{config.SettingList: "list"}[setting.Kind], "value")
		body = termui.EditorLines(label, m.form.input, width)
		for _, text := range termui.Wrap(m.form.refusal, width) {
			body = append(body, termui.Line{{Text: text, Attr: termui.AttrRed}})
		}
		return head, body
	}
	if len(m.form.fixes) == 1 {
		fix := m.form.fixes[0].Fix
		head = append(heading(fix.Action+"?", width), changeLines(fix.Changes, width)...)
	} else {
		head = heading(fmt.Sprintf("Fix %d things?", len(m.form.fixes)), width)
		for _, check := range m.form.fixes {
			head = append(head, paragraph(check.Name()+": "+check.Fix.Action, width)...)
			head = append(head, changeLines(check.Fix.Changes, width)...)
		}
	}
	return append(head, nil), termui.AnswerLines(m.form.choice)
}

var (
	moveHints    = []termui.KeyHint{{Key: "↑↓ j k", Label: "move"}, {Key: "pgup pgdn", Label: "page"}, {Key: "home end", Label: "first and last"}, {Key: "←→ h l 1-5", Label: "tabs"}}
	actHints     = []termui.KeyHint{{Key: "enter", Label: "fix, or change a setting"}, {Key: "F", Label: "fix everything that can be"}, {Key: "u", Label: "back to the default"}, {Key: "r", Label: "check again"}}
	leaveHints   = []termui.KeyHint{{Key: "esc", Label: "leave a form"}, {Key: "q", Label: "quit"}, {Key: "ctrl+c", Label: "quit"}}
	confirmHints = []termui.KeyHint{{Key: "↑↓", Label: "move"}, {Key: "enter", Label: "choose"}, {Key: "y", Label: "yes"}, {Key: "n", Label: "no"}, {Key: "esc", Label: "cancel"}}
	choiceHints  = []termui.KeyHint{{Key: "↑↓", Label: "move"}, {Key: "enter", Label: "choose"}, {Key: "esc", Label: "cancel"}}
	editorHints  = []termui.KeyHint{{Key: "enter", Label: "save"}, {Key: "esc", Label: "cancel"}}
)

func helpLines(width int) []termui.Line {
	lines := slices.Concat(termui.HelpSection("Move", moveHints, width), termui.HelpSection("Act", actHints, width), termui.HelpSection("Leave", leaveHints, width), []termui.Line{nil})
	for _, text := range termui.Wrap("Settings are saved in "+configFile+". A project can override some of them.", max(1, width-2)) {
		lines = append(lines, termui.Dim(" "+text))
	}
	return lines
}

func (m Model) footer(width int) termui.Line {
	var leading, trailing []termui.KeyHint
	switch m.form.kind {
	case formFix:
		leading = confirmHints
	case formChoice:
		leading = choiceHints
	case formEditor:
		leading = editorHints
	default:
		if m.showHelp {
			leading = []termui.KeyHint{{Key: "any key", Label: "closes help"}}
			break
		}
		leading = m.rowHints()
		trailing = []termui.KeyHint{{Key: "←→", Label: "tabs"}, {Key: "r", Label: "check again"}, {Key: "?", Label: "help"}, {Key: "q", Label: "quit"}}
	}
	if m.form.kind != formNone {
		return termui.Footer("", leading, trailing, width)
	}
	return termui.Footer(m.message, leading, trailing, width)
}

// rowHints is what the keys do on the selected row.
func (m Model) rowHints() []termui.KeyHint {
	hints := []termui.KeyHint{}
	add := func(key, label string) { hints = append(hints, termui.KeyHint{Key: key, Label: label}) }
	r, ok := m.selected()
	switch {
	case !ok:
	case r.advanced && m.showsAdvanced[m.tab]:
		add("enter", "hide")
	case r.advanced:
		add("enter", "show")
	case r.setting != nil:
		if r.setting.Kind == config.SettingSwitch {
			add("enter", map[string]string{"on": "turn off", "off": "turn on"}[cmp.Or(r.setting.Global, r.setting.Default)])
		} else {
			add("enter", "change")
		}
		if r.setting.IsSet {
			add("u", "default")
		}
	case r.check == nil:
	case r.check.Fix != nil:
		add("enter", strings.ToLower(r.check.Fix.Action[:1])+r.check.Fix.Action[1:])
	case r.check.Setting != "":
		add("enter", "open the setting")
	}
	if m.tab == tabHealth && len(m.fixable()) > 1 {
		add("F", "fix all")
	}
	return hints
}
