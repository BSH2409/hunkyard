package toolstui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/statusline"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

var (
	accountChoices    = []tools.Choice{{Value: "octocat"}, {Value: "octocat-work"}, {Value: "mona", Detail: "needs gh auth login"}}
	repositoryChoices = []tools.Choice{{Value: "octocat/*", Detail: "everything there, 1 repository now"}, {Value: "example/*", Detail: "everything there, 2 repositories now"}, {Value: "octocat/shop"}, {Value: "example/cart"}, {Value: "example/site"}}
)

func pickedRow(state State, accounts, repositories string) Row {
	row := reviewsRow(state, accounts, repositories, "medium")
	row.Options[0].HasPicker, row.Options[1].HasPicker = true, true
	return row
}

// repositoryPicker is open with example/* saved.
func repositoryPicker(t *testing.T) Model {
	t.Helper()
	m, asked := press(Model{host: tools.Claude}.loaded([]Row{pickedRow(On, "octocat", "example/*")}, nil), "e", "down", "enter")
	if asked == nil || asked.choicesFor != tools.ReviewRepositories {
		t.Fatalf("asked %+v", asked)
	}
	return m.listed(repositoryChoices, nil)
}

func search(m Model, text string) Model {
	for _, r := range text {
		m, _ = m.handled(termui.Key{Rune: r}, 80, 24)
	}
	return m
}

func TestTurningOnPicksAccountsAndThenRepositories(t *testing.T) {
	m, asked := press(Model{host: tools.Claude}.loaded([]Row{pickedRow(Off, "", "")}, nil), "enter")
	if asked == nil || asked.choicesFor != tools.ReviewAccounts || !strings.Contains(screenText(m, 80, 24), "Reading your accounts") {
		t.Fatalf("asked %+v\n%s", asked, screenText(m, 80, 24))
	}
	// Every account that is signed in is picked to begin with.
	m, asked = press(m.listed(accountChoices, nil), "enter")
	if want := (effect{option: tools.ReviewAccounts, text: "octocat, octocat-work"}); asked == nil || *asked != want {
		t.Fatalf("asked %+v, want %+v", asked, want)
	}
	m, asked = m.loaded([]Row{pickedRow(Off, "octocat, octocat-work", "")}, nil).applied(*asked, nil)
	if asked == nil || asked.choicesFor != tools.ReviewRepositories {
		t.Fatalf("asked %+v", asked)
	}
	m = m.listed(repositoryChoices, nil)
	if m, asked = press(m, "enter"); asked != nil || !strings.Contains(screenText(m, 80, 24), "Pick at least one") {
		t.Fatalf("asked %+v\n%s", asked, screenText(m, 80, 24))
	}
	m, asked = press(m, " ", "down", "down", "down", " ", "enter")
	if want := (effect{option: tools.ReviewRepositories, text: "octocat/*, example/cart", switches: true, host: tools.Claude, id: tools.ReviewRequests, on: true}); asked == nil || *asked != want {
		t.Fatalf("asked %+v, want %+v", asked, want)
	}
	if m, asked = m.loaded([]Row{pickedRow(On, "octocat", "octocat/*")}, nil).applied(*asked, nil); m.focus != onTools || asked != nil {
		t.Errorf("after switching on:\n%s", screenText(m, 80, 24))
	}
}

func TestAnOwnerIncludesItsRepositories(t *testing.T) {
	m := repositoryPicker(t)
	text := screenText(m, 80, 24)
	for _, line := range []string{"[ ] octocat/*", "[x] example/*", "[ ] octocat/shop", "[x] example/cart", "1 picked"} {
		if !strings.Contains(text, line) {
			t.Errorf("no %q in\n%s", line, text)
		}
	}
	m, _ = press(m, "end", " ")
	if !strings.Contains(screenText(m, 80, 24), "Already in example/*") {
		t.Errorf("screen:\n%s", screenText(m, 80, 24))
	}
	// A repository picked before its owner is not saved twice.
	m, _ = press(m, "home", "down", " ", "end", " ", "home", "down", " ")
	if _, asked := press(m, "enter"); asked == nil || asked.text != "example/*" {
		t.Errorf("asked %+v", asked)
	}
}

