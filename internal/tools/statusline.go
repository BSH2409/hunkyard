package tools

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const (
	StatuslinePreset          = "statusline.preset"
	StatuslineItems           = "statusline.items"
	StatuslineStyle           = "statusline.style"
	StatuslineSeparator       = "statusline.separator"
	StatuslineTheme           = "statusline.theme"
	StatuslineColors          = "statusline.colors"
	StatuslineIcons           = "statusline.icons"
	StatuslineLabels          = "statusline.labels"
	StatuslineBar             = "statusline.bar"
	StatuslineBarWidth        = "statusline.bar-width"
	StatuslineResets          = "statusline.resets"
	StatuslineAmber           = "statusline.amber"
	StatuslineRed             = "statusline.red"
	StatuslineFolder          = "statusline.folder"
	StatuslineClock           = "statusline.clock"
	StatuslineText            = "statusline.text"
	StatuslineCommand         = "statusline.command"
	StatuslineCommandSeconds  = "statusline.command-seconds"
	StatuslineHunkyard        = "statusline.hunkyard"
	StatuslineAnimation       = "statusline.animation"
	StatuslineAnimationSpeed  = "statusline.animation-speed"
	StatuslineRulesColor      = "statusline.rules-color"
	StatuslineCorrectionColor = "statusline.correction-color"
	StatuslineBlockedColor    = "statusline.blocked-color"
)

// CustomPreset is what the preset reads when the options fit none.
const CustomPreset = "custom"

// The items that arrange the others instead of showing something.
const (
	SecondLine = "second-line"
	ThirdLine  = "third-line"
	RightEdge  = "right-edge"
)

// StatuslineItemChoices is every item of the status line, in the order of the list.
var StatuslineItemChoices = []Choice{
	{"hunkyard", "your rules, what waits for you, the next maintenance"},
	{"model", "Opus 5.6"},
	{"effort", "how hard the model thinks: high"},
	{"model-effort", "both as one item: Opus 5.6 · high"},
	{"fast", "a mark while fast mode is on"},
	{"output-style", "the output style, unless it is the default"},
	{"vim", "the vim mode: NORMAL"},
	{"agent", "the agent the session runs as"},
	{"session", "the name you gave the session"},
	{"version", "the version of Claude Code"},
	{"folder", "the folder you are in"},
	{"repository", "octocat/shop"},
	{"branch", "the Git branch: main"},
	{"changes", "changed files: ✓ staged, ~ changed, ? new, ! conflict"},
	{"sync", "commits to push ↑ and to pull ↓"},
	{"worktree", "the Git worktree"},
	{"pull-request", "PR #42 approved"},
	{"context", "how full the context window is: 42%"},
	{"tokens", "tokens in the context window: 84k/200k"},
	{"five-hours", "how much of the 5-hour limit is used"},
	{"week", "how much of the weekly limit is used"},
	{"spend-limit", "how much of your company's spend limit is used"},
	{"cost", "what the session cost, estimated: $3.20"},
	{"cost-rate", "the cost per hour"},
	{"cache", "how much of the prompt came from the cache"},
	{"lines", "lines added and removed: +156 -23"},
	{"duration", "how long the session has lasted: 1h 12m"},
	{"clock", "the time"},
	{"text", "words of your own"},
	{"command", "what a command of your own prints"},
	{SecondLine, "start the second line here"},
	{ThirdLine, "start the third line here"},
	{RightEdge, "push what comes next to the right"},
}

type statuslinePreset struct {
	Choice
	options map[string]string
}

var statuslinePresets = []statuslinePreset{
	{Choice{"hunkyard", "only Hunkyard's text"}, nil},
	{Choice{"essentials", "model, folder, branch and context"}, map[string]string{
		StatuslineItems: "model, effort, folder, branch, changes, context, hunkyard", StatuslineTheme: "terminal"}},
	{Choice{"limits", "bars for the context and your limits"}, map[string]string{
		StatuslineItems: "model, context, five-hours, week, cost, hunkyard", StatuslineTheme: "terminal", StatuslineBar: "blocks", StatuslineResets: optionOn}},
	{Choice{"git", "branch, changes and pull request"}, map[string]string{
		StatuslineItems: "folder, branch, changes, sync, lines, pull-request, hunkyard", StatuslineTheme: "terminal", StatuslineSeparator: "dot"}},
	{Choice{"two-lines", "nearly everything, on two lines"}, map[string]string{
		StatuslineItems: "model, effort, folder, branch, changes, sync, pull-request, right-edge, duration, second-line, context, five-hours, week, cost, cache, hunkyard",
		StatuslineTheme: "catppuccin", StatuslineBar: "line", StatuslineResets: optionOn}},
	{Choice{"pills", "coloured blocks, any font"}, map[string]string{
		StatuslineItems: "model, folder, branch, context, five-hours, hunkyard", StatuslineTheme: "nord", StatuslineStyle: "pills"}},
	{Choice{"powerline", "arrows and icons, needs a Nerd Font"}, map[string]string{
		StatuslineItems: "model, folder, branch, changes, context, five-hours, hunkyard", StatuslineTheme: "tokyo-night", StatuslineStyle: "powerline", StatuslineIcons: "nerd-font", StatuslineLabels: optionOff}},
}

