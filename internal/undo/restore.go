package undo

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // Git's own object names.
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	fileMode       = "100644"
	executableMode = "100755"
	symlinkMode    = "120000"
	folderMode     = "040000"
)

// ChangedSinceError names the files that are no longer as the command left them.
type ChangedSinceError struct{ Paths []Path }

func (e *ChangedSinceError) Error() string {
	names := make([]string, 0, len(e.Paths))
	for _, changed := range e.Paths {
		names = append(names, changed.String())
	}
	return strings.Join(names, ", ") + " changed since"
}

// Restoration is what an undo did.
type Restoration struct {
	Restored int `json:"restored"`
	// Undo is the entry that takes this undo back.
	Undo string `json:"undo,omitempty"`
}

// Restore puts back what the command changed, or changes nothing when a file is neither
// as the command left it nor as it was before.
//
// Each file is replaced or removed in one step and the entry stays until all are done, so
// after a crash every file is in one of those two states and the same undo finishes it.
func Restore(home, id string) (Restoration, error) {
	s, _, err := findEntry(home, id)
	if err != nil {
		return Restoration{}, err
	}
	unlock, err := s.lock()
	if err != nil {
		return Restoration{}, err
	}
	defer unlock()
	// The first read only found the store to lock; a command can have joined the entry since.
	s, recorded, err := findEntry(home, id)
	if err != nil {
		return Restoration{}, err
	}
	described, err := s.describe()
	if err != nil {
		return Restoration{}, err
	}
	root, err := os.OpenRoot(described.Root)
	if err != nil {
		return Restoration{}, err
	}
	defer root.Close()
	r := restorer{store: s, rootPath: described.Root, root: root, staging: ".hunkyard-undo-" + recorded.ID, objectFormat: described.ObjectFormat}
	executableBit, _ := s.git(context.Background(), described.Root, nil, "config", "--type=bool", "--get", "core.filemode")
	r.ignoresExecutableBit = strings.TrimSpace(string(executableBit)) == "false"
	return r.restore(recorded)
}

// restorer reaches files only through root, which refuses to leave the working tree.
type restorer struct {
	store                store
	rootPath             string
	root                 *os.Root
	staging              string
	objectFormat         string
	ignoresExecutableBit bool
}

func (r restorer) restore(recorded entry) (Restoration, error) {
	pending, err := r.pendingChanges(recorded.Changes)
	if err != nil || len(pending) == 0 {
		return Restoration{}, err
	}
	// Left by an undo that crashed.
	if err := r.root.RemoveAll(r.staging); err != nil {
		return Restoration{}, err
	}
	defer func() { _ = r.root.RemoveAll(r.staging) }()
	reversal := entry{ID: newID(), Undoes: recorded.ID, StartedAt: time.Now(), FinishedAt: time.Now()}
	for _, changed := range pending {
		reversal.Changes = append(reversal.Changes, change{changed.Path, changed.After, changed.Before})
		if info, err := r.root.Lstat(string(changed.Path)); err == nil && isPrivate(info) {
			reversal.Private = append(reversal.Private, changed.Path)
		}
	}
	if err := r.stage(pending, recorded.Private); err != nil {
		return Restoration{}, err
	}
	// Saved first: undoing a reversal that crashed halfway skips the files it never reached.
	if err := writeJSON(r.store.entryFile(reversal.ID), reversal); err != nil {
		return Restoration{}, err
	}
	for done, changed := range pending {
		if err := r.apply(done, changed); err != nil {
			if done == 0 {
				return Restoration{}, errors.Join(err, os.Remove(r.store.entryFile(reversal.ID)))
			}
			return Restoration{done, reversal.ID}, fmt.Errorf("stopped after %d of %d files: %w", done, len(pending), err)
		}
	}
	return Restoration{len(pending), reversal.ID}, os.Remove(r.store.entryFile(recorded.ID))
}

