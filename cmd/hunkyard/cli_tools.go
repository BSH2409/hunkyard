package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/denials"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/reviewrequests"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/toolstui"
	"github.com/BSH2409/hunkyard/internal/turntests"
	"github.com/BSH2409/hunkyard/internal/webhook"
)

var toolsUsage = `Usage: hunkyard tools [--json] [--no-mouse]
       hunkyard tools on|off TOOL [--host claude|codex] [--json]
       hunkyard tools set [OPTION [VALUE | --clear]]
       hunkyard tools tests [COMMAND | --clear]
       hunkyard tools notify [URL | --clear]
       hunkyard tools reviews [--json | --clear]
       hunkyard tools allow ID

List Hunkyard's tools for Claude Code and Codex, switch the optional ones and
change their options. Without a terminal, or with --json, print them instead.
--host is claude unless you name codex, which has undo, command-guard,
secret-guard, tests and devils-advocate.

Optional:
` + toolSummaries(true) + `
Always on:
` + toolSummaries(false) + `
set lists the options; with an OPTION it shows or changes that one, and --clear
goes back to its default. tests and notify do the same for tests.command and
notify.webhook. reviews lists what review-requests has done, and --clear deletes
its files.

allow lets a call that a guard blocked through once, within 10 minutes. Only you
can run allow, set, tests, notify, reviews --clear and on review-requests:
Hunkyard's hooks refuse them from an agent.

In Claude Code, /hunkyard tools opens the same list.
To review a folder named tools, use hunkyard ./tools.`

func toolSummaries(isOptional bool) string {
	const nameWidth, summaryWidth = 17, 61
	var text strings.Builder
	for _, tool := range tools.Catalog {
		if tool.IsOptional != isOptional {
			continue
		}
		name := tool.ID
		for _, line := range termui.Wrap(tool.Summary, summaryWidth) {
			fmt.Fprintf(&text, "  %-*s%s\n", nameWidth, name, line)
			name = ""
		}
	}
	return text.String()
}

type toolsSetup struct{ home string }

func (h toolsSetup) Switch(host tools.Host, id string, on bool) error {
	tool := tools.Find(id)
	if tool.IsScheduledJob {
		return switchReviewRequests(h.home, on)
	}
	if on && tool.IsInPreferenceHooks {
		if state := preferenceHookState(host); state.State != toolstui.On {
			return errors.New(state.Detail)
		}
	}
	if host == tools.Codex {
		return switchCodexTool(h.home, id, on)
	}
	return switchClaudeTool(h.home, id, on)
}

func (h toolsSetup) SetOption(key, text string) error {
	switch {
	case key == tools.TestCommand:
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		return turntests.SetCommand(h.home, cwd, strings.TrimSpace(text))
	case key == tools.NotifyWebhook && text != "":
		return connectWebhook(h.home, text)
	case key == tools.NotifyWebhook:
		return tools.SetWebhook(tools.File(h.home), "")
	case key == tools.ReviewAgent || key == tools.ReviewModel || key == tools.ReviewHelperModel:
		return h.setReviewer(key, text)
	}
	return tools.SetOption(tools.File(h.home), key, text)
}

// setReviewer keeps the models fitting the agent: each has its own, and a default
// is not stored, so that a later Hunkyard can choose a better one.
func (h toolsSetup) setReviewer(key, text string) error {
	path := tools.File(h.home)
	switches, err := tools.Read(path)
	if err != nil {
		return err
	}
	host := switches.Option(tools.ReviewAgent)
	if key != tools.ReviewAgent && strings.TrimSpace(text) == defaultReviewModel(key, switches) {
		text = ""
	}
	if err := tools.SetOption(path, key, text); err != nil || key != tools.ReviewAgent {
		return err
	}
	if switches, err = tools.Read(path); err != nil || switches.Option(tools.ReviewAgent) == host {
		return err
	}
	return errors.Join(tools.SetOption(path, tools.ReviewModel, ""), tools.SetOption(path, tools.ReviewHelperModel, ""))
}

