// Package turntests runs a repository's test command after a turn that edited files.
package turntests

import (
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/toolhooks"
	"github.com/BSH2409/hunkyard/internal/tools"
)

const (
	// codexTimeLimit stays below the timeout in the Codex plugin's hooks.json, which
	// cannot change without asking every user to trust the plugin again.
	codexTimeLimit = 2 * time.Minute
	sentLines      = 50
)

func Handle(home string, call toolhooks.Call) (toolhooks.Reply, error) {
	switches, err := tools.Read(tools.File(home))
	if err != nil {
		return toolhooks.Reply{}, err
	}
	return answer(home, call, timeLimit(switches, call.Host))
}

func timeLimit(switches tools.Switches, host tools.Host) time.Duration {
	limit := time.Duration(switches.Number(tools.TestMinutes)) * time.Minute
	if host == tools.Codex {
		return min(limit, codexTimeLimit)
	}
	return limit
}

func answer(home string, call toolhooks.Call, limit time.Duration) (toolhooks.Reply, error) {
	if call.Event != toolhooks.PreToolUse && call.Event != toolhooks.Stop {
		return toolhooks.Reply{}, nil
	}
	command, err := Command(home, call.Cwd)
	if command == "" || err != nil {
		return toolhooks.Reply{}, err
	}
	root, err := git(call.Cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return toolhooks.Reply{}, err
	}
	turn := newTurn(home, call.Session, strings.TrimRight(root, "\r\n"))
	if call.Event == toolhooks.PreToolUse {
		return toolhooks.Reply{}, turn.begin()
	}
	hasEdits, isRepeat, err := turn.end()
	if !hasEdits || err != nil {
		return toolhooks.Reply{}, err
	}
	result := runTests(turn.root, command, limit)
	notice := func(text string) toolhooks.Reply {
		return toolhooks.Reply{Notice: "Tests after edits: " + text}
	}
	switch result.outcome {
	case interrupted:
		return toolhooks.Reply{}, nil
	case notStarted:
		return notice("could not start: " + result.detail), nil
	case timedOut:
		return notice("stopped after " + limit.String()), nil
	case passed:
		return notice("passed in " + max(result.spent, time.Second).Round(time.Second).String()), nil
	}
	if isRepeat {
		return notice("failed again"), nil
	}
	// Nothing goes back unless it is on record: the record is what ends the loop.
	if err := turn.recordSentBack(); err != nil {
		return notice("failed"), err
	}
	reply := notice("failed, sent back to " + call.Host.Name())
	reply.Continue = result.failureReport(command)
	return reply, nil
}

// Command returns the test command of the repository that holds cwd, or "".
func Command(home, cwd string) (string, error) {
	switches, err := tools.Read(tools.File(home))
	if err != nil || len(switches.TestCommands) == 0 {
		return "", err
	}
	key, err := repositoryKey(cwd)
	return switches.TestCommands[key], err
}

// SetCommand removes the command when it is empty.
func SetCommand(home, cwd, command string) error {
	key, err := repositoryKey(cwd)
	if err != nil {
		return err
	}
	if key == "" {
		return errors.New("not in a Git repository")
	}
	return tools.SetTestCommand(tools.File(home), key, command)
}

// repositoryKey resolves links first: Git reports the shared folder of a linked
// worktree without them.
func repositoryKey(cwd string) (string, error) {
	folder, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", err
	}
	return preferences.RepositoryKey(folder)
}
