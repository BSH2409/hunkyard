package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/session"
)

func (m machineSetup) Fix(id string) error {
	switch id {
	case checkStatusline:
		return installClaudeStatusline("", io.Discard)
	case checkStore:
		_, err := preferences.UpgradeStore("")
		return err
	case checkCron:
		return preferences.InstallCron()
	}
	for _, agent := range doctorAgents {
		switch id {
		case agent.hookHost + checkSkill:
			return m.install(agent.integration, "--global", "--force")
		case agent.hookHost + checkHooks:
			return preferences.InstallHook(agent.hookHost)
		}
	}
	return fmt.Errorf("nothing fixes %q", id)
}

func (m machineSetup) Settings() ([]config.SettingValue, error) {
	settings, err := config.ReadSettings(m.projectDir)
	if err != nil {
		path := config.GlobalConfigPath()
		return nil, errors.New(strings.ReplaceAll(err.Error(), path, session.UnderHome(path)))
	}
	return settings, nil
}

func (m machineSetup) Save(key, text string) (offer string, err error) {
	if err := config.SaveSetting(key, text); err != nil {
		return "", err
	}
	switch key {
	case modelRequestsLogSetting:
		return "codex" + checkHooks, nil
	case maintenanceHostSetting:
		return checkCron, nil
	}
	return "", nil
}

func (m machineSetup) Reset(key string) error { return config.ResetSetting(key) }

// installApart runs `hunkyard install` in a process of its own and gives the
// last line it printed as the reason when it fails.
func installApart(args ...string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	output, err := exec.Command(executable, append([]string{"install"}, args...)...).CombinedOutput()
	if err == nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if last := strings.TrimPrefix(lines[len(lines)-1], "Error: "); last != "" {
		return errors.New(last)
	}
	return err
}
