package preferences

import (
	"regexp"
	"slices"
	"strings"
)

var (
	diffIndexLine = regexp.MustCompile(`(?m)^index [0-9a-f]{7,40}\.\.([0-9a-f]{7,40})\b`)
	diffNewName   = regexp.MustCompile(`(?m)^\+\+\+ (?:b/)?([^\t\n]+)`)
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

// codeSentBy lists the code files a push of commit changes: those that differ
// from where commit left the default branch and, when output says what the
// remote branch was at, from there too.
func codeSentBy(commit, dir, output string) []changedFile {
	_, base := pushBase(commit, dir, output)
	if base == "" {
		return nil
	}
	sent := codeChanged(base, commit, dir)
	previous := previousCommit(commit, output)
	if previous == "" || previous == base {
		return sent
	}
	sinceLastPush := codeChanged(previous, commit, dir)
	return slices.DeleteFunc(sent, func(file changedFile) bool { return !slices.Contains(sinceLastPush, file) })
}

// previousCommit is what output says the remote branch was at before a push
// of commit.
func previousCommit(commit, output string) string {
	for _, match := range pushedRange.FindAllStringSubmatch(output, -1) {
		if strings.HasPrefix(commit, match[2]) {
			return match[1]
		}
	}
	return ""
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
