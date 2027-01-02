// Package toolstui is the screen of hunkyard tools.
package toolstui

import (
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/statusline"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

type State string

const (
	AlwaysOn State = "always on"
	On       State = "on"
	Off      State = "off"
	BuiltIn  State = "built in"
	// NeedsApproval is a tool that is on but whose hooks the user has not trusted.
	NeedsApproval State = "needs approval"
	NotAvailable  State = "not available"
)

type HostState struct {
	State  State  `json:"state"`
	Detail string `json:"detail,omitempty"`
	// NeedsSetup is a tool that is on but does nothing until a required option is set.
	NeedsSetup bool `json:"needs_setup,omitempty"`
}

// OptionValue is an option as it stands. The value of a secret one is what may be
// shown of it.
type OptionValue struct {
	tools.Option
	Value string
	IsSet bool
}

func (v OptionValue) Shown() string {
	switch {
	case v.Value == "":
		return v.WhenEmpty
	case len(v.Listed) > 0:
		return readable(v.Value)
	case v.Key == tools.StatuslineColors:
		return strings.ReplaceAll(v.Value, "=", " ")
	case v.Unit != "":
		return v.Value + " " + v.Unit
	}
	return v.Value
}

func (v OptionValue) nextChoice() string {
	return v.Choices[(slices.Index(v.Choices, v.Value)+1)%len(v.Choices)]
}

type Row struct {
	ID                string    `json:"id"`
	Name              string    `json:"name"`
	IsOptional        bool      `json:"optional"`
	IsOptionalInCodex bool      `json:"optional_in_codex"`
	Claude            HostState `json:"claude"`
	Codex             HostState `json:"codex"`
	// Summary and Options are for the user's eyes: agents can read the JSON.
	Summary string `json:"-"`
	// RunsAlone tools belong to no agent, so both columns show the same switch.
	RunsAlone bool          `json:"-"`
	Options   []OptionValue `json:"-"`
}

func (r Row) forHost(host tools.Host) (state HostState, hasSwitch bool) {
	if host == tools.Codex {
		return r.Codex, r.IsOptionalInCodex
	}
	return r.Claude, r.IsOptional
}

// hasOnlyOptions is true for a tool that nobody can switch.
func (r Row) hasOnlyOptions() bool {
	return !r.IsOptional && !r.IsOptionalInCodex && len(r.Options) > 0
}

// missingOption is the first option the tool cannot work without, or -1.
func (r Row) missingOption() int {
	return slices.IndexFunc(r.Options, func(option OptionValue) bool { return option.IsRequired && !option.IsSet })
}

type Setup interface {
	Tools() ([]Row, error)
	Switch(host tools.Host, id string, on bool) error
	// SetOption goes back to the default when text is empty.
	SetOption(key, text string) error
	// Choices are the values to pick from. Some can come with an error.
	Choices(key string) ([]tools.Choice, error)
	// CommandText is what the user's command for the status line prints.
	CommandText(command string) string
}

// effect is what a key asks the loop to do.
type effect struct {
	quits bool
	// choicesFor is the key of the option whose choices to read.
	choicesFor string
	// option is the key of the option to set to text, before any switching.
	option, text string
	// switches turns the tool on or off.
	switches bool
	host     tools.Host
	id       string
	on       bool
}

func (e effect) apply(setup Setup) error {
	if e.option != "" {
		if err := setup.SetOption(e.option, e.text); err != nil {
			return err
		}
	}
	if e.switches {
		return setup.Switch(e.host, e.id, e.on)
	}
	return nil
}

type focus int

const (
	onTools focus = iota
	onOptions
	onEditor
	onPicker
)

type Model struct {
	// terminal is the one the preview of the status line is drawn for.
	terminal statusline.Terminal
	rows     []Row
	cursor   int
	// host is the column whose tools the keys switch.
	host   tools.Host
	focus  focus
	option int
	input  string
	picker picker
	// isTurningOn is an editor that opened because the tool needs its option first.
	isTurningOn bool
	// running is the change being made.
	running  *effect
	failure  string
	message  string
	showHelp bool
	preview  preview
}

func (m Model) loaded(rows []Row, err error) Model {
	m.running, m.failure = nil, ""
	if len(rows) > 0 {
		m.rows, m.cursor = rows, termui.Clamped(m.cursor, len(rows))
	}
	if err != nil {
		m.failure = err.Error()
	}
	return m
}

func (m Model) selected() Row {
	if len(m.rows) == 0 {
		return Row{}
	}
	return m.rows[m.cursor]
}

// settings are what the screen shows, of every tool.
func (m Model) settings() tools.Switches {
	settings := tools.Switches{Claude: map[string]bool{}, Options: map[string]string{}}
	for _, row := range m.rows {
		settings.Claude[row.ID] = row.Claude.State == On
		for _, option := range row.Options {
			settings.Options[option.Key] = option.Value
		}
	}
	return settings
}

// options leaves out those of the selected tool that have no effect as the others
// stand.
func (m Model) options() []OptionValue {
	settings := m.settings()
	return slices.DeleteFunc(slices.Clone(m.selected().Options), func(option OptionValue) bool { return !settings.HasEffect(option.Option) })
}

func (m Model) selectedOption() OptionValue {
	options := m.options()
	if m.option >= len(options) {
		return OptionValue{}
	}
	return options[m.option]
}

// isTyping is when letters go into a field instead of being keys.
func (m Model) isTyping() bool { return m.focus == onEditor || m.focus == onPicker }

func (m Model) handled(key termui.Key, width, height int) (Model, *effect) {
	switch mouse := key.Mouse; {
	case mouse != nil && mouse.Wheel != 0 && m.focus == onPicker && m.running == nil && !m.showHelp:
		m.picker = m.picker.moved(m.picker.cursor + termui.WheelStep*mouse.Wheel)
		return m, nil
	case key.Pasted && !m.isTyping(), mouse != nil && mouse.Wheel != 0:
		return m, nil
	case mouse != nil:
		return m.clicked(mouse.X, mouse.Y, width, height)
	}
	return m.update(key)
}

func (m Model) update(key termui.Key) (Model, *effect) {
	m.preview.frame = 0
	name := termui.KeyName(key)
	switch {
	case name == "ctrl+c", name == "q" && !m.isTyping() && !m.showHelp:
		return m, &effect{quits: true}
	case m.running != nil:
		return m, nil
	}
	m.message, m.failure = "", ""
	switch {
	case m.showHelp:
		m.showHelp = false
		return m, nil
	case m.focus == onEditor:
		return m.edit(key)
	case m.focus == onPicker:
		return m.pick(key)
	case name == "?":
		m.showHelp = true
		return m, nil
	case m.focus == onOptions:
		return m.browseOptions(name)
	}
	return m.browseTools(name)
}

func (m Model) browseTools(name string) (Model, *effect) {
	switch name {
	case "tab":
		if m.host == tools.Codex {
			return m.browseTools("left")
		}
		return m.browseTools("right")
	case "left", "h":
		m.host = tools.Claude
	case "right", "l":
		m.host = tools.Codex
	case "enter", " ":
		return m.switchTool()
	case "e":
		return m.openOptions()
	default:
		m.cursor = termui.MovedCursor(m.cursor, len(m.rows), name)
	}
	return m, nil
}

func (m Model) openOptions() (Model, *effect) {
	if row := m.selected(); len(row.Options) > 0 {
		m.focus, m.option = onOptions, max(0, row.missingOption())
		if row.missingOption() >= 0 {
			return m.changeOption()
		}
	}
	return m, nil
}

func (m Model) switchTool() (Model, *effect) {
	row := m.selected()
	state, hasSwitch := row.forHost(m.host)
	switch {
	case row.hasOnlyOptions():
		return m.openOptions()
	case !hasSwitch || state.State == NotAvailable:
		return m, nil
	}
	isTurningOn := state.State == Off
	if missing := row.missingOption(); isTurningOn && missing >= 0 {
		m.option, m.isTurningOn = missing, true
		return m.changeOption()
	}
	return m.started(effect{switches: true, host: m.host, id: row.ID, on: isTurningOn})
}

func (m Model) started(change effect) (Model, *effect) {
	m.running = &change
	return m, &change
}

func (m Model) browseOptions(name string) (Model, *effect) {
	option := m.selectedOption()
	switch name {
	case "esc", "e", "left", "h":
		m.focus = onTools
	case "enter", " ":
		return m.changeOption()
	case "+", "=":
		return m.stepped(option.Step)
	case "-":
		return m.stepped(-option.Step)
	case "u":
		if option.IsSet {
			return m.started(effect{option: option.Key})
		}
	default:
		m.option = termui.MovedCursor(m.option, len(m.options()), name)
	}
	return m, nil
}

// stepped changes a number without typing it.
func (m Model) stepped(by int) (Model, *effect) {
	option := m.selectedOption()
	number, err := strconv.Atoi(option.Value)
	next := max(option.Low, min(option.High, number+by))
	if option.Kind != tools.NumberOption || err != nil || next == number {
		return m, nil
	}
	return m.started(effect{option: option.Key, text: strconv.Itoa(next)})
}

func (m Model) changeOption() (Model, *effect) {
	option := m.selectedOption()
	switch {
	case option.Key == tools.StatuslineColors:
		return m.choosingItemToColor(""), nil
	case option.IsColor:
		return m.choosingColor(), nil
	}
	if option.Kind == tools.SwitchOption {
		flipped := map[string]string{"on": "off", "off": "on"}[option.Value]
		return m.started(effect{option: option.Key, text: flipped})
	}
	if option.Kind == tools.ChoiceOption {
		return m.started(effect{option: option.Key, text: option.nextChoice()})
	}
	if len(option.Listed) > 0 {
		return m.listed(option.Listed, nil), nil
	}
	if option.HasPicker {
		return m.started(effect{choicesFor: option.Key})
	}
	return m.openEditor(), nil
}

func (m Model) openEditor() Model {
	option := m.selectedOption()
	m.focus, m.input = onEditor, ""
	if option.IsSet && !option.IsSecret {
		m.input = option.Value
	}
	return m
}

func (m Model) edit(key termui.Key) (Model, *effect) {
	option, name := m.selectedOption(), termui.KeyName(key)
	switch {
	case name == "esc":
		return m.leftEditor(), nil
	case name != "enter":
		m.input = termui.EditedInput(m.input, key)
		return m, nil
	case strings.TrimSpace(m.input) == "" && (option.IsSecret || !option.IsSet):
		return m.leftEditor(), nil
	}
	return m.saved(strings.TrimSpace(m.input))
}

// saved sets the selected option, and turns the tool on when that was all it needed.
func (m Model) saved(text string) (Model, *effect) {
	option := m.selectedOption()
	change := effect{option: option.Key, text: text}
	isLastMissing := !slices.ContainsFunc(m.selected().Options, func(another OptionValue) bool {
		return another.IsRequired && !another.IsSet && another.Key != option.Key
	})
	if m.isTurningOn && isLastMissing {
		change.switches, change.host, change.id, change.on = true, m.host, m.selected().ID, true
	}
	return m.started(change)
}

// leftEditor goes back to where the editor was opened.
func (m Model) leftEditor() Model {
	m.focus, m.input, m.picker = onOptions, "", picker{}
	if m.isTurningOn {
		m.focus, m.isTurningOn = onTools, false
	}
	return m
}

func (m Model) clicked(x, y, width, height int) (Model, *effect) {
	target, ok := m.frame(width, height).At(x, y)
	if !ok {
		return m, nil
	}
	switch {
	case target.Kind == termui.ClickKey:
		return m.update(termui.KeyNamed(target.Key))
	case m.running != nil:
		return m, nil
	case target.Kind == termui.ClickChoice && m.focus == onPicker:
		return m.clickedChoice(target.Index)
	case target.Kind == termui.ClickChoice:
		isSelected := m.focus == onOptions && m.option == target.Index
		m.message, m.failure, m.focus, m.option = "", "", onOptions, target.Index
		if isSelected {
			return m.changeOption()
		}
	case target.Kind == termui.ClickRow:
		host, isOnHost := m.hostAt(x, width)
		isSelected := m.focus == onTools && m.cursor == target.Index && isOnHost && host == m.host
		m.message, m.failure, m.focus, m.cursor = "", "", onTools, target.Index
		if isOnHost {
			m.host = host
		}
		if isSelected {
			return m.switchTool()
		}
	}
	return m, nil
}

// applied follows loaded, which has the new state. It asks for the next option that
// the tool needs.
func (m Model) applied(change effect, err error) (Model, *effect) {
	if err != nil {
		return m, nil
	}
	if missing := m.selected().missingOption(); m.isTurningOn && !change.switches && missing >= 0 {
		m.option = missing
		return m.changeOption()
	}
	coloredItem := m.picker.item
	if m.isTyping() {
		m = m.leftEditor()
	}
	if coloredItem != "" {
		m = m.choosingItemToColor(coloredItem)
	}
	m.message = m.nextStep(change)
	return m, nil
}

// nextStep says what to do or look at after change.
func (m Model) nextStep(change effect) string {
	settings := m.settings()
	isEmpty := func(item, key string) bool {
		return change.option == tools.StatuslineItems && slices.Contains(settings.List(tools.StatuslineItems), item) && settings.Option(key) == ""
	}
	switch {
	case isEmpty("text", tools.StatuslineText):
		return "Now write it under Details, in Your text"
	case isEmpty("command", tools.StatuslineCommand):
		return "Now set it under Details, in Your command"
	case change.option == tools.NotifyWebhook && change.text != "":
		return "Sent a test message"
	case change.switches && change.on && change.host == tools.Claude && change.id == tools.CopyButton:
		return "Test it with /hunkyard tools in Claude Code"
	}
	return ""
}
