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

type UpdateCheck struct {
	CheckedAt time.Time `json:"checked_at"`
	Latest    string    `json:"latest"`
}

// Commands a person runs at a terminal. Agent-facing commands, hooks and the
// daemon never show the notice.
var noticeCommands = []string{"review", "status", "inbox", "stats", "resume", "cleanup", "config", "check", "stop", "yard", "doctor", "tools", "preferences yard", "--version"}

func updateCheckCachePath() string {
	return filepath.Join(hunkyardHome(), "update-check.json")
}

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
	data, err := json.Marshal(check)
	if err != nil {
		return err
	}
	return config.AtomicWriteFile(updateCheckCachePath(), append(data, '\n'), 0600)
}

func IsNoticeCommand(command string) bool { return slices.Contains(noticeCommands, command) }

func updateChecksOff(getenv func(string) string, configOff bool) bool {
	return configOff || getenv("HUNKYARD_NO_UPDATE_CHECK") == "1"
}

func configChecksOff() bool {
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	return global.NoUpdateCheck
}

// installsAutomatically is false for a config it cannot read, which may say no.
func installsAutomatically() bool {
	if ChecksOff() || os.Getenv("CI") != "" {
		return false
	}
	switch os.Getenv("HUNKYARD_AUTO_UPDATE") {
	case "0":
		return false
	case "1":
		return true
	}
	global, _, err := config.LoadConfigFile(config.GlobalConfigPath())
	return err == nil && global.AutoUpdateEnabled()
}

func AvailableRelease(current string) string {
	if ChecksOff() {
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

func ShowUpdateNotice(command string, args []string, stderr io.Writer) {
	terminal := term.IsTerminal(int(os.Stdout.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
	if !IsNoticeCommand(command) || !terminal {
		return
	}
	if !canShowNotice(command, args, os.Getenv, terminal, buildinfo.InstallSource(), configChecksOff()) {
		return
	}
	if noticeFromCache(time.Now(), stderr) {
		_ = startDetached("_update-check")
	}
}

// A due refresh is recorded first, so a check that fails is not retried on
// every run.
func noticeFromCache(now time.Time, stderr io.Writer) bool {
	cached, ok := ReadUpdateCheck()
	if ok && IsNewerVersion(cached.Latest, buildinfo.Version) {
		fmt.Fprintf(stderr, "Hunkyard %s is available (you have %s). Run \"hunkyard update\".\n", cached.Latest, buildinfo.Version)
	}
	return claimDueCheck(now, cached)
}

func claimDueCheck(now time.Time, cached UpdateCheck) bool {
	return now.Sub(cached.CheckedAt) >= updateCheckInterval && saveUpdateCheck(UpdateCheck{CheckedAt: now, Latest: cached.Latest}) == nil
}

func ChecksOff() bool { return updateChecksOff(os.Getenv, configChecksOff()) }

// DailyRelease returns a newer release for the user to install, looking it up
// first when the last check is a day old. One that is being installed
// automatically is returned only by a later call, if this version still runs then.
func DailyRelease() string {
	if buildinfo.InstallSource() != buildinfo.SourceRelease || ChecksOff() {
		return ""
	}
	cached, _ := ReadUpdateCheck()
	if claimDueCheck(time.Now(), cached) {
		CheckAndUpdate()
		if installsAutomatically() {
			return ""
		}
	}
	return AvailableRelease(buildinfo.Version)
}

// startDetached runs hunkyard on its own, so that it outlives the terminal or the
// Claude Code session that started it.
func startDetached(args ...string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	command := exec.Command(executable, args...)
	detachProcess(command)
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}

// CheckAndUpdate looks up the latest release and starts installing a newer one,
// unless the user turned that off. After a failed install the notice remains.
func CheckAndUpdate() int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if code := githubReleases().refreshUpdateCheck(ctx); code != 0 {
		return code
	}
	if AvailableRelease(buildinfo.Version) != "" && installsAutomatically() && startDetached("update", "--yes") != nil {
		return 1
	}
	return 0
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
