package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/turntests"
)

const toolsTestsUsage = `Usage: hunkyard tools tests [COMMAND | --clear]

Show, set or remove the command that Tests after edits runs in this repository.
Quote it: hunkyard tools tests 'go test ./...'`

func runToolsTests(args []string) {
	home, err := os.UserHomeDir()
	if err == nil {
		var cwd string
		if cwd, err = os.Getwd(); err == nil {
			err = toolsTests(os.Stdout, home, cwd, args)
		}
	}
	clicmd.Exit(err)
}

func toolsTests(stdout io.Writer, home, cwd string, args []string) error {
	switch {
	case len(args) == 0:
		command, err := turntests.Command(home, cwd)
		if err != nil {
			return err
		}
		if command == "" {
			command = "No test command for this repository"
		}
		fmt.Fprintln(stdout, command)
		return nil
	case len(args) == 1 && args[0] == "--clear":
		return turntests.SetCommand(home, cwd, "")
	case len(args) == 1 && strings.TrimSpace(args[0]) != "" && !strings.HasPrefix(args[0], "-"):
		return turntests.SetCommand(home, cwd, args[0])
	}
	return toolsUsageError(toolsTestsUsage)
}
