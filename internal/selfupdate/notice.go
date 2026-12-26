package selfupdate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/config"
	"golang.org/x/term"
)

const updateCheckInterval = 24 * time.Hour

// UpdateCheck is the cached result of the daily check,
// ~/.hunkyard/update-check.json.
type UpdateCheck struct {
	CheckedAt time.Time `json:"checked_at"`
	Latest    string    `json:"latest"`
}

// Commands a person runs at a terminal. Agent-facing commands, hooks and the
// daemon never show the notice.
var noticeCommands = []string{"review", "status", "inbox", "stats", "resume", "cleanup", "config", "check", "stop", "yard", "doctor", "preferences yard", "--version"}

func updateCheckCachePath() string {
	return filepath.Join(hunkyardHome(), "update-check.json")
}

// ReadUpdateCheck returns the cached check, if there is one.
func ReadUpdateCheck() (UpdateCheck, bool) {
	data, err := os.ReadFile(updateCheckCachePath())
	if err != nil {
		return UpdateCheck{}, false
	}
	var cached UpdateCheck
	if json.Unmarshal(data, &cached) != nil {
		return UpdateCheck{}, false
	}
	return cached, true
}

func saveUpdateCheck(check UpdateCheck) error {
	path := updateCheckCachePath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(check)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".update-check-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(append(data, '\n')); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

// IsNoticeCommand reports whether command is one a person runs at a
// terminal, where the update notice may show.
func IsNoticeCommand(command string) bool { return slices.Contains(noticeCommands, command) }

// updateChecksOff reports whether the user turned update checks off, with
// no_update_check in the global config or HUNKYARD_NO_UPDATE_CHECK=1.
func updateChecksOff(getenv func(string) string, configOff bool) bool {
	return configOff || getenv("HUNKYARD_NO_UPDATE_CHECK") == "1"
}

func configChecksOff() bool {
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	return global.NoUpdateCheck
}

// AvailableRelease is the newer release the daily check found, or "" when
// there is none or update checks are off.
func AvailableRelease(current string) string {
	if updateChecksOff(os.Getenv, configChecksOff()) {
		return ""
	}
	if check, ok := ReadUpdateCheck(); ok && IsNewerVersion(check.Latest, current) {
		return check.Latest
	}
	return ""
}

func canShowNotice(command string, args []string, getenv func(string) string, isTerminal bool, installSource string, configOff bool) bool {
	return isTerminal &&
		getenv("CI") == "" &&
		!updateChecksOff(getenv, configOff) &&
		installSource == buildinfo.SourceRelease &&
		IsNoticeCommand(command) &&
		!slices.Contains(args, "--json")
}

// ShowUpdateNotice prints the cached "newer release" line for command and,
// at most once a day, starts a detached `hunkyard _update-check` to refresh
// the cache for the next run. It never waits on the network.
func ShowUpdateNotice(command string, args []string, stderr io.Writer) {
	terminal := term.IsTerminal(int(os.Stdout.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
	if !IsNoticeCommand(command) || !terminal {
		return
	}
	if !canShowNotice(command, args, os.Getenv, terminal, buildinfo.InstallSource(), configChecksOff()) {
		return
	}
	if noticeFromCache(time.Now(), stderr) {
		startBackgroundCheck()
	}
}

// noticeFromCache prints the notice when the cache names a newer release, and
// reports whether a refresh is due. A due refresh is recorded first, so a
// check that fails is not retried on every run.
func noticeFromCache(now time.Time, stderr io.Writer) bool {
	cached, ok := ReadUpdateCheck()
	if ok && IsNewerVersion(cached.Latest, buildinfo.Version) {
		fmt.Fprintf(stderr, "Hunkyard %s is available (you have %s). Run \"hunkyard update\".\n", cached.Latest, buildinfo.Version)
	}
	if ok && now.Sub(cached.CheckedAt) < updateCheckInterval {
		return false
	}
	return saveUpdateCheck(UpdateCheck{CheckedAt: now, Latest: cached.Latest}) == nil
}

func startBackgroundCheck() {
	executable, err := os.Executable()
	if err != nil {
		return
	}
	command := exec.Command(executable, "_update-check")
	detachProcess(command)
	if command.Start() == nil {
		_ = command.Process.Release()
	}
}

// RefreshUpdateCheck is `hunkyard _update-check`: one bounded lookup of the
// latest release, saved for the next notice.
func RefreshUpdateCheck() int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return githubReleases().refreshUpdateCheck(ctx)
}

func (r releaseServer) refreshUpdateCheck(ctx context.Context) int {
	latest, err := r.resolveLatestVersion(ctx)
	if err != nil {
		recordUpdate("check", "error", "")
		return 1
	}
	recordUpdate("check", checkOutcome(latest), latest)
	if saveUpdateCheck(newUpdateCheck(latest)) != nil {
		return 1
	}
	return 0
}

func newUpdateCheck(latest string) UpdateCheck {
	return UpdateCheck{CheckedAt: time.Now().UTC(), Latest: latest}
}