var statuslineThemes = []Choice{
	{"none", "no colours, except for a limit that fills up"},
	{"terminal", "the colours your terminal has"},
	{"catppuccin", "for a dark background"},
	{"latte", "for a light background"},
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

const (
	lookSection      = "Look"
	usageSection     = "Context and limits"
	detailsSection   = "Details"
	animationSection = "Animation of Hunkyard's text"
)

var (
	showsHunkyard = Need{Key: StatuslineItems, Values: []string{"hunkyard"}}
	showsUsage    = Need{Key: StatuslineItems, Values: []string{"context", "five-hours", "week", "spend-limit"}}
	coloursUsage  = Need{Key: StatuslineItems, Values: showsUsage.Values, OrTool: Usage}
	isAnimated    = Need{Key: StatuslineAnimation, Values: []string{optionOn}}
)

var statuslineOptions = []Option{
	{Key: StatuslinePreset, Label: "Preset", Kind: TextOption, HasPicker: true, Listed: statuslinePresetChoices(), Default: "hunkyard", Help: "The quickest start: a ready-made line that you can change afterwards. It replaces the items and the look."},
	{Key: StatuslineItems, Label: "Items", Kind: ListOption, HasPicker: true, Listed: StatuslineItemChoices, IsOrdered: true, Default: "hunkyard", Help: "What the line shows, and in which order. An item with nothing to say is left out, and the last ones go first in a narrow terminal."},

	{Key: StatuslineTheme, Section: lookSection, Label: "Theme", Kind: TextOption, HasPicker: true, Listed: statuslineThemes, Default: "none", Help: "The colours of the whole line."},
	{Key: StatuslineColors, Section: lookSection, Label: "Item colours", Kind: ListOption, WhenEmpty: "from the theme", Help: "Give an item a colour of its own."},
	{Key: StatuslineStyle, Section: lookSection, Label: "Style", Kind: ChoiceOption, Default: "plain", Choices: []string{"plain", "pills", "powerline"}, Help: "pills puts each item on a coloured block. powerline joins the blocks with arrows, and needs a Nerd Font or a Powerline font."},
	{Key: StatuslineSeparator, Section: lookSection, Label: "Separator", Kind: ChoiceOption, Default: "bar", Choices: []string{"bar", "dot", "slash", "arrow", "space"}, Needs: Need{Key: StatuslineStyle, Values: []string{"plain"}}, Help: "What stands between two items."},
	{Key: StatuslineIcons, Section: lookSection, Label: "Icons", Kind: ChoiceOption, Default: "none", Choices: []string{"none", "emoji", "nerd-font"}, Help: "A picture before each item. If nerd-font shows boxes, your terminal font does not have them."},
	{Key: StatuslineLabels, Section: lookSection, Label: "Labels", Kind: SwitchOption, Default: optionOn, Help: "On reads context 42%, off only 42%."},

	{Key: StatuslineBar, Section: usageSection, Label: "Bar", Kind: ChoiceOption, Default: "none", Choices: []string{"none", "blocks", "line", "dots", "ascii"}, Needs: showsUsage, Help: "Draw a small bar before the percentage."},
	{Key: StatuslineBarWidth, Section: usageSection, Label: "Bar width", Kind: NumberOption, Default: "8", Unit: "columns", Low: 4, High: 30, Step: 1, Needs: Need{Key: StatuslineBar, Values: []string{"blocks", "line", "dots", "ascii"}}, Help: "From 4 to 30 columns."},
	{Key: StatuslineResets, Section: usageSection, Label: "Time left", Kind: SwitchOption, Default: optionOff, Needs: Need{Key: StatuslineItems, Values: append([]string{"cache"}, showsUsage.Values...)}, Help: "Also show how long until a limit starts over, or the prompt cache goes cold: 5h 78% (2h 10m)."},
	{Key: StatuslineAmber, Section: usageSection, Label: "Turns amber at", Kind: NumberOption, Default: "75", Unit: "%", Low: 1, High: 100, Step: 5, Needs: coloursUsage, Help: "A first warning that the context or a limit is filling up. Usage figures follows it too."},
	{Key: StatuslineRed, Section: usageSection, Label: "Turns red at", Kind: NumberOption, Default: "90", Unit: "%", Low: 1, High: 100, Step: 5, Needs: coloursUsage, Help: "The last warning before the context or a limit is full. Usage figures follows it too."},

	{Key: StatuslineFolder, Section: detailsSection, Label: "Folder", Kind: ChoiceOption, Default: "name", Choices: []string{"name", "short", "full"}, Needs: Need{Key: StatuslineItems, Values: []string{"folder"}}, Help: "shop, ~/p/shop or ~/projects/shop."},
	{Key: StatuslineClock, Section: detailsSection, Label: "Clock", Kind: ChoiceOption, Default: "24h", Choices: []string{"24h", "12h"}, Needs: Need{Key: StatuslineItems, Values: []string{"clock"}}, Help: "15:04 or 3:04 PM."},
	{Key: StatuslineText, Section: detailsSection, Label: "Your text", Kind: TextOption, WhenEmpty: "not set", Needs: Need{Key: StatuslineItems, Values: []string{"text"}}, Help: "The words that the item text shows."},
	{Key: StatuslineCommand, Section: detailsSection, Label: "Your command", Kind: TextOption, WhenEmpty: "not set", Needs: Need{Key: StatuslineItems, Values: []string{"command"}}, Help: "The line shows the first line this prints, for example: kubectl config current-context. It runs in the folder of the session."},
	{Key: StatuslineCommandSeconds, Section: detailsSection, Label: "Run it every", Kind: NumberOption, Default: "30", Unit: "seconds", Low: 2, High: 3600, Step: 5, Needs: Need{Key: StatuslineItems, Values: []string{"command"}}, Help: "How often your command runs again, from 2 to 3600 seconds."},
	{Key: StatuslineHunkyard, Section: detailsSection, Label: "Hunkyard's text", Kind: ChoiceOption, Default: "full", Choices: []string{"full", "short"}, Needs: showsHunkyard, Help: "short leaves out when maintenance and polish run next."},

	{Key: StatuslineAnimation, Section: animationSection, Label: "Animation", Kind: SwitchOption, Default: optionOn, Needs: showsHunkyard, Help: "Hunkyard's text lights up for a moment when it did something."},
	{Key: StatuslineAnimationSpeed, Section: animationSection, Label: "Speed", Kind: ChoiceOption, Default: "normal", Choices: []string{"slow", "normal", "fast"}, Needs: isAnimated, Help: "About two seconds, one second or half a second."},
	{Key: StatuslineRulesColor, Section: animationSection, Label: "Rules used", Kind: TextOption, IsColor: true, Default: "cyan", Needs: isAnimated, Help: "The colour of the light when your rules were loaded or saved, or a review was delivered."},
	{Key: StatuslineCorrectionColor, Section: animationSection, Label: "Correction noted", Kind: TextOption, IsColor: true, Default: "yellow", Needs: isAnimated, Help: "The colour of the pending number when it goes up because you corrected the agent."},
	{Key: StatuslineBlockedColor, Section: animationSection, Label: "Command blocked", Kind: TextOption, IsColor: true, Default: "red", Needs: isAnimated, Help: "The colour of the flash when a guard stopped the agent."},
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

// ItemColors are the colours that the user gave items.
func (s Switches) ItemColors() map[string]string {
	colors := map[string]string{}
	for _, text := range s.List(StatuslineColors) {
		item, color, _ := strings.Cut(text, "=")
		colors[item] = color
	}
	// A user who puts the two together keeps the colour they gave the model.
	if model, hasOwn := colors["model"]; hasOwn && colors["model-effort"] == "" {
		colors["model-effort"] = model
	}
	return colors
}

// WithItemColor is the text of StatuslineColors with another colour for item, or
// that of the theme when color is empty.
func (s Switches) WithItemColor(item, color string) string {
	colors := slices.DeleteFunc(s.List(StatuslineColors), func(text string) bool { return strings.HasPrefix(text, item+"=") })
	if color != "" {
		colors = append(colors, item+"="+color)
	}
	return strings.Join(colors, ", ")
}

// IsArrangement is true for an item that shows nothing itself.
func IsArrangement(item string) bool {
	return item == SecondLine || item == ThirdLine || item == RightEdge
}

// ColorNames are those of the terminal, in the order of their codes from 31.
var ColorNames = []string{"red", "green", "yellow", "blue", "magenta", "cyan", "white"}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func IsColor(text string) bool {
	return text == "gray" || slices.Contains(ColorNames, text) || hexColor.MatchString(text)
}

func checkColor(color string) error {
	if !IsColor(color) {
		return fmt.Errorf("%q is not a colour: use #rrggbb, gray, %s", color, strings.Join(ColorNames, ", "))
	}
	return nil
}

// checkItemColor refuses what is not ITEM=COLOUR.
func checkItemColor(text string) error {
	item, color, _ := strings.Cut(text, "=")
	if !slices.ContainsFunc(StatuslineItemChoices, func(choice Choice) bool { return choice.Value == item }) {
		return fmt.Errorf("%s does not start with an item and =, as in model=cyan", text)
	}
	return checkColor(color)
}
