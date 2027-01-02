package tools

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const (
	StatuslinePreset         = "statusline.preset"
	StatuslineItems          = "statusline.items"
	StatuslineStyle          = "statusline.style"
	StatuslineSeparator      = "statusline.separator"
	StatuslineTheme          = "statusline.theme"
	StatuslineColors         = "statusline.colors"
	StatuslineIcons          = "statusline.icons"
	StatuslineLabels         = "statusline.labels"
	StatuslineBar            = "statusline.bar"
	StatuslineBarWidth       = "statusline.bar-width"
	StatuslineResets         = "statusline.resets"
	StatuslineAmber          = "statusline.amber"
	StatuslineRed            = "statusline.red"
	StatuslineFolder         = "statusline.folder"
	StatuslineClock          = "statusline.clock"
	StatuslineText           = "statusline.text"
	StatuslineCommand        = "statusline.command"
	StatuslineCommandSeconds = "statusline.command-seconds"
	StatuslineHunkyard       = "statusline.hunkyard"
)

// CustomPreset is what the preset reads when the options fit none.
const CustomPreset = "custom"

// The items that arrange the others instead of showing something.
const (
	SecondLine = "line-2"
	ThirdLine  = "line-3"
	RightEdge  = "right"
)

// StatuslineItemChoices is every item of the status line, in the order of the list.
var StatuslineItemChoices = []Choice{
	{"hunkyard", "your rules, what waits and when maintenance runs"},
	{"model", "the model"},
	{"effort", "how long the model thinks"},
	{"fast", "when fast mode is on"},
	{"output-style", "the output style, unless it is the default"},
	{"vim", "the mode of the vim keys"},
	{"agent", "the agent of the session"},
	{"session", "the name of the session"},
	{"version", "the version of Claude Code"},
	{"folder", "the folder you are in"},
	{"repository", "owner and name on GitHub or GitLab"},
	{"branch", "the Git branch"},
	{"changes", "files staged, changed, new and in conflict"},
	{"sync", "commits ahead of and behind the remote"},
	{"worktree", "the Git worktree"},
	{"pull-request", "its number and review"},
	{"context", "how full the context window is"},
	{"tokens", "tokens in the context window"},
	{"five-hours", "the five-hour limit"},
	{"week", "the weekly limit"},
	{"spend-limit", "the spend limit of your company's gateway"},
	{"cost", "the session's cost, by estimate"},
	{"cost-rate", "the cost for each hour"},
	{"cache", "how much of the prompt came from the cache"},
	{"lines", "lines added and removed"},
	{"duration", "how long the session has lasted"},
	{"clock", "the time"},
	{"text", "a text of your own"},
	{"command", "what a command of your own prints"},
	{SecondLine, "what follows goes on a second line"},
	{ThirdLine, "what follows goes on a third line"},
	{RightEdge, "what follows goes to the right edge"},
}

type statuslinePreset struct {
	Choice
	options map[string]string
}

var statuslinePresets = []statuslinePreset{
	{Choice{"hunkyard", "only Hunkyard's part"}, nil},
	{Choice{"essentials", "model, folder, branch and context"}, map[string]string{
		StatuslineItems: "model, effort, folder, branch, changes, context, hunkyard", StatuslineTheme: "terminal"}},
	{Choice{"limits", "bars for the context and your limits"}, map[string]string{
		StatuslineItems: "model, context, five-hours, week, cost, hunkyard", StatuslineTheme: "terminal", StatuslineBar: "blocks", StatuslineResets: optionOn}},
	{Choice{"git", "branch, changes and pull request"}, map[string]string{
		StatuslineItems: "folder, branch, changes, sync, lines, pull-request, hunkyard", StatuslineTheme: "terminal", StatuslineSeparator: "dot"}},
	{Choice{"two-lines", "nearly everything, on two lines"}, map[string]string{
		StatuslineItems: "model, effort, folder, branch, changes, sync, pull-request, right, duration, line-2, context, five-hours, week, cost, cache, hunkyard",
		StatuslineTheme: "catppuccin", StatuslineBar: "line", StatuslineResets: optionOn}},
	{Choice{"pills", "coloured blocks, any font"}, map[string]string{
		StatuslineItems: "model, folder, branch, context, five-hours, hunkyard", StatuslineTheme: "nord", StatuslineStyle: "pills"}},
	{Choice{"powerline", "arrows and icons, needs a Nerd Font"}, map[string]string{
		StatuslineItems: "model, folder, branch, changes, context, five-hours, hunkyard", StatuslineTheme: "tokyo-night", StatuslineStyle: "powerline", StatuslineIcons: "nerd-font", StatuslineLabels: optionOff}},
}

var statuslineThemes = []Choice{
	{"none", "colours only a figure that runs high"},
	{"terminal", "the colours of your terminal"},
	{"catppuccin", "for a dark background"},
	{"latte", "Catppuccin for a light background"},
	{"dracula", "for a dark background"},
	{"gruvbox", "for a dark background"},
	{"nord", "for a dark background"},
	{"rose-pine", "for a dark background"},
	{"tokyo-night", "for a dark background"},
}

// presetOptions are the ones a preset decides. Your own text, command, colours
// and limits stay when you choose another.
var presetOptions = []string{StatuslineItems, StatuslineStyle, StatuslineSeparator, StatuslineTheme, StatuslineIcons, StatuslineLabels, StatuslineBar, StatuslineResets}

func statuslinePresetChoices() []Choice {
	var choices []Choice
	for _, preset := range statuslinePresets {
		choices = append(choices, preset.Choice)
	}
	return choices
}