func TestTypingSearchesTheList(t *testing.T) {
	m := search(repositoryPicker(t), "SHOPq")
	if text := screenText(m, 80, 24); !strings.Contains(text, "Nothing has that in its name") {
		t.Errorf("screen:\n%s", text)
	}
	m, _ = press(m, "backspace")
	if text := screenText(m, 80, 24); !strings.Contains(text, "octocat/shop") || strings.Contains(text, "example/cart") {
		t.Errorf("screen:\n%s", text)
	}
	m, _ = press(m, " ", "esc")
	if m.focus != onPicker || m.picker.search != "" {
		t.Fatal("the first esc does not clear the search")
	}
	if _, asked := press(m, "enter"); asked == nil || asked.text != "example/*, octocat/shop" {
		t.Errorf("asked %+v", asked)
	}
	if m, _ = press(m, "esc"); m.focus != onOptions {
		t.Error("the second esc does not leave the list")
	}
}

func TestARepositoryThatIsNotListedCanBeAdded(t *testing.T) {
	m := search(repositoryPicker(t), "elsewhere/tool")
	if !strings.Contains(screenText(m, 80, 24), "Add elsewhere/tool") {
		t.Fatalf("screen:\n%s", screenText(m, 80, 24))
	}
	if _, asked := press(m, " ", "enter"); asked == nil || asked.text != "elsewhere/tool, example/*" {
		t.Errorf("asked %+v", asked)
	}
}

func TestASavedValueThatIsNotListedStays(t *testing.T) {
	m, _ := press(Model{host: tools.Claude}.loaded([]Row{pickedRow(On, "octocat", "gone/tool, Example/*")}, nil), "e", "down", "enter")
	if _, asked := press(m.listed(repositoryChoices, nil), "enter"); asked == nil || asked.text != "gone/tool, example/*" {
		t.Errorf("asked %+v", asked)
	}
}

func TestWithoutAListTheValueIsTyped(t *testing.T) {
	m, _ := press(Model{host: tools.Claude}.loaded([]Row{pickedRow(On, "octocat", "example/*")}, nil), "e", "down", "enter")
	m = m.listed(nil, errors.New("GitHub cannot be reached"))
	if text := screenText(m, 80, 24); m.focus != onEditor || !strings.Contains(text, "GitHub cannot be reached") || !strings.Contains(text, "Repositories: example/*") {
		t.Errorf("screen:\n%s", text)
	}
}

func TestOneClickPicks(t *testing.T) {
	m := repositoryPicker(t)
	for y, line := range strings.Split(screenText(m, 80, 24), "\n") {
		if at := strings.Index(line, "[ ] octocat/shop"); at >= 0 {
			m, _ = m.handled(termui.Key{Mouse: &termui.Mouse{X: at, Y: y}}, 80, 24)
		}
	}
	if values := strings.Join(m.picker.values(), " "); values != "example/* octocat/shop" {
		t.Errorf("picked %q", values)
	}
	if m, _ = m.handled(termui.Key{Mouse: &termui.Mouse{Wheel: 1}}, 80, 24); m.picker.cursor != 4 {
		t.Errorf("the wheel moved to %d", m.picker.cursor)
	}
}

func TestThePickerFitsEveryScreen(t *testing.T) {
	var many []tools.Choice
	for number := range 80 {
		many = append(many, tools.Choice{Value: fmt.Sprintf("a-long-organization-name/repository-%d", number)})
	}
	m, _ := press(repositoryPicker(t).listed(append(repositoryChoices, many...), nil), "end")
	m.failure = "octocat-work: signed out"
	for _, size := range [][2]int{{120, 32}, {80, 24}, {46, 22}, {32, 14}, {80, 10}} {
		text := screenText(m, size[0], size[1])
		if lines := strings.Split(text, "\n"); len(lines) != size[1] || !strings.Contains(text, "▸ [ ] a-long-organ") || !strings.Contains(text, "Search") || !strings.Contains(text, "signed out") {
			t.Errorf("%v, %d lines:\n%s", size, len(lines), text)
		}
		for _, line := range strings.Split(text, "\n") {
			if termui.TextWidth(line) > size[0] {
				t.Errorf("%v: too wide: %q", size, line)
			}
		}
	}
}

