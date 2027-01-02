package statusline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
	"github.com/BSH2409/hunkyard/internal/detached"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/usershell"
)

const (
	gitKept = 3 * time.Second
	// Claude Code stops a status command that is still running when the next one is
	// due, so a slow reading goes on in a process of its own and shows next time.
	waitForReading = 250 * time.Millisecond
	pollReading    = 5 * time.Millisecond
	readingLimit   = 10 * time.Second
	readingsKept   = 24 * time.Hour
)

// Source is something the line reads by running a program.
type Source string

const (
	gitSource     Source = "git"
	commandSource Source = "command"
)

// reading is what a source had to say about a folder.
type reading struct {
	At      time.Time  `json:"at"`
	Git     GitFigures `json:"git,omitzero"`
	Command string     `json:"command,omitempty"`
}

// Readings keeps what the sources said between two runs of the status command.
type Readings struct {
	home     string
	settings tools.Switches
}

func NewReadings(home string, settings tools.Switches) Readings { return Readings{home, settings} }

func (r Readings) folder() string { return filepath.Join(r.home, ".hunkyard", "statusline") }

func (r Readings) path(source Source, dir string) string {
	id := string(source) + "\x00" + dir
	if source == commandSource {
		id += "\x00" + r.settings.Option(tools.StatuslineCommand)
	}
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(r.folder(), hex.EncodeToString(sum[:12])+".json")
}

func load(path string) reading {
	var last reading
	if data, err := atomicfile.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &last)
	}
	return last
}

// Around reads what the items of the line need. start runs Refresh in a process
// of its own.
func (r Readings) Around(dir string, start func(Source) error) Surroundings {
	shows := map[string]bool{}
	for _, item := range r.settings.List(tools.StatuslineItems) {
		shows[item] = true
	}
	var around Surroundings
	if dir == "" {
		return around
	}
	if shows["branch"] || shows["changes"] || shows["sync"] {
		around.Git = r.latest(gitSource, dir, gitKept, start).Git
	}
	if shows["command"] && r.settings.Option(tools.StatuslineCommand) != "" {
		around.Command = r.latest(commandSource, dir, time.Duration(r.settings.Number(tools.StatuslineCommandSeconds))*time.Second, start).Command
	}
	return around
}

func (r Readings) latest(source Source, dir string, kept time.Duration, start func(Source) error) reading {
	path := r.path(source, dir)
	last := load(path)
	if age := time.Since(last.At); age >= 0 && age < kept || !r.claim(path) {
		return last
	}
	if start(source) != nil {
		_ = os.Remove(path + ".lock")
		return last
	}
	for waited := time.Duration(0); waited < waitForReading; waited += pollReading {
		time.Sleep(pollReading)
		if now := load(path); now.At.After(last.At) {
			return now
		}
	}
	return last
}

// claim is false while another process reads the same. Refresh gives it back.
func (r Readings) claim(path string) bool {
	if os.MkdirAll(r.folder(), 0o700) != nil {
		return false
	}
	lock := path + ".lock"
	if info, err := os.Stat(lock); err == nil && time.Since(info.ModTime()) > 2*readingLimit {
		_ = os.Remove(lock)
	}
	file, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false
	}
	return file.Close() == nil
}

// Refresh reads source anew. A source that fails has nothing to say.
func (r Readings) Refresh(source Source, dir string) error {
	path := r.path(source, dir)
	if err := os.MkdirAll(r.folder(), 0o700); err != nil {
		return err
	}
	defer os.Remove(path + ".lock")
	ctx, cancel := context.WithTimeout(context.Background(), readingLimit)
	defer cancel()
	var now reading
	switch source {
	case gitSource:
		now.Git, _ = readGit(ctx, dir)
	case commandSource:
		now.Command = CommandText(ctx, r.settings.Option(tools.StatuslineCommand), dir)
	}
	now.At = time.Now()
	r.forgetOld(now.At)
	data, err := json.Marshal(now)
	if err != nil {
		return err
	}
	return atomicfile.Replace(path, data, 0o600)
}

func (r Readings) forgetOld(now time.Time) {
	entries, _ := os.ReadDir(r.folder())
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && now.Sub(info.ModTime()) > readingsKept {
			_ = os.Remove(filepath.Join(r.folder(), entry.Name()))
		}
	}
}

var escapes = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

const longestCommandText = 200

// CommandText is the first line that the user's command prints in dir, and is empty
// for one that failed.
func CommandText(ctx context.Context, command, dir string) string {
	ctx, cancel := context.WithTimeout(ctx, readingLimit)
	defer cancel()
	shell := usershell.Command(ctx, command, dir)
	output, err := shell.Output()
	if shell.Process != nil {
		usershell.KillLeftovers(shell.Process)
	}
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return ""
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(output)), "\n")
	return termui.Truncate(termui.Printable(escapes.ReplaceAllString(first, "")), longestCommandText)
}

// StartRefresh runs this program's refresh of source for dir.
func StartRefresh(source Source, dir string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	command := exec.Command(executable, "preferences", "statusline", "--refresh", string(source))
	command.Dir = dir
	return detached.Start(command)
}
