package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/doctortui"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/selfupdate"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/tools"
)

type doctorAgent struct{ name, integration, hookHost string }

var doctorAgents = []doctorAgent{
	{"Claude Code", "claude-code", "claude"},
	{"Codex", "codex", "codex"},
}

const (
	checkSkill       = "_skill"
	checkHooks       = "_hooks"
	checkClaudeTools = "claude_tools"
	checkCodexTools  = "codex_tools"
	checkStore       = "store"
	checkMaintenance = "maintenance"
	checkCron        = "cron"
)

const (
	maintenanceHostSetting  = "preferences_maintenance.host"
	autoPolishSetting       = "preferences_maintenance.polish.auto"
	modelRequestsLogSetting = "telemetry_model_requests"
)

type machineSetup struct {
	home       string
	projectDir string
	install    func(args ...string) error
}

func (m machineSetup) Checks() doctortui.Report {
	report := doctortui.Report{Checks: m.configChecks()}
	add := func(checks ...doctortui.Check) { report.Checks = append(report.Checks, checks...) }
	add(gitCheck(), releaseCheck())
	diagnosis, storeErr := preferences.Diagnose("")
	found := map[string]preferences.DoctorCheck{}
	for _, check := range diagnosis {
		found[check.Name] = check
	}
	present := detectPresentAgents(m.home)
	for _, agent := range doctorAgents {
		if !slices.Contains(present, agent.integration) {
			report.AbsentAgents = append(report.AbsentAgents, agent.name)
			continue
		}
		add(m.skillCheck(agent))
		if storeErr != nil {
			continue
		}
		add(hookChecks(agent, found)...)
		if agent.hookHost == "claude" {
			add(claudeToolsCheck(m.home))
		} else {
			add(codexToolsChecks(m.home)...)
		}
	}
	add(storeCheck(found, storeErr))
	if storeErr == nil {
		add(maintenanceChecks(found)...)
	}
	return report
}

func (m machineSetup) configChecks() []doctortui.Check {
	path := session.UnderHome(config.GlobalConfigPath())
	settings, err := m.Settings()
	if err != nil {
		return []doctortui.Check{{ID: "config", Title: "Config file", State: doctortui.Broken, Detail: err.Error() + ". Until it is corrected reviews listen on this computer only and every other setting is at its default. Doctor does not change the file."}}
	}
	checks := []doctortui.Check{}
	for _, setting := range settings {
		if setting.Problem != "" {
			checks = append(checks, doctortui.Check{ID: "config_" + setting.Key, Title: setting.Label, State: doctortui.Broken, Setting: setting.Key,
				Detail: fmt.Sprintf("%s in %s is not usable: %s.", setting.Key, path, setting.Problem)})
		}
	}
	if len(checks) > 0 {
		return checks
	}
	detail := path + " is valid."
	if _, err := os.Stat(config.GlobalConfigPath()); errors.Is(err, os.ErrNotExist) {
		detail = "No config file yet; every setting is at its default."
	}
	return []doctortui.Check{{ID: "config", Title: "Config file", State: doctortui.Working, Detail: detail}}
}

func gitCheck() doctortui.Check {
	check := doctortui.Check{ID: "git", Title: "Git", State: doctortui.Working}
	path, err := exec.LookPath("git")
	if err != nil {
		check.State, check.Detail = doctortui.Broken, "The git command is not on PATH. Install Git to review code changes; files and web pages work without it."
		return check
	}
	check.Detail = "Found at " + path + "."
	return check
}

func releaseCheck() doctortui.Check {
	check := doctortui.Check{ID: "release", Title: "Version", State: doctortui.Working, Detail: "This is " + buildinfo.Version + "."}
	if latest := selfupdate.AvailableRelease(buildinfo.Version); latest != "" && buildinfo.InstallSource() == buildinfo.SourceRelease {
		check.State, check.Detail = doctortui.Reminder, fmt.Sprintf("%s is out; this is %s. Run: hunkyard update", latest, buildinfo.Version)
	}
	return check
}