func modelPicker(t *testing.T, saved string) Model {
	t.Helper()
	row := pickedRow(On, "octocat", "example/*")
	row.Options = append(row.Options, OptionValue{tools.Option{Key: tools.ReviewModel, Label: "Model", Help: "The model that reviews.", Kind: tools.TextOption, HasPicker: true, WhenEmpty: "gpt-a (default)"}, saved, saved != ""})
	m, asked := press(Model{host: tools.Claude}.loaded([]Row{row}, nil), "e", "end", "enter")
	if asked == nil || asked.choicesFor != tools.ReviewModel {
		t.Fatalf("asked %+v", asked)
	}
	return m.listed([]tools.Choice{{Value: "gpt-a", Detail: "default"}, {Value: "gpt-b", Detail: "Faster."}, {Value: "gpt-c"}}, nil)
}

func TestOneModelIsChosenFromTheList(t *testing.T) {
	m := modelPicker(t, "")
	text := screenText(m, 80, 24)
	if !strings.Contains(text, "▸ ● gpt-a  default") || !strings.Contains(text, "○ gpt-b  Faster.") || strings.Contains(text, "picked") {
		t.Errorf("screen:\n%s", text)
	}
	if _, asked := press(m, "down", "enter"); asked == nil || *asked != (effect{option: tools.ReviewModel, text: "gpt-b"}) {
		t.Errorf("asked %+v", asked)
	}
	// The list opens on the model in use, also when it is not listed.
	if m = modelPicker(t, "gpt-c"); !strings.Contains(screenText(m, 80, 24), "▸ ● gpt-c") {
		t.Errorf("screen:\n%s", screenText(m, 80, 24))
	}
	if m = modelPicker(t, "gpt-old"); !strings.Contains(screenText(m, 80, 24), "▸ ● gpt-old") {
		t.Errorf("screen:\n%s", screenText(m, 80, 24))
	}
	if _, asked := press(search(m, "gpt-x"), "enter"); asked == nil || asked.text != "gpt-x" {
		t.Errorf("asked %+v", asked)
	}
}

func TestTheSecondClickUsesTheModel(t *testing.T) {
	m := modelPicker(t, "")
	var asked *effect
	for range 2 {
		if asked != nil {
			t.Fatal("the first click already saved")
		}
		for y, line := range strings.Split(screenText(m, 80, 24), "\n") {
			if at := strings.Index(line, "○ gpt-b"); at >= 0 {
				m, asked = m.handled(termui.Key{Mouse: &termui.Mouse{X: at, Y: y}}, 80, 24)
				break
			}
		}
	}
	if asked == nil || asked.text != "gpt-b" {
		t.Errorf("asked %+v", asked)
	}
}

func TestAPastedSpaceChoosesNothing(t *testing.T) {
	m := modelPicker(t, "")
	var asked *effect
	for _, r := range " gpt-c" {
		if m, asked = m.handled(termui.Key{Rune: r, Pasted: true}, 80, 24); asked != nil {
			t.Fatalf("asked %+v", asked)
		}
	}
	if _, asked = press(m, "enter"); asked == nil || asked.text != "gpt-c" {
		t.Errorf("asked %+v", asked)
	}
}

// statuslineRow has the real options, at their defaults but for those in set.
func statuslineRow(set map[string]string) Row {
	settings := tools.Switches{Options: set}
	row := Row{ID: tools.Statusline, Name: "Status line", Claude: HostState{State: AlwaysOn}, Codex: HostState{State: NotAvailable}}
	for _, option := range tools.Find(tools.Statusline).Options {
		row.Options = append(row.Options, OptionValue{option, settings.Option(option.Key), settings.IsOptionSet(option.Key)})
	}
	return row
}

func statuslineModel(set map[string]string) Model {
	return Model{host: tools.Claude}.loaded([]Row{statuslineRow(set)}, nil)
}

func lastLines(m Model, width, height, count int) string {
	lines := strings.Split(screenText(m, width, height), "\n")
	return strings.Join(lines[len(lines)-1-count:len(lines)-1], "\n")
}

