package undo

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // Git's own checksum.
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
)

const (
	snapshotTimeout       = 5 * time.Second
	firstSnapshotMaxBytes = 200 << 20
	fileMaxBytes          = 50 << 20
)

// snapshot is the working tree at one moment.
type snapshot struct {
	Tree string `json:"tree"`
	// Outside are the files and folders that were there and are not covered: what Git
	// ignores, and repositories inside this one.
	Outside []Path `json:"outside,omitempty"`
	// Unrecorded are files that are too large or cannot be read.
	Unrecorded []unrecordedFile `json:"unrecorded,omitempty"`
	// Private are files that others on this machine cannot read. Git does not record that.
	Private []Path `json:"private,omitempty"`
}

type unrecordedFile struct {
	Path        Path   `json:"path"`
	Fingerprint string `json:"fingerprint"`
}

// tooCostlyError is the reason to stop recording a repository.
type tooCostlyError struct{ reason string }

func (e tooCostlyError) Error() string { return e.reason }

func splitNames(list []byte) []string {
	return strings.Split(strings.TrimSuffix(string(list), "\x00"), "\x00")
}

// snapshot also covers the files named in extra, which the repository may ignore by now.
func (s store) snapshot(repo repository, extra []string) (snapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), snapshotTimeout)
	defer cancel()
	taken, isFirst, err := s.takeSnapshot(ctx, repo, extra)
	if errors.Is(err, context.DeadlineExceeded) {
		err = tooCostlyError{fmt.Sprintf("a snapshot takes over %d seconds", int(snapshotTimeout.Seconds()))}
	}
	if err == nil && isFirst {
		var sizes map[string]int64
		if sizes, err = s.objectSizes(); err == nil && total(sizes) > firstSnapshotMaxBytes {
			err = tooCostlyError{fmt.Sprintf("the first snapshot takes over %d MB", firstSnapshotMaxBytes>>20)}
		}
	}
	if isFirst && err != nil {
		err = errors.Join(err, os.RemoveAll(s.path("git")))
	}
	return taken, err
}

