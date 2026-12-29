package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"

	"golang.org/x/term"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/denials"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/toolstui"
	"github.com/BSH2409/hunkyard/internal/turntests"
)

const toolsUsage = `Usage: hunkyard tools [--json] [--no-mouse]
       hunkyard tools on|off TOOL [--host claude|codex] [--json]
       hunkyard tools tests [COMMAND | --clear]
       hunkyard tools notify [URL | --clear]
       hunkyard tools allow ID

List Hunkyard's tools for Claude Code and Codex and switch the optional ones.
Without a terminal, or with --json, print them instead. --host is claude unless
you name codex, which has undo, command-guard, secret-guard and tests.

Optional:
  copy           A copy button under every code block
  usage          Context, limits and cost at the end of your status line
  undo           [undo] under a shell command that changed files
  command-guard  Blocks commands that discard work nobody can bring back
  secret-guard   Blocks reading .env files, private keys and credentials
  handoff        /hunkyard handoff gives the command that continues in Codex
  tests          Runs your test command after a turn that edited files. Set it in
                 each repository: hunkyard tools tests 'go test ./...'
  notify         Lets Claude message your chat while you are away. Set it up:
                 hunkyard tools notify URL

Always on:
  yard           /hunkyard yard opens the Preference Yard beside the chat
  statusline     Hunkyard's events, and updates to install from /hunkyard tools

allow lets a call that a guard blocked through once, within 10 minutes. Only you
can run it: the guards refuse it from an agent.

In Claude Code, /hunkyard tools opens the same list.
To review a folder named tools, use hunkyard ./tools.`

type hostTools struct{ home string }

func (h hostTools) Switch(host tools.Host, id string, on bool) error {
	if host == tools.Codex {
		return switchCodexTool(h.home, id, on)
	}
	return switchClaudeTool(h.home, id, on)
}

func (h hostTools) SetWebhook(address string) error { return setWebhook(h.home, address) }

func (h hostTools) Tools() ([]toolstui.Row, error) {
	switches, err := tools.Read(tools.File(h.home))
	codexStates := codexToolStates(h.home, switches)
	_, claudeErr := exec.LookPath("claude")
	isInstalled := pluginIsEnabled(claudeProfileInUse(), claudeToolsPlugin)
	var rows []toolstui.Row
	for _, tool := range tools.Catalog {
		row := toolstui.Row{ID: tool.ID, Name: tool.Name, IsOptional: tool.IsOptional, IsOptionalInCodex: tool.IsOptionalInCodex,
			NeedsWebhook: tool.ID == tools.Notify && switches.Webhook == "",
			Claude:       toolstui.HostState{State: toolstui.Off}, Codex: codexStates[tool.ID]}
		switch isOn := !tool.IsOptional || switches.IsOn(tools.Claude, tool.ID); {
		case claudeErr != nil:
			row.Claude = toolstui.HostState{State: toolstui.NotAvailable, Detail: "The claude command is not on PATH"}
		case isOn && !isInstalled:
			row.Claude.Detail = "The plugin is not enabled in this Claude Code profile. Run: hunkyard install claude-tools"
		case !tool.IsOptional:
			row.Claude.State = toolstui.AlwaysOn
		case isOn:
			row.Claude.State = toolstui.On
			switch {
			case tool.ID == tools.TurnTests:
				row.Claude.Detail = h.missingTestCommand()
			case row.NeedsWebhook:
				row.Claude.Detail = "Set where the messages go: hunkyard tools notify URL"
			}
		}
		if tool.ID == tools.TurnTests && row.Codex.State == toolstui.On {
			row.Codex.Detail = h.missingTestCommand()
		}
		rows = append(rows, row)
	}
	return rows, err
}

func (h hostTools) missingTestCommand() string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	if command, err := turntests.Command(h.home, cwd); err != nil || command != "" {
		return ""
	}
	return "Set the command in each repository: hunkyard tools tests 'COMMAND'"
}

// codexToolStates starts Codex only when a tool is on there.
func codexToolStates(home string, switches tools.Switches) map[string]toolstui.HostState {
	on, off := toolstui.HostState{State: toolstui.On}, toolstui.HostState{State: toolstui.Off}
	if _, err := exec.LookPath("codex"); err != nil {
		on = toolstui.HostState{State: toolstui.NotAvailable, Detail: "The codex command is not on PATH"}
		off = on
	} else if hasCodexToolOn(switches) {
		switch state, err := readCodexPluginState(home); {
		case err != nil:
			on = toolstui.HostState{State: toolstui.Off, Detail: capitalized(err.Error())}
		case state == codexPluginMissing:
			on = toolstui.HostState{State: toolstui.Off, Detail: "The plugin is not enabled in Codex. Switch the tool on again to install it"}
		case state == codexPluginNeedsApproval:
			on = toolstui.HostState{State: toolstui.NeedsApproval, Detail: codexToolsNeedApproval}
		}
	}
	states := map[string]toolstui.HostState{}
	for _, tool := range tools.Catalog {
		switch {
		case tool.IsOptionalInCodex && switches.IsOn(tools.Codex, tool.ID):
			states[tool.ID] = on
		case tool.IsOptionalInCodex:
			states[tool.ID] = off
		case tool.InCodex != "":
			states[tool.ID] = toolstui.HostState{State: toolstui.BuiltIn, Detail: tool.InCodex}
		default:
			states[tool.ID] = toolstui.HostState{State: toolstui.NotAvailable}
		}
	}
	return states
}

var toolsSubcommands = map[string]func(args []string){
	"allow":         runToolsAllow,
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
	setup := hostTools{home}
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
		fmt.Fprintf(stdout, "%-14s %-25s %-15s %s\n", row.ID, row.Name, row.Claude.State, row.Codex.State)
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
