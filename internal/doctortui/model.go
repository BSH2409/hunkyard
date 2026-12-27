package doctortui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/termui"
)

type State string

const (
	Working  State = "ok"
	Broken   State = "problem"
	Reminder State = "reminder"
	NotAdded State = "off"
)

type Check struct {
	ID      string // stable, for scripts and for Setup.Fix
	Agent   string
	Title   string
	State   State
	Detail  string
	Fix     *Fix
	Setting string
}

func (c Check) Name() string {
	if c.Agent == "" {
		return c.Title
	}
	return c.Agent + " · " + c.Title
}

type Fix struct {
	Action  string
	Changes []string
}

type Report struct {
	Checks       []Check
	AbsentAgents []string
}

func (r Report) Problems() int {
	count := 0
	for _, check := range r.Checks {
		if check.State == Broken {
			count++
		}
	}
	return count
}

type Setup interface {
	Checks() Report
	Fix(id string) error
	Settings() ([]config.SettingValue, error)
	Save(key, text string) (offer string, err error)
	Reset(key string) error
}

type tab int

const (
	tabHealth tab = iota
	tabAgents
	tabReviews
	tabPreferences
	tabPrivacy
	tabCount = 5
)

var (
	tabNames      = [tabCount]string{"Health", "Agents", "Reviews", "Preferences", "Privacy"}
	settingGroups = map[tab]config.SettingGroup{tabReviews: config.ReviewSettings, tabPreferences: config.PreferenceSettings, tabPrivacy: config.PrivacySettings}
)

type effectKind int

const (
	effectQuit effectKind = iota
	effectLeave
	effectCheck
	effectFix
	effectSave
	effectReset
)

type Effect struct {
	Kind      effectKind
	Fixes     []Check
	Key, Text string
}

type formKind int

const (
	formNone formKind = iota
	formFix
	formChoice
	formEditor
)

type form struct {
	kind    formKind
	fixes   []Check
	setting config.SettingValue
	choice  int
	input   string
	refusal string
}

type row struct {
	check    *Check
	setting  *config.SettingValue
	fileOnly *config.FileOnlySetting
	advanced bool
}

func (r row) id() string {
	switch {
	case r.check != nil:
		return "check " + r.check.ID
	case r.setting != nil:
		return "setting " + r.setting.Key
	case r.fileOnly != nil:
		return "file " + r.fileOnly.Key
	}
	return "advanced"
}

type Model struct {
	report          Report
	checked         bool
	settings        []config.SettingValue
	settingsProblem string
	tab             tab
	cursors         [tabCount]int
	showsAdvanced   [tabCount]bool
	form            form
	failures        map[string]string
	busy            string
	seconds         int
	offer           string
	message         string
	showHelp        bool
	color           bool
	isMovingOn      bool
}

func (m Model) checkRows(state func(State) bool) []row {
	rows := []row{}
	for i := range m.report.Checks {
		if state(m.report.Checks[i].State) {
			rows = append(rows, row{check: &m.report.Checks[i]})
		}
	}
	return rows
}

type section struct {
	heading string
	rows    []row
}

func (m Model) sections() []section {
	switch m.tab {
	case tabHealth:
		sections := []section{}
		for _, group := range []struct {
			heading string
			state   State
		}{{"Needs attention", Broken}, {"Worth knowing", Reminder}, {"Working", Working}} {
			if rows := m.checkRows(func(state State) bool { return state == group.state }); len(rows) > 0 {
				sections = append(sections, section{fmt.Sprintf("%s · %d", group.heading, len(rows)), rows})
			}
		}
		return sections
	case tabAgents:
		return m.agentSections()
	}
	return m.settingSections()
}

func (m Model) agentSections() []section {
	sections := []section{}
	for _, r := range m.checkRows(func(State) bool { return true }) {
		if r.check.Agent == "" {
			continue
		}
		if last := len(sections) - 1; last >= 0 && sections[last].heading == r.check.Agent {
			sections[last].rows = append(sections[last].rows, r)
			continue
		}
		sections = append(sections, section{r.check.Agent, []row{r}})
	}
	for _, agent := range m.report.AbsentAgents {
		sections = append(sections, section{heading: agent + " · not on this machine"})
	}
	return sections
}

