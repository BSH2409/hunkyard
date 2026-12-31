package reviewrequests

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	// A larger diff goes into files, which the agent opens and shares among its
	// subagents.
	inlineLimit = 300_000
	// patchLimit is what Claude's Read tool shows in one go.
	patchLimit = 60_000
	diffLimit  = 20_000_000
	// A longer line is generated or minified code.
	lineLimit = 5_000
)

var hunkStart = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)`)

// patches is a diff that is too large for a prompt, as numbered files in a folder of
// the private copy.
type patches struct {
	folder string
	names  []string
}

// writePatches keeps the order of the diff, so that the files of a folder of the
// repository stay together. The folder has a random name, which a pull request
// cannot use itself.
func (c checkout) writePatches() (patches, error) {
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
	for i, section := range strings.Split("\n"+c.diff, "\ndiff --git ")[1:] {
		for _, piece := range pieces("diff --git " + strings.TrimSuffix(section, "\n") + "\n") {
			if patch.Len()+len(piece) > patchLimit {
				if err := write(); err != nil {
					return patches{}, err
				}
			}
			patch.WriteString(piece)
			fmt.Fprintf(&index, "%04d.patch: %s\n", len(written.names)+1, c.files[i])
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
