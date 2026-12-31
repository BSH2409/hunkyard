package commandguard

import (
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/shellscript"
)

// earlierStash is what the same command line did to the stash before the command
// being judged: the checks see the repository as it was before all of them.
type earlierStash struct{ isSaved, isApplied bool }

// gitArguments leaves out names that only the shell can tell.
func gitArguments(words []string, valued ...string) shellscript.Arguments {
	isUnknown := func(name string) bool { return strings.Contains(name, shellscript.Unresolved) }
	read := shellscript.ReadArguments(words, valued...)
	read.Operands = slices.DeleteFunc(read.Operands, isUnknown)
	read.Paths = slices.DeleteFunc(read.Paths, isUnknown)
	return read
}

func gitLoss(repo repository, verb string, words []string, stash *earlierStash) (string, error) {
	switch verb {
	case "reset":
		if gitArguments(words).Has("", "--hard") {
			return trackedChangesLoss(repo, stash)
		}
	case "checkout":
		return checkoutLoss(repo, words, stash)
	case "switch":
		if gitArguments(words, "-c", "-C", "--create", "--force-create").Has("f", "--force", "--discard-changes") {
			return trackedChangesLoss(repo, stash)
		}
	case "restore":
		return restoreLoss(repo, words, stash)
	case "clean":
		return cleanLoss(repo, words)
	case "push":
		return pushLoss(repo, words)
	case "branch":
		return branchLoss(repo, words)
	case "stash":
		return stashLoss(repo, words, stash)
	}
	return "", nil
}

func uncommittedLoss(files int) string {
	if files == 0 {
		return ""
	}
	return "discards uncommitted changes in " + counted(files, "file")
}

func trackedChangesLoss(repo repository, stash *earlierStash) (string, error) {
	if stash.isSaved {
		return "", nil
	}
	found, err := repo.changes("no")
	return uncommittedLoss(found.staged + found.unstaged), err
}

func checkoutLoss(repo repository, words []string, stash *earlierStash) (string, error) {
	read := gitArguments(words, "-b", "-B", "--orphan")
	// These take one side of a conflict, or ask about each change.
	if stash.isSaved || read.Has("mp", "--ours", "--theirs", "--merge", "--patch") {
		return "", nil
	}
	paths, isFromIndex := read.Paths, len(read.Operands) == 0
	if !read.HasSeparator && len(read.Operands) > 0 {
		isRevision, err := repo.has(read.Operands[0] + "^{commit}")
		if err != nil {
			return "", err
		}
		isRevision = isRevision || read.Operands[0] == "-"
		paths, isFromIndex = read.Operands, !isRevision
		if isRevision {
			paths = read.Operands[1:]
		}
	}
	if len(paths) == 0 {
		if read.Has("f", "--force") {
			return trackedChangesLoss(repo, stash)
		}
		return "", nil
	}
	found, err := repo.changes("no", paths...)
	if isFromIndex {
		return uncommittedLoss(found.unstaged), err
	}
	return uncommittedLoss(found.staged + found.unstaged), err
}

func restoreLoss(repo repository, words []string, stash *earlierStash) (string, error) {
	read := gitArguments(words, "-s", "--source")
	isStaged := read.Has("S", "--staged")
	paths := slices.Concat(read.Operands, read.Paths)
	if stash.isSaved || len(paths) == 0 || isStaged && !read.Has("W", "--worktree") || read.Has("mp", "--ours", "--theirs", "--merge", "--patch") {
		return "", nil
	}
	found, err := repo.changes("no", paths...)
	if isStaged {
		return uncommittedLoss(found.staged + found.unstaged), err
	}
	return uncommittedLoss(found.unstaged), err
}

func cleanLoss(repo repository, words []string) (string, error) {
	read := gitArguments(words, "-e", "--exclude")
	if !read.Has("f", "--force") || read.Has("ni", "--dry-run", "--interactive") {
		return "", nil
	}
	output, err := repo.read(cleanPreview(words)...)
	removed, noun := 0, "untracked file"
	for line := range strings.Lines(output) {
		name, isRemoved := strings.CutPrefix(strings.TrimSpace(line), "Would remove ")
		if !isRemoved {
			continue
		}
		removed++
		if strings.HasSuffix(name, "/") {
			noun = "untracked file or folder"
		}
	}
	switch {
	case removed == 0:
		return "", err
	case removed > 1 && noun != "untracked file":
		noun = "untracked files and folder"
	}
	return "deletes " + counted(removed, noun), err
}

func cleanPreview(words []string) []string {
	preview := []string{"clean", "--dry-run"}
	for _, word := range words {
		if strings.Contains(word, shellscript.Unresolved) {
			continue
		}
		// Quiet, the preview would list nothing.
		if word != "--quiet" && word != "-q" {
			if strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "--") && !strings.Contains(word, "e") {
				word = strings.ReplaceAll(word, "q", "")
			}
			preview = append(preview, word)
		}
	}
	return preview
}

func branchLoss(repo repository, words []string) (string, error) {
	read := gitArguments(words)
	isForced := read.Has("D") || read.Has("d", "--delete") && read.Has("f", "--force")
	branches := slices.Concat(read.Operands, read.Paths)
	// A deleted remote-tracking branch comes back with the next fetch.
	if !isForced || read.Has("r", "--remotes") || len(branches) == 0 {
		return "", nil
	}
	var deleted, kept []string
	for _, branch := range branches {
		isBranch, err := repo.has("refs/heads/" + branch)
		if err != nil {
			return "", err
		}
		if isBranch {
			deleted = append(deleted, "refs/heads/"+branch)
			kept = append(kept, "--exclude="+branch)
		}
	}
	if len(deleted) == 0 {
		return "", nil
	}
	lost, err := repo.count(slices.Concat(deleted, []string{"--not"}, kept, []string{"--branches", "--remotes", "--tags"})...)
	if lost == 0 {
		return "", err
	}
	return "deletes " + counted(lost, "commit") + " that no other branch has", err
}

func stashLoss(repo repository, words []string, stash *earlierStash) (string, error) {
	action := "push"
	if len(words) > 0 && !strings.HasPrefix(words[0], "-") {
		action, words = words[0], words[1:]
	}
	switch action {
	case "push", "save":
		read := gitArguments(words, "-m", "--message")
		savesOnlyPaths := action == "push" && (read.HasSeparator || len(read.Operands) > 0)
		stash.isSaved = stash.isSaved || !savesOnlyPaths
	case "apply":
		stash.isApplied = true
	case "pop":
		stash.isSaved = false
	case "drop", "clear":
		return stashRemovalLoss(repo, action, stash)
	}
	return "", nil
}

func stashRemovalLoss(repo repository, action string, stash *earlierStash) (string, error) {
	if stash.isSaved && !stash.isApplied {
		stash.isSaved = false
		return trackedChangesLoss(repo, stash)
	}
	count, err := repo.stashes()
	if count == 0 || action == "drop" && stash.isApplied {
		return "", err
	}
	if action == "drop" {
		count = 1
	}
	return "deletes " + counted(count, "stash"), err
}
