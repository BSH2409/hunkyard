package shellscript

import (
	"path"
	"slices"
	"strings"
)

var gitValueOptions = []string{"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env"}

// GitSubcommand returns the words from the subcommand on, and the folder it works in.
func GitSubcommand(words []string, dir string) (gitDir string, rest []string, ok bool) {
	if len(words) < 2 || path.Base(words[0]) != "git" {
		return "", nil, false
	}
	gitDir = dir
	i := 1
	for i < len(words) && strings.HasPrefix(words[i], "-") {
		if slices.Contains(gitValueOptions, words[i]) && i+1 < len(words) {
			if words[i] == "-C" && !strings.Contains(words[i+1], Unresolved) {
				gitDir = Resolve(gitDir, words[i+1])
			}
			i++
		}
		i++
	}
	if i >= len(words) {
		return "", nil, false
	}
	return gitDir, words[i:], true
}
