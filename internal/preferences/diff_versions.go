package preferences

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

var (
	diffIndexLine = regexp.MustCompile(`(?m)^index [0-9a-f]{7,40}\.\.([0-9a-f]{7,40})\b`)
	diffNewName   = regexp.MustCompile(`(?m)^\+\+\+ (?:b/)?([^\t\n]+)`)
	pushedRange   = regexp.MustCompile(`(?m)^\s*\+?\s*([0-9a-f]{7,40})\.{2,3}([0-9a-f]{7,40})\s+\S+ -> `)
)

// changedFile is a file a push changes, with the content version it leaves.
type changedFile struct{ path, version string }

// shownVersions are the file contents whose diff output prints. git names the
// new content of each file in its index line; when a filter removed those
// lines, the files that are named are taken as they are in root now.
func shownVersions(output, root string) []string {
	var versions []string
	for _, match := range diffIndexLine.FindAllStringSubmatch(output, -1) {
		versions = append(versions, match[1])
	}
	if len(versions) > 0 || root == "" {
		return versions
	}
	for _, match := range diffNewName.FindAllStringSubmatch(output, -1) {
		if version := strings.TrimSpace(gitOutput(root, "hash-object", "--", match[1])); version != "" {
			versions = append(versions, version)
		}
	}
	return versions
}

func isVersionAmong(version string, shown []string) bool {
	return slices.ContainsFunc(shown, func(prefix string) bool { return strings.HasPrefix(version, prefix) })
}

// pushedCommit is the branch and commit a push sends from the working tree at
// dir: the ones its refspec names, or those checked out. Both are empty for a
// push that deletes a branch or sends tags.
func pushedCommit(args []string, dir string) (branch, commit string) {
	var positional []string
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--delete" || arg == "-d" || arg == "--tags":
			return "", ""
		case arg == "-o" || arg == "--push-option":
			i++
		case !strings.HasPrefix(arg, "-"):
			positional = append(positional, arg)
		}
	}
	source := "HEAD"
	if len(positional) > 1 {
		source, _, _ = strings.Cut(strings.TrimPrefix(positional[1], "+"), ":")
	}
	if source == "" || strings.HasPrefix(source, "refs/tags/") || gitOutput(dir, "rev-parse", "--verify", "--quiet", "refs/tags/"+source) != "" {
		return "", ""
	}
	commit = gitOutput(dir, "rev-parse", "--verify", "--quiet", source+"^{commit}")
	if commit == "" {
		source, commit = "HEAD", gitOutput(dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	}
	branch = strings.TrimSpace(gitOutput(dir, "rev-parse", "--abbrev-ref", source))
	return cmp.Or(branch, source), strings.TrimSpace(commit)
}

// codeSentBy lists the code files a push of commit changes: those that differ
// from where commit left the default branch and, when output says what the
// remote branch was at, from there too.
func codeSentBy(commit, dir, output string) []changedFile {
	_, base, previous := pushBase(commit, dir, output)
	if base == "" {
		return nil
	}
	sent := codeChanged(base, commit, dir)
	if previous == "" || previous == base {
		return sent
	}
	sinceLastPush := codeChanged(previous, commit, dir)
	return slices.DeleteFunc(sent, func(file changedFile) bool { return !slices.Contains(sinceLastPush, file) })
}

// pushBase is where commit left the default branch, and what output says the
// remote branch was at before the push. A push to the default branch has moved
// it to commit already: its base is previous, and defaultBranch is empty.
func pushBase(commit, dir, output string) (defaultBranch, base, previous string) {
	for _, branch := range []string{"origin/HEAD", "origin/main", "origin/master"} {
		if base = strings.TrimSpace(gitOutput(dir, "merge-base", commit, branch)); base != "" {
			defaultBranch = strings.TrimSpace(gitOutput(dir, "rev-parse", "--abbrev-ref", branch))
			break
		}
	}
	for _, match := range pushedRange.FindAllStringSubmatch(output, -1) {
		if strings.HasPrefix(commit, match[2]) {
			previous = match[1]
		}
	}
	if base == commit {
		return "", previous, previous
	}
	return defaultBranch, base, previous
}

func codeChanged(base, commit, dir string) []changedFile {
	var changed []changedFile
	for line := range strings.Lines(gitOutput(dir, "diff", "--raw", "--no-abbrev", "--no-renames", "--diff-filter=d", base, commit)) {
		entry, name, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		if fields := strings.Fields(entry); len(fields) == 5 && languageOf(name) != "" {
			changed = append(changed, changedFile{path: name, version: fields[3]})
		}
	}
	return changed
}
