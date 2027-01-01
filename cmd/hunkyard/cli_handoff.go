package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/handoff"
	"github.com/BSH2409/hunkyard/internal/tools"
)

const handoffUsage = `Usage: hunkyard handoff [SESSION] [--to claude|codex] [--json]

Write a session's requests, latest answers, branch and changed files to a file
in ~/.hunkyard/handoffs, and print the command that continues the work in the
other agent. Without SESSION, hand off the session this runs in, or else the
newest Claude Code or Codex session of the current folder.

Options:
  --to HOST  Agent to continue in (default: the one the session is not from)
  --json     Print the file and the command as JSON

No model writes the file. It is readable only by you and deleted after 7 days.
To review a folder named handoff, use hunkyard ./handoff.`

// handoffReply is read by integrations/claude-code-tools/hooks/handoff.tsx.
type handoffReply struct {
	To      tools.Host `json:"to"`
	File    string     `json:"file"`
	Command string     `json:"command"`
}

func runHandoff(args []string) {
	parser := flag.NewFlagSet("handoff", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	to := parser.String("to", "", "Agent to continue in")
	asJSON := parser.Bool("json", false, "Print the file and the command as JSON")
	parseErr := parser.Parse(clicmd.ReorderFlagsFirst(args, map[string]bool{"json": true}))
	target := tools.Host(*to)
	if parseErr != nil || parser.NArg() > 1 || target != "" && !target.IsKnown() {
		fmt.Fprintln(os.Stderr, handoffUsage)
		clicmd.ExitCode(2)
	}
	reply, err := writeHandoff(parser.Arg(0), target, *asJSON)
	if err != nil {
		if *asJSON {
			_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"error": err.Error()})
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		clicmd.ExitCode(1)
	}
	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(reply)
		return
	}
	fmt.Printf("Handoff to %s is ready\n  %s\n", reply.To.Name(), reply.Command)
}

// writeHandoff leaves the step into the folder out of the command only for a
// terminal that is already there. An agent's user pastes it somewhere else.
func writeHandoff(id string, target tools.Host, isRunElsewhere bool) (handoffReply, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return handoffReply{}, err
	}
	current, err := os.Getwd()
	if err != nil {
		return handoffReply{}, err
	}
	host, launchingID, _ := strings.Cut(feedback.LaunchingSession(), ":")
	if tools.Host(host).IsKnown() {
		isRunElsewhere = true
		if id == "" {
			id = launchingID
		}
	}
	var session handoff.Session
	if id != "" {
		session, err = handoff.Find(home, id)
	} else {
		session, err = handoff.Newest(home, current)
	}
	if err != nil {
		return handoffReply{}, err
	}
	if target == "" {
		target = tools.Codex
		if session.Host == tools.Codex {
			target = tools.Claude
		}
	}
	file, err := handoff.Write(home, session, handoff.EnterRepository(session.Folder), time.Now())
	if err != nil {
		return handoffReply{}, err
	}
	folder := session.Folder
	if !isRunElsewhere && samePath(folder, current) {
		folder = ""
	}
	return handoffReply{To: target, File: file, Command: handoff.StartCommand(home, target, folder, file)}, nil
}
