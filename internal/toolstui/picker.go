package toolstui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

// picker is a list whose values the user ticks instead of typing them.
type picker struct {
	// takesOne lists save the value at the cursor. Their first one is the default.
	takesOne bool
	// isClosed lists take no value that is not in them.
	isClosed bool
	// order has the picked values of a list that keeps it, and is nil for the others.
	order   []string
	choices []tools.Choice
	picked  map[string]bool
	search  string
	cursor  int
}

func (p picker) isShown(choice tools.Choice) bool {
	return strings.Contains(strings.ToLower(choice.Value), strings.ToLower(p.search))
}

func (p picker) shown() []tools.Choice {
	return slices.DeleteFunc(slices.Clone(p.choices), func(choice tools.Choice) bool { return !p.isShown(choice) })
}

// unlisted is what the user searched for when the list does not have it, such as a
// repository that only another account can see.
func (p picker) unlisted() string {
	name := strings.TrimSpace(p.search)
	owner, repository, _ := strings.Cut(name, "/")
	isWhole := owner != "" && repository != "" || p.takesOne && name != ""
	if p.isClosed {
		return ""
	}
	isListed := slices.ContainsFunc(p.choices, func(choice tools.Choice) bool { return strings.EqualFold(choice.Value, name) })
	if !isWhole || strings.ContainsAny(name, ", ") || isListed {
		return ""
	}
	return name
}

func (p picker) rowCount() int {
	count := len(p.shown())
	if p.unlisted() != "" {
		count++
	}
	return count
}

func (p picker) hasRows() bool { return p.rowCount() > 0 }

func (p picker) hints() []termui.KeyHint {
	leave := "cancel"
	if p.search != "" {
		leave = "clear the search"
	}
	hints := []termui.KeyHint{{Key: "enter", Label: "save"}, {Key: "esc", Label: leave}}
	if p.takesOne {
		hints[0].Label = "use it"
	} else if p.hasRows() {
		hints = append([]termui.KeyHint{{Key: " ", Label: "pick"}}, hints...)
	}
	if slices.Contains(p.order, p.atCursor()) {
		hints = append(hints, termui.KeyHint{Key: "←→", Label: "move it"})
	}
	return hints
}

func (p picker) moved(cursor int) picker {
	p.cursor = termui.Clamped(cursor, p.rowCount())
	return p
}

// includedBy is the picked owner that has the repository already.
func (p picker) includedBy(value string) string {
	owner, _, isRepository := strings.Cut(value, "/")
	for whole := range p.picked {
		if isRepository && !strings.EqualFold(whole, value) && strings.EqualFold(whole, owner+"/*") {
			return whole
		}
	}
	return ""
}

// atCursor is empty on the row that adds a value.
func (p picker) atCursor() string {
	if shown := p.shown(); p.cursor < len(shown) {
		return shown[p.cursor].Value
	}
	return ""
}

// shifted moves the picked value at the cursor to another place in the order.
func (p picker) shifted(by int) picker {
	from := slices.Index(p.order, p.atCursor())
	if to := from + by; from >= 0 && to >= 0 && to < len(p.order) {
		p.order = slices.Clone(p.order)
		p.order[from], p.order[to] = p.order[to], p.order[from]
	}
	return p
}

func (p picker) values() []string {
	if p.order != nil {
		return p.order
	}
	var values []string
	for _, choice := range p.choices {
		if p.picked[choice.Value] && p.includedBy(choice.Value) == "" {
			values = append(values, choice.Value)
		}
	}
	return values
}

// listed opens the picker, or the editor when there is nothing to pick from.
func (m Model) listed(choices []tools.Choice, err error) Model {
	m.running, m.failure = nil, ""
	if len(choices) == 0 {
		m = m.openEditor()
	} else {
		m.focus, m.picker = onPicker, newPicker(m.selectedOption(), choices)
	}
	if err != nil {
		m.failure = err.Error()
	}
	return m
}