// pendingChanges leaves out the files that already are as they were. Removals come first,
// because a file can stand where a folder has to return.
func (r restorer) pendingChanges(changes []change) ([]change, error) {
	var pending []change
	var changedSince []Path
	removed := map[string]bool{}
	for _, changed := range changes {
		current, _, err := r.stateOf(changed.Path)
		if err != nil {
			return nil, err
		}
		switch {
		case current == changed.Before:
		case isAsLeft(changed, current):
			pending = append(pending, changed)
			if changed.Before.isAbsent() {
				removed[string(changed.Path)] = true
			}
		default:
			changedSince = append(changedSince, changed.Path)
		}
	}
	for _, changed := range pending {
		if changed.Before.isAbsent() {
			continue
		}
		isFree, err := r.isFree(string(changed.Path), removed)
		if err != nil {
			return nil, err
		}
		if !isFree {
			changedSince = append(changedSince, changed.Path)
		}
	}
	if len(changedSince) > 0 {
		return nil, &ChangedSinceError{changedSince}
	}
	slices.SortStableFunc(pending, func(a, b change) int {
		switch isRemoval := a.Before.isAbsent(); {
		case isRemoval == b.Before.isAbsent():
			return 0
		case isRemoval:
			return -1
		}
		return 1
	})
	return pending, nil
}

// isAsLeft allows a folder in the place of a deleted file: isFree looks into it.
func isAsLeft(changed change, current state) bool {
	return current == changed.After || current.Mode == folderMode && changed.After.isAbsent()
}

// isFree reports whether a file can be put at name once the removed files are gone.
func (r restorer) isFree(name string, removed map[string]bool) (bool, error) {
	info, obstacle, err := workingTreeIn(r.root).at(name)
	if err != nil || info == nil {
		return obstacle == "" || removed[obstacle], err
	}
	if !info.IsDir() {
		return true, nil
	}
	files, _, err := r.contentsOf(name)
	return !slices.ContainsFunc(files, func(file string) bool { return !removed[file] }), err
}

// contentsOf lists every file and folder in a folder, a folder after what it holds.
func (r restorer) contentsOf(name string) (files, folders []string, err error) {
	opened, err := r.root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	defer opened.Close()
	contents, err := opened.ReadDir(-1)
	if err != nil {
		return nil, nil, err
	}
	for _, found := range contents {
		inside := name + "/" + found.Name()
		if !found.IsDir() {
			files = append(files, inside)
			continue
		}
		filesInside, foldersInside, err := r.contentsOf(inside)
		if err != nil {
			return nil, nil, err
		}
		files, folders = append(files, filesInside...), append(append(folders, foldersInside...), inside)
	}
	return files, folders, nil
}

func (r restorer) stateOf(name Path) (state, os.FileInfo, error) {
	info, _, err := workingTreeIn(r.root).at(string(name))
	if err != nil || info == nil {
		return state{}, nil, err
	}
	switch mode := info.Mode(); {
	case mode.IsDir():
		return state{Mode: folderMode}, info, nil
	case mode&os.ModeSymlink != 0:
		target, err := r.root.Readlink(string(name))
		if err != nil {
			return state{}, nil, err
		}
		return state{symlinkMode, r.objectName([]byte(target))}, info, nil
	case !mode.IsRegular() || info.Size() > fileMaxBytes:
		return state{Mode: mode.String()}, info, nil
	}
	contents, err := r.root.ReadFile(string(name))
	if err != nil {
		return state{}, nil, err
	}
	mode := fileMode
	if info.Mode().Perm()&0o100 != 0 && !r.ignoresExecutableBit {
		mode = executableMode
	}
	return state{mode, r.objectName(contents)}, info, nil
}

func (r restorer) objectName(contents []byte) string {
	var sum hash.Hash = sha1.New() //nolint:gosec // Git's own object names.
	if r.objectFormat == "sha256" {
		sum = sha256.New()
	}
	fmt.Fprintf(sum, "blob %d\x00", len(contents))
	sum.Write(contents)
	return hex.EncodeToString(sum.Sum(nil))
}

func (r restorer) stagedPath(position int) string { return r.staging + "/" + strconv.Itoa(position) }