func (m Model) settingSections() []section {
	common, advanced := []row{}, []row{}
	for i, setting := range m.settings {
		switch {
		case setting.Group != settingGroups[m.tab]:
		case setting.IsAdvanced:
			advanced = append(advanced, row{setting: &m.settings[i]})
		default:
			common = append(common, row{setting: &m.settings[i]})
		}
	}
	if len(common) == 0 {
		return nil
	}
	shown := []row{{advanced: true}}
	if m.showsAdvanced[m.tab] {
		shown = append(shown, advanced...)
	}
	sections := []section{{rows: common}, {fmt.Sprintf("Advanced · %d", len(advanced)), shown}}
	if m.tab == tabReviews && m.showsAdvanced[m.tab] {
		inFile := []row{}
		for i := range config.FileOnlySettings {
			inFile = append(inFile, row{fileOnly: &config.FileOnlySettings[i]})
		}
		sections = append(sections, section{"Edited in the config file", inFile})
	}
	return sections
}

func (m Model) rows() []row {
	rows := []row{}
	for _, s := range m.sections() {
		rows = append(rows, s.rows...)
	}
	return rows
}

func (m Model) selected() (row, bool) {
	rows := m.rows()
	if m.cursors[m.tab] >= len(rows) {
		return row{}, false
	}
	return rows[m.cursors[m.tab]], true
}

func (m Model) onRow(id string) Model {
	rows := m.rows()
	if i := slices.IndexFunc(rows, func(r row) bool { return r.id() == id }); i >= 0 {
		m.cursors[m.tab] = i
	}
	m.cursors[m.tab] = termui.Clamped(m.cursors[m.tab], len(rows))
	return m
}

func (m Model) Checked(report Report) Model {
	current, _ := m.selected()
	m.report, m.checked, m.busy = report, true, ""
	m = m.onRow(current.id())
	failures := map[string]string{}
	for _, check := range report.Checks {
		if problem := m.failures[check.ID]; problem != "" && check.State != Working {
			failures[check.ID] = problem
		}
	}
	m.failures = failures
	if m.isMovingOn {
		m.cursors[tabHealth], m.isMovingOn = 0, false
	}
	offered := m.offer
	m.offer = ""
	if offered != "" && m.form.kind == formNone {
		if i := slices.IndexFunc(report.Checks, func(c Check) bool { return c.ID == offered && c.Fix != nil }); i >= 0 {
			m.form = form{kind: formFix, fixes: report.Checks[i : i+1], choice: termui.AnswerYes}
		}
	}
	return m
}

func (m Model) SettingsRead(values []config.SettingValue, err error) Model {
	current, _ := m.selected()
	m.settings, m.settingsProblem = values, ""
	if err != nil {
		m.settingsProblem = err.Error()
	}
	return m.onRow(current.id())
}

func (m Model) Fixed(outcomes map[string]string) Model {
	m.failures = map[string]string{}
	failed := 0
	for id, problem := range outcomes {
		if problem != "" {
			m.failures[id] = problem
			failed++
		}
	}
	switch {
	case failed == 0:
		m.message, m.isMovingOn = "Done.", true
	case len(outcomes) == 1:
		m.message = "That did not work; the reason is on its row."
	default:
		m.message = fmt.Sprintf("%d of %d did not work; the reason is on each row.", failed, len(outcomes))
	}
	return m
}

func (m Model) fixable() []Check {
	checks := []Check{}
	for _, check := range m.report.Checks {
		if check.State == Broken && check.Fix != nil {
			checks = append(checks, check)
		}
	}
	return checks
}

func (m Model) handled(key termui.Key, width, height int) (Model, *Effect) {
	switch mouse := key.Mouse; {
	case mouse == nil:
		return m.Update(key)
	case mouse.Wheel == 0:
		return m.Clicked(mouse.X, mouse.Y, width, height)
	default:
		return m.Scrolled(mouse.X, mouse.Y, mouse.Wheel, width, height), nil
	}
}

