package toolstui

import (
	"errors"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

func limit(value string) OptionValue {
	return OptionValue{tools.Option{Key: "undo.limit", Label: "Keep for", Help: "How long.", Kind: tools.NumberOption, Default: "7", Unit: "days"}, value, value != "7"}
}

func command(value string) OptionValue {
	return OptionValue{tools.Option{Key: tools.TestCommand, Label: "Command", Help: "What to run.", Kind: tools.TextOption, IsRequired: true, WhenEmpty: "not set"}, value, value != ""}
}

func force(value string) OptionValue {
	return OptionValue{tools.Option{Key: "guards.force", Label: "Force pushes", Help: "Block them.", Kind: tools.SwitchOption, Default: "on"}, value, value != "on"}
}

var rows = []Row{
	{ID: "copy", Name: "Copy button", Summary: "Copies code.", IsOptional: true, Claude: HostState{State: On}, Codex: HostState{State: BuiltIn, Detail: "/copy"}},
	{ID: "guards", Name: "Guards", IsOptional: true, Claude: HostState{State: Off, Detail: "The plugin is not enabled"}, Codex: HostState{State: BuiltIn, Detail: "hunkyard yard"}, Options: []OptionValue{force("on")}},
	{ID: "undo", Name: "Undo", IsOptional: true, IsOptionalInCodex: true, Claude: HostState{State: Off}, Codex: HostState{State: NeedsApproval, Detail: "Open /hooks"}, Options: []OptionValue{force("off"), limit("14")}},
	{ID: "statusline", Name: "Status line", Claude: HostState{State: AlwaysOn}, Codex: HostState{State: NotAvailable}},
	{ID: "tests", Name: "Tests", IsOptional: true, IsOptionalInCodex: true, Claude: HostState{State: Off}, Codex: HostState{State: On, NeedsSetup: true}, Options: []OptionValue{limit("7"), command("")}},
}

var loadedModel = Model{host: tools.Claude}.loaded(rows, nil)

func typed(m Model, text string) Model {
	for _, r := range text {
		m, _ = m.handled(termui.Key{Rune: r, Pasted: true}, 80, 24)
	}
	return m
}

func press(m Model, names ...string) (Model, *effect) {
	var asked *effect
	for _, name := range names {
		m, asked = m.update(termui.KeyNamed(name))
	}
	return m, asked
}

var styles = regexp.MustCompile("\033\\[[0-9;?]*[A-Za-z]")

func screenText(m Model, width, height int) string {
	return styles.ReplaceAllString(strings.Join(m.frame(width, height).Rendered(true), "\n"), "")
}

func TestEveryScreenFitsTheTerminal(t *testing.T) {
	busy, _ := press(loadedModel, "enter")
	options, _ := press(loadedModel, "j", "j", "e")
	editor, _ := press(options, "j", "enter")
	help, _ := press(loadedModel, "?")
	webhook := []Row{{ID: tools.Notify, Name: "Notify", IsOptional: true, Claude: HostState{State: Off}, Options: []OptionValue{{Option: tools.Option{Key: tools.NotifyWebhook, Label: "Webhook", IsRequired: true, IsSecret: true}}}}}
	steps, _ := press(Model{host: tools.Claude}.loaded(webhook, nil), "enter")
	screens := map[string]Model{
		"empty": {}, "list": loadedModel, "busy": busy, "options": options, "editor": typed(editor, strings.Repeat("long text ", 30)), "help": help, "webhook": steps,
		"failure": loadedModel.loaded(rows, errors.New("claude plugin install failed: "+strings.Repeat("a long reason ", 30))),
	}
	for name, m := range screens {
		for _, size := range [][2]int{{400, 100}, {200, 50}, {100, 30}, {99, 30}, {80, 24}, {60, 20}, {40, 12}, {20, 4}, {3, 2}, {1, 1}} {
			lines := strings.Split(screenText(m, size[0], size[1]), "\n")
			if len(lines) != size[1] {
				t.Errorf("%s %v: %d lines", name, size, len(lines))
			}
			for _, line := range lines {
				if termui.TextWidth(line) > size[0] {
					t.Errorf("%s %v: %d cells in %q", name, size, termui.TextWidth(line), line)
				}
			}
		}
	}
	if text := screenText(loadedModel, 100, 30); strings.Contains(text, "…") {
		t.Errorf("the list is cut beside the area:\n%s", text)
	}
}

func TestTheScreenSaysWhatTheSelectedToolDoesAndNeeds(t *testing.T) {
	for _, test := range []struct {
		keys []string
		want []string
	}{
		{nil, []string{"Claude Code", "Codex", "Copies code.", "built in", "always on", "needs setup", "turn off in Claude Code"}},
		{[]string{"right"}, []string{"In Codex: /copy"}},
		{[]string{"j"}, []string{"The plugin is not enabled", "Force pushes  on", "turn on in Claude Code", "e options"}},
		{[]string{"j", "j", "right"}, []string{"Open /hooks", "Keep for      14 days", "turn off in Codex"}},
		{[]string{"j", "j", "j", "right"}, []string{"Not available in Codex."}},
		{[]string{"end"}, []string{"Command   not set", "e set up"}},
		{[]string{"j", "j", "e", "j"}, []string{"How long.", "u default"}},
		{[]string{"?"}, []string{"back to the default", "any key closes help"}},
	} {
		m, _ := press(loadedModel, test.keys...)
		text := screenText(m, 80, 24)
		for _, want := range test.want {
			if !strings.Contains(text, want) {
				t.Errorf("after %q no %q in\n%s", test.keys, want, text)
			}
		}
	}
}

func TestKeysAskForEffects(t *testing.T) {
	for _, test := range []struct {
		keys []string
		want *effect
	}{
		{[]string{"enter"}, &effect{switches: true, host: tools.Claude, id: "copy"}},
		{[]string{"j", " "}, &effect{switches: true, host: tools.Claude, id: "guards", on: true}},
		{[]string{"j", "j", "j", "enter"}, nil},
		{[]string{"tab", "enter"}, nil},
		{[]string{"tab", "j", "j", "enter"}, &effect{switches: true, host: tools.Codex, id: "undo"}},
		{[]string{"tab", "tab", "j", "j", "enter"}, &effect{switches: true, host: tools.Claude, id: "undo", on: true}},
		{[]string{"right", "end", "enter"}, &effect{switches: true, host: tools.Codex, id: "tests"}},
		{[]string{"j", "e"}, nil},
		{[]string{"j", "e", "enter"}, &effect{option: "guards.force", text: "off"}},
		{[]string{"j", "e", "u"}, nil},
		{[]string{"j", "j", "e", "enter"}, &effect{option: "guards.force", text: "on"}},
		{[]string{"j", "j", "e", "j", "u"}, &effect{option: "undo.limit"}},
		{[]string{"j", "j", "e", "j", "enter", "backspace", "enter"}, &effect{option: "undo.limit", text: "1"}},
		{[]string{"j", "j", "e", "j", "enter", "esc", "esc", "q"}, &effect{quits: true}},
		{[]string{"j", "j", "e", "j", "enter", "ctrl+c"}, &effect{quits: true}},
		{[]string{"end", "enter", "enter"}, nil},
		{[]string{"q"}, &effect{quits: true}},
	} {
		if _, asked := press(loadedModel, test.keys...); !reflect.DeepEqual(asked, test.want) {
			t.Errorf("%q asked for %+v, want %+v", test.keys, asked, test.want)
		}
	}
}

func TestOnlyTheAgentAboutToChangeIsMarked(t *testing.T) {
	m, _ := press(loadedModel, "end")
	for host, want := range map[tools.Host]string{tools.Claude: "off", tools.Codex: "needs setup"} {
		m.host = host
		line := m.frame(80, 24).Lines[2+len(rows)-1]
		var marked strings.Builder
		for _, span := range line {
			if strings.Contains(span.Attr, termui.AttrReverse) {
				marked.WriteString(span.Text)
			}
		}
		if got := strings.Fields(strings.TrimPrefix(marked.String(), "❯ Tests")); strings.Join(got, " ") != want {
			t.Errorf("%s: marked %q", host, marked.String())
		}
	}
}

func TestKeysWaitWhileAChangeRuns(t *testing.T) {
	m, _ := press(loadedModel, "enter")
	if _, asked := press(m, "enter"); asked != nil {
		t.Errorf("enter started %+v", asked)
	}
	if text := screenText(m, 80, 24); !strings.Contains(text, "Claude Code is updating its plugins…") {
		t.Errorf("no progress in\n%s", text)
	}
	if _, asked := press(m, "q"); asked == nil {
		t.Error("cannot quit")
	}
}

func TestTheFirstClickSelectsAndTheSecondSwitches(t *testing.T) {
	const undo = 2 + 2
	m, asked := loadedModel.clicked(4, undo, 80, 24)
	if asked != nil || m.selected().ID != "undo" || m.host != tools.Claude {
		t.Fatalf("the first click asked for %+v", asked)
	}
	if again, asked := m.clicked(4, undo, 80, 24); asked != nil || again.selected().ID != "undo" {
		t.Errorf("a click on the name asked for %+v", asked)
	}
	m, asked = m.clicked(nameWidth+hostWidth+1, undo, 80, 24)
	if asked != nil || m.host != tools.Codex {
		t.Errorf("the first click in the other column asked for %+v", asked)
	}
	if _, asked = m.clicked(nameWidth+hostWidth+1, undo, 80, 24); asked == nil || asked.host != tools.Codex || asked.id != "undo" {
		t.Errorf("the second click asked for %+v", asked)
	}
}

func TestASecondClickSwitchesOnANarrowScreen(t *testing.T) {
	const undo = 2 + 2
	m, _ := press(loadedModel, "right")
	m, _ = m.clicked(nameWidth+1, undo, 50, 24)
	if _, asked := m.clicked(nameWidth+1, undo, 50, 24); asked == nil || asked.host != tools.Codex || asked.id != "undo" {
		t.Errorf("asked %+v", asked)
	}
}

func TestClicksReachTheOptions(t *testing.T) {
	m, _ := press(loadedModel, "j")
	for y, line := range strings.Split(screenText(m, 80, 24), "\n") {
		if strings.Contains(line, "Force pushes") {
			selected, asked := m.clicked(5, y, 80, 24)
			if asked != nil || selected.focus != onOptions {
				t.Fatalf("the first click asked for %+v", asked)
			}
			for y, line := range strings.Split(screenText(selected, 80, 24), "\n") {
				if strings.Contains(line, "Force pushes") {
					if _, asked = selected.clicked(5, y, 80, 24); asked == nil || asked.option != "guards.force" {
						t.Errorf("the second click asked for %+v", asked)
					}
				}
			}
			return
		}
	}
	t.Fatal("no option")
}

func TestTheColumnBeingSwitchedStaysOnANarrowScreen(t *testing.T) {
	m, _ := press(loadedModel, "j", "j")
	if text := screenText(m, 50, 24); strings.Contains(text, "Codex") {
		t.Errorf("Codex in\n%s", text)
	}
	m, _ = press(m, "tab")
	text := screenText(m, 50, 24)
	for _, want := range []string{"Codex", "needs setup", "Open /hooks"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
}

func TestTurningOnAToolAsksForWhatItNeedsFirst(t *testing.T) {
	m, asked := press(loadedModel, "end", "enter")
	if asked != nil || !strings.Contains(screenText(m, 80, 24), "Command: █") {
		t.Fatalf("asked %+v\n%s", asked, screenText(m, 80, 24))
	}
	m, asked = press(typed(m, " make test "), "enter")
	if want := (effect{option: tools.TestCommand, text: "make test", switches: true, host: tools.Claude, id: "tests", on: true}); asked == nil || *asked != want {
		t.Fatalf("asked %+v, want %+v", asked, want)
	}
	refused, _ := m.loaded(rows, errors.New("not in a Git repository")).applied(*asked, errors.New("refused"))
	if text := screenText(refused, 80, 24); !strings.Contains(text, "make test") || !strings.Contains(text, "not in a Git repository") {
		t.Errorf("after a refusal:\n%s", text)
	}
	if saved, _ := m.loaded(rows, nil).applied(*asked, nil); saved.focus != onTools {
		t.Errorf("after saving:\n%s", screenText(saved, 80, 24))
	}
	if cancelled, _ := press(refused, "esc"); cancelled.focus != onTools {
		t.Error("esc kept the form open")
	}
	setUp, asked := press(loadedModel, "right", "end", "e")
	if asked != nil || setUp.focus != onEditor || setUp.selectedOption().Key != tools.TestCommand {
		t.Fatalf("e does not open the missing option: %+v", asked)
	}
	if _, asked = press(typed(setUp, "make"), "enter"); asked == nil || asked.switches {
		t.Errorf("setting the command of a tool that is on asked for %+v", asked)
	}
}

func TestTheWebhookIsNeverShownOrClearedByAccident(t *testing.T) {
	webhook := OptionValue{tools.Option{Key: tools.NotifyWebhook, Label: "Webhook", Kind: tools.TextOption, IsRequired: true, IsSecret: true, WhenEmpty: "not set"}, "", false}
	notify := []Row{{ID: tools.Notify, Name: "Notify", IsOptional: true, Claude: HostState{State: Off}, Codex: HostState{State: NotAvailable}, Options: []OptionValue{webhook}}}
	m, _ := press(Model{host: tools.Claude}.loaded(notify, nil), "enter")
	for _, want := range []string{"Apps & integrations", "Copy link", "Webhook: █"} {
		if text := screenText(m, 80, 24); !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	m, asked := press(typed(m, "https://example.com/q"), "enter")
	if asked == nil || !strings.Contains(screenText(m, 80, 24), "Sending a test message…") {
		t.Fatalf("asked %+v", asked)
	}
	webhook.Value, webhook.IsSet = "example.com", true
	notify[0].Claude.State, notify[0].Options = On, []OptionValue{webhook}
	saved, _ := m.loaded(notify, nil).applied(*asked, nil)
	if text := screenText(saved, 80, 24); !strings.Contains(text, "Sent a test message") || !strings.Contains(text, "Webhook  example.com") {
		t.Errorf("after saving:\n%s", text)
	}
	if moved, _ := press(saved, "j"); strings.Contains(screenText(moved, 80, 24), "Sent a test message") {
		t.Error("the message hides the keys after the next key")
	}
	changing, _ := press(saved, "e", "enter")
	if changing.input != "" {
		t.Errorf("the editor starts with %q", changing.input)
	}
	if left, asked := press(changing, "enter"); asked != nil || left.focus != onOptions {
		t.Errorf("an empty address asked for %+v", asked)
	}
}

func reviewsRow(state State, accounts, repositories, effort string) Row {
	required := func(key, label, value string) OptionValue {
		return OptionValue{tools.Option{Key: key, Label: label, Kind: tools.ListOption, IsRequired: true, WhenEmpty: "not set"}, value, value != ""}
	}
	return Row{ID: tools.ReviewRequests, Name: "Review requests", IsOptional: true, IsOptionalInCodex: true, RunsAlone: true, Claude: HostState{State: state}, Codex: HostState{State: state}, Options: []OptionValue{
		required(tools.ReviewAccounts, "Accounts", accounts), required(tools.ReviewRepositories, "Repositories", repositories),
		{tools.Option{Key: tools.ReviewEffort, Label: "Effort", Kind: tools.ChoiceOption, Default: "medium", Choices: []string{"low", "medium", "high"}}, effort, effort != "medium"},
	}}
}

func TestEveryMissingOptionIsAskedBeforeTurningOn(t *testing.T) {
	m, _ := press(Model{host: tools.Claude}.loaded([]Row{reviewsRow(Off, "", "", "medium")}, nil), "enter")
	m, asked := press(typed(m, "octocat"), "enter")
	if want := (effect{option: tools.ReviewAccounts, text: "octocat"}); asked == nil || *asked != want {
		t.Fatalf("asked %+v, want %+v", asked, want)
	}
	m, _ = m.loaded([]Row{reviewsRow(Off, "octocat", "", "medium")}, nil).applied(*asked, nil)
	if text := screenText(m, 80, 24); !strings.Contains(text, "Repositories: █") {
		t.Fatalf("the second option is not asked:\n%s", text)
	}
	m, asked = press(typed(m, "example/*"), "enter")
	if want := (effect{option: tools.ReviewRepositories, text: "example/*", switches: true, host: tools.Claude, id: tools.ReviewRequests, on: true}); asked == nil || *asked != want {
		t.Fatalf("asked %+v, want %+v", asked, want)
	}
	if m, _ = m.loaded([]Row{reviewsRow(On, "octocat", "example/*", "medium")}, nil).applied(*asked, nil); m.focus != onTools {
		t.Errorf("after switching on:\n%s", screenText(m, 80, 24))
	}
}

func TestAChoiceShowsAllValuesAndEnterTakesTheNext(t *testing.T) {
	for effort, next := range map[string]string{"medium": "high", "high": "low"} {
		m, asked := press(Model{host: tools.Claude}.loaded([]Row{reviewsRow(On, "octocat", "example/*", effort)}, nil), "e", "end")
		text := screenText(m, 80, 24)
		if asked != nil || !strings.Contains(text, "● "+effort) || !strings.Contains(text, "○ "+next) || !strings.Contains(text, "enter use "+next) {
			t.Errorf("%s:\n%s", effort, text)
		}
		if _, asked = press(m, "enter"); asked == nil || asked.option != tools.ReviewEffort || asked.text != next {
			t.Errorf("%s: asked %+v", effort, asked)
		}
	}
}

func TestAToolOfItsOwnNamesNoAgent(t *testing.T) {
	m := Model{host: tools.Codex}.loaded([]Row{reviewsRow(On, "octocat", "example/*", "medium")}, nil)
	if text := screenText(m, 80, 24); !strings.Contains(text, "turn off") || strings.Contains(text, "turn off in") {
		t.Errorf("footer:\n%s", text)
	}
	m, _ = press(m, "enter")
	if text := screenText(m, 80, 24); strings.Contains(text, "plugins") {
		t.Errorf("while switching:\n%s", text)
	}
}

func TestTheChosenValueStaysVisibleWhenNarrow(t *testing.T) {
	m, _ := press(Model{host: tools.Claude}.loaded([]Row{reviewsRow(On, "octocat", "example/*", "high")}, nil), "e", "end")
	for _, width := range []int{28, 32, 46} {
		if text := screenText(m, width, 24); !strings.Contains(text, "● high") {
			t.Errorf("%d columns:\n%s", width, text)
		}
	}
}

func TestAFailureToSaveIsShownAtEverySize(t *testing.T) {
	reviews := []Row{reviewsRow(On, "octocat", "example/*", "high")}
	m, _ := press(Model{host: tools.Claude}.loaded(reviews, nil), "e", "end")
	m = m.loaded(reviews, errors.New("disk full"))
	for _, height := range []int{8, 14, 24} {
		if text := screenText(m, 80, height); strings.Count(text, "disk full") != 1 || !strings.Contains(text, "● high") {
			t.Errorf("%d rows:\n%s", height, text)
		}
	}
}
