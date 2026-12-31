package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/doctortui"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

const doctorUsage = `Usage: hunkyard doctor [--json] [--no-mouse]

Check Hunkyard's setup, fix what is wrong and change your settings, in one
terminal menu: the skill and hooks of each agent, the preference store,
maintenance, and every setting in ~/.hunkyard.config.json.

Without a terminal, or with --json, print the checks instead: exit 0 when
nothing needs attention and 1 when something does.
To review a file named doctor, use hunkyard ./doctor.`

func newMachineSetup() (machineSetup, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return machineSetup{}, err
	}
	projectDir, err := os.Getwd()
	if err != nil {
		projectDir = home
	}
	if backend := vcs.DetectVCS(""); backend != nil {
		if root, err := backend.RepoRoot(); err == nil {
			projectDir = root
		}
	}
	return machineSetup{home: home, projectDir: projectDir, install: installApart}, nil
}

func runDoctor(args []string) {
	parser := flag.NewFlagSet("doctor", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	asJSON := parser.Bool("json", false, "Print the checks as JSON")
	noMouse := parser.Bool("no-mouse", false, "Leave mouse reporting off, so the terminal selects text")
	if parser.Parse(args) != nil || parser.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "Usage: hunkyard doctor [--json] [--no-mouse]")
		clicmd.ExitCode(2)
	}
	setup, err := newMachineSetup()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		clicmd.ExitCode(1)
	}
	if !*asJSON && preferences.SupportedPlatform && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		config.LoadCodexModels()
		if err := doctortui.Run(setup, os.Stdin, os.Stdout, !*noMouse, termui.ColorEnabled(os.LookupEnv)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			clicmd.ExitCode(1)
		}
		return
	}
	report := setup.Checks()
	if *asJSON {
		err = printReportJSON(os.Stdout, report)
	} else {
		printReport(os.Stdout, report)
	}
	if err != nil || report.Problems() > 0 {
		clicmd.ExitCode(1)
	}
}

type reportedCheck struct {
	ID      string          `json:"id"`
	Agent   string          `json:"agent,omitempty"`
	Title   string          `json:"title"`
	State   doctortui.State `json:"state"`
	Detail  string          `json:"detail"`
	Fix     string          `json:"fix,omitempty"`
	Setting string          `json:"setting,omitempty"`
}

func printReportJSON(out io.Writer, report doctortui.Report) error {
	checks := make([]reportedCheck, 0, len(report.Checks))
	for _, check := range report.Checks {
		reported := reportedCheck{ID: check.ID, Agent: check.Agent, Title: check.Title, State: check.State, Detail: check.Detail, Setting: check.Setting}
		if check.Fix != nil {
			reported.Fix = check.Fix.Action
		}
		checks = append(checks, reported)
	}
	status := "ok"
	if report.Problems() > 0 {
		status = "attention"
	}
	return json.NewEncoder(out).Encode(map[string]any{"status": status, "checks": checks})
}

func printReport(out io.Writer, report doctortui.Report) {
	for _, group := range []struct {
		heading string
		state   doctortui.State
	}{{"Needs attention", doctortui.Broken}, {"Worth knowing", doctortui.Reminder}, {"Working", doctortui.Working}, {"Not added", doctortui.NotAdded}} {
		heading := group.heading
		for _, check := range report.Checks {
			if check.State != group.state {
				continue
			}
			if heading != "" {
				fmt.Fprintln(out, heading)
				heading = ""
			}
			fmt.Fprintf(out, "  %s: %s\n", check.Name(), check.Detail)
		}
		if heading == "" {
			fmt.Fprintln(out)
		}
	}
	if len(report.AbsentAgents) > 0 {
		fmt.Fprintf(out, "Not on this machine: %s\n\n", strings.Join(report.AbsentAgents, ", "))
	}
	if report.Problems() == 0 {
		fmt.Fprintln(out, "Nothing needs attention. Run hunkyard doctor in a terminal to change settings.")
		return
	}
	fmt.Fprintln(out, "Run hunkyard doctor in a terminal to fix these.")
}
