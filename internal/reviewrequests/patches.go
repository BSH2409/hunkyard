package reviewrequests

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	// A larger diff goes into files, which the agent opens as it needs them.
	inlineLimit = 300_000
	// partLimit is how much of a diff one reader still reads closely.
	partLimit = 120_000
	// patchLimit is what Claude's Read tool shows in one go.
	patchLimit = 60_000
	diffLimit  = 20_000_000
	// A longer line is generated or minified code.
	lineLimit = 5_000
	// A file with longer lines on average is recorded data or generated code.
	dataLineLength = 500
	dataLimit      = 20_000
	dataShown      = 4_000
)

var hunkStart = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)`)

// patches is a diff that is too large for a prompt, as numbered files in a folder of
// the private copy.
type patches struct {
	folder string
	names  []string
	parts  []part
}

// part is what one reader gets of a large diff.
type part struct {
	diff  string
	files []string
}

// fileDiffs cuts a diff where a file starts, and drops the "diff --git " there. Git
// shows the files in the same order as it names them.
func fileDiffs(diff string) []string { return strings.Split("\n"+diff, "\ndiff --git ")[1:] }

// sections is the diff by file. The files that are data are cut to their start, and
// named in data.
func (c checkout) sections() (diffs map[string]string, data []string) {
	diffs = map[string]string{}
	for i, section := range fileDiffs(c.diff) {
		section = "diff --git " + strings.TrimSuffix(section, "\n") + "\n"
		if len(section) > dataLimit && len(section)/strings.Count(section, "\n") > dataLineLength {
			section = strings.ToValidUTF8(section[:dataShown], "") + "\n… (the rest of this data is left out)\n"
			data = append(data, c.files[i])
		}
		diffs[c.files[i]] = section
	}
	return diffs, data
}

func (c checkout) joined(sections map[string]string) string {
	var diff strings.Builder
	for _, file := range c.files {
		diff.WriteString(sections[file])
	}
	return diff.String()
}

// writePatches keeps the order of the diff, so that the files of a folder of the
// repository stay together. The folder has a random name, which a pull request
// cannot use itself.
func (c checkout) writePatches(sections map[string]string) (patches, error) {
	folder, err := os.MkdirTemp(c.folder, "pull-request-diff-")
	if err != nil {
		return patches{}, err
	}
	written := patches{folder: filepath.Base(folder)}
	var patch, index strings.Builder
	write := func() error {
		if patch.Len() == 0 {
			return nil
		}
		name := fmt.Sprintf("%04d.patch", len(written.names)+1)
		written.names = append(written.names, name)
		err := os.WriteFile(filepath.Join(folder, name), []byte(patch.String()), 0o600)
		patch.Reset()
		return err
	}
	for _, file := range c.files {
		for _, piece := range pieces(sections[file]) {
			if patch.Len()+len(piece) > patchLimit {
				if err := write(); err != nil {
					return patches{}, err
				}
			}
			patch.WriteString(piece)
			fmt.Fprintf(&index, "%04d.patch: %s\n", len(written.names)+1, file)
			last := len(written.parts) - 1
			if last < 0 || len(written.parts[last].diff)+len(piece) > partLimit {
				written.parts = append(written.parts, part{})
				last++
			}
			written.parts[last].diff += piece
			if !slices.Contains(written.parts[last].files, file) {
				written.parts[last].files = append(written.parts[last].files, file)
			}
		}
	}
	if err := write(); err != nil {
		return patches{}, err
	}
	return written, os.WriteFile(filepath.Join(folder, "index.txt"), []byte(index.String()), 0o600)
}

// pieces cuts the diff of one file where it exceeds the size of a patch. Each piece
// says which file and lines it is about.
func pieces(diff string) []string {
	var (
		cut              []string
		header, piece    strings.Builder
		oldLine, newLine int
		isInHunk         bool
	)
	for line := range strings.Lines(diff) {
		if len(line) > lineLimit {
			line = strings.ToValidUTF8(line[:lineLimit], "") + "… (the rest of this line is left out)\n"
		}
		start := hunkStart.FindStringSubmatch(line)
		if start == nil && !isInHunk {
			header.WriteString(line)
			piece.WriteString(line)
			continue
		}
		if piece.Len()+len(line) > patchLimit {
			cut = append(cut, piece.String())
			piece.Reset()
			piece.WriteString(header.String())
			if start == nil {
				fmt.Fprintf(&piece, "@@ -%d +%d @@ (continued)\n", oldLine, newLine)
			}
		}
		piece.WriteString(line)
		switch {
		case start != nil:
			isInHunk = true
			oldLine, _ = strconv.Atoi(start[1])
			newLine, _ = strconv.Atoi(start[2])
		case line[0] == '+':
			newLine++
		case line[0] == '-':
			oldLine++
		case line[0] == ' ':
			oldLine++
			newLine++
		}
	}
	return append(cut, piece.String())
}