// stage writes the earlier contents beside the working tree's files, so that a missing
// object or a full disk is found before any of those changes.
func (r restorer) stage(pending []change, private []Path) error {
	if err := r.root.Mkdir(r.staging, 0o700); err != nil {
		return err
	}
	// Git, and with it the next snapshot, then ignores what a crash leaves here.
	if err := r.root.WriteFile(r.staging+"/.gitignore", []byte("*\n"), 0o600); err != nil {
		return err
	}
	var positions []int
	var objects bytes.Buffer
	for position, changed := range pending {
		if !changed.Before.isAbsent() {
			positions = append(positions, position)
			fmt.Fprintln(&objects, changed.Before.Object)
		}
	}
	if len(positions) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader := exec.CommandContext(ctx, "git", "cat-file", "--batch")
	reader.Env = append(isolatedEnvironment(), "GIT_DIR="+r.store.path("git"))
	reader.Stdin = &objects
	output, err := reader.StdoutPipe()
	if err != nil {
		return err
	}
	if err := reader.Start(); err != nil {
		return err
	}
	stream := bufio.NewReader(output)
	for _, position := range positions {
		changed := pending[position]
		contents, err := readObject(stream)
		if err == nil && r.objectName(contents) != changed.Before.Object {
			err = errors.New("its recorded contents are damaged")
		}
		if err == nil {
			err = r.stageFile(position, changed, contents, slices.Contains(private, changed.Path))
		}
		if err != nil {
			cancel()
			_ = reader.Wait()
			return fmt.Errorf("%s: %w", changed.Path, err)
		}
	}
	return reader.Wait()
}

func readObject(stream *bufio.Reader) ([]byte, error) {
	header, err := stream.ReadString('\n')
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(header)
	if len(fields) != 3 {
		return nil, errors.New("its recorded contents are gone")
	}
	size, err := strconv.Atoi(fields[2])
	if err != nil {
		return nil, err
	}
	contents := make([]byte, size+1)
	_, err = io.ReadFull(stream, contents)
	return contents[:size], err
}

func (r restorer) stageFile(position int, changed change, contents []byte, isPrivate bool) error {
	staged := r.stagedPath(position)
	if changed.Before.Mode == symlinkMode {
		return r.root.Symlink(string(contents), staged)
	}
	permissions := os.FileMode(0o666)
	if isPrivate {
		permissions = 0o600
	}
	isExecutable := changed.Before.Mode == executableMode
	if isExecutable {
		permissions |= permissions & 0o444 >> 2
	}
	file, err := r.root.OpenFile(staged, os.O_CREATE|os.O_EXCL|os.O_WRONLY, permissions)
	if err != nil {
		return err
	}
	_, err = file.Write(contents)
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	_, current, err := r.stateOf(changed.Path)
	if err != nil || current == nil || !current.Mode().IsRegular() {
		return err
	}
	permissions = current.Mode().Perm()
	if !r.ignoresExecutableBit {
		permissions &^= 0o111
		if isExecutable {
			permissions |= permissions & 0o444 >> 2
		}
	}
	return r.root.Chmod(staged, permissions)
}

func (r restorer) apply(position int, changed change) error {
	name := string(changed.Path)
	current, _, err := r.stateOf(changed.Path)
	if err != nil {
		return err
	}
	if !isAsLeft(changed, current) {
		return &ChangedSinceError{[]Path{changed.Path}}
	}
	if changed.Before.isAbsent() {
		if err := r.root.Remove(name); err != nil {
			return err
		}
		r.removeEmptyFoldersAbove(name)
		return nil
	}
	_, obstacle, err := workingTreeIn(r.root).at(name)
	if err != nil {
		return err
	}
	if obstacle != "" {
		return &ChangedSinceError{[]Path{Path(obstacle)}}
	}
	if current.Mode == folderMode {
		_, folders, err := r.contentsOf(name)
		if err != nil {
			return err
		}
		for _, folder := range append(folders, name) {
			if err := r.root.Remove(folder); err != nil {
				return err
			}
		}
	}
	if err := r.root.MkdirAll(path.Dir(name), 0o777); err != nil {
		return err
	}
	return r.root.Rename(r.stagedPath(position), name)
}

// removeEmptyFoldersAbove does what Git does when it removes a file.
func (r restorer) removeEmptyFoldersAbove(name string) {
	for folder := path.Dir(name); folder != "." && r.root.Remove(folder) == nil; folder = path.Dir(folder) {
	}
}
