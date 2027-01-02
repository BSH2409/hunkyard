// Package tools holds the tools Hunkyard adds to Claude Code and Codex, and
// which of the optional ones are on.
package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
	"github.com/BSH2409/hunkyard/internal/config"
)

type Host string

func (h Host) IsKnown() bool { return h == Claude || h == Codex }

func (h Host) Name() string {
	if h == Codex {
		return "Codex"
	}
	return "Claude Code"
}

const (
	Claude Host = "claude"
	Codex  Host = "codex"
)

const (
	CopyButton     = "copy"
	Usage          = "usage"
	Undo           = "undo"
	CommandGuard   = "command-guard"
	SecretGuard    = "secret-guard"
	Handoff        = "handoff"
	TurnTests      = "tests"
	Notify         = "notify"
	DevilsAdvocate = "devils-advocate"
	Yard           = "yard"
	Statusline     = "statusline"
	ReviewRequests = "review-requests"
)

type Tool struct {
	ID, Name string
	// Summary says what the tool does, on the screen and in the help.
	Summary string
	// IsOptional tools have a switch in Claude Code; the others are on wherever the
	// plugin is.
	IsOptional bool
	// IsOptionalInCodex tools work in Codex too, each with a switch.
	IsOptionalInCodex bool
	// IsInPreferenceHooks tools need no plugin, only Hunkyard's preference hooks.
	IsInPreferenceHooks bool
	// IsScheduledJob tools need neither a plugin nor hooks, only their cron job.
	IsScheduledJob bool
	// CodexAlternative is what Codex users have instead.
	CodexAlternative string
	// Options hold for both hosts.
	Options []Option
}