func defaultReviewModel(key string, switches tools.Switches) string {
	host := switches.Option(tools.ReviewAgent)
	if key == tools.ReviewHelperModel {
		return reviewrequests.DefaultHelperModel(host, reviewrequests.ReviewModel(switches))
	}
	return reviewrequests.DefaultModel(host)
}

func (h toolsSetup) Choices(key string) ([]tools.Choice, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if key == tools.ReviewAccounts {
		return reviewrequests.AccountChoices(ctx)
	}
	switches, err := tools.Read(tools.File(h.home))
	if err != nil {
		return nil, err
	}
	if key == tools.ReviewModel || key == tools.ReviewHelperModel {
		return reviewrequests.ModelChoices(switches.Option(tools.ReviewAgent), defaultReviewModel(key, switches)), nil
	}
	return reviewrequests.RepositoryChoices(ctx, switches.List(tools.ReviewAccounts))
}

func (h toolsSetup) options(tool tools.Tool, switches tools.Switches) []toolstui.OptionValue {
	var values []toolstui.OptionValue
	for _, option := range tool.Options {
		value := toolstui.OptionValue{Option: option, Value: switches.Option(option.Key), IsSet: switches.IsOptionSet(option.Key)}
		switch option.Key {
		case tools.TestCommand:
			// Outside a repository there is none.
			cwd, _ := os.Getwd()
			value.Value, _ = turntests.Command(h.home, cwd)
			value.IsSet = value.Value != ""
		case tools.ReviewModel, tools.ReviewHelperModel:
			value.WhenEmpty = defaultReviewModel(option.Key, switches) + " (default)"
		case tools.NotifyWebhook:
			value.IsSet = switches.Webhook != ""
			if value.IsSet {
				value.Value = webhook.Host(switches.Webhook)
			}
		}
		values = append(values, value)
	}
	return values
}

// howToSetUp says it for where the option cannot be edited in place.
var howToSetUp = map[string]string{
	tools.TestCommand:   "Set the command in each repository: hunkyard tools tests 'COMMAND'",
	tools.NotifyWebhook: "Set where the messages go: hunkyard tools notify URL",
}

func (h toolsSetup) Tools() ([]toolstui.Row, error) {
	switches, err := tools.Read(tools.File(h.home))
	codexStates := codexToolStates(h.home, switches)
	_, claudeErr := exec.LookPath("claude")
	isPluginEnabled := pluginIsEnabled(claudeProfileInUse(), claudeToolsPlugin)
	var rows []toolstui.Row
	for _, tool := range tools.Catalog {
		row := toolstui.Row{ID: tool.ID, Name: tool.Name, IsOptional: tool.IsOptional, IsOptionalInCodex: tool.IsOptionalInCodex,
			Claude: claudeToolState(tool, switches, isPluginEnabled), Codex: codexStates[tool.ID],
			Summary: tool.Summary, RunsAlone: tool.IsScheduledJob, Options: h.options(tool, switches)}
		if tool.IsScheduledJob {
			row.IsOptionalInCodex, row.Codex = true, row.Claude
		} else if claudeErr != nil {
			row.Claude = toolstui.HostState{State: toolstui.NotAvailable, Detail: "The claude command is not on PATH"}
		}
		for _, option := range row.Options {
			for _, host := range []*toolstui.HostState{&row.Claude, &row.Codex} {
				if option.IsRequired && !option.IsSet && host.State == toolstui.On {
					host.NeedsSetup, host.Detail = true, howToSetUp[option.Key]
				}
			}
		}
		rows = append(rows, row)
	}
	return rows, err
}

func claudeToolState(tool tools.Tool, switches tools.Switches, isPluginEnabled bool) toolstui.HostState {
	switch {
	case tool.IsOptional && !switches.IsOn(tools.Claude, tool.ID):
		return toolstui.HostState{State: toolstui.Off}
	case tool.IsScheduledJob:
		if !reviewrequests.HasCron() {
			return toolstui.HostState{State: toolstui.Off, Detail: "The cron job is missing. Switch the tool on again"}
		}
		return toolstui.HostState{State: toolstui.On}
	case tool.IsInPreferenceHooks:
		return preferenceHookState(tools.Claude)
	case !isPluginEnabled:
		return toolstui.HostState{State: toolstui.Off, Detail: "The plugin is not enabled in this Claude Code profile. Run: hunkyard install claude-tools"}
	case !tool.IsOptional:
		return toolstui.HostState{State: toolstui.AlwaysOn}
	}
	return toolstui.HostState{State: toolstui.On}
}

