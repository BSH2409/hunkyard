// Package commandguard blocks shell commands that would discard work nobody can bring back.
package commandguard

import (
	"cmp"
	"path"

	"github.com/BSH2409/hunkyard/internal/denials"
	"github.com/BSH2409/hunkyard/internal/shellscript"
	"github.com/BSH2409/hunkyard/internal/toolhooks"
	"github.com/BSH2409/hunkyard/internal/tools"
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
	switches, err := tools.Read(tools.File(home))
	if err != nil {
		return toolhooks.Reply{}, err
	}
	loss, err := lossOf(home, call.Cwd, commands, switches)
	if loss == "" {
		return toolhooks.Reply{}, err
	}
	return denials.DenyUnlessAllowed(home, call, command, loss)
}

// optionOfVerb names the option for each Git verb that loses something other than
// uncommitted changes.
var optionOfVerb = map[string]string{
	"stash":  tools.CommandGuardStashes,
	"branch": tools.CommandGuardBranches,
	"push":   tools.CommandGuardPushes,
}

// lossOf says what the first destructive command would lose, of what the user wants
// blocked. An error in one check does not hide what another finds.
func lossOf(home, cwd string, commands []shellscript.Command, switches tools.Switches) (loss string, err error) {
	stashes := map[string]*earlierStash{}
	for _, run := range commands {
		dir := shellscript.Resolve(cwd, run.Dir)
		words := shellscript.ExpandAlternatives(run.Words)
		var failure error
		option := tools.CommandGuardFolders
		if gitDir, rest, isGit := shellscript.GitSubcommand(words, dir); isGit {
			repo := repository{dir: gitDir, options: locationOptions(words[1 : len(words)-len(rest)])}
			if stashes[gitDir] == nil {
				stashes[gitDir] = &earlierStash{}
			}
			option = cmp.Or(optionOfVerb[rest[0]], tools.CommandGuardChanges)
			loss, failure = gitLoss(repo, rest[0], rest[1:], stashes[gitDir])
		} else if path.Base(words[0]) == "rm" {
			loss, failure = removalLoss(home, cwd, dir, words[1:])
		}
		if loss != "" && switches.IsOptionOn(option) {
			return loss, nil
		}
		if failure != nil {
			err = failure
		}
	}
	return "", err
}
