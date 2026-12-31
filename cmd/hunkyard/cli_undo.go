package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/undo"
)

const undoUsage = `Usage: hunkyard undo [--json]
       hunkyard undo ID [--yes] [--json]
       hunkyard undo --clear

List the shell commands of Claude Code and Codex that changed files in this
repository, newest first. With an ID, show what the command changed and ask
before putting it back. If any of those files changed since, nothing is undone.

  --yes    Do not ask
  --json   Print JSON; an ID without --yes only shows the changes
  --clear  Delete everything recorded for this repository

An undo is listed too, so it can be undone. Entries are kept for 7 days and up to
500 MB for each repository, unless you change that in hunkyard tools, in
~/.hunkyard/undo. Edits you make while a command
runs or waits for approval count as its changes.

Not covered: files Git ignores, files over 50 MB, files outside the repository,
submodules, commits and branch moves, databases and remote changes, and what a
background command changes after it returns.

Switch recording on with hunkyard tools on undo.
To review a folder named undo, use hunkyard ./undo.`

// undoRequest is what the arguments of hunkyard undo ask for.
type undoRequest struct {
	id                          string
	isConfirmed, asJSON, clears bool
}

func parseUndo(args []string) (undoRequest, bool) {
	var request undoRequest
	parser := flag.NewFlagSet("undo", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	parser.BoolVar(&request.isConfirmed, "yes", false, "")
	parser.BoolVar(&request.asJSON, "json", false, "")
	parser.BoolVar(&request.clears, "clear", false, "")
	if parser.Parse(clicmd.ReorderFlagsFirst(args, map[string]bool{"yes": true, "json": true, "clear": true})) != nil || parser.NArg() > 1 {
		return undoRequest{}, false
	}
	request.id = parser.Arg(0)
	isValid := !request.isConfirmed || request.id != ""
	if request.clears {
		isValid = request == undoRequest{clears: true}
	}
	return request, isValid
}

func runUndo(args []string) {
	request, isValid := parseUndo(args)
	if !isValid {
		fmt.Fprintln(os.Stderr, undoUsage)
		clicmd.ExitCode(2)
	}
	home, err := os.UserHomeDir()
	var cwd string
	if err == nil {
		cwd, err = os.Getwd()
	}
	if err == nil {
		err = undo.Sweep(home)
	}
	if err != nil {
		clicmd.Exit(err)
	}
	command := undoCommand{home: home, cwd: cwd, stdin: os.Stdin, stdout: os.Stdout,
		canAsk: term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))}
	clicmd.Exit(command.run(request))
}

type undoCommand struct {
	home, cwd string
	stdin     io.Reader
	stdout    io.Writer
	canAsk    bool
}

func (c undoCommand) run(request undoRequest) error {
	switch {
	case request.clears:
		if err := undo.Clear(c.home, c.cwd); err != nil {
			return err
		}
		fmt.Fprintln(c.stdout, "Deleted everything recorded for this repository.")
		return nil
	case request.id == "":
		return c.list(request.asJSON)
	case request.asJSON && !request.isConfirmed:
		found, err := undo.Find(c.home, request.id)
		if err != nil {
			return c.printJSON(undoReply{Error: err.Error()}, err)
		}
		return c.printJSON(found, nil)
	case request.asJSON:
		return c.restoreAsJSON(request.id)
	}
	return c.restore(request)
}

func (c undoCommand) list(asJSON bool) error {
	listing, err := undo.List(c.home, c.cwd)
	if err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(listing, nil)
	}
	if listing.Skipped != "" {
		fmt.Fprintf(c.stdout, "Commands are not recorded in this repository: %s. hunkyard undo --clear tries again.\n", listing.Skipped)
	} else if len(listing.Entries) == 0 {
		fmt.Fprintln(c.stdout, "Nothing to undo in this repository.")
		c.sayWhenOff()
	}
	for _, entry := range listing.Entries {
		fmt.Fprintf(c.stdout, "%s  %s\n", entry.ID, describeUndo(entry))
		c.printFiles(entry, listedFiles)
	}
	return nil
}

func (c undoCommand) sayWhenOff() {
	switches, err := tools.Read(tools.File(c.home))
	if err != nil || !switches.IsOn(tools.Claude, tools.Undo) && !switches.IsOn(tools.Codex, tools.Undo) {
		fmt.Fprintln(c.stdout, "Commands are not recorded: switch it on with hunkyard tools on undo.")
	}
}

const listedFiles = 5

func describeUndo(entry undo.Summary) string {
	source := "undo of " + entry.Undoes
	if entry.Undoes == "" {
		var hosts []string
		for _, host := range entry.Hosts {
			hosts = append(hosts, host.Name())
		}
		source = strings.Join(hosts, " and ")
	}
	return fmt.Sprintf("%s  %s  %s changed", entry.Time.Local().Format("2006-01-02 15:04"), source, termui.Plural(len(entry.Files), "file"))
}

func (c undoCommand) printFiles(entry undo.Summary, limit int) {
	for i, file := range entry.Files {
		if i == limit {
			fmt.Fprintf(c.stdout, "  and %d more\n", len(entry.Files)-limit)
			break
		}
		fmt.Fprintf(c.stdout, "  %-8s  %s\n", file.Change, file.Path)
	}
	for _, path := range entry.NotRecorded {
		fmt.Fprintf(c.stdout, "  cannot be restored  %s\n", path)
	}
}

func (c undoCommand) restore(request undoRequest) error {
	entry, err := undo.Find(c.home, request.id)
	if err != nil {
		return err
	}
	fmt.Fprintln(c.stdout, describeUndo(entry))
	c.printFiles(entry, len(entry.Files))
	if !request.isConfirmed {
		if !c.canAsk {
			return errors.New("rerun with --yes to restore")
		}
		fmt.Fprintf(c.stdout, "Restore %s? [y/N] ", termui.Plural(len(entry.Files), "file"))
		answer, _ := bufio.NewReader(c.stdin).ReadString('\n')
		if answer = strings.ToLower(strings.TrimSpace(answer)); answer != "y" && answer != "yes" {
			fmt.Fprintln(c.stdout, "Nothing was changed.")
			return nil
		}
	}
	done, err := undo.Restore(c.home, request.id)
	if err != nil && done.Undo == "" {
		return fmt.Errorf("Not restored: %w", err) //nolint:staticcheck // A sentence for the user.
	}
	if done.Undo == "" {
		fmt.Fprintln(c.stdout, "These files already are as they were.")
		return nil
	}
	fmt.Fprintf(c.stdout, "%s restored. To take that back: hunkyard undo %s\n", termui.Plural(done.Restored, "file"), done.Undo)
	return err
}

// undoReply is read by integrations/claude-code-tools/hooks/undo-row.tsx.
type undoReply struct {
	undo.Restoration
	Error        string      `json:"error,omitempty"`
	ChangedSince []undo.Path `json:"changed_since,omitempty"`
}

func (c undoCommand) restoreAsJSON(id string) error {
	done, err := undo.Restore(c.home, id)
	reply := undoReply{Restoration: done}
	if err != nil {
		reply.Error = err.Error()
		var changed *undo.ChangedSinceError
		if errors.As(err, &changed) {
			reply.ChangedSince = changed.Paths
		}
	}
	return c.printJSON(reply, err)
}

// printJSON leaves a failure to the JSON and the exit code.
func (c undoCommand) printJSON(value any, failure error) error {
	if err := json.NewEncoder(c.stdout).Encode(value); err != nil {
		return err
	}
	if failure != nil {
		return clicmd.ExitError{Code: 1, Err: clicmd.ErrReported}
	}
	return nil
}
