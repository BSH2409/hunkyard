// Package undo records what each shell command changed in a repository and restores it.
package undo

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/toolhooks"
	"github.com/BSH2409/hunkyard/internal/tools"
)

var shellTools = []string{"Bash", "PowerShell", "shell", "exec_command"}

// runningCommand is a command that has not reported back.
type runningCommand struct {
	Repository repository `json:"repository"`
	Host       tools.Host `json:"host"`
	StartedAt  time.Time  `json:"started_at"`
	Before     snapshot   `json:"before"`
}

func Handle(home string, call toolhooks.Call) (toolhooks.Reply, error) {
	if !slices.Contains(shellTools, call.Tool) {
		return toolhooks.Reply{}, nil
	}
	switch call.Event {
	case toolhooks.PreToolUse:
		return toolhooks.Reply{}, errors.Join(begin(home, call), sweepDaily(home))
	case toolhooks.PostToolUse:
		recorded, err := finish(home, call)
		if err != nil || recorded == nil {
			return toolhooks.Reply{}, err
		}
		return toolhooks.Reply{Undo: &toolhooks.Undo{ID: recorded.ID, Files: len(recorded.Changes)}}, nil
	}
	return toolhooks.Reply{}, nil
}

func begin(home string, call toolhooks.Call) error {
	repo, err := findRepository(call.Cwd)
	if errors.Is(err, errNoRepository) {
		return nil
	}
	if err != nil {
		return err
	}
	s := storeOf(home, repo)
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	described, err := s.describe()
	if err != nil || described.Skipped != "" {
		return err
	}
	// Written each time, because its age says when the repository was last used.
	if err := writeJSON(s.path("repository.json"), description{repository: repo}); err != nil {
		return err
	}
	started := time.Now()
	before, err := s.snapshot(repo, nil)
	if err != nil {
		return s.skipWhenTooCostly(repo, err)
	}
	file := fmt.Sprintf("%s-%020d.json", callKey(call), started.UnixNano())
	return writeJSON(s.path("running", file), runningCommand{repo, call.Host, started, before})
}

func (s store) skipWhenTooCostly(repo repository, err error) error {
	var tooCostly tooCostlyError
	if !errors.As(err, &tooCostly) {
		return err
	}
	return writeJSON(s.path("repository.json"), description{repo, tooCostly.reason})
}

// callKey stands in for a missing call ID with a hash of the call, so that no text of the
// command is stored.
func callKey(call toolhooks.Call) string {
	identity := call.ToolUseID
	if identity == "" {
		var input bytes.Buffer
		if json.Compact(&input, call.Input) != nil {
			input.Write(call.Input)
		}
		identity = call.Tool + "\x00" + input.String()
	}
	sum := sha256.Sum256([]byte(string(call.Host) + "\x00" + call.Session + "\x00" + identity))
	return hex.EncodeToString(sum[:12])
}

// finish finds the command by its call, because a command can change the session's folder.
func finish(home string, call toolhooks.Call) (*entry, error) {
	files, err := filepath.Glob(filepath.Join(undoFolder(home), "*", "running", callKey(call)+"-*.json"))
	if err != nil || len(files) == 0 {
		return nil, err
	}
	// Without call IDs an equal command that never reported back can be there too; the
	// names end in the time the command started.
	file := slices.MaxFunc(files, func(a, b string) int { return strings.Compare(filepath.Base(a), filepath.Base(b)) })
	s := store{home, filepath.Base(filepath.Dir(filepath.Dir(file)))}
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	var command runningCommand
	err = readJSON(file, &command)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err := errors.Join(err, os.Remove(file)); err != nil {
		return nil, err
	}
	recorded, err := s.recordCommand(command)
	if err != nil {
		return nil, s.skipWhenTooCostly(command.Repository, err)
	}
	if recorded == nil {
		return nil, nil
	}
	if err := s.expire(time.Now(), false); err != nil {
		return nil, err
	}
	if _, err := os.Stat(s.entryFile(recorded.ID)); err != nil {
		return nil, fmt.Errorf("what the command changed is too large to keep: %w", err)
	}
	return recorded, nil
}