func newPicker(option OptionValue, choices []tools.Choice) picker {
	opened := picker{picked: map[string]bool{}, takesOne: option.Kind != tools.ListOption, isClosed: len(option.Listed) > 0}
	if option.IsOrdered {
		opened.order = []string{}
	}
	if opened.takesOne && option.Value == "" {
		opened.picked[choices[0].Value] = true
	}
	for value := range strings.SplitSeq(option.Value, ",") {
		if value = strings.TrimSpace(value); value == "" {
			continue
		}
		at := slices.IndexFunc(choices, func(choice tools.Choice) bool { return strings.EqualFold(choice.Value, value) })
		if at < 0 && opened.isClosed {
			continue
		}
		if at < 0 {
			opened.choices = append(opened.choices, tools.Choice{Value: value})
		} else {
			value = choices[at].Value
		}
		opened.picked[value] = true
		if option.IsOrdered {
			opened.order = append(opened.order, value)
		}
	}
	opened.choices = append(opened.choices, choices...)
	if option.Key == tools.ReviewAccounts && !option.IsSet {
		for _, choice := range choices {
			opened.picked[choice.Value] = choice.Detail == ""
		}
	}
	if opened.takesOne {
		opened.cursor = max(0, slices.IndexFunc(opened.choices, func(choice tools.Choice) bool { return opened.picked[choice.Value] }))
	}
	return opened
}

func (m Model) pick(key termui.Key) (Model, *effect) {
	name := termui.KeyName(key)
	if key.Pasted && name == " " {
		return m, nil // No name has a space.
	}
	if m.picker.takesOne && (name == "enter" || name == " ") {
		return m.usePicked()
	}
	switch name {
	case "esc":
		if m.picker.search == "" {
			return m.leftEditor(), nil
		}
		m.picker.search, m.picker.cursor = "", 0
	case "enter":
		values := m.picker.values()
		if len(values) == 0 {
			m.message = "Pick at least one with space"
			return m, nil
		}
		return m.saved(strings.Join(values, ", "))
	case " ":
		return m.toggled(), nil
	case "left", "right":
		m.picker = m.picker.shifted(map[string]int{"left": -1, "right": 1}[name])
	case "up", "down", "pgup", "pgdn", "home", "end":
		m.picker.cursor = termui.MovedCursor(m.picker.cursor, m.picker.rowCount(), name)
	default:
		if search := termui.EditedInput(m.picker.search, key); search != m.picker.search {
			m.picker.search, m.picker.cursor = search, 0
		}
	}
	return m, nil
}

// clickedChoice ticks a value. Where the list takes one, the second click uses it.
func (m Model) clickedChoice(index int) (Model, *effect) {
	m.message, m.failure = "", ""
	isAgain := m.picker.cursor == index
	m.picker = m.picker.moved(index)
	switch {
	case !m.picker.takesOne:
		return m.toggled(), nil
	case isAgain:
		return m.usePicked()
	}
	return m, nil
}

// usePicked saves the value at the cursor of a list that takes one.
func (m Model) usePicked() (Model, *effect) {
	p := m.picker
	if !p.hasRows() {
		return m, nil
	}
	if shown := p.shown(); p.cursor < len(shown) {
		return m.saved(shown[p.cursor].Value)
	}
	return m.saved(p.unlisted())
}

func (m Model) toggled() Model {
	p, shown := m.picker, m.picker.shown()
	if !p.hasRows() {
		return m
	}
	p.picked = make(map[string]bool, len(m.picker.picked))
	for value, isPicked := range m.picker.picked {
		if isPicked {
			p.picked[value] = true
		}
	}
	if p.cursor == len(shown) {
		added := p.unlisted()
		p.choices = append([]tools.Choice{{Value: added}}, p.choices...)
		p.picked[added], p.search, p.cursor = true, "", 0
		m.picker = p
		return m
	}
	value := shown[p.cursor].Value
	if owner := p.includedBy(value); owner != "" {
		m.message = "Already in " + owner
		return m
	}
	isOrdered := p.order != nil
	if p.picked[value] {
		delete(p.picked, value)
		p.order = slices.DeleteFunc(slices.Clone(p.order), func(picked string) bool { return picked == value })
	} else {
		p.picked[value] = true
		if isOrdered {
			p.order = append(slices.Clone(p.order), value)
		}
	}
	m.picker = p
	return m
}