// preferenceHookState is the state of a tool that is switched on and runs in
// the preference hooks.
func preferenceHookState(host tools.Host) toolstui.HostState {
	if file, err := preferences.HookFile(string(host)); err == nil {
		hooks, _ := os.ReadFile(file)
		if strings.Contains(string(hooks), " preferences hook --event UserPromptSubmit ") {
			return toolstui.HostState{State: toolstui.On}
		}
	}
	return toolstui.HostState{State: toolstui.Off, Detail: fmt.Sprintf("Hunkyard's hooks are missing in %s. Run: hunkyard preferences install-hook --host %s", host.Name(), host)}
}

// codexToolStates starts Codex only when a tool of the plugin is on there.
func codexToolStates(home string, switches tools.Switches) map[string]toolstui.HostState {
	whenOn, whenOff := toolstui.HostState{State: toolstui.On}, toolstui.HostState{State: toolstui.Off}
	if _, err := exec.LookPath("codex"); err != nil {
		whenOn = toolstui.HostState{State: toolstui.NotAvailable, Detail: "The codex command is not on PATH"}
		whenOff = whenOn
	} else if hasCodexToolOn(switches) {
		switch state, err := readCodexPluginState(home); {
		case err != nil:
			whenOn = toolstui.HostState{State: toolstui.Off, Detail: capitalized(err.Error())}
		case state == codexPluginMissing:
			whenOn = toolstui.HostState{State: toolstui.Off, Detail: "The plugin is not enabled in Codex. Switch the tool on again to install it"}
		case state == codexPluginNeedsApproval:
			whenOn = toolstui.HostState{State: toolstui.NeedsApproval, Detail: codexToolsNeedApproval}
		}
	}
	states := map[string]toolstui.HostState{}
	for _, tool := range tools.Catalog {
		switch isOn := switches.IsOn(tools.Codex, tool.ID); {
		case tool.IsInPreferenceHooks && isOn && whenOff.State == toolstui.Off:
			states[tool.ID] = preferenceHookState(tools.Codex)
		case tool.IsOptionalInCodex && isOn:
			states[tool.ID] = whenOn
		case tool.IsOptionalInCodex:
			states[tool.ID] = whenOff
		case tool.CodexAlternative != "":
			states[tool.ID] = toolstui.HostState{State: toolstui.BuiltIn, Detail: tool.CodexAlternative}
		default:
			states[tool.ID] = toolstui.HostState{State: toolstui.NotAvailable}
		}
	}
	return states
}

var toolsSubcommands = map[string]func(args []string){
	"allow":         runToolsAllow,
	"set":           runToolsSet,
	"reviews":       runToolsReviews,
	tools.Notify:    runToolsNotify,
	tools.TurnTests: runToolsTests,
}

func runTools(args []string) {
	if len(args) > 0 && toolsSubcommands[args[0]] != nil {
		toolsSubcommands[args[0]](args[1:])
		return
	}
	parser := flag.NewFlagSet("tools", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	asJSON := parser.Bool("json", false, "Print the tools as JSON")
	host := parser.String("host", string(tools.Claude), "The agent whose tool to switch: claude or codex")
	noMouse := parser.Bool("no-mouse", false, "Leave mouse reporting off, so the terminal selects text")
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		clicmd.ExitCode(1)
	}
	setup := toolsSetup{home}
	parseErr := parser.Parse(clicmd.ReorderFlagsFirst(args, map[string]bool{"json": true, "no-mouse": true}))
	change, isKnown := toolsChange(setup, tools.Host(*host), parser.Args())
	if parseErr != nil || !isKnown {
		fmt.Fprintln(os.Stderr, toolsUsage)
		clicmd.ExitCode(2)
	}
	if change == nil && !*asJSON && preferences.SupportedPlatform && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		if err := toolstui.Run(setup, os.Stdin, os.Stdout, !*noMouse, termui.ColorEnabled(os.LookupEnv)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			clicmd.ExitCode(1)
		}
		return
	}
	if change != nil {
		err = change()
	}
	if !reportTools(os.Stdout, os.Stderr, setup, err, *asJSON) {
		clicmd.ExitCode(1)
	}
}

