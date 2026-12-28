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
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/toolstui"
)

const toolsUsage = `Usage: hunkyard tools [--json] [--no-mouse]
       hunkyard tools on|off TOOL [--json]

List Hunkyard's tools for Claude Code and switch the optional ones. Without a
terminal, or with --json, print them instead.

Optional:
  copy        A copy button under every code block

Always on:
  yard        /hunkyard yard opens the Preference Yard beside the chat
  statusline  Hunkyard's events, and updates to install from /hunkyard tools

In Claude Code, /hunkyard tools opens the same list.
To review a folder named tools, use hunkyard ./tools.`

type claudeTools struct{ home string }

func (c claudeTools) Switch(id string, on bool) error { return switchClaudeTool(c.home, id, on) }

func (c claudeTools) Tools() ([]toolstui.Row, error) {
	switches, err := tools.Read(tools.File(c.home))
	_, claudeErr := exec.LookPath("claude")
	isInstalled := pluginIsEnabled(claudeProfileInUse(), claudeToolsPlugin)
	var rows []toolstui.Row
	for _, tool := range tools.Catalog {
		row := toolstui.Row{ID: tool.ID, Name: tool.Name, IsOptional: tool.IsOptional, Claude: toolstui.HostState{State: toolstui.Off}, Codex: toolstui.HostState{State: toolstui.NotAvailable}}
		if tool.InCodex != "" {
			row.Codex = toolstui.HostState{State: toolstui.BuiltIn, Detail: tool.InCodex}
		}
		switch isOn := !tool.IsOptional || switches.IsOn(tools.Claude, tool.ID); {
		case claudeErr != nil:
			row.Claude = toolstui.HostState{State: toolstui.NotAvailable, Detail: "The claude command is not on PATH"}
		case isOn && !isInstalled:
			row.Claude.Detail = "The plugin is not enabled in this Claude Code profile. Run: hunkyard install claude-tools"
		case !tool.IsOptional:
			row.Claude.State = toolstui.AlwaysOn
		case isOn:
			row.Claude.State = toolstui.On
		}
		rows = append(rows, row)
	}
	return rows, err
}

func runTools(args []string) {
	parser := flag.NewFlagSet("tools", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	asJSON := parser.Bool("json", false, "Print the tools as JSON")
	noMouse := parser.Bool("no-mouse", false, "Leave mouse reporting off, so the terminal selects text")
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		clicmd.ExitCode(1)
	}
	setup := claudeTools{home}
	parseErr := parser.Parse(clicmd.ReorderFlagsFirst(args, map[string]bool{"json": true, "no-mouse": true}))
	change, isKnown := toolsChange(setup, parser.Args())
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

// toolsChange returns a nil change for the bare command.
func toolsChange(setup toolstui.Setup, words []string) (change func() error, isKnown bool) {
	switch {
	case len(words) == 0:
		return nil, true
	case len(words) == 2 && (words[0] == "on" || words[0] == "off") && slices.ContainsFunc(tools.Catalog, func(tool tools.Tool) bool { return tool.ID == words[1] }):
		return func() error { return setup.Switch(words[1], words[0] == "on") }, true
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
		fmt.Fprintf(stdout, "%-11s %-13s %s\n", row.ID, row.Name, row.Claude.State)
	}
	return true
}
