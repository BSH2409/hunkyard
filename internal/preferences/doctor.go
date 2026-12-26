package preferences

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
)

// DoctorCheck is one finding of `hunkyard preferences doctor`. Status is ok,
// info, warn or fail.
type DoctorCheck struct {
	Detail string `json:"detail"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// Diagnose checks the preference setup under root ("" for the default one).
func Diagnose(root string) ([]DoctorCheck, error) {
	s, err := Open(Config{Root: root})
	if err != nil {
		return nil, err
	}
	return s.doctor(), nil
}

// InstallHook installs or updates the hooks of a host, claude or codex, as
// `hunkyard preferences install-hook` does.
func InstallHook(host string) error {
	s, err := Open(Config{})
	if err != nil {
		return err
	}
	_, err = s.installHook(host)
	return err
}

// InstallCron adds the hourly maintenance job to the user's crontab, as
// `hunkyard preferences install-cron` does.
func InstallCron() error {
	s, err := Open(Config{})
	if err != nil {
		return err
	}
	_, err = s.installCron(readCrontab, writeCrontab)
	return err
}

// HookFile is the file a host's hooks are installed in.
func HookFile(host string) (string, error) {
	s, err := Open(Config{})
	if err != nil {
		return "", err
	}
	return s.hookPath(host)
}

// doctor checks the whole preference setup: store integrity, hooks on each
// host, maintenance configuration and its last run, and the cron job.
func (s *Store) doctor() []DoctorCheck {
	checks := []DoctorCheck{}
	add := func(name, status, detail string) {
		checks = append(checks, DoctorCheck{Name: name, Status: status, Detail: detail})
	}
	if audit := s.audit(false); audit.Status == "success" {
		add("store", "ok", "audit passed")
	} else {
		add("store", "fail", "audit errors: "+strings.Join(audit.Errors, ", "))
	}
	if format, err := s.loadStoreFormat(); err != nil {
		add("store_format", "fail", err.Error())
	} else {
		add("store_format", "ok", fmt.Sprintf("format %d", format))
	}
	// Open moves the old folder, so one beside the store was written after
	// the move — by an older Hunkyard still running — and is invisible here.
	legacy := filepath.Join(s.config.Root, legacyStoreDirName)
	if _, err := os.Lstat(legacy); err == nil {
		add("legacy_store", "warn", fmt.Sprintf("%s was written after the store moved to %s (an older Hunkyard still running?); stop old daemons, copy anything you need, then remove it", legacy, s.dataPath()))
	}
	for _, host := range []string{"claude", "codex"} {
		missing := s.missingHookEvents(host)
		if len(missing) == 0 {
			add(host+"_hooks", "ok", "all events installed")
		} else {
			add(host+"_hooks", "warn", fmt.Sprintf("missing or stale: %s; run: hunkyard preferences install-hook --host %s", strings.Join(missing, ", "), host))
		}
	}
	add("codex_trust", "warn", "confirm the Hunkyard commands are trusted in Codex's /hooks view")
	maintenance := config.PreferencesMaintenance{}
	if global, _, err := config.LoadConfigFile(config.GlobalConfigPath()); err == nil {
		maintenance = global.PreferencesMaintenance.Resolved()
	}
	run := s.lastMaintenanceRun()
	switch {
	case maintenance.Host == "":
		add("maintenance", "warn", "automatic maintenance is off; set preferences_maintenance.host in ~/.hunkyard.config.json")
	case !maintenance.Supported():
		add("maintenance", "fail", fmt.Sprintf("unknown preferences_maintenance.host %q; use claude or codex", maintenance.Host))
	case run.Outcome == "failed":
		add("maintenance", "fail", fmt.Sprintf("%s %s last run failed: %s at %s", maintenance.Host, maintenance.Model, run.ErrorClass, run.At))
	default:
		add("maintenance", "ok", fmt.Sprintf("%s %s (%s effort)", maintenance.Host, maintenance.Model, maintenance.Effort))
	}
	if maintenance.Supported() {
		status, detail := s.autoPolishCheck(maintenance)
		add("auto_polish", status, detail)
	}
	if status, err := s.status(); err == nil && status["cron_installed"] == true {
		add("cron", "ok", "hourly maintenance check installed")
	} else {
		add("cron", "warn", "run: hunkyard preferences install-cron")
	}
	return checks
}

// doctorOverall is "attention" when a check warns or fails, other than the
// standing Codex trust reminder; an info check is a suggestion and needs
// none.
func doctorOverall(checks []DoctorCheck) string {
	for _, check := range checks {
		if check.Status != "ok" && check.Status != "info" && check.Name != "codex_trust" {
			return "attention"
		}
	}
	return "ok"
}

// missingHookEvents lists events whose current Hunkyard command is absent
// from a host's hook configuration.
func (s *Store) missingHookEvents(host string) []string {
	target, err := s.hookPath(host)
	if err != nil {
		return []string{"configuration path"}
	}
	hooks := record(readJSONFile(target)["hooks"])
	var missing []string
	for _, event := range hookEventsFor(host) {
		want, err := s.hookCommand(host, event.handlerName())
		if err != nil {
			return []string{"hook command"}
		}
		found := false
		groups, _ := mapArray(hooks[event.name])
		for _, group := range groups {
			entries, _ := mapArray(group["hooks"])
			for _, entry := range entries {
				found = found || textField(entry["command"]) == want
			}
		}
		if !found {
			missing = append(missing, event.handlerName())
		}
	}
	return missing
}
