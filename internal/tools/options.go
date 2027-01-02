package tools

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

type OptionKind string

const (
	SwitchOption OptionKind = "switch"
	NumberOption OptionKind = "number"
	ListOption   OptionKind = "list"
	TextOption   OptionKind = "text"
	ChoiceOption OptionKind = "choice"
)

const (
	optionOn  = "on"
	optionOff = "off"
)

const (
	UsageContext   = "usage.context"
	UsageFiveHours = "usage.five-hours"
	UsageWeek      = "usage.week"
	UsageCost      = "usage.cost"

	UndoKeepDays     = "undo.keep-days"
	UndoMaxMegabytes = "undo.max-megabytes"

	CommandGuardChanges  = "command-guard.uncommitted-changes"
	CommandGuardStashes  = "command-guard.stashes"
	CommandGuardBranches = "command-guard.branches"
	CommandGuardPushes   = "command-guard.force-pushes"
	CommandGuardFolders  = "command-guard.folders"

	DevilsAdvocateLongRequests = "devils-advocate.long-requests"
	DevilsAdvocateWords        = "devils-advocate.words"
	DevilsAdvocateQuestions    = "devils-advocate.questions"

	ReviewAccounts     = "review-requests.accounts"
	ReviewRepositories = "review-requests.repositories"
	ReviewPosts        = "review-requests.post"
	ReviewAgent        = "review-requests.agent"
	ReviewModel        = "review-requests.model"
	ReviewEffort       = "review-requests.effort"
	ReviewHelperModel  = "review-requests.helper-model"
	ReviewSearches     = "review-requests.web-search"
	ReviewLargest      = "review-requests.largest"
	ReviewDaily        = "review-requests.daily"

	SecretGuardProtect = "secret-guard.protect"
	SecretGuardAllow   = "secret-guard.allow"

	// TestCommand is kept for each repository, in Switches.TestCommands.
	TestCommand = "tests.command"
	TestMinutes = "tests.minutes"

	CopyBlocks       = "copy.blocks"
	CopyBlockLines   = "copy.block-lines"
	CopyStripPrompts = "copy.strip-prompts"
	CopyFenced       = "copy.fenced"
	CopyReplies      = "copy.replies"
	CopyReplyLines   = "copy.reply-lines"
	CopyCommands     = "copy.commands"
	CopyOutput       = "copy.output"
	CopyPaths        = "copy.paths"
	CopyLabel        = "copy.label"

	// NotifyWebhook is kept in Switches.Webhook.
	NotifyWebhook      = "notify.webhook"
	NotifyQuietMinutes = "notify.quiet-minutes"
)

// Option is something the user can set about a tool. Every value is text.
type Option struct {
	// Key is the tool's ID, a dot and the option's own name.
	Key, Label, Help string
	Kind             OptionKind
	Default          string
	// Unit follows a number.
	Unit      string
	Low, High int
	// Choices are the values a choice can have.
	Choices []string
	// HasPicker options take their values from what the user has, such as their
	// repositories: a list several of them, a text one.
	HasPicker bool
	// Listed are all the values of a picker whose list never changes.
	Listed []Choice
	// IsOrdered lists keep the order the user gave their values.
	IsOrdered bool
	// IsColor texts are a colour.
	IsColor bool
	// Section is the heading above the option and those that follow it.
	Section string
	// Needs is what gives the option an effect.
	Needs Need
	// Step is how much one key press changes a number, which is typed when it is zero.
	Step int
	// WhenEmpty is shown in place of an empty value.
	WhenEmpty string
	// IsRequired options have no default, and their tool does nothing without them.
	IsRequired bool
	// IsSecret values are never shown.
	IsSecret bool
}

// Need is met while the option Key has one of Values. An empty one is always met.
type Need struct {
	Key    string
	Values []string
	// OrTool meets the need too while it is on in Claude Code.
	OrTool string
}

// Choice is a value that a picked list can have.
type Choice struct{ Value, Detail string }