func TestItemsKeepTheOrderTheUserGivesThem(t *testing.T) {
	m, asked := press(statuslineModel(map[string]string{tools.StatuslineItems: "model, branch, cost"}), "e", "down", "enter")
	if asked != nil || m.focus != onPicker {
		t.Fatalf("asked %+v", asked)
	}
	m = search(m, "cost")
	m, _ = press(m, "left")
	if got := lastLines(m, 120, 30, 1); !strings.Contains(got, "Opus 5.6 │ $3.20 │ main") {
		t.Errorf("the preview does not follow: %q", got)
	}
	m, _ = press(m, "left", "left", "esc")
	m = search(m, "folder")
	if text := screenText(m, 120, 30); !strings.Contains(text, "Not on your line") || !strings.Contains(text, "+ folder") || strings.Contains(text, "earlier") {
		t.Errorf("before picking:\n%s", text)
	}
	m, _ = press(m, " ")
	if text := screenText(m, 120, 30); !strings.Contains(text, " 4. folder") || !strings.Contains(text, "earlier") {
		t.Errorf("after picking:\n%s", text)
	}
	m, _ = press(m, "esc")
	m, _ = press(search(m, "model"), " ")
	if _, asked = press(m, "enter"); asked == nil || asked.option != tools.StatuslineItems || asked.text != "cost, branch, folder" {
		t.Errorf("asked %+v", asked)
	}
}

func TestAListOfFixedValuesTakesNoOther(t *testing.T) {
	m, _ := press(statuslineModel(nil), "e", "down", "enter")
	if text := screenText(search(m, "a/b"), 120, 30); strings.Contains(text, "Add a/b") {
		t.Errorf("offers an unknown item:\n%s", text)
	}
	m, _ = press(statuslineModel(nil), "e", "enter")
	m = search(m, "weather")
	if _, asked := press(m, "enter"); asked != nil || strings.Contains(screenText(m, 120, 30), "not in this list") {
		t.Errorf("offers an unknown preset: %+v", asked)
	}
}

func TestThePreviewShowsWhatIsAboutToBeChosen(t *testing.T) {
	m := statuslineModel(nil)
	if got := lastLines(m, 120, 34, 1); !strings.Contains(got, "◆ Hunkyard: 12 rules") {
		t.Errorf("at first: %q", got)
	}
	m, _ = press(m, "e", "enter", "end", "up", "up", "up")
	if text := screenText(m, 120, 34); !strings.Contains(text, "▸ ○ git") || !strings.Contains(lastLines(m, 120, 34, 1), "shop · main · ✓2 ~3 ?1") {
		t.Errorf("over a preset:\n%s", text)
	}
	if _, asked := press(m, "enter"); asked == nil || asked.option != tools.StatuslinePreset || asked.text != "git" {
		t.Errorf("asked %+v", asked)
	}
	mine := statuslineModel(map[string]string{tools.StatuslineItems: "text, model"})
	mine.focus, mine.option = onOptions, slices.IndexFunc(mine.options(), func(option OptionValue) bool { return option.Key == tools.StatuslineText })
	mine, _ = press(mine, "enter")
	if got := lastLines(typed(mine, "hello"), 120, 34, 1); !strings.Contains(got, "hello │ Opus 5.6") {
		t.Errorf("while typing: %q", got)
	}
}

func TestTheStatusLineFitsEveryTerminal(t *testing.T) {
	two := map[string]string{tools.StatuslineItems: "model, folder, right-edge, clock, second-line, context, third-line, cost, hunkyard", tools.StatuslineStyle: "powerline"}
	options, _ := press(statuslineModel(two), "e")
	items, _ := press(options, "down", "enter")
	toColor, _ := press(options, "down", "down", "down", "enter")
	colors, _ := press(toColor, "enter")
	for name, m := range map[string]Model{"tools": statuslineModel(two), "options": options, "items": items, "items to colour": toColor, "colours": colors} {
		for _, size := range [][2]int{{400, 100}, {100, 30}, {99, 30}, {80, 24}, {60, 18}, {40, 12}, {20, 4}, {3, 2}, {1, 1}} {
			lines := strings.Split(screenText(m, size[0], size[1]), "\n")
			if len(lines) != size[1] {
				t.Errorf("%s %v: %d lines", name, size, len(lines))
			}
			for _, line := range lines {
				if termui.TextWidth(line) > size[0] {
					t.Errorf("%s %v: %q", name, size, line)
				}
			}
		}
	}
}

func optionNamed(t *testing.T, m Model, key string) Model {
	t.Helper()
	m.focus, m.option = onOptions, slices.IndexFunc(m.options(), func(option OptionValue) bool { return option.Key == key })
	if m.option < 0 {
		t.Fatalf("%s is not shown", key)
	}
	return m
}

