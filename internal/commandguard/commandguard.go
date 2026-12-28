// Package commandguard blocks shell commands that would discard work nobody can bring back.
package commandguard

import (
	"path"

	"github.com/BSH2409/hunkyard/internal/denials"
	"github.com/BSH2409/hunkyard/internal/shellscript"
	"github.com/BSH2409/hunkyard/internal/toolhooks"
)

func Handle(home string, call toolhooks.Call) (toolhooks.Reply, error) {
	if call.Event != toolhooks.PreToolUse {
		return toolhooks.Reply{}, nil
	}
	command := call.Command()
	if command == "" {
		return toolhooks.Reply{}, nil
	}
	commands := shellscript.Read(command)
	if denials.IsUserOnly(commands) {
		return denials.RefuseUserOnly(), nil
	}
	loss, err := lossOf(home, call.Cwd, commands)
	if loss == "" {
		return toolhooks.Reply{}, err
	}
	return denials.Deny(home, call, command, loss)
}

// lossOf says what the first destructive command would lose. An error in one
// check does not hide what another finds.
func lossOf(home, cwd string, commands []shellscript.Command) (loss string, err error) {
	stashes := map[string]*earlierStash{}
	for _, run := range commands {
		dir := shellscript.Resolve(cwd, run.Dir)
		words := shellscript.ExpandAlternatives(run.Words)
		var failure error
		if gitDir, rest, isGit := shellscript.GitSubcommand(words, dir); isGit {
			repo := repository{dir: gitDir, options: locationOptions(words[1 : len(words)-len(rest)])}
			if stashes[gitDir] == nil {
				stashes[gitDir] = &earlierStash{}
			}
			loss, failure = gitLoss(repo, rest[0], rest[1:], stashes[gitDir])
		} else if path.Base(words[0]) == "rm" {
			loss, failure = removalLoss(home, cwd, dir, words[1:])
		}
		if loss != "" {
			return loss, nil
		}
		if failure != nil {
			err = failure
		}
	}
	return "", err
}
