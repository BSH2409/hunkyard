//go:build !windows

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/doctortui"
	"github.com/BSH2409/hunkyard/internal/preferences"
)

const fakeCrontab = `#!/bin/sh
if [ "$1" = -l ]; then
  [ -f "$HOME/crontab" ] && exec cat "$HOME/crontab"
  echo "no crontab for you" >&2
  exit 1
fi
cat > "$HOME/crontab"
`

// doctorHome is an empty home with claude, codex and crontab commands, and
// the setup the doctor finds there. Its installs run in this process.
func doctorHome(t *testing.T) (string, machineSetup) {
	t.Helper()
	home := statuslineHome(t, "exit 0\n")
	t.Setenv("CODEX_HOME", "")
	for name, script := range map[string]string{"codex": "#!/bin/sh\n", "crontab": fakeCrontab} {
		if err := os.WriteFile(filepath.Join(home, "bin", name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	install := func(args ...string) error {
		t.Chdir(home)
		for _, file := range integrationMap[args[0]] {
			if err := installOneFile(file, destFor(file, true, home, args[0]), true); err != nil {
				return err
			}
		}
		return nil
	}
	return home, machineSetup{home: home, projectDir: home, install: install}
}

func checkNamed(t *testing.T, setup machineSetup, id string) doctortui.Check {
	t.Helper()
	checks := setup.Checks().Checks
	i := slices.IndexFunc(checks, func(check doctortui.Check) bool { return check.ID == id })
	if i < 0 {
		t.Fatalf("no check %q in %+v", id, checks)
	}
	return checks[i]
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDoctorSetsUpAnEmptyHome(t *testing.T) {
	_, setup := doctorHome(t)
	for _, id := range []string{"claude_skill", "claude_hooks", "codex_skill", "codex_hooks"} {
		check := checkNamed(t, setup, id)
		if check.State != doctortui.Broken || check.Fix == nil {
			t.Fatalf("%s before the fix: %+v", id, check)
		}
		if err := setup.Fix(id); err != nil {
			t.Fatalf("fix %s: %v", id, err)
		}
		if check = checkNamed(t, setup, id); check.State != doctortui.Working || check.Fix != nil {
			t.Errorf("%s after the fix: %+v", id, check)
		}
	}
	if problems := setup.Checks().Problems(); problems != 0 {
		t.Errorf("%d problems left: %+v", problems, setup.Checks())
	}
}

func TestDoctorOffersTheHourlyJobWithMaintenance(t *testing.T) {
	home, setup := doctorHome(t)
	if check := checkNamed(t, setup, checkMaintenance); check.State != doctortui.Reminder || check.Setting != maintenanceHostSetting {
		t.Fatalf("maintenance while off: %+v", check)
	}
	offer, err := setup.Save(maintenanceHostSetting, "claude")
	if err != nil || offer != checkCron {
		t.Fatalf("offer %q, error %v", offer, err)
	}
	if err := setup.Fix(offer); err != nil {
		t.Fatal(err)
	}
	if check := checkNamed(t, setup, checkCron); check.State != doctortui.Working {
		t.Errorf("hourly job after the fix: %+v", check)
	}
	if table, _ := os.ReadFile(filepath.Join(home, "crontab")); !strings.Contains(string(table), "preferences maintain --auto") {
		t.Errorf("crontab: %s", table)
	}
}

func TestDoctorChangesTheClaudeProfileInUse(t *testing.T) {
	home, setup := doctorHome(t)
	profile := filepath.Join(home, ".claude-work")
	writeFile(t, filepath.Join(home, ".claude", "settings.json"), "{}")
	writeFile(t, filepath.Join(profile, "settings.json"), "{}")
	t.Setenv("CLAUDE_CONFIG_DIR", profile)
	for id, want := range map[string]string{"claude_skill": "~/.claude-work/skills/hunkyard", "claude_hooks": "~/.claude-work/settings.json"} {
		check := checkNamed(t, setup, id)
		if check.Fix == nil || !strings.HasPrefix(check.Fix.Changes[0], want) {
			t.Fatalf("%s would change %+v, want %s", id, check.Fix, want)
		}
		if err := setup.Fix(id); err != nil {
			t.Fatal(err)
		}
		if check := checkNamed(t, setup, id); check.State != doctortui.Working {
			t.Errorf("%s after the fix: %+v", id, check)
		}
	}
	if settings, _ := os.ReadFile(filepath.Join(home, ".claude", "settings.json")); string(settings) != "{}" {
		t.Errorf("the other profile changed: %s", settings)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills")); err == nil {
		t.Error("the skill went to the other profile")
	}
}

func TestDoctorDoesNotReplaceALinkedSkill(t *testing.T) {
	home, setup := doctorHome(t)
	copied := filepath.Join(home, "dotfiles", "hunkyard")
	writeFile(t, filepath.Join(copied, "SKILL.md"), "an old skill")
	if err := os.MkdirAll(filepath.Join(home, ".claude", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(copied, filepath.Join(home, ".claude", "skills", "hunkyard")); err != nil {
		t.Fatal(err)
	}
	if check := checkNamed(t, setup, "claude_skill"); check.State != doctortui.Broken || check.Fix != nil || !strings.Contains(check.Detail, "link") {
		t.Errorf("linked skill: %+v", check)
	}
}

func TestDoctorFindsMissingSkillFiles(t *testing.T) {
	home, setup := doctorHome(t)
	if err := setup.Fix("claude_skill"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, ".claude", "skills", "hunkyard", "references", "rules.md")); err != nil {
		t.Fatal(err)
	}
	if check := checkNamed(t, setup, "claude_skill"); check.State != doctortui.Broken || check.Fix == nil {
		t.Errorf("skill without rules.md: %+v", check)
	}
}

func TestDoctorNeverWritesABrokenConfig(t *testing.T) {
	_, setup := doctorHome(t)
	const broken = `{"port": 5000,`
	writeFile(t, config.GlobalConfigPath(), broken)
	if check := checkNamed(t, setup, "config"); check.State != doctortui.Broken || check.Fix != nil || !strings.Contains(check.Detail, ".hunkyard.config.json") {
		t.Errorf("config check: %+v", check)
	}
	if _, err := setup.Save("port", "7000"); err == nil {
		t.Error("saved over a config that cannot be read")
	}
	if err := setup.Reset("port"); err == nil {
		t.Error("reset in a config that cannot be read")
	}
	if text, _ := os.ReadFile(config.GlobalConfigPath()); string(text) != broken {
		t.Errorf("the config became %s", text)
	}
}

func TestDoctorNamesAnUnusableSetting(t *testing.T) {
	_, setup := doctorHome(t)
	writeFile(t, config.GlobalConfigPath(), `{"port": "many", "author": "me"}`)
	if check := checkNamed(t, setup, "config_port"); check.State != doctortui.Broken || check.Setting != "port" {
		t.Errorf("port check: %+v", check)
	}
	if err := setup.Reset("port"); err != nil {
		t.Fatal(err)
	}
	if check := checkNamed(t, setup, "config"); check.State != doctortui.Working {
		t.Errorf("config after the reset: %+v", check)
	}
	if text, _ := os.ReadFile(config.GlobalConfigPath()); !strings.Contains(string(text), `"author"`) {
		t.Errorf("the reset lost the author: %s", text)
	}
}

func TestDoctorReport(t *testing.T) {
	report := doctortui.Report{
		Checks: []doctortui.Check{
			{ID: "git", Title: "Git", State: doctortui.Working, Detail: "Found."},
			{ID: "claude_skill", Agent: "Claude Code", Title: "Skill", State: doctortui.Broken, Detail: "Not installed.", Fix: &doctortui.Fix{Action: "Install the skill"}},
		},
		AbsentAgents: []string{"Codex"},
	}
	var text, encoded bytes.Buffer
	printReport(&text, report)
	want := `Needs attention
  Claude Code · Skill: Not installed.

Working
  Git: Found.

Not on this machine: Codex

Run hunkyard doctor in a terminal to fix these.
`
	if text.String() != want {
		t.Errorf("report:\n%s\nwant:\n%s", text.String(), want)
	}
	if err := printReportJSON(&encoded, report); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Status string          `json:"status"`
		Checks []reportedCheck `json:"checks"`
	}
	if err := json.Unmarshal(encoded.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Status != "attention" || len(decoded.Checks) != 2 || decoded.Checks[1].Fix != "Install the skill" {
		t.Errorf("JSON: %s", encoded.String())
	}
}

func TestDoctorChecksTheStoreFormat(t *testing.T) {
	home, setup := doctorHome(t)
	manifest := filepath.Join(home, ".agents", "hunkyard-preferences", "store.json")
	writeFile(t, manifest, `{"format": 9999, "written_by": "v99.0.0"}`)
	if check := checkNamed(t, setup, checkStore); check.State != doctortui.Broken || check.Fix != nil || !strings.Contains(check.Detail, "v99.0.0") {
		t.Errorf("store of a newer Hunkyard: %+v", check)
	}
	if checks := setup.Checks(); !slices.ContainsFunc(checks.Checks, func(c doctortui.Check) bool { return c.ID == "claude_skill" }) {
		t.Error("the other checks are gone")
	}
}

func TestDoctorUpgradesAnOlderStore(t *testing.T) {
	home, setup := doctorHome(t)
	if status := preferences.Run([]string{"create", "--directive", "Use tabs.", "--scope", "global", "--surface", "naming", "--json"}, strings.NewReader(""), io.Discard, io.Discard); status != 0 {
		t.Fatalf("create exits %d", status)
	}
	if check := checkNamed(t, setup, checkStore); check.State != doctortui.Working {
		t.Fatalf("new store: %+v", check)
	}
	writeFile(t, filepath.Join(home, ".agents", "hunkyard-preferences", "store.json"), `{"format": 1, "written_by": "v1.0.0"}`)
	if check := checkNamed(t, setup, checkStore); check.State != doctortui.Broken || check.Fix == nil {
		t.Fatalf("older store: %+v", check)
	}
	if err := setup.Fix(checkStore); err != nil {
		t.Fatal(err)
	}
	if check := checkNamed(t, setup, checkStore); check.State != doctortui.Working {
		t.Errorf("upgraded store: %+v", check)
	}
}