var Catalog = []Tool{
	{ID: CopyButton, Name: "Copy buttons", IsOptional: true, CodexAlternative: "/copy",
		Summary: "Buttons that copy a code block, a reply, a command, its output or the path of a file.",
		Options: []Option{
			{Key: CopyBlocks, Section: "Under code blocks", Label: "Copy", Kind: SwitchOption, Default: optionOn, Help: "Copies the code."},
			{Key: CopyFenced, Section: "Under code blocks", Label: "Copy as Markdown", Kind: SwitchOption, Default: optionOff, Help: "Copies the code between ``` lines, ready for a pull request or a chat."},
			{Key: CopyStripPrompts, Section: "Under code blocks", Label: "Leave out $", Kind: SwitchOption, Default: optionOff, Needs: Need{Key: CopyBlocks, Values: []string{optionOn}}, Help: "From a shell example, copy only the commands: without the $ before them and without their output."},
			{Key: CopyBlockLines, Section: "Under code blocks", Label: "Shortest block", Kind: NumberOption, Default: "1", Unit: "lines", Low: 1, High: 100, Step: 1, Help: "A code block with fewer lines gets no button."},
			{Key: CopyReplies, Section: "Under Claude's replies", Label: "Copy reply", Kind: SwitchOption, Default: optionOff, Help: "Copies what Claude wrote, as Markdown."},
			{Key: CopyReplyLines, Section: "Under Claude's replies", Label: "Shortest reply", Kind: NumberOption, Default: "5", Unit: "lines", Low: 1, High: 100, Step: 1, Needs: Need{Key: CopyReplies, Values: []string{optionOn}}, Help: "A reply with fewer lines gets no button."},
			{Key: CopyCommands, Section: "Under what Claude did", Label: "Copy command", Kind: SwitchOption, Default: optionOff, Help: "Copies the shell command Claude ran."},
			{Key: CopyOutput, Section: "Under what Claude did", Label: "Copy output", Kind: SwitchOption, Default: optionOff, Help: "Copies what the command printed."},
			{Key: CopyPaths, Section: "Under what Claude did", Label: "Copy path", Kind: SwitchOption, Default: optionOff, Help: "Copies the path of a file Claude read or changed."},
			{Key: CopyLabel, Section: "All buttons", Label: "Looks like", Kind: ChoiceOption, Default: "text", Choices: []string{"text", "icon", "both"}, Help: "copy, ⧉ or ⧉ copy."},
		}},
	{ID: Usage, Name: "Usage figures", IsOptional: true, CodexAlternative: "/statusline",
		Summary: "Context, limits and estimated cost at the end of your status line. It leaves out what the status line shows already.",
		Options: []Option{
			{Key: UsageContext, Label: "Context", Kind: SwitchOption, Default: optionOn, Help: "How full the context window is."},
			{Key: UsageFiveHours, Label: "Five hours", Kind: SwitchOption, Default: optionOn, Help: "How much of the five-hour limit is used."},
			{Key: UsageWeek, Label: "Week", Kind: SwitchOption, Default: optionOn, Help: "How much of the weekly limit is used."},
			{Key: UsageCost, Label: "Cost", Kind: SwitchOption, Default: optionOn, Help: "What the session has cost by Claude Code's own estimate, which is not a bill."},
		}},
	{ID: Undo, Name: "Undo for commands", IsOptional: true, IsOptionalInCodex: true,
		Summary: "Records what each shell command changes, so that hunkyard undo, or [undo] under the command in Claude Code, can put the files back.",
		Options: []Option{
			{Key: UndoKeepDays, Label: "Keep for", Kind: NumberOption, Default: "7", Unit: "days", Low: 1, High: 90, Help: "How long a command can be undone, from 1 to 90 days."},
			{Key: UndoMaxMegabytes, Label: "Disk space", Kind: NumberOption, Default: "500", Unit: "MB", Low: 100, High: 10_000, Help: "The most that the copies of one repository take, from 100 to 10000 MB. The oldest go first."},
		}},
	{ID: CommandGuard, Name: "Command guard", IsOptional: true, IsOptionalInCodex: true,
		Summary: "Blocks shell commands that discard work nobody can bring back. You can let a blocked one through once.",
		Options: []Option{
			{Key: CommandGuardChanges, Label: "Uncommitted changes", Kind: SwitchOption, Default: optionOn, Help: "Block git reset --hard, checkout, restore, switch and clean when they would discard changes."},
			{Key: CommandGuardStashes, Label: "Stashes", Kind: SwitchOption, Default: optionOn, Help: "Block git stash drop and git stash clear."},
			{Key: CommandGuardBranches, Label: "Unmerged branches", Kind: SwitchOption, Default: optionOn, Help: "Block git branch -D when nothing else has the commits. A squash-merged branch counts as unmerged."},
			{Key: CommandGuardPushes, Label: "Force pushes", Kind: SwitchOption, Default: optionOn, Help: "Block a force push that overwrites commits on the remote."},
			{Key: CommandGuardFolders, Label: "Deleted folders", Kind: SwitchOption, Default: optionOn, Help: "Block rm -r of the disk, your home folder, or a repository with work that is nowhere else."},
		}},
	{ID: SecretGuard, Name: "Secret guard", IsOptional: true, IsOptionalInCodex: true,
		Summary: "Blocks reading .env files, private keys and credentials. You can let a blocked call through once.",
		Options: []Option{
			{Key: SecretGuardProtect, Label: "Also protect", Kind: ListOption, WhenEmpty: "nothing more", Help: "More files the agent may not read, separated by commas: *.tfvars, config/prod.yml, secrets/."},
			{Key: SecretGuardAllow, Label: "Allow", Kind: ListOption, WhenEmpty: "nothing", Help: "Files the agent may read although they look like secrets, separated by commas: .env.test, fixtures/."},
		}},
	{ID: Handoff, Name: "Handoff", IsOptional: true, CodexAlternative: "hunkyard handoff",
		Summary: "/hunkyard handoff gives the command that continues the session in Codex."},
	{ID: TurnTests, Name: "Tests after edits", IsOptional: true, IsOptionalInCodex: true,
		Summary: "Runs your tests after a turn that edited files, and sends a failure back to the agent once.",
		Options: []Option{
			{Key: TestCommand, Label: "Command", Kind: TextOption, IsRequired: true, WhenEmpty: "not set in this repository", Help: "What to run in this repository, such as go test ./... Each repository has its own."},
			{Key: TestMinutes, Label: "Stop after", Kind: NumberOption, Default: "2", Unit: "min", Low: 1, High: 9, Help: "How long the tests may take, from 1 to 9 minutes. Codex always stops them after 2."},
		}},
	{ID: Notify, Name: "Notify", IsOptional: true,
		Summary: "Lets Claude message your chat when you are away and it needs you, or long work has finished or failed.",
		Options: []Option{
			{Key: NotifyWebhook, Label: "Webhook", Kind: TextOption, IsRequired: true, IsSecret: true, WhenEmpty: "not set", Help: "The chat address that gets the messages. Whoever has it can post there, so only its host is shown."},
			{Key: NotifyQuietMinutes, Label: "Away after", Kind: NumberOption, Default: "3", Unit: "min", Low: 1, High: 120, Help: "Nothing is sent until you have not typed in the session for this long, from 1 to 120 minutes."},
		}},
	{ID: DevilsAdvocate, Name: "Dev-il's Advocate", IsOptional: true, IsOptionalInCodex: true, IsInPreferenceHooks: true,
		Summary: "Has the agent interview you before it builds: it reads the code first, then asks for the decisions only you can make, each with a recommended answer. Type interview me, let's brainstorm or ask me questions first to start, and go to end.",
		Options: []Option{
			{Key: DevilsAdvocateLongRequests, Label: "Long requests", Kind: SwitchOption, Default: optionOn, Help: "Also start by itself, once in a session, when a long message asks for a change."},
			{Key: DevilsAdvocateWords, Label: "Long from", Kind: NumberOption, Default: "80", Unit: "words", Low: 20, High: 600, Help: "How many words you type make a message long, from 20 to 600."},
			{Key: DevilsAdvocateQuestions, Label: "Questions", Kind: NumberOption, Default: "1", Unit: "at a time", Low: 1, High: 5, Help: "How many questions one message may ask, from 1 to 5."},
		}},
	{ID: ReviewRequests, Name: "Review requests", IsOptional: true, IsScheduledJob: true,
		Summary: "Reviews a pull request when someone asks for your review on GitHub, and messages your chat. It can request changes for you, never approve.",
		Options: []Option{
			{Key: ReviewAccounts, Label: "Accounts", Kind: ListOption, HasPicker: true, IsRequired: true, WhenEmpty: "not set", Help: "Your GitHub logins to watch. gh auth login adds another one."},
			{Key: ReviewRepositories, Label: "Repositories", Kind: ListOption, HasPicker: true, IsRequired: true, WhenEmpty: "not set", Help: "Where a request counts. my-company/* is every repository there, new ones too."},
			{Key: ReviewPosts, Label: "Request changes", Kind: SwitchOption, Default: optionOff, Help: "Post the review on GitHub when something should stop the branch from being deployed. While off, your chat shows what it would have posted."},
			{Key: ReviewAgent, Label: "Agent", Kind: ChoiceOption, Default: "codex", Choices: []string{"codex", "claude"}, Help: "Which of your agents reviews: codex or claude."},
			{Key: ReviewModel, Label: "Model", Kind: TextOption, HasPicker: true, WhenEmpty: "the default for the agent", Help: "The model that reviews. Another agent starts with its own default."},
			{Key: ReviewEffort, Label: "Effort", Kind: ChoiceOption, Default: "medium", Choices: []string{"low", "medium", "high"}, Help: "How long the model thinks: low, medium or high."},
			{Key: ReviewHelperModel, Label: "Helper model", Kind: TextOption, HasPicker: true, WhenEmpty: "chosen by the model", Help: "Reads the parts of a large change and checks what a removal leaves behind. The model above still reads the whole change and checks every finding."},
			{Key: ReviewSearches, Label: "Web search", Kind: SwitchOption, Default: optionOff, Help: "Let the agent search the web for public facts, such as how a library behaves. It opens no address itself and is told to keep your code out of a search, which nothing enforces."},
			{Key: ReviewLargest, Label: "Largest size", Kind: NumberOption, Default: "100000", Unit: "lines", Low: 100, High: 100_000, Help: "A pull request with more changed lines is not reviewed, and your chat says so. From 100 to 100000. A large one takes many model calls."},
			{Key: ReviewDaily, Label: "Reviews a day", Kind: NumberOption, Default: "100", Low: 1, High: 1000, Help: "The most reviews in a day, from 1 to 1000. The rest wait until tomorrow."},
		}},
	{ID: Yard, Name: "Yard sidebar", CodexAlternative: "hunkyard yard",
		Summary: "/hunkyard yard opens the Preference Yard beside the chat."},
	{ID: Statusline, Name: "Status line",
		Summary: "The line under the prompt. Show your model, Git branch, limits, cost and more, next to what Hunkyard is doing.",
		Options: statuslineOptions},
}

