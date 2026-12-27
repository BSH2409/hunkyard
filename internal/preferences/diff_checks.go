package preferences

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func gitOutput(dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// workingDiffDigest fingerprints uncommitted changes so a turn that changed
// nothing, or that was already reviewed, is not reviewed again.
func workingDiffDigest(dir string) string {
	var state strings.Builder
	state.WriteString(gitOutput(dir, append([]string{"diff", "HEAD"}, plainDiff...)...))
	for _, name := range untrackedFiles(dir) {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil {
			fmt.Fprintf(&state, "\x00%s %d %d", name, info.Size(), info.ModTime().UnixNano())
		}
	}
	return digest(state.String())
}

const untrackedFileLimit = 256 * 1024

func untrackedFiles(dir string) []string {
	names := gitOutput(dir, "ls-files", "--others", "--exclude-standard", "-z")
	return strings.FieldsFunc(names, func(r rune) bool { return r == 0 })
}

// key identifies an added line by file and content, so a line the user had
// already written before the turn is not attributed to the agent.
func (l AddedLine) key() string {
	return digest(l.Path + "\x00" + l.Text)[:16]
}

// plainDiff are the git arguments that keep the diff settings in effect out
// of a patch. localonly sets an empty diff.external, with which git fails on
// any change unless --no-ext-diff is given.
var plainDiff = []string{"-U0", "--no-color", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/"}

var hunkHeader = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// readPatch calls added for each line a -U0 patch adds and other for each
// line outside its hunks.
func readPatch(patch io.Reader, added func(AddedLine), other func(string)) error {
	count := func(text string) int {
		if text == "" {
			return 1
		}
		n, _ := strconv.Atoi(text)
		return n
	}
	path, number, removals, additions := "", 0, 0, 0
	scanner := bufio.NewScanner(patch)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		switch header := hunkHeader.FindStringSubmatch(line); {
		case removals > 0 && strings.HasPrefix(line, "-"):
			removals--
		case additions > 0 && strings.HasPrefix(line, "+"):
			added(AddedLine{Path: path, Number: number, Text: line[1:]})
			number, additions = number+1, additions-1
		case header != nil:
			removals, additions = count(header[1]), count(header[3])
			number, _ = strconv.Atoi(header[2])
		case strings.HasPrefix(line, "+++ "):
			// Git ends a name that has spaces with a tab.
			path = strings.TrimSuffix(strings.TrimPrefix(line, "+++ b/"), "\t")
		default:
			other(line)
		}
	}
	return scanner.Err()
}

// changedFiles is the uncommitted changes of the repository at dir, with each
// file's content.
func changedFiles(dir string) []ChangedFile {
	root := strings.TrimSpace(gitOutput(dir, "rev-parse", "--show-toplevel"))
	var files []ChangedFile
	patch := gitOutput(dir, append([]string{"-c", "core.quotepath=off", "diff", "HEAD"}, plainDiff...)...)
	_ = readPatch(strings.NewReader(patch), func(line AddedLine) {
		if len(files) == 0 || files[len(files)-1].Path != line.Path {
			content, _ := os.ReadFile(filepath.Join(root, line.Path))
			files = append(files, ChangedFile{Path: line.Path, Content: string(content)})
		}
		last := &files[len(files)-1]
		last.Added = append(last.Added, line)
	}, func(string) {})
	// New files the agent has not staged are not in `git diff HEAD`; every
	// line of a small untracked text file counts as added.
	for _, name := range untrackedFiles(dir) {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() || info.Size() > untrackedFileLimit {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		files = append(files, newFile(filepath.ToSlash(name), string(data)))
	}
	return files
}