func TestOptionsWithoutEffectAreNotShown(t *testing.T) {
	for _, test := range []struct {
		set           map[string]string
		shown, hidden []string
	}{
		{nil, []string{"Look", "Separator", "Speed", "Animation of Hunkyard's text"}, []string{"Bar", "Time left", "Your text", "Your command", "Clock", "Folder"}},
		{map[string]string{tools.StatuslineItems: "text, clock, week", tools.StatuslineBar: "dots", tools.StatuslineStyle: "pills"}, []string{"Bar width", "Your text", "Clock"}, []string{"Separator", "Hunkyard's text", "Speed", "Animation"}},
		{map[string]string{tools.StatuslineAnimation: "off"}, []string{"Animation "}, []string{"Speed", "Rules used"}},
	} {
		m, _ := press(statuslineModel(test.set), "e")
		text := screenText(m, 120, 50)
		for _, label := range test.shown {
			if !strings.Contains(text, label) {
				t.Errorf("%v: no %s in\n%s", test.set, label, text)
			}
		}
		for _, label := range test.hidden {
			if strings.Contains(text, "  "+label) {
				t.Errorf("%v: %s in\n%s", test.set, label, text)
			}
		}
	}
}

func TestAColourIsPickedForEachItem(t *testing.T) {
	set := map[string]string{tools.StatuslineItems: "model, second-line, effort", tools.StatuslineColors: "model=#8ccf7e"}
	m, _ := press(optionNamed(t, statuslineModel(set), tools.StatuslineColors), "enter")
	text := screenText(m, 120, 40)
	if !strings.Contains(text, "■ model   #8ccf7e") || !strings.Contains(text, "effort  the theme's colour") || strings.Contains(text, "second line") {
		t.Errorf("the items:\n%s", text)
	}
	m, _ = press(m, "down", "enter")
	if text := screenText(m, 120, 40); !strings.Contains(text, "The colour of effort") || !strings.Contains(text, "● ") {
		t.Errorf("the colours:\n%s", text)
	}
	picked, asked := press(search(m, "gray"), "enter")
	if asked == nil || asked.text != "model=#8ccf7e, effort=gray" {
		t.Fatalf("asked %+v", asked)
	}
	set[tools.StatuslineColors] = asked.text
	picked, _ = picked.loaded([]Row{statuslineRow(set)}, nil).applied(*asked, nil)
	if text := screenText(picked, 120, 40); !strings.Contains(text, "▸ ■ effort  gray") {
		t.Errorf("afterwards:\n%s", text)
	}
	if _, asked = press(search(m, "ff8800"), "enter"); asked == nil || asked.text != "model=#8ccf7e, effort=#ff8800" {
		t.Errorf("typed: %+v", asked)
	}
	if _, asked = press(search(m, "puce"), "enter"); asked != nil {
		t.Errorf("an unknown colour: %+v", asked)
	}
	back, _ := press(m, "esc")
	if back, _ = press(back, "up", "enter"); back.picker.chosen() != "#8ccf7e" {
		t.Errorf("the cursor is on %q", back.picker.chosen())
	}
	if _, asked = press(back, "home", "enter"); asked == nil || asked.text != "" {
		t.Errorf("the theme's colour: %+v", asked)
	}
}

func TestAnOptionThatIsAColourIsPicked(t *testing.T) {
	m, _ := press(optionNamed(t, statuslineModel(nil), tools.StatuslineBlockedColor), "enter")
	if _, asked := press(search(m, "#00FF88"), "enter"); asked == nil || asked.text != "#00ff88" {
		t.Errorf("asked %+v", asked)
	}
}

func TestNumbersChangeWithoutTyping(t *testing.T) {
	m := optionNamed(t, statuslineModel(map[string]string{tools.StatuslineItems: "context"}), tools.StatuslineAmber)
	if _, asked := press(m, "+"); asked == nil || asked.text != "80" {
		t.Errorf("+ asked %+v", asked)
	}
	if _, asked := press(m, "-"); asked == nil || asked.text != "70" {
		t.Errorf("- asked %+v", asked)
	}
	full := optionNamed(t, statuslineModel(map[string]string{tools.StatuslineItems: "context", tools.StatuslineAmber: "100"}), tools.StatuslineAmber)
	if _, asked := press(full, "+"); asked != nil {
		t.Errorf("above the highest: %+v", asked)
	}
}

