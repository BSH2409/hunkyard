package preferences

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Where HEAD was when the prompt arrived: the commit, empty before the first
// one, and how many moves its reflog had.
type turnStart struct {
	Root   string `json:"root"`
	Commit string `json:"commit,omitempty"`
	Moves  int    `json:"moves"`
}

func headPosition(root string) *turnStart {
	return &turnStart{
		Root:   root,
		Commit: strings.TrimSpace(gitOutput(root, "rev-parse", "--verify", "--quiet", "HEAD")),
		Moves:  headMoves(root),
	}
}

func headMoves(root string) int {
	return strings.Count(gitOutput(root, "log", "--walk-reflogs", "--format=%H", "HEAD"), "\n")
}

var commitMove = regexp.MustCompile(`^commit( \((initial|amend)\))?: `)

// The reflog tells the commits made in the turn from those that a pull, rebase,
// merge or checkout brought in.
func (t *turnStart) commitsSince(root string) []string {
	if t == nil || t.Root != root {
		return nil
	}
	moves := headMoves(root) - t.Moves
	if moves <= 0 {
		return nil
	}
	var commits []string
	for line := range strings.Lines(gitOutput(root, "log", "--walk-reflogs", "--max-count="+strconv.Itoa(moves), "--format=%H %gs", "HEAD")) {
		if commit, move, _ := strings.Cut(line, " "); commitMove.MatchString(move) {
			commits = append(commits, commit)
		}
	}
	return commits
}

const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// The comparison with the start of the turn gives the lines their current
// numbers; it also has lines from commits made elsewhere, which are dropped.
func (t *turnStart) changedFiles(root string, commits []string) []ChangedFile {
	uncommitted := changedFiles(root, "HEAD")
	if len(commits) == 0 {
		return uncommitted
	}
	written := map[string]bool{}
	for _, file := range uncommitted {
		for _, line := range file.Added {
			written[line.key()] = true
		}
	}
	show := append([]string{"-c", "core.quotepath=off", "-c", "log.showRoot=true", "log", "--no-walk", "--no-merges", "--format=", "--patch"}, plainDiff...)
	_ = readPatch(strings.NewReader(gitOutput(root, append(show, commits...)...)), func(line AddedLine) { written[line.key()] = true }, func(string) {})
	files := changedFiles(root, cmp.Or(t.Commit, emptyTree))
	for i := range files {
		files[i].Added = slices.DeleteFunc(files[i].Added, func(line AddedLine) bool { return !written[line.key()] })
	}
	return slices.DeleteFunc(files, func(file ChangedFile) bool { return len(file.Added) == 0 })
}