// recordCommand returns nil when the command changed nothing that can be restored.
func (s store) recordCommand(command runningCommand) (*entry, error) {
	entries, err := s.entries()
	if err != nil {
		return nil, err
	}
	recorded := entry{ID: newID(), Hosts: []tools.Host{command.Host}, StartedAt: command.StartedAt, Before: &command.Before}
	overlapping := slices.DeleteFunc(entries, func(other entry) bool { return other.FinishedAt.Before(command.StartedAt) })
	for i, other := range overlapping {
		if i == 0 {
			recorded.ID = other.ID
		} else {
			recorded.Includes = append(recorded.Includes, other.ID)
		}
		recorded.include(other)
	}
	if err := s.fillInChanges(command.Repository, &recorded); err != nil {
		return nil, err
	}
	for _, other := range overlapping {
		if other.ID != recorded.ID || len(recorded.Changes) == 0 {
			if err := os.Remove(s.entryFile(other.ID)); err != nil {
				return nil, err
			}
		}
	}
	if len(recorded.Changes) == 0 {
		return nil, nil
	}
	// The first snapshot is needed again only by a command that still runs.
	if running, err := os.ReadDir(s.path("running")); err != nil || len(running) == 0 {
		recorded.Before = nil
	}
	return &recorded, writeJSON(s.entryFile(recorded.ID), recorded)
}

func (e *entry) include(other entry) {
	e.Includes = append(e.Includes, other.Includes...)
	for _, host := range other.Hosts {
		if !slices.Contains(e.Hosts, host) {
			e.Hosts = append(e.Hosts, host)
		}
	}
	if other.Before != nil && other.StartedAt.Before(e.StartedAt) {
		e.StartedAt, e.Before = other.StartedAt, other.Before
	}
}

func (s store) fillInChanges(repo repository, recorded *entry) error {
	before := *recorded.Before
	after, changes, err := s.changesSince(repo, before, nil)
	if err != nil {
		return err
	}
	// A command that changes .gitignore hides files without deleting them.
	tree := workingTreeAt(repo.Root)
	var hidden []string
	for _, changed := range changes {
		if info, _, err := tree.at(string(changed.Path)); changed.After.isAbsent() && err == nil && info != nil && !info.IsDir() {
			hidden = append(hidden, string(changed.Path))
		}
	}
	if len(hidden) > 0 {
		if after, changes, err = s.changesSince(repo, before, hidden); err != nil {
			return err
		}
	}
	recorded.FinishedAt = time.Now()
	recorded.Unrecorded = before.unrecordedChanges(after)
	recorded.Changes = slices.DeleteFunc(changes, func(changed change) bool {
		isUnrecorded := func(file unrecordedFile) bool { return file.Path == changed.Path }
		return changed.Before.isAbsent() && before.isOutside(changed.Path) ||
			slices.ContainsFunc(before.Unrecorded, isUnrecorded) || slices.ContainsFunc(after.Unrecorded, isUnrecorded)
	})
	for _, changed := range recorded.Changes {
		if slices.Contains(before.Private, changed.Path) {
			recorded.Private = append(recorded.Private, changed.Path)
		}
	}
	return nil
}

func (s store) changesSince(repo repository, before snapshot, hidden []string) (snapshot, []change, error) {
	after, err := s.snapshot(repo, hidden)
	if err != nil {
		return snapshot{}, nil, err
	}
	changes, err := s.changesBetween(repo.Root, before.Tree, after.Tree)
	return after, changes, err
}

func (s snapshot) isOutside(path Path) bool {
	return slices.ContainsFunc(s.Outside, func(outside Path) bool {
		return path == outside || strings.HasSuffix(string(outside), "/") && strings.HasPrefix(string(path), string(outside))
	})
}

func (s snapshot) unrecordedChanges(after snapshot) []Path {
	var changed []Path
	for _, file := range s.Unrecorded {
		if !slices.Contains(after.Unrecorded, file) {
			changed = append(changed, file.Path)
		}
	}
	for _, file := range after.Unrecorded {
		if !slices.Contains(s.Unrecorded, file) && !slices.Contains(changed, file.Path) && !s.isOutside(file.Path) {
			changed = append(changed, file.Path)
		}
	}
	return changed
}

func newID() string {
	var random [4]byte
	_, _ = rand.Read(random[:])
	return hex.EncodeToString(random[:])
}