func (m Model) Update(key termui.Key) (Model, *Effect) {
	if key.Name == "ctrl+c" {
		return m, &Effect{Kind: effectLeave}
	}
	if key.Pasted && m.form.kind != formEditor {
		return m, nil
	}
	m.message = ""
	switch {
	case m.form.kind != formNone:
		return m.updateForm(key)
	case m.showHelp:
		m.showHelp = false
		return m, nil
	}
	return m.browse(termui.KeyName(key))
}

func (m Model) browse(name string) (Model, *Effect) {
	switch name {
	case "q":
		if m.busy != "" && !m.isChecking() {
			m.message = m.busy + " is still running. ctrl+c leaves anyway; it finishes on its own."
			return m, nil
		}
		return m, &Effect{Kind: effectQuit}
	case "?":
		m.showHelp = true
	case "left", "h":
		m.tab = max(0, m.tab-1)
	case "right", "l":
		m.tab = min(tabCount-1, m.tab+1)
	case "1", "2", "3", "4", "5":
		m.tab = tab(name[0] - '1')
	case "j", "down", "k", "up", "pgdn", "pgup", "home", "end":
		m.cursors[m.tab] = termui.MovedCursor(m.cursors[m.tab], len(m.rows()), name)
	case "enter":
		return m.act()
	case "F":
		return m.confirmFixes(m.fixable()), nil
	case "r":
		if m.busy != "" {
			m.message = m.busy + " is still running."
			return m, nil
		}
		return m.started(checking), &Effect{Kind: effectCheck}
	case "u":
		return m.reset()
	}
	return m, nil
}

func (m Model) reset() (Model, *Effect) {
	r, ok := m.selected()
	switch {
	case !ok || r.setting == nil:
		return m, nil
	case !r.setting.IsSet:
		m.message = r.setting.Label + " is at its default."
		return m, nil
	}
	return m, &Effect{Kind: effectReset, Key: r.setting.Key}
}

const checking = "Checking"

func (m Model) isChecking() bool { return m.busy == checking }

func (m Model) started(what string) Model {
	m.busy, m.seconds = what, 0
	return m
}

func (m Model) confirmFixes(fixes []Check) Model {
	switch {
	case m.busy != "":
		m.message = m.busy + " is still running."
		return m
	case len(fixes) == 0:
		m.message = "Nothing here can be fixed for you."
		return m
	}
	m.form = form{kind: formFix, fixes: fixes, choice: termui.AnswerYes}
	return m
}

func (m Model) act() (Model, *Effect) {
	r, ok := m.selected()
	switch {
	case !ok:
	case r.advanced:
		m.showsAdvanced[m.tab] = !m.showsAdvanced[m.tab]
	case r.fileOnly != nil:
		m.message = "Edit " + r.fileOnly.Key + " in " + configFile + "."
	case r.setting != nil:
		return m.change(*r.setting)
	case r.check.Fix != nil:
		return m.confirmFixes([]Check{*r.check}), nil
	case r.check.Setting != "":
		return m.showSetting(r.check.Setting), nil
	case r.check.State == Working:
		m.message = "Nothing to do here."
	default:
		m.message = "This one is yours to do; the steps are beside it."
	}
	return m, nil
}

func (m Model) showSetting(key string) Model {
	i := slices.IndexFunc(m.settings, func(s config.SettingValue) bool { return s.Key == key })
	if i < 0 {
		m.message = cmp.Or(m.settingsProblem, "There is no such setting.")
		return m
	}
	for t, group := range settingGroups {
		if group == m.settings[i].Group {
			m.tab = t
		}
	}
	m.showsAdvanced[m.tab] = m.showsAdvanced[m.tab] || m.settings[i].IsAdvanced
	return m.onRow("setting " + key)
}

func (m Model) change(setting config.SettingValue) (Model, *Effect) {
	current := setting.Value
	if setting.IsOverridden() {
		current = cmp.Or(setting.Global, setting.Default)
	}
	switch setting.Kind {
	case config.SettingSwitch:
		flipped := map[string]string{"on": "off", "off": "on"}[current]
		return m, &Effect{Kind: effectSave, Key: setting.Key, Text: flipped}
	case config.SettingChoice:
		m.form = form{kind: formChoice, setting: setting}
		for i, option := range setting.Options {
			if option.Value == current {
				m.form.choice = i
			}
		}
	default:
		if !setting.IsSet {
			current = ""
		}
		m.form = form{kind: formEditor, setting: setting, input: current}
	}
	return m, nil
}