func (m machineSetup) skillCheck(agent doctorAgent) doctortui.Check {
	check := doctortui.Check{ID: agent.hookHost + checkSkill, Agent: agent.name, Title: "Skill", State: doctortui.Broken}
	folder := filepath.Dir(m.skillFile(agent, integrationMap[agent.integration][0]))
	fix := &doctortui.Fix{Changes: []string{session.UnderHome(folder)}}
	stale := slices.DeleteFunc(checkInstalledIntegrations(m.home, m.home), func(file staleFile) bool { return file.agent != agent.integration })
	switch {
	case slices.Contains(checkMissingIntegrations(m.home, m.home), agent.integration):
		check.Detail = "Not installed, so " + agent.name + " does not know how to open a review for you."
		fix.Action = "Install the skill"
	case len(stale) > 0 && stale[0].location != locationHome && stale[0].location != locationProject:
		check.Detail = "Out of date. It came with a plugin. " + strings.ReplaceAll(stale[0].updateHint(), "\n", ", then ")
		fix = nil
	case len(stale) > 0 && hasSymlinkedSkill(agent.integration, m.home):
		check.Detail = session.UnderHome(folder) + " is a link to another copy, which is out of date. Update that copy."
		fix = nil
	case len(stale) > 0:
		check.Detail = "Out of date: " + session.UnderHome(stale[0].dest) + " is not the version this Hunkyard ships."
		fix.Action = "Update the skill"
		fix.Changes[0] += " (edits you made there are replaced)"
	case m.isSkillIncomplete(agent, folder):
		check.Detail = "Some of its files are missing from " + session.UnderHome(folder) + "."
		fix.Action = "Install the missing files"
	default:
		check.State, check.Detail = doctortui.Working, "Installed and up to date."
		return check
	}
	check.Fix = fix
	return check
}

func (m machineSetup) skillFile(agent doctorAgent, file integration) string {
	dest := destFor(file, true, m.home, agent.integration)
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(m.home, dest)
	}
	return dest
}

func (m machineSetup) isSkillIncomplete(agent doctorAgent, folder string) bool {
	if _, err := os.Stat(filepath.Join(folder, "SKILL.md")); err != nil {
		return false
	}
	return slices.ContainsFunc(integrationMap[agent.integration], func(file integration) bool {
		_, err := os.Stat(m.skillFile(agent, file))
		return errors.Is(err, os.ErrNotExist)
	})
}

func hookChecks(agent doctorAgent, found map[string]preferences.DoctorCheck) []doctortui.Check {
	hooks := doctortui.Check{ID: agent.hookHost + checkHooks, Agent: agent.name, Title: "Preference hooks", State: doctortui.Working, Detail: "Installed. They give " + agent.name + " your rules and notice corrections."}
	if result := found[agent.hookHost+"_hooks"]; result.Status != "ok" {
		events, _, _ := strings.Cut(result.Detail, "; run:")
		hooks.State, hooks.Detail = doctortui.Broken, "Without them "+agent.name+" does not get your rules. "+strings.ToUpper(events[:1])+events[1:]+"."
		hooks.Fix = &doctortui.Fix{Action: "Install the hooks"}
		if file, err := preferences.HookFile(agent.hookHost); err == nil {
			hooks.Fix.Changes = []string{session.UnderHome(file) + " (your other hooks stay)"}
		}
		if executable, err := os.Executable(); err == nil {
			hooks.Fix.Changes = append(hooks.Fix.Changes, "the hooks run "+session.UnderHome(executable))
		}
	}
	if agent.hookHost != "codex" || hooks.State != doctortui.Working {
		return []doctortui.Check{hooks}
	}
	return []doctortui.Check{hooks, {ID: "codex_trust", Agent: agent.name, Title: "Trust for the hooks", State: doctortui.Reminder,
		Detail: "Codex runs a hook only once you trust it, and Hunkyard cannot see whether you did. In Codex, open /hooks and look for the Hunkyard commands."}}
}

func claudeToolsCheck(home string) doctortui.Check {
	check := doctortui.Check{ID: checkClaudeTools, Agent: "Claude Code", Title: "Hunkyard tools", State: doctortui.Working}
	profile := claudeProfileInUse()
	_, claudeErr := exec.LookPath("claude")
	_, switchesErr := tools.Read(tools.File(home))
	switch {
	case pluginIsEnabled(profile, claudeToolsPlugin) && switchesErr != nil:
		check.State, check.Detail = doctortui.Broken, "The optional tools are off. "+capitalized(session.UnderHome(switchesErr.Error()))+"."
	case pluginIsEnabled(profile, claudeToolsPlugin):
		check.Detail = "The Yard and the status line are always on. Run hunkyard tools for the optional ones."
	case pluginIsKnown(profile, claudeToolsPlugin) || pluginIsKnown(profile, claudeStatuslinePlugin) && !pluginIsEnabled(profile, claudeStatuslinePlugin):
		check.State, check.Detail = doctortui.Reminder, "Turned off in Claude Code. To turn them on, run: hunkyard install claude-tools"
	case claudeErr != nil:
		check.State, check.Detail = doctortui.Reminder, "Not installed. They need the claude command, which is not on PATH."
	default:
		check.State, check.Detail = doctortui.Broken, "Not installed, so Claude Code has no Yard and no animated status line."
		check.Fix = &doctortui.Fix{Action: "Install the plugin", Changes: []string{session.UnderHome(claudeModMarketplaceDir(home)), session.UnderHome(claudeSettings(profile))}}
	}
	return check
}