// Find returns an empty tool for an unknown ID.
func Find(id string) Tool {
	for _, tool := range Catalog {
		if tool.ID == id {
			return tool
		}
	}
	return Tool{}
}

const switchesFormat = 1

// Switches is also read by integrations/claude-code-tools/hooks/switches.ts.
type Switches struct {
	Format int             `json:"format"`
	Claude map[string]bool `json:"claude,omitempty"`
	Codex  map[string]bool `json:"codex,omitempty"`
	// TestCommands holds what Tests after edits runs, by repository key.
	TestCommands map[string]string `json:"tests,omitempty"`
	// Webhook is where Notify posts. Its address holds a key.
	Webhook string `json:"webhook,omitempty"`
	// Options holds what differs from the default, by Option.Key.
	Options map[string]string `json:"options,omitempty"`
}

func File(home string) string { return filepath.Join(home, ".hunkyard", "tools.json") }

func (s Switches) IsOn(host Host, id string) bool {
	if host == Codex {
		return s.Codex[id]
	}
	return s.Claude[id]
}

// Read returns every optional tool off together with any error.
func Read(path string) (Switches, error) {
	off := Switches{Format: switchesFormat}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return off, nil
	}
	if err != nil {
		return off, err
	}
	var switches Switches
	if err := json.Unmarshal(data, &switches); err != nil {
		return off, fmt.Errorf("%s is not valid JSON for the tool switches: %w", path, err)
	}
	switch {
	case switches.Format > switchesFormat:
		return off, fmt.Errorf("%s was written by a newer Hunkyard; run hunkyard update", path)
	case switches.Format < switchesFormat:
		return off, fmt.Errorf("%s has no format number", path)
	}
	return switches, nil
}