var statuslineOptions = []Option{
	{Key: StatuslinePreset, Label: "Preset", Kind: TextOption, HasPicker: true, Listed: statuslinePresetChoices(), Default: "hunkyard", Help: "A ready-made line to start from. It replaces the items and the look, and keeps your own text, command and colours."},
	{Key: StatuslineItems, Label: "Items", Kind: ListOption, HasPicker: true, Listed: StatuslineItemChoices, IsOrdered: true, Default: "hunkyard", Help: "What the line shows, in order. One that has nothing to say is left out. When the terminal is too narrow, the last ones go first."},
	{Key: StatuslineStyle, Label: "Style", Kind: ChoiceOption, Default: "plain", Choices: []string{"plain", "pills", "powerline"}, Help: "Plain text, coloured blocks, or blocks joined by arrows, which need a Nerd Font or a Powerline font."},
	{Key: StatuslineSeparator, Label: "Separator", Kind: ChoiceOption, Default: "bar", Choices: []string{"bar", "dot", "slash", "arrow", "space"}, Help: "What stands between two items in the plain style."},
	{Key: StatuslineTheme, Label: "Theme", Kind: TextOption, HasPicker: true, Listed: statuslineThemes, Default: "none", Help: "The colours of the line."},
	{Key: StatuslineColors, Label: "Colours", Kind: ListOption, WhenEmpty: "those of the theme", Help: "Your own colour for an item, separated by commas: model=cyan, branch=#8ccf7e. Names are red, green, yellow, blue, magenta, cyan, white and gray."},
	{Key: StatuslineIcons, Label: "Icons", Kind: ChoiceOption, Default: "none", Choices: []string{"none", "emoji", "nerd-font"}, Help: "A picture before each item. nerd-font needs such a font in your terminal."},
	{Key: StatuslineLabels, Label: "Labels", Kind: SwitchOption, Default: optionOn, Help: "The word before a figure, such as context in context 42%."},
	{Key: StatuslineBar, Label: "Bar", Kind: ChoiceOption, Default: "none", Choices: []string{"none", "blocks", "line", "dots", "ascii"}, Help: "Draw the context and the limits as a bar too."},
	{Key: StatuslineBarWidth, Label: "Bar width", Kind: NumberOption, Default: "8", Unit: "columns", Low: 4, High: 30, Help: "How wide a bar is, from 4 to 30 columns."},
	{Key: StatuslineResets, Label: "Time to reset", Kind: SwitchOption, Default: optionOff, Help: "How long until a limit starts over, after its figure."},
	{Key: StatuslineAmber, Label: "Amber from", Kind: NumberOption, Default: "75", Unit: "%", Low: 1, High: 100, Help: "From when the context or a limit turns amber, also in Usage figures."},
	{Key: StatuslineRed, Label: "Red from", Kind: NumberOption, Default: "90", Unit: "%", Low: 1, High: 100, Help: "From when the context or a limit turns red, also in Usage figures."},
	{Key: StatuslineFolder, Label: "Folder", Kind: ChoiceOption, Default: "name", Choices: []string{"name", "short", "full"}, Help: "Only its name, the path with its parents cut to a letter, or the whole path."},
	{Key: StatuslineClock, Label: "Clock", Kind: ChoiceOption, Default: "24h", Choices: []string{"24h", "12h"}, Help: "How the item clock writes the time."},
	{Key: StatuslineText, Label: "Your text", Kind: TextOption, WhenEmpty: "not set", Help: "What the item text shows."},
	{Key: StatuslineCommand, Label: "Your command", Kind: TextOption, WhenEmpty: "not set", Help: "The item command shows the first line this prints, such as kubectl config current-context. It runs in the folder of the session, for at most 10 seconds."},
	{Key: StatuslineCommandSeconds, Label: "Run it every", Kind: NumberOption, Default: "30", Unit: "seconds", Low: 2, High: 3600, Help: "How long what your command printed is shown before it runs again, from 2 to 3600 seconds."},
	{Key: StatuslineHunkyard, Label: "Hunkyard's part", Kind: ChoiceOption, Default: "full", Choices: []string{"full", "short"}, Help: "full adds when maintenance and polish run next."},
}

func (s Switches) statuslinePreset() string {
	for _, preset := range statuslinePresets {
		if !slices.ContainsFunc(presetOptions, func(key string) bool {
			option, _ := FindOption(key)
			want, isSet := preset.options[key]
			if !isSet {
				want = option.Default
			}
			return s.Option(key) != want
		}) {
			return preset.Value
		}
	}
	return CustomPreset
}

// WithStatuslinePreset leaves s as it is. An unknown preset changes nothing.
func (s Switches) WithStatuslinePreset(name string) Switches {
	at := slices.IndexFunc(statuslinePresets, func(preset statuslinePreset) bool { return preset.Value == name })
	if at < 0 {
		return s
	}
	options := maps.Clone(s.Options)
	if options == nil {
		options = map[string]string{}
	}
	for _, key := range presetOptions {
		delete(options, key)
	}
	maps.Copy(options, statuslinePresets[at].options)
	s.Options = options
	return s
}

// ColorNames are those of the terminal, in the order of their codes from 31.
var ColorNames = []string{"red", "green", "yellow", "blue", "magenta", "cyan", "white"}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// checkColor refuses what is not ITEM=COLOUR.
func checkColor(text string) error {
	item, color, _ := strings.Cut(text, "=")
	isItem := func(choice Choice) bool { return choice.Value == item }
	switch {
	case !slices.ContainsFunc(StatuslineItemChoices, isItem):
		return fmt.Errorf("%s does not start with an item and =, as in model=cyan", text)
	case color != "gray" && !slices.Contains(ColorNames, color) && !hexColor.MatchString(color):
		return fmt.Errorf("%q is not a colour: use #rrggbb, gray, %s", color, strings.Join(ColorNames, ", "))
	}
	return nil
}