// codexToolsChecks is empty until a tool is switched on for Codex.
func codexToolsChecks(home string) []doctortui.Check {
	switches, _ := tools.Read(tools.File(home)) // claudeToolsCheck reports a file it cannot read
	if !hasCodexToolOn(switches) {
		return nil
	}
	check := doctortui.Check{ID: checkCodexTools, Agent: "Codex", Title: "Hunkyard tools", State: doctortui.Working, Detail: "Installed, and Codex trusts their hooks."}
	state, err := readCodexPluginState(home)
	_, hunkyardErr := exec.LookPath("hunkyard")
	switch {
	case err != nil:
		check.State, check.Detail = doctortui.Reminder, capitalized(err.Error())+"."
	case hunkyardErr != nil:
		check.State, check.Detail = doctortui.Broken, "The hunkyard command is not on PATH, where Codex's hooks look for it."
	case state == codexPluginMissing:
		check.State, check.Detail = doctortui.Broken, "The plugin is not enabled in Codex, so the tools you switched on do nothing there."
		check.Fix = &doctortui.Fix{Action: "Install the plugin", Changes: []string{session.UnderHome(codexMarketplaceDir(home)), session.UnderHome(filepath.Join(codexHome(home), "config.toml"))}}
	case state == codexPluginNeedsApproval:
		check.State, check.Detail = doctortui.Reminder, codexToolsNeedApproval+"."
	}
	return []doctortui.Check{check}
}

func storeCheck(found map[string]preferences.DoctorCheck, storeErr error) doctortui.Check {
	check := doctortui.Check{ID: checkStore, Title: "Preference store", State: doctortui.Broken}
	if errors.Is(storeErr, preferences.ErrUnsupportedPlatform) {
		check.State, check.Detail = doctortui.Reminder, "Preferences need Linux or macOS. Reviews work here without them."
		return check
	}
	if storeErr != nil {
		check.Detail = storeErr.Error()
		return check
	}
	format, err := preferences.StoreFormatAt("")
	switch {
	case err != nil:
		check.Detail = capitalized(err.Error()) + "."
		return check
	case format == 0:
		check.State, check.Detail = doctortui.Working, "No rules yet. The first one you keep starts the store."
		return check
	case format < preferences.CurrentStoreFormat:
		check.Detail = fmt.Sprintf("It was written by an older Hunkyard (format %d, now %d) and cannot learn until it is upgraded.", format, preferences.CurrentStoreFormat)
		check.Fix = &doctortui.Fix{Action: "Upgrade the preference store", Changes: []string{"your rules, after a backup"}}
		return check
	}
	for _, name := range []string{"store_format", "store", "legacy_store", "guards"} {
		if result := found[name]; result.Status == "fail" || result.Status == "warn" {
			check.Detail = result.Detail
			return check
		}
	}
	check.State, check.Detail = doctortui.Working, "Your rules are readable and consistent."
	return check
}

func maintenanceChecks(found map[string]preferences.DoctorCheck) []doctortui.Check {
	maintenance := doctortui.Check{ID: checkMaintenance, Title: "Maintenance", State: doctortui.Working, Detail: "Runs on " + found["maintenance"].Detail + ".", Setting: maintenanceHostSetting}
	switch found["maintenance"].Status {
	case "warn":
		maintenance.State = doctortui.Reminder
		maintenance.Detail = "Off. Your corrections wait in the Yard until you turn them into rules yourself. Choose an AI to do it once a day."
		return []doctortui.Check{maintenance}
	case "fail":
		maintenance.State, maintenance.Detail = doctortui.Broken, capitalized(found["maintenance"].Detail)+"."
	}
	checks := []doctortui.Check{maintenance}
	if polish, ok := found["auto_polish"]; ok {
		state := map[string]doctortui.State{"ok": doctortui.Working, "info": doctortui.Reminder}[polish.Status]
		checks = append(checks, doctortui.Check{ID: "auto_polish", Title: "Automatic polish", State: cmp.Or(state, doctortui.Broken), Detail: capitalized(polish.Detail) + ".", Setting: autoPolishSetting})
	}
	return append(checks, cronCheck(found[checkCron]))
}

func cronCheck(result preferences.DoctorCheck) doctortui.Check {
	check := doctortui.Check{ID: checkCron, Title: "Hourly job", State: doctortui.Working, Detail: "Installed. Maintenance runs on time without an agent session."}
	if result.Status == "ok" {
		return check
	}
	check.State, check.Detail = doctortui.Reminder, "Not installed, so maintenance runs only when an agent session starts."
	if _, err := exec.LookPath("crontab"); err != nil {
		check.Detail += " This machine has no crontab command."
		return check
	}
	check.Fix = &doctortui.Fix{Action: "Install the hourly job", Changes: []string{"your crontab, after a backup"}}
	return check
}

func capitalized(text string) string {
	text = strings.TrimSuffix(text, ".")
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}
