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
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/toolstui"
)

func toolStates(t *testing.T, home string) map[string]toolstui.HostState {
	t.Helper()
	rows, err := claudeTools{home}.Tools()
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
	if reportTools(&out, &bytes.Buffer{}, claudeTools{home}, errors.New("claude says no"), true) {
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
		if got := toolsCheck(home); got.State != want || !strings.Contains(got.Detail, detail) {
			t.Fatalf("check = %+v, want %s with %q", got, want, detail)
		}
	}
	check(doctortui.Broken, "Not installed")
	if err := (machineSetup{home: home}).Fix(checkTools); err != nil {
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
