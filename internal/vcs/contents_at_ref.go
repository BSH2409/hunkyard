package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// BatchReader reads many files at one ref in one VCS call. Backends without
// it keep the per-file path.
type BatchReader interface {
	// ContentsAtRef returns the content of paths at ref, by path, without
	// the paths ref does not hold. It fails when it cannot tell what one of
	// them is; callers then read the files one by one.
	ContentsAtRef(ref string, paths []string, dir string) (map[string][]byte, error)
}

var errBatchRead = errors.New("batched read did not split cleanly")

func (g *GitVCS) ContentsAtRef(ref string, paths []string, dir string) (map[string][]byte, error) {
	// An unknown ref reads as if every path were missing, so the first
	// request is ref itself.
	var requests strings.Builder
	requests.WriteString(ref + "^{tree}\n")
	for _, path := range paths {
		if strings.ContainsAny(path, "\r\n") {
			return nil, errBatchRead
		}
		requests.WriteString(ref + ":" + path + "\n")
	}
	cmd := exec.Command("git", "cat-file", "--batch")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(requests.String())
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git cat-file: %w", err)
	}
	kind, _, out, err := nextBatchObject(out)
	if err != nil || kind != "tree" {
		return nil, errBatchRead
	}
	contents := make(map[string][]byte, len(paths))
	for _, path := range paths {
		var content []byte
		if kind, content, out, err = nextBatchObject(out); err != nil {
			return nil, err
		}
		switch kind {
		case "blob":
			contents[path] = content
		case "missing":
		default:
			return nil, errBatchRead
		}
	}
	return contents, nil
}

// nextBatchObject splits the first answer off git cat-file --batch output:
// "<name> missing\n", or "<id> <kind> <size>\n<content>\n".
func nextBatchObject(out []byte) (kind string, content, rest []byte, err error) {
	header, rest, found := bytes.Cut(out, []byte("\n"))
	if !found {
		return "", nil, nil, errBatchRead
	}
	if bytes.HasSuffix(header, []byte(" missing")) {
		return "missing", nil, rest, nil
	}
	fields := strings.Fields(string(header))
	if len(fields) != 3 {
		return "", nil, nil, errBatchRead
	}
	size, err := strconv.Atoi(fields[2])
	if err != nil || size < 0 || size >= len(rest) {
		return "", nil, nil, errBatchRead
	}
	return fields[1], rest[:size:size], rest[size+1:], nil
}