func TestEnterOpensTheOptionsOfAToolThatIsAlwaysOn(t *testing.T) {
	if m, asked := press(statuslineModel(nil), "enter"); asked != nil || m.focus != onOptions {
		t.Errorf("asked %+v", asked)
	}
}

func TestAnAddedItemLeavesTheCursorOnTheNext(t *testing.T) {
	m, _ := press(optionNamed(t, statuslineModel(nil), tools.StatuslineItems), "enter", "down", " ", " ")
	if got := strings.Join(m.picker.values(), ", "); got != "hunkyard, model, effort" || m.picker.atCursor() != "model-effort" {
		t.Errorf("%s, and the cursor is on %s", got, m.picker.atCursor())
	}
}

func TestAnItemOfYoursSaysWhereToWriteIt(t *testing.T) {
	set := map[string]string{tools.StatuslineItems: "model, text"}
	m, _ := statuslineModel(set).applied(effect{option: tools.StatuslineItems, text: "model, text"}, nil)
	if text := screenText(m, 120, 40); !strings.Contains(text, "Now write it under Details, in Your text") {
		t.Errorf("no next step:\n%s", text)
	}
}

func TestThePreviewMovesOnlyForTheAnimation(t *testing.T) {
	m := statuslineModel(map[string]string{tools.StatuslineAnimationSpeed: "fast"})
	for key, want := range map[string][]statusline.Motion{
		tools.StatuslineItems:           nil,
		tools.StatuslineAnimationSpeed:  {statusline.Sweep, statusline.Tick, statusline.Flash},
		tools.StatuslineCorrectionColor: {statusline.Tick},
	} {
		if got := optionNamed(t, m, key).motions(); !slices.Equal(got, want) {
			t.Errorf("%s moves %v", key, got)
		}
	}
	if got := optionNamed(t, statuslineModel(map[string]string{tools.StatuslineAnimation: "off"}), tools.StatuslineAnimation).motions(); got != nil {
		t.Errorf("off moves %v", got)
	}
	correction := optionNamed(t, m, tools.StatuslineCorrectionColor)
	correction.preview.frame = 6
	if got := lastLines(correction, 120, 44, 1); !strings.Contains(got, "5 pending") {
		t.Errorf("after the number went up: %q", got)
	}
	if correction, _ = press(correction, "down"); correction.preview.frame != 0 {
		t.Error("another option does not start over")
	}
}

func TestThePreviewShowsWhatTheCommandPrints(t *testing.T) {
	m := statuslineModel(map[string]string{tools.StatuslineItems: "command", tools.StatuslineCommand: "date"})
	if got := m.commandToRun(); got != "date" {
		t.Errorf("runs %q", got)
	}
	m.preview.command, m.preview.commandText = "date", "Saturday"
	if got := lastLines(m, 120, 44, 1); m.commandToRun() != "" || !strings.Contains(got, "Saturday") {
		t.Errorf("runs %q, shows %q", m.commandToRun(), got)
	}
}

func TestThePreviewFollowsTheUsageFigures(t *testing.T) {
	usage := Row{ID: tools.Usage, Name: "Usage figures", IsOptional: true, Claude: HostState{State: On}}
	for _, option := range tools.Find(tools.Usage).Options {
		usage.Options = append(usage.Options, OptionValue{option, option.Default, false})
	}
	m := Model{host: tools.Claude}.loaded([]Row{statuslineRow(nil), usage}, nil)
	at := optionNamed(t, m, tools.StatuslineAmber)
	if got := lastLines(at, 120, 44, 1); !strings.Contains(got, "context 75%  5h 90%") {
		t.Errorf("at the limits: %q", got)
	}
	m, _ = press(m, "down")
	if got := lastLines(m, 120, 44, 1); !strings.Contains(got, "context 42%  5h 78%") {
		t.Errorf("on Usage figures: %q", got)
	}
	m.rows[1].Claude.State = Off
	if got := lastLines(m, 120, 44, 1); strings.Contains(got, "context") {
		t.Errorf("switched off: %q", got)
	}
}
