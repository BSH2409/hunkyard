package turntests

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
	"github.com/BSH2409/hunkyard/internal/config"
)

const staleAfter = 7 * 24 * time.Hour

// turn is the current turn of one session in one working tree.
type turn struct {
	root, file, lockFile string
}

type turnState struct {
	// Start is the fingerprint of the working tree before the turn's first tool call.
	Start string `json:"start,omitempty"`
	// IsSentBack is set when the previous Stop sent a failure back. The Stop after
	// it never does, so the tests alone cannot keep an agent going.
	IsSentBack bool `json:"sent_back,omitempty"`
}

func newTurn(home, session, root string) turn {
	hunkyard := filepath.Join(home, ".hunkyard")
	id := sha256.Sum256([]byte(session + "\x00" + root))
	return turn{
		root:     root,
		file:     filepath.Join(hunkyard, "tools", "tests", hex.EncodeToString(id[:12])+".json"),
		lockFile: filepath.Join(hunkyard, "locks", "turn-tests.lock"),
	}
}

// begin runs before every tool call and records the tree before the first one.
func (t turn) begin() error {
	if state, err := t.read(); err != nil || state.Start != "" {
		return err
	}
	return t.update(func(state *turnState) error {
		if state.Start != "" {
			return nil
		}
		t.removeStale()
		var err error
		state.Start, err = fingerprint(t.root)
		return err
	})
}

// end forgets the turn, so files the tests write belong to no turn.
func (t turn) end() (hasEdits, isRepeat bool, err error) {
	err = t.update(func(state *turnState) error {
		start := state.Start
		isRepeat = state.IsSentBack
		*state = turnState{}
		if start == "" {
			return nil
		}
		now, err := fingerprint(t.root)
		hasEdits = now != start
		return err
	})
	return hasEdits, isRepeat, err
}

func (t turn) recordSentBack() error {
	return t.update(func(state *turnState) error {
		state.IsSentBack = true
		return nil
	})
}

func (t turn) read() (turnState, error) {
	var state turnState
	data, err := atomicfile.ReadFile(t.file)
	if errors.Is(err, fs.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if json.Unmarshal(data, &state) != nil {
		// A damaged file counts as no turn and is replaced.
		state = turnState{}
	}
	return state, nil
}

func (t turn) update(change func(*turnState) error) error {
	unlock, err := config.LockFile(t.lockFile)
	if err != nil {
		return err
	}
	defer unlock()
	state, err := t.read()
	if err != nil {
		return err
	}
	changeErr := change(&state)
	if state == (turnState{}) {
		if err := os.Remove(t.file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return changeErr
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(t.file), 0o700); err != nil {
		return err
	}
	return errors.Join(changeErr, atomicfile.Replace(t.file, data, 0o600))
}

// removeStale drops the turns of sessions that ended without a Stop.
func (t turn) removeStale() {
	folder := filepath.Dir(t.file)
	entries, _ := os.ReadDir(folder)
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > staleAfter {
			_ = os.Remove(filepath.Join(folder, entry.Name()))
		}
	}
}

// fingerprint covers the name, mode, size and modification time of every file Git
// does not ignore. Unlike git status, it stays the same when a commit or git add
// changes no file.
func fingerprint(root string) (string, error) {
	listed, err := git(root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return "", err
	}
	// git add moves a name from the untracked files to the tracked ones, and a
	// conflicted file is listed once per side.
	names := strings.Split(strings.TrimSuffix(listed, "\x00"), "\x00")
	slices.Sort(names)
	digest := sha256.New()
	for _, name := range slices.Compact(names) {
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil || info.IsDir() {
			continue
		}
		fmt.Fprintf(digest, "%s\x00%o %d %d\n", name, info.Mode(), info.Size(), info.ModTime().UnixNano())
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func git(dir string, args ...string) (string, error) {
	output, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return "", fmt.Errorf("git %s in %s: %w", args[0], dir, err)
	}
	return string(output), nil
}