// normalized is the text to store.
func (o Option) normalized(text string) (string, error) {
	text = strings.TrimSpace(text)
	switch o.Kind {
	case SwitchOption:
		if text != optionOn && text != optionOff {
			return "", errors.New("choose on or off")
		}
	case NumberOption:
		number, err := strconv.Atoi(text)
		if err != nil || number < o.Low || number > o.High {
			return "", fmt.Errorf("type a whole number from %d to %d", o.Low, o.High)
		}
		return strconv.Itoa(number), nil
	case ChoiceOption:
		if !slices.Contains(o.Choices, text) {
			last := len(o.Choices) - 1
			return "", fmt.Errorf("choose %s or %s", strings.Join(o.Choices[:last], ", "), o.Choices[last])
		}
	case ListOption:
		return o.normalizedList(listItems(text))
	case TextOption:
		if len(o.Listed) > 0 && !o.lists(text) {
			return "", fmt.Errorf("there is no %s %s", strings.ToLower(o.Label), text)
		}
		if o.IsColor {
			return text, checkColor(text)
		}
	}
	return text, nil
}

func (o Option) normalizedList(items []string) (string, error) {
	for i, item := range items {
		if err := o.checkItem(item); err != nil {
			return "", err
		}
		if o.IsOrdered && slices.Contains(items[:i], item) {
			return "", fmt.Errorf("%s is there twice", item)
		}
	}
	return strings.Join(items, ", "), nil
}

func (o Option) lists(value string) bool {
	return slices.ContainsFunc(o.Listed, func(choice Choice) bool { return choice.Value == value })
}

func (o Option) checkItem(item string) error {
	switch {
	case o.Key == StatuslineColors:
		return checkItemColor(item)
	case len(o.Listed) > 0 && !o.lists(item):
		return fmt.Errorf("there is no item %s", item)
	}
	if _, err := path.Match(item, ""); err != nil {
		return fmt.Errorf("%s is not a file pattern", item)
	}
	return nil
}

func listItems(text string) []string {
	var items []string
	for item := range strings.SplitSeq(text, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

func FindOption(key string) (Option, bool) {
	for _, tool := range Catalog {
		if at := slices.IndexFunc(tool.Options, func(option Option) bool { return option.Key == key }); at >= 0 {
			return tool.Options[at], true
		}
	}
	return Option{}, false
}

// HasEffect is false for an option that changes nothing as the others stand.
func (s Switches) HasEffect(option Option) bool {
	if option.Needs.Key == "" {
		return true
	}
	if option.Needs.OrTool != "" && s.IsOn(Claude, option.Needs.OrTool) {
		return true
	}
	needed, _ := FindOption(option.Needs.Key)
	values := listItems(s.Option(needed.Key))
	return s.HasEffect(needed) && slices.ContainsFunc(option.Needs.Values, func(value string) bool { return slices.Contains(values, value) })
}

func (s Switches) Option(key string) string {
	if key == StatuslinePreset {
		return s.statuslinePreset()
	}
	option, _ := FindOption(key)
	if text, err := option.normalized(s.Options[key]); err == nil && s.Options[key] != "" {
		return text
	}
	return option.Default
}

// IsOptionSet is false for a stored value that cannot be used.
func (s Switches) IsOptionSet(key string) bool {
	option, _ := FindOption(key)
	return s.Option(key) != option.Default
}

func (s Switches) IsOptionOn(key string) bool { return s.Option(key) == optionOn }

func (s Switches) Number(key string) int {
	number, _ := strconv.Atoi(s.Option(key))
	return number
}

func (s Switches) List(key string) []string { return listItems(s.Option(key)) }

// SetOption goes back to the default when text is empty.
func SetOption(path, key, text string) error {
	option, isKnown := FindOption(key)
	if !isKnown {
		return fmt.Errorf("there is no option %s", key)
	}
	if strings.TrimSpace(text) != "" {
		var err error
		if text, err = option.normalized(text); err != nil {
			return err
		}
	}
	return change(path, func(switches *Switches) {
		if key == StatuslinePreset {
			if text == "" {
				text = option.Default
			}
			*switches = switches.WithStatuslinePreset(text)
			return
		}
		if text == "" || text == option.Default {
			delete(switches.Options, key)
			return
		}
		if switches.Options == nil {
			switches.Options = map[string]string{}
		}
		switches.Options[key] = text
	})
}
