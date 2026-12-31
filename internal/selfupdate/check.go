package selfupdate

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/detached"
)

const updateCheckInterval = 24 * time.Hour

type UpdateCheck struct {
	CheckedAt time.Time `json:"checked_at"`
	Latest    string    `json:"latest"`
}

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

// claimDueCheck records a due check first, so one that fails is not retried on every
// run.
func claimDueCheck(now time.Time, cached UpdateCheck) bool {
	return now.Sub(cached.CheckedAt) >= updateCheckInterval && saveUpdateCheck(UpdateCheck{CheckedAt: now, Latest: cached.Latest}) == nil
}

func ChecksOff() bool { return updateChecksOff(os.Getenv, configChecksOff()) }

// RunDailyCheck returns a newer release for the user to install, looking it up
// first when the last check is a day old. One that is being installed
// automatically is returned only by a later call, if this version still runs then.
func RunDailyCheck() string {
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

// startOwnCommand runs hunkyard on its own, so that it outlives the terminal or the
// Claude Code session that started it.
func startOwnCommand(args ...string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	command := exec.Command(executable, args...)
	return detached.Start(command)
}

// CheckAndUpdate looks up the latest release and starts installing a newer one,
// unless the user turned that off. After a failed install the notice remains.
func CheckAndUpdate() int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if code := githubReleases().refreshUpdateCheck(ctx); code != 0 {
		return code
	}
	if AvailableRelease(buildinfo.Version) != "" && installsAutomatically() && startOwnCommand("update", "--yes") != nil {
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