func runToolsAllow(args []string) {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, toolsUsage)
		clicmd.ExitCode(2)
	}
	home, err := os.UserHomeDir()
	if err == nil {
		err = denials.Allow(home, args[0])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		clicmd.ExitCode(1)
	}
	fmt.Printf("Allowed once. The agent can run it within %.0f minutes.\n", denials.AllowedFor.Minutes())
}

func runToolsSet(args []string) {
	home, err := os.UserHomeDir()
	if err == nil {
		err = toolsSet(os.Stdout, toolsSetup{home}, args)
	}
	switch {
	case errors.Is(err, errToolsSetUsage):
		fmt.Fprintln(os.Stderr, toolsUsage)
		clicmd.ExitCode(2)
	case err != nil:
		fmt.Fprintln(os.Stderr, err)
		clicmd.ExitCode(1)
	}
}

var errToolsSetUsage = errors.New("unknown arguments")

// toolsSet shows every option, or the one that args name after changing it.
func toolsSet(stdout io.Writer, setup toolsSetup, args []string) error {
	switch {
	case len(args) > 2 || len(args) > 0 && strings.HasPrefix(args[0], "-"):
		return errToolsSetUsage
	case len(args) > 0:
		if _, isKnown := tools.FindOption(args[0]); !isKnown {
			return fmt.Errorf("there is no option %s. hunkyard tools set lists them", args[0])
		}
	}
	if len(args) == 2 {
		text := args[1]
		if text == "--clear" {
			text = ""
		}
		if err := setup.SetOption(args[0], text); err != nil {
			return err
		}
	}
	rows, err := setup.Tools()
	if err != nil {
		return err
	}
	for _, row := range rows {
		for _, option := range row.Options {
			if len(args) == 0 || option.Key == args[0] {
				fmt.Fprintf(stdout, "%-34s %s\n", option.Key, option.Shown())
			}
		}
	}
	return nil
}

// toolsChange returns a nil change for the bare command.
func toolsChange(setup toolstui.Setup, host tools.Host, words []string) (change func() error, isKnown bool) {
	switch {
	case !host.IsKnown():
		return nil, false
	case len(words) == 0:
		return nil, true
	case len(words) == 2 && (words[0] == "on" || words[0] == "off") && slices.ContainsFunc(tools.Catalog, func(tool tools.Tool) bool { return tool.ID == words[1] }):
		return func() error { return setup.Switch(host, words[1], words[0] == "on") }, true
	}
	return nil, false
}

// reportTools prints the state after the change; the plugin's dashboard reads the
// JSON, also after a failure.
func reportTools(stdout, stderr io.Writer, setup toolstui.Setup, failure error, asJSON bool) bool {
	rows, err := setup.Tools()
	if failure == nil {
		failure = err
	}
	if asJSON {
		reply := map[string]any{"tools": rows}
		if failure != nil {
			reply["error"] = failure.Error()
		}
		return json.NewEncoder(stdout).Encode(reply) == nil && failure == nil
	}
	if failure != nil {
		fmt.Fprintln(stderr, failure)
		return false
	}
	for _, row := range rows {
		fmt.Fprintf(stdout, "%-16s %-25s %-15s %s\n", row.ID, row.Name, row.Claude.State, row.Codex.State)
	}
	var hints []string
	for _, row := range rows {
		for _, host := range []toolstui.HostState{row.Claude, row.Codex} {
			needsAStep := host.State == toolstui.On || host.State == toolstui.NeedsApproval
			if needsAStep && host.Detail != "" && !slices.Contains(hints, host.Detail) {
				hints = append(hints, host.Detail)
			}
		}
	}
	for _, hint := range hints {
		fmt.Fprintln(stdout, hint)
	}
	return true
}
