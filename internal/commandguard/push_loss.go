package commandguard

import (
	"cmp"
	"slices"
	"strings"
)

// pushLoss compares with the remote as last fetched, so it needs no network.
// --force-with-lease passes: Git itself refuses it when the remote has commits
// that were never fetched.
func pushLoss(repo repository, words []string) (string, error) {
	read := gitArguments(words, "-o", "--push-option", "--repo", "--receive-pack", "--exec")
	operands := slices.Concat(read.Operands, read.Paths)
	isForced := read.Has("f", "--force", "--mirror")
	if read.Has("n", "--dry-run") || !isForced && !slices.ContainsFunc(operands, func(operand string) bool { return strings.HasPrefix(operand, "+") }) {
		return "", nil
	}
	branch, err := repo.read("symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return "", err
	}
	branch = strings.TrimSpace(branch)
	if len(operands) == 0 {
		remote, err := pushRemote(repo, branch)
		if err != nil {
			return "", err
		}
		operands = []string{remote}
	}
	remote, refspecs := operands[0], operands[1:]
	if read.Has("", "--mirror", "--all", "--branches") {
		return overwriteLoss(repo, remote, "--remotes="+remote, "--not", "--branches")
	}
	if len(refspecs) == 0 {
		refspecs = []string{"HEAD"}
	}
	for _, refspec := range refspecs {
		loss, err := refspecLoss(repo, remote, branch, refspec, isForced)
		if loss != "" || err != nil {
			return loss, err
		}
	}
	return "", nil
}

func refspecLoss(repo repository, remote, branch, refspec string, isForced bool) (string, error) {
	refspec, isRefspecForced := strings.CutPrefix(refspec, "+")
	source, target, _ := strings.Cut(refspec, ":")
	if source == "" || !isForced && !isRefspecForced {
		return "", nil
	}
	target = strings.TrimPrefix(cmp.Or(target, source), "refs/heads/")
	if target == "HEAD" {
		target = branch
	}
	onRemote := remote + "/" + target
	// Commits that a rebase only moved are still in what is pushed.
	return overwriteLoss(repo, onRemote, "--cherry-pick", "--right-only", source+"...refs/remotes/"+onRemote)
}

func pushRemote(repo repository, branch string) (string, error) {
	for _, key := range []string{"branch." + branch + ".pushRemote", "remote.pushDefault", "branch." + branch + ".remote"} {
		if remote, err := repo.read("config", "--get", key); remote != "" || err != nil {
			return strings.TrimSpace(remote), err
		}
	}
	return "origin", nil
}

func overwriteLoss(repo repository, onRemote string, commits ...string) (string, error) {
	lost, err := repo.count(commits...)
	if lost == 0 {
		return "", err
	}
	return "overwrites " + counted(lost, "commit") + " on " + onRemote, err
}