func (m Model) updateForm(key termui.Key) (Model, *Effect) {
	name := termui.KeyName(key)
	if name == "esc" {
		m.form = form{}
		return m, nil
	}
	switch m.form.kind {
	case formFix:
		return m.updateConfirm(name)
	case formChoice:
		return m.updateChoice(name)
	}
	if name == "enter" {
		return m.save(m.form.input)
	}
	m.form.input, m.form.refusal = termui.EditedInput(m.form.input, key), ""
	return m, nil
}

func (m Model) updateConfirm(name string) (Model, *Effect) {
	switch {
	case name == "y", name == "enter" && m.form.choice == termui.AnswerYes:
		fixes := m.form.fixes
		m.form = form{}
		what := fixes[0].Fix.Action
		if len(fixes) > 1 {
			what = fmt.Sprintf("Fixing %d things", len(fixes))
		}
		return m.started(what), &Effect{Kind: effectFix, Fixes: fixes}
	case name == "n", name == "enter":
		m.form, m.message = form{}, "Nothing changed."
	case name == "left":
		m.form.choice = termui.AnswerYes
	case name == "right":
		m.form.choice = termui.AnswerNo
	default:
		m.form.choice = termui.MovedCursor(m.form.choice, termui.AnswerCount, name)
	}
	return m, nil
}

func (m Model) updateChoice(name string) (Model, *Effect) {
	options := m.form.setting.Options
	count := len(options)
	if m.form.setting.AllowsOther {
		count++
	}
	switch {
	case name != "enter":
		m.form.choice = termui.MovedCursor(m.form.choice, count, name)
	case m.form.choice < len(options):
		return m.save(options[m.form.choice].Value)
	case count > 0:
		m.form.kind, m.form.input = formEditor, m.form.setting.Global
	}
	return m, nil
}

func (m Model) save(text string) (Model, *Effect) {
	if strings.TrimSpace(text) == "" && !m.form.setting.IsSet {
		m.form = form{}
		return m, nil
	}
	return m, &Effect{Kind: effectSave, Key: m.form.setting.Key, Text: text}
}

func (m Model) Saved(key, offer string, err error) Model {
	i := slices.IndexFunc(m.settings, func(s config.SettingValue) bool { return s.Key == key })
	switch {
	case err != nil && m.form.kind == formEditor:
		m.form.refusal = err.Error()
		return m
	case err != nil:
		m.form, m.message = form{}, err.Error()
		return m
	case i < 0:
		return m
	}
	setting := m.settings[i]
	m.form, m.offer = form{}, offer
	m.message = setting.Label + ": " + shownValue(setting) + "."
	switch {
	case setting.IsOverridden():
		m.message = "Saved, but " + sourceText(setting) + " decides here."
	case setting.IsRestart:
		m.message += " It applies from the next review."
	}
	return m
}

func (m Model) Clicked(x, y, width, height int) (Model, *Effect) {
	if m.showHelp {
		m.showHelp = false
		return m, nil
	}
	target, ok := m.frame(width, height).At(x, y)
	if !ok {
		return m, nil
	}
	switch target.Kind {
	case termui.ClickKey:
		return m.Update(termui.KeyNamed(target.Key))
	case termui.ClickRow:
		if target.Index == m.cursors[m.tab] {
			return m.Update(termui.Key{Name: "enter"})
		}
		m.message, m.cursors[m.tab] = "", target.Index
	case termui.ClickChoice:
		if target.Index == m.form.choice {
			return m.Update(termui.Key{Name: "enter"})
		}
		m.form.choice = target.Index
	}
	return m, nil
}

func (m Model) Scrolled(x, y, delta, width, height int) Model {
	target, ok := m.frame(width, height).At(x, y)
	if !ok || target.Kind != termui.ClickRow && target.Kind != termui.ClickHeader {
		return m
	}
	m.message = ""
	m.cursors[m.tab] = termui.Clamped(m.cursors[m.tab]+termui.WheelStep*delta, len(m.rows()))
	return m
}
