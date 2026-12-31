package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"golang.org/x/term"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/denials"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/toolstui"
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