func (s store) takeSnapshot(ctx context.Context, repo repository, extra []string) (taken snapshot, isFirst bool, err error) {
	if isFirst, err = s.createGitFolder(ctx, repo); err != nil {
		return snapshot{}, isFirst, err
	}
	// The store is locked, so a lock on its index was left by a Git that was stopped.
	if err := os.Remove(s.path("git", "index.lock")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return snapshot{}, isFirst, err
	}
	var listed, ignored, indexed []byte
	var listErr, ignoredErr, indexErr error
	var lists sync.WaitGroup
	lists.Go(func() {
		listed, listErr = repo.git(ctx, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	})
	lists.Go(func() {
		ignored, ignoredErr = repo.git(ctx, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	})
	lists.Go(func() {
		indexed, indexErr = s.git(ctx, repo.Root, nil, "ls-files", "-z")
	})
	lists.Wait()
	if err := errors.Join(listErr, ignoredErr); err != nil {
		return snapshot{}, isFirst, err
	}
	files := s.sortFiles(repo.Root, append(splitNames(listed), extra...))
	files.Outside = append(files.Outside, ignoredPaths(splitNames(ignored))...)
	if indexErr == nil {
		files.Tree, indexErr = s.writeTree(ctx, repo, files, splitNames(indexed))
	}
	if indexErr == nil || ctx.Err() != nil {
		return files.snapshot, isFirst, indexErr
	}
	// The index is damaged, or relies on an object that the repository has since deleted.
	if err := os.Remove(s.path("git", "index")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return snapshot{}, isFirst, err
	}
	files.Tree, err = s.writeTree(ctx, repo, files, nil)
	return files.snapshot, isFirst, err
}

type sortedFiles struct {
	snapshot
	covered   []string
	isCovered map[string]bool
}

func (s store) sortFiles(root string, names []string) sortedFiles {
	files := sortedFiles{isCovered: make(map[string]bool, len(names))}
	tree := workingTreeAt(root)
	// Set when the working tree is a home folder: undo must not take back Hunkyard's own files.
	own, err := filepath.Rel(root, filepath.Join(s.home, ".hunkyard"))
	if err != nil {
		own = ".."
	}
	own = filepath.ToSlash(own) + "/"
	for _, name := range names {
		if name == "" || files.isCovered[name] || strings.HasPrefix(name, own) {
			continue
		}
		info, _, err := tree.at(strings.TrimSuffix(name, "/"))
		switch {
		case err != nil:
			files.Unrecorded = append(files.Unrecorded, unrecordedFile{Path(name), "unreadable"})
		case info == nil:
		case info.IsDir():
			files.Outside = append(files.Outside, Path(strings.TrimSuffix(name, "/")+"/"))
		case info.Mode().IsRegular() && (info.Size() > fileMaxBytes || !isReadable(filepath.Join(root, filepath.FromSlash(name)), info)):
			files.Unrecorded = append(files.Unrecorded, unrecordedFile{Path(name), fingerprint(info)})
		case info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0:
			files.covered = append(files.covered, name)
			files.isCovered[name] = true
			if isPrivate(info) {
				files.Private = append(files.Private, Path(name))
			}
		}
	}
	return files
}

func isPrivate(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Mode().Perm()&0o044 == 0
}

func fingerprint(info os.FileInfo) string {
	return fmt.Sprintf("%d %d %o", info.Size(), info.ModTime().UnixNano(), info.Mode())
}

// isReadable opens only a file that somebody cannot read: opening them all is slow.
func isReadable(path string, info os.FileInfo) bool {
	if info.Mode().Perm()&0o444 == 0o444 {
		return true
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	return file.Close() == nil
}

// ignoredPaths drops the folders whose files Git lists one by one: those folders are not
// ignored themselves, so a new file in them can be covered.
func ignoredPaths(names []string) []Path {
	hasListedFiles := map[string]bool{}
	for _, name := range names {
		for at := strings.LastIndexByte(strings.TrimSuffix(name, "/"), '/'); at >= 0; at = strings.LastIndexByte(name[:at], '/') {
			if hasListedFiles[name[:at+1]] {
				break
			}
			hasListedFiles[name[:at+1]] = true
		}
	}
	var ignored []Path
	for _, name := range names {
		if name != "" && !hasListedFiles[name] {
			ignored = append(ignored, Path(name))
		}
	}
	return ignored
}

// writeTree brings the index up to date with the covered files and returns its tree. Git
// reads only the files whose size, times or inode changed.
func (s store) writeTree(ctx context.Context, repo repository, files sortedFiles, indexed []string) (string, error) {
	var removed, present bytes.Buffer
	noObject := strings.Repeat("0", 40)
	if repo.ObjectFormat == "sha256" {
		noObject = strings.Repeat("0", 64)
	}
	for _, name := range indexed {
		if name != "" && !files.isCovered[name] {
			fmt.Fprintf(&removed, "0 %s\t%s\x00", noObject, name)
		}
	}
	for _, name := range files.covered {
		present.WriteString(name)
		present.WriteByte(0)
	}
	if removed.Len() > 0 {
		if _, err := s.git(ctx, repo.Root, removed.Bytes(), "update-index", "-z", "--index-info"); err != nil {
			return "", err
		}
	}
	if _, err := s.git(ctx, repo.Root, present.Bytes(), "update-index", "--add", "--remove", "--replace", "-z", "--stdin"); err != nil {
		return "", err
	}
	return s.treeOfIndex(ctx, repo.Root)
}

func (s store) lastTreeFile() string { return s.path("git", "last-tree") }

// treeOfIndex saves running Git when the index is the one it wrote the last tree of.
func (s store) treeOfIndex(ctx context.Context, root string) (string, error) {
	index, err := os.ReadFile(s.path("git", "index"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	// An index ends in a checksum of itself.
	checksum := hex.EncodeToString(index[max(0, len(index)-sha1.Size):])
	written, _ := os.ReadFile(s.lastTreeFile())
	if tree, isCurrent := strings.CutPrefix(string(written), checksum+" "); isCurrent && checksum != "" {
		return tree, nil
	}
	out, err := s.git(ctx, root, nil, "write-tree")
	if err != nil {
		return "", err
	}
	tree := strings.TrimSpace(string(out))
	return tree, atomicfile.Replace(s.lastTreeFile(), []byte(checksum+" "+tree), 0o600)
}

// state is what Git records of a file; an absent one has no mode.
type state struct {
	Mode   string `json:"mode,omitempty"`
	Object string `json:"object,omitempty"`
}

func (s state) isAbsent() bool { return s.Mode == "" }

type change struct {
	Path   Path  `json:"path"`
	Before state `json:"before"`
	After  state `json:"after"`
}

func (s store) changesBetween(root, before, after string) ([]change, error) {
	if before == after {
		return nil, nil
	}
	out, err := s.git(context.Background(), root, nil, "diff-tree", "-r", "-z", "--raw", "--no-renames", "--no-abbrev", before, after)
	if err != nil {
		return nil, err
	}
	fields := splitNames(out)
	var changes []change
	for i := 0; i+1 < len(fields); i += 2 {
		columns := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		if len(columns) != 5 {
			return nil, fmt.Errorf("git diff-tree printed %q", fields[i])
		}
		stateOf := func(mode, object string) state {
			if number, _ := strconv.ParseUint(mode, 8, 32); number == 0 {
				return state{}
			}
			return state{mode, object}
		}
		changes = append(changes, change{Path(fields[i+1]), stateOf(columns[0], columns[2]), stateOf(columns[1], columns[3])})
	}
	return changes, nil
}
