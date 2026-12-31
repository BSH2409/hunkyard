//go:build !windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/doctortui"
	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/toolstui"
)

func toolStates(t *testing.T, home string) map[string]toolstui.HostState {
	t.Helper()
	rows, err := toolsSetup{home}.Tools()
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]toolstui.HostState{}
	for _, row := range rows {
		states[row.ID] = row.Claude
	}
	return states
}

func TestToolsFollowThePlugin(t *testing.T) {
	home := claudeHome(t)
	writeClaudeProfile(t, home, ".claude", nil, true)
	if states := toolStates(t, home); states[tools.Yard].State != toolstui.Off || states[tools.Yard].Detail == "" || states[tools.CopyButton].State != toolstui.Off {
		t.Fatalf("without the plugin: %+v", states)
	}
	if err := switchClaudeTool(home, tools.CopyButton, true); err != nil {
		t.Fatal(err)
	}
	states := toolStates(t, home)
	if states[tools.CopyButton].State != toolstui.On || states[tools.Yard].State != toolstui.AlwaysOn || states[tools.Statusline].State != toolstui.AlwaysOn {
		t.Fatalf("with the plugin: %+v", states)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude-other"))
	if copyState := toolStates(t, home)[tools.CopyButton]; copyState.State != toolstui.Off || copyState.Detail == "" {
		t.Fatalf("in a profile without the plugin: %+v", copyState)
	}
}

func TestToolsJSONCarriesTheFailureAndTheState(t *testing.T) {
	home := claudeHome(t)
	var out bytes.Buffer
	if reportTools(&out, &bytes.Buffer{}, toolsSetup{home}, errors.New("claude says no"), true) {
		t.Fatal("a failure reported success")
	}
	var reply struct {
		Error string
		Tools []toolstui.Row
	}
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil || reply.Error != "claude says no" || len(reply.Tools) != len(tools.Catalog) {
		t.Fatalf("%s: %v", out.String(), err)
	}
}

func TestDoctorFollowsTheToolsPlugin(t *testing.T) {
	home := claudeHome(t)
	check := func(want doctortui.State, detail string) {
		t.Helper()
		if got := claudeToolsCheck(home); got.State != want || !strings.Contains(got.Detail, detail) {
			t.Fatalf("check = %+v, want %s with %q", got, want, detail)
		}
	}
	check(doctortui.Broken, "Not installed")
	if err := (machineSetup{home: home}).Fix(checkClaudeTools); err != nil {
		t.Fatal(err)
	}
	check(doctortui.Working, "always on")
	writeClaudeProfile(t, home, ".claude", map[string]bool{claudeToolsPlugin: false}, true)
	check(doctortui.Reminder, "Turned off")
	writeClaudeProfile(t, home, ".claude", map[string]bool{claudeToolsPlugin: true}, true)
	if err := os.WriteFile(tools.File(home), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	check(doctortui.Broken, "not valid JSON")
}

func TestAToolThatIsOnButDoesNothingNeedsSetup(t *testing.T) {
	home := claudeHome(t)
	writeClaudeProfile(t, home, ".claude", nil, true)
	repo := t.TempDir()
	testutil.Git(t, repo, "init", "-q")
	t.Chdir(repo)
	setup := toolsSetup{home}
	if err := setup.Switch(tools.Claude, tools.TurnTests, true); err != nil {
		t.Fatal(err)
	}
	if state := toolStates(t, home)[tools.TurnTests]; state.State != toolstui.On || !state.NeedsSetup || state.Detail == "" {
		t.Errorf("without a command: %+v", state)
	}
	if err := setup.SetOption(tools.TestCommand, " make test "); err != nil {
		t.Fatal(err)
	}
	if state := toolStates(t, home)[tools.TurnTests]; state.NeedsSetup || state.Detail != "" {
		t.Errorf("with a command: %+v", state)
	}
	t.Chdir(t.TempDir())
	if err := setup.SetOption(tools.TestCommand, "make test"); err == nil {
		t.Error("a command was set outside a repository")
	}
}

func TestToolsSetShowsAndChangesOptions(t *testing.T) {
	home := claudeHome(t)
	set := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := toolsSet(&out, toolsSetup{home}, args); err != nil {
			return err.Error()
		}
		return strings.Join(strings.Fields(out.String()), " ")
	}
	for _, step := range []struct {
		args []string
		want string
	}{
		{[]string{tools.UndoKeepDays}, "undo.keep-days 7 days"},
		{[]string{tools.UndoKeepDays, "30"}, "undo.keep-days 30 days"},
		{[]string{tools.UndoKeepDays, "300"}, "type a whole number from 1 to 90"},
		{[]string{tools.UndoKeepDays}, "undo.keep-days 30 days"},
		{[]string{tools.UndoKeepDays, "--clear"}, "undo.keep-days 7 days"},
		{[]string{"undo.keep"}, "there is no option undo.keep. hunkyard tools set lists them"},
		{[]string{"--all"}, errToolsSetUsage.Error()},
	} {
		if got := set(step.args...); got != step.want {
			t.Errorf("%q: %q, want %q", step.args, got, step.want)
		}
	}
	if err := tools.SetWebhook(tools.File(home), "https://example.com/fixture"); err != nil {
		t.Fatal(err)
	}
	if list := set(); !strings.Contains(list, "notify.webhook example.com") || strings.Contains(list, "fixture") || !strings.Contains(list, "usage.cost on") {
		t.Errorf("list = %s", list)
	}
}

func TestTheJSONForAgentsLeavesOptionsOut(t *testing.T) {
	home := claudeHome(t)
	if err := tools.SetOption(tools.File(home), tools.SecretGuardAllow, "fixture.pem"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if !reportTools(&out, &bytes.Buffer{}, toolsSetup{home}, nil, true) || strings.Contains(out.String(), "fixture.pem") {
		t.Errorf("%s", out.String())
	}
}

func TestDevilsAdvocateNeedsTheHooksAndNoPlugin(t *testing.T) {
	home := claudeHome(t)
	codexHome := filepath.Join(home, ".codex")
	t.Setenv("CODEX_HOME", codexHome)
	testutil.WriteFile(t, filepath.Join(home, "bin", "codex"), "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(filepath.Join(home, "bin", "codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	states := func() [2]toolstui.HostState {
		rows, err := toolsSetup{home}.Tools()
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.ID == tools.DevilsAdvocate {
				return [2]toolstui.HostState{row.Claude, row.Codex}
			}
		}
		t.Fatal("no row")
		return [2]toolstui.HostState{}
	}
	for _, host := range []tools.Host{tools.Claude, tools.Codex} {
		if err := (toolsSetup{home}).Switch(host, tools.DevilsAdvocate, true); err == nil || !strings.Contains(err.Error(), "install-hook --host "+string(host)) {
			t.Errorf("%s without the hooks: %v", host, err)
		}
	}
	if switches, err := tools.Read(tools.File(home)); err != nil || switches.IsOn(tools.Claude, tools.DevilsAdvocate) || switches.IsOn(tools.Codex, tools.DevilsAdvocate) {
		t.Errorf("switched on without the hooks: %+v, %v", switches, err)
	}
	const hooks = `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"'/bin/hunkyard' preferences hook --event UserPromptSubmit --host x --root '/r'"}]}]}}`
	testutil.WriteFile(t, filepath.Join(home, ".claude", "settings.json"), hooks)
	testutil.WriteFile(t, filepath.Join(codexHome, "hooks.json"), hooks)
	for _, host := range []tools.Host{tools.Claude, tools.Codex} {
		if err := (toolsSetup{home}).Switch(host, tools.DevilsAdvocate, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, state := range states() {
		if state.State != toolstui.On || state.Detail != "" {
			t.Errorf("with the hooks: %+v", state)
		}
	}
	if calls := claudeCalls(t, home); len(calls) != 0 {
		t.Errorf("a plugin was installed: %q", calls)
	}
}