func Switch(path string, host Host, id string, on bool) error {
	return change(path, func(switches *Switches) {
		ofHost := &switches.Claude
		if host == Codex {
			ofHost = &switches.Codex
		}
		if *ofHost == nil {
			*ofHost = map[string]bool{}
		}
		(*ofHost)[id] = on
	})
}

// SetTestCommand removes the repository's command when command is empty.
func SetTestCommand(path, repositoryKey, command string) error {
	return change(path, func(switches *Switches) {
		if command == "" {
			delete(switches.TestCommands, repositoryKey)
			return
		}
		if switches.TestCommands == nil {
			switches.TestCommands = map[string]string{}
		}
		switches.TestCommands[repositoryKey] = command
	})
}

// SetWebhook removes the webhook when address is empty.
func SetWebhook(path, address string) error {
	return change(path, func(switches *Switches) { switches.Webhook = address })
}

func change(path string, apply func(*Switches)) error {
	unlock, err := config.LockFile(filepath.Join(filepath.Dir(path), "locks", "tools.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	switches, err := Read(path)
	if err != nil {
		return err
	}
	apply(&switches)
	data, err := json.MarshalIndent(switches, "", "  ")
	if err != nil {
		return err
	}
	// A test command can hold a token, and the webhook does.
	return atomicfile.Replace(path, append(data, '\n'), 0o600)
}