func (m Model) pickerLines(head []termui.Line, width, rows int) []termui.Line {
	option, p := m.selectedOption(), m.picker
	count := ""
	if !p.takesOne {
		count = fmt.Sprintf("%d picked", len(p.values()))
	}
	search := termui.EditorLines("Search", p.search, max(1, width-len(count)-2))[:1]
	top := []termui.Line{append(termui.Pad(search[0], max(0, width-len(count))), termui.Dim(count)...), nil}
	bottom := colored(m.failure, termui.AttrRed, width)
	if len(bottom) > 0 {
		bottom = append([]termui.Line{nil}, bottom...)
	}
	// The list needs room before the explanations do.
	const listRows = 5
	about := termui.Paragraph(option.Help, width)
	if about = append(about, nil); len(head)+len(about)+len(top)+listRows+len(bottom) > rows {
		about = nil
	}
	if len(head)+len(about)+len(top)+listRows+len(bottom) > rows {
		head = nil
	}
	if len(top)+listRows+len(bottom) > rows {
		top = top[:1]
	}
	lines := slices.Concat(head, about, top)
	lines = append(lines, m.choiceRows(width, max(1, rows-len(lines)-len(bottom)))...)
	return append(lines, bottom...)
}

func (m Model) choiceRows(width, rows int) []termui.Line {
	p := m.picker
	shown := p.shown()
	if !p.hasRows() {
		return []termui.Line{termui.Dim("  Nothing has that in its name.")}
	}
	valueWidth := 0
	for _, choice := range shown {
		if choice.Detail != "" {
			valueWidth = max(valueWidth, termui.TextWidth(choice.Value))
		}
	}
	var lines []termui.Line
	start := termui.WindowStart(p.cursor, p.rowCount(), rows)
	for i := start; i < min(p.rowCount(), start+rows); i++ {
		marker := "  "
		if i == p.cursor {
			marker = "▸ "
		}
		var line termui.Line
		if i == len(shown) {
			line = termui.Plain(marker + "[ ] Add " + p.unlisted())
			if p.takesOne {
				line = termui.Plain(marker + "○ " + p.unlisted() + ", which is not in this list")
			}
		} else {
			line = p.row(shown[i], marker, valueWidth)
		}
		if line = termui.Clip(line, width); i == p.cursor {
			line = termui.Styled(line, termui.AttrReverse)
		}
		lines = append(lines, termui.Clickable(line, termui.Click{Kind: termui.ClickChoice, Index: i}))
	}
	return lines
}

func (p picker) row(choice tools.Choice, marker string, valueWidth int) termui.Line {
	if p.includedBy(choice.Value) != "" {
		return termui.Line{{Text: marker}, {Text: "[x] " + choice.Value, Attr: termui.AttrDim}}
	}
	boxes := map[bool]string{false: "[ ] ", true: "[x] "}
	if p.takesOne {
		boxes = map[bool]string{false: "○ ", true: "● "}
	}
	box := boxes[p.picked[choice.Value]]
	if place := slices.Index(p.order, choice.Value); place >= 0 {
		box = fmt.Sprintf("%2d. ", place+1)
	}
	line := termui.Plain(marker + box)
	name := termui.Span{Text: choice.Value}
	if p.picked[choice.Value] {
		name.Attr = termui.AttrBold
	}
	if choice.Detail == "" {
		return append(line, name)
	}
	name.Text = termui.PadRight(choice.Value, valueWidth)
	return append(line, name, termui.Span{Text: "  " + choice.Detail, Attr: termui.AttrDim})
}
