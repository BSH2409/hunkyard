package undo

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/tools"
)

// entry is what one command changed, or several that ran at the same time.
type entry struct {
	ID string `json:"id"`
	// Includes are the entries that became part of this one.
	Includes []string `json:"includes,omitempty"`
	// Undoes is set on the entry of an undo, which has no host.
	Undoes     string       `json:"undoes,omitempty"`
	Hosts      []tools.Host `json:"hosts,omitempty"`
	StartedAt  time.Time    `json:"started_at"`
	FinishedAt time.Time    `json:"finished_at"`
	Changes    []change     `json:"changes"`
	Unrecorded []Path       `json:"unrecorded,omitempty"`
	Private    []Path       `json:"private,omitempty"`
	Before     *snapshot    `json:"before,omitempty"`
}

var isEntryID = regexp.MustCompile(`^[0-9a-f]{8}$`).MatchString

func (s store) entryFile(id string) string { return s.path("entries", id+".json") }

// entries are newest first.
func (s store) entries() ([]entry, error) {
	files, err := os.ReadDir(s.path("entries"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []entry
	for _, file := range files {
		id, isEntry := strings.CutSuffix(file.Name(), ".json")
		if !isEntry || !isEntryID(id) {
			continue
		}
		var recorded entry
		err := readJSON(s.entryFile(id), &recorded)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		entries = append(entries, recorded)
	}
	slices.SortFunc(entries, func(a, b entry) int { return b.FinishedAt.Compare(a.FinishedAt) })
	return entries, nil
}

// findEntry looks in every working tree, because a session can leave the folder it
// started in.
func findEntry(home, id string) (store, entry, error) {
	keys, err := storeKeys(home)
	if err != nil {
		return store{}, entry{}, err
	}
	for _, key := range keys {
		s := store{home, key}
		entries, err := s.entries()
		if err != nil {
			return store{}, entry{}, err
		}
		for _, recorded := range entries {
			if recorded.ID == id || slices.Contains(recorded.Includes, id) {
				return s, recorded, nil
			}
		}
	}
	return store{}, entry{}, fmt.Errorf("there is nothing to undo with the ID %s", Path(id))
}

func storeKeys(home string) ([]string, error) {
	folders, err := os.ReadDir(undoFolder(home))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var keys []string
	for _, found := range folders {
		if found.IsDir() {
			keys = append(keys, found.Name())
		}
	}
	return keys, nil
}

const (
	// A command that has not reported back for this long never will.
	abandonedAfter = 24 * time.Hour
	sweptEvery     = 24 * time.Hour
)

// retention is how long entries are kept, and how much their objects may take.
func (s store) retention() (keptFor time.Duration, maxBytes int64, err error) {
	switches, err := tools.Read(tools.File(s.home))
	return time.Duration(switches.Number(tools.UndoKeepDays)) * 24 * time.Hour, int64(switches.Number(tools.UndoMaxMegabytes)) << 20, err
}

// expire deletes what is too old or too much. Finding every object that nothing needs is
// slow, so it does that only when it has deleted something or is thorough.
func (s store) expire(now time.Time, isThorough bool) error {
	keptFor, maxBytes, err := s.retention()
	if err != nil {
		return nil //nolint:nilerr // nothing goes before the user's limits are known, and hunkyard doctor reports the file
	}
	entries, err := s.entries()
	if err != nil {
		return err
	}
	var outdated []string
	entries = slices.DeleteFunc(entries, func(recorded entry) bool {
		isOutdated := now.Sub(recorded.FinishedAt) > keptFor
		if isOutdated {
			outdated = append(outdated, s.entryFile(recorded.ID))
		}
		return isOutdated
	})
	running, err := filepath.Glob(s.path("running", "*.json"))
	if err != nil {
		return err
	}
	for _, file := range running {
		if info, err := os.Stat(file); err == nil && now.Sub(info.ModTime()) > abandonedAfter {
			outdated = append(outdated, file)
		}
	}
	for _, file := range outdated {
		if err := os.Remove(file); err != nil {
			return err
		}
	}
	sizes, err := s.objectSizes()
	isDue := isThorough || len(outdated) > 0 || total(sizes) > maxBytes
	if err != nil || len(sizes) == 0 || !isDue {
		return err
	}
	return s.dropOldestBeyond(entries, sizes, maxBytes)
}

// dropOldestBeyond keeps what the index and running commands need, then as many entries as
// fit, the newest first.
func (s store) dropOldestBeyond(entries []entry, sizes map[string]int64, maxBytes int64) error {
	needed, err := s.objectsInUse(entries)
	if err != nil {
		return err
	}
	var size int64
	for object := range needed {
		size += sizes[object]
	}
	kept := 0
	for ; kept < len(entries); kept++ {
		added := entries[kept].objects()
		for object := range added {
			if !needed[object] {
				size += sizes[object]
			}
		}
		if size > maxBytes {
			break
		}
		maps.Copy(needed, added)
	}
	for _, dropped := range entries[kept:] {
		if err := os.Remove(s.entryFile(dropped.ID)); err != nil {
			return err
		}
	}
	if kept == 0 && size > maxBytes {
		// The next snapshot starts afresh, and skips the repository if it is too large.
		return os.RemoveAll(s.path("git"))
	}
	return s.deleteObjectsExcept(needed, sizes)
}

func (s store) deleteObjectsExcept(needed map[string]bool, sizes map[string]int64) error {
	// It names a tree that can be among them.
	if err := os.Remove(s.lastTreeFile()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for object := range sizes {
		if !needed[object] {
			if err := os.Remove(s.objectFile(object)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e entry) objects() map[string]bool {
	objects := map[string]bool{}
	for _, changed := range e.Changes {
		objects[changed.Before.Object], objects[changed.After.Object] = true, true
	}
	return objects
}

func (s store) objectsInUse(entries []entry) (map[string]bool, error) {
	inUse := map[string]bool{}
	addObjects := func(args ...string) error {
		out, err := s.git(context.Background(), s.path(), nil, args...)
		for _, line := range splitNames(out) {
			columns, _, _ := strings.Cut(line, "\t")
			for column := range strings.FieldsSeq(columns) {
				inUse[column] = true
			}
		}
		return err
	}
	if err := addObjects("ls-files", "--stage", "-z"); err != nil {
		return nil, err
	}
	var trees []string
	for _, recorded := range entries {
		if recorded.Before != nil {
			trees = append(trees, recorded.Before.Tree)
		}
	}
	running, err := filepath.Glob(s.path("running", "*.json"))
	if err != nil {
		return nil, err
	}
	for _, file := range running {
		var command runningCommand
		if err := readJSON(file, &command); err != nil {
			return nil, err
		}
		trees = append(trees, command.Before.Tree)
	}
	for _, tree := range trees {
		inUse[tree] = true
		if err := addObjects("ls-tree", "-r", "-t", "-z", "--full-tree", tree); err != nil {
			return nil, err
		}
	}
	return inUse, nil
}

func (s store) objectFile(object string) string {
	return s.path("git", "objects", object[:2], object[2:])
}

func (s store) objectSizes() (map[string]int64, error) {
	sizes := map[string]int64{}
	objects := s.path("git", "objects")
	err := filepath.WalkDir(objects, func(path string, found fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || found.IsDir() {
			return err
		}
		prefix := filepath.Base(filepath.Dir(path))
		if len(prefix) != 2 {
			return nil
		}
		info, err := found.Info()
		if err != nil {
			return err
		}
		sizes[prefix+found.Name()] = info.Size()
		return nil
	})
	return sizes, err
}

func total(sizes map[string]int64) int64 {
	var sum int64
	for _, size := range sizes {
		sum += size
	}
	return sum
}

func sweepDaily(home string) error {
	marker := filepath.Join(undoFolder(home), ".last-sweep")
	if info, err := os.Stat(marker); err == nil && time.Since(info.ModTime()) < sweptEvery {
		return nil
	}
	if _, err := os.Stat(undoFolder(home)); err != nil {
		return nil //nolint:nilerr // Nothing was ever recorded.
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		return err
	}
	return Sweep(home)
}

// Sweep deletes what has expired in every repository, also in those no longer used.
func Sweep(home string) error {
	keys, err := storeKeys(home)
	if err != nil {
		return err
	}
	for _, key := range keys {
		err = errors.Join(err, store{home, key}.sweep(time.Now()))
	}
	return err
}

func (s store) sweep(now time.Time) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	keptFor, _, err := s.retention()
	if err != nil {
		return nil //nolint:nilerr // as in expire
	}
	info, err := os.Stat(s.path("repository.json"))
	if err != nil || now.Sub(info.ModTime()) > keptFor {
		return os.RemoveAll(s.path())
	}
	return s.expire(now, true)
}

// Clear deletes everything recorded of the repository that cwd is in.
func Clear(home, cwd string) error {
	repo, err := findRepository(cwd)
	if err != nil {
		return err
	}
	s := storeOf(home, repo)
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	return os.RemoveAll(s.path())
}

// Summary is an entry as hunkyard undo prints it.
type Summary struct {
	ID string `json:"id"`
	// Undoes is the entry that this one, itself an undo, took back.
	Undoes string       `json:"undoes,omitempty"`
	Hosts  []tools.Host `json:"hosts,omitempty"`
	Time   time.Time    `json:"time"`
	Files  []File       `json:"files"`
	// Unrecorded changed too, but are too large or cannot be read.
	Unrecorded []Path `json:"not_recorded,omitempty"`
}

type File struct {
	Path   Path   `json:"path"`
	Change string `json:"change"`
}

func (e entry) summary() Summary {
	files := make([]File, 0, len(e.Changes))
	for _, changed := range e.Changes {
		kind := "modified"
		switch {
		case changed.Before.isAbsent():
			kind = "added"
		case changed.After.isAbsent():
			kind = "deleted"
		}
		files = append(files, File{changed.Path, kind})
	}
	return Summary{ID: e.ID, Undoes: e.Undoes, Hosts: e.Hosts, Time: e.FinishedAt, Files: files, Unrecorded: e.Unrecorded}
}

type Listing struct {
	Repository string `json:"repository"`
	// Skipped is why commands are not recorded here.
	Skipped string    `json:"skipped,omitempty"`
	Entries []Summary `json:"entries"`
}

func List(home, cwd string) (Listing, error) {
	repo, err := findRepository(cwd)
	if err != nil {
		return Listing{}, err
	}
	s := storeOf(home, repo)
	described, err := s.describe()
	if err != nil {
		return Listing{}, err
	}
	entries, err := s.entries()
	listing := Listing{Repository: repo.Root, Skipped: described.Skipped, Entries: []Summary{}}
	for _, recorded := range entries {
		listing.Entries = append(listing.Entries, recorded.summary())
	}
	return listing, err
}

func Find(home, id string) (Summary, error) {
	_, recorded, err := findEntry(home, id)
	return recorded.summary(), err
}
