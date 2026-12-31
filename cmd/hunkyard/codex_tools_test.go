//go:build !windows

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/doctortui"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/toolstui"
)

// TestFakeCodex stands in for the codex command, as TestFakeClaude does for claude.
// The state of the plugin's hooks is in a file: installed, trusted or absent.
func TestFakeCodex(t *testing.T) {
	folder := os.Getenv("FAKE_CODEX")
	if folder == "" {
		return
	}
	args := strings.Join(os.Args[slices.Index(os.Args, "--")+1:], " ")
	hooks := filepath.Join(folder, "codex-hooks")
	if args != "app-server" {
		calls, err := os.OpenFile(filepath.Join(folder, "codex.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(calls, args)
		_ = calls.Close()
	}
	switch args {
	case "plugin add hunkyard-tools@hunkyard-local":
		if os.Getenv("FAKE_CODEX_REFUSES") != "" {
			fmt.Fprintln(os.Stderr, "codex says no")
			os.Exit(1)
		}
		if _, err := os.Stat(hooks); err != nil {
			if err := os.WriteFile(hooks, []byte("untrusted"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	case "app-server":
		requests := bufio.NewScanner(os.Stdin)
		for requests.Scan() {
			var request struct {
				ID     int
				Method string
			}
			if err := json.Unmarshal(requests.Bytes(), &request); err != nil {
				t.Fatal(err)
			}
			switch request.Method {
			case "initialize":
				fmt.Printf("{\"id\":%d,\"result\":{}}\n{\"method\":\"remoteControl/status/changed\",\"params\":{}}\n", request.ID)
			case "hooks/list":
				listed := []any{map[string]any{"pluginId": nil, "enabled": true, "trustStatus": "untrusted"}}
				if trust, err := os.ReadFile(hooks); err == nil {
					listed = append(listed, map[string]any{"pluginId": "hunkyard-tools@hunkyard-local", "enabled": true, "trustStatus": string(trust)})
				}
				reply, _ := json.Marshal(map[string]any{"id": request.ID, "result": map[string]any{"data": []any{map[string]any{"hooks": listed}}}})
				fmt.Println(string(reply))
			}
		}
		os.Exit(0)
	}
}

func codexToolsHome(t *testing.T) string {
	t.Helper()
	home := claudeHome(t)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("FAKE_CODEX_REFUSES", "")
	bin := filepath.Join(home, "bin")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	script := fmt.Sprintf("#!/bin/sh\nFAKE_CODEX='%s' exec '%s' -test.run '^TestFakeCodex$' -- \"$@\"\n", home, os.Args[0])
	for name, content := range map[string]string{"codex": script, "hunkyard": "#!/bin/sh\n"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func codexCalls(t *testing.T, home string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "codex.log"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Fields(strings.ReplaceAll(strings.ReplaceAll(string(data), " ", "_"), home, "~"))
}

func trustCodexTools(t *testing.T, home string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "codex-hooks"), []byte("trusted"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func codexStateOf(t *testing.T, home, id string) toolstui.HostState {
	t.Helper()
	rows, err := toolsSetup{home}.Tools()
	if err != nil {
		t.Fatal(err)
	}
	return rows[slices.IndexFunc(rows, func(row toolstui.Row) bool { return row.ID == id })].Codex
}

func TestTheFirstCodexToolInstallsThePluginAndWaitsForTrust(t *testing.T) {
	home := codexToolsHome(t)
	if state := codexStateOf(t, home, tools.Undo); state.State != toolstui.Off || state.Detail != "" {
		t.Fatalf("at first: %+v", state)
	}
	setup := toolsSetup{home}
	if err := setup.Switch(tools.Codex, tools.Undo, true); err != nil {
		t.Fatal(err)
	}
	installed := []string{"plugin_marketplace_add_~/.hunkyard/codex-plugins", "plugin_add_hunkyard-tools@hunkyard-local"}
	if calls := codexCalls(t, home); !slices.Equal(calls, installed) {
		t.Fatalf("codex ran %q", calls)
	}
	if state := codexStateOf(t, home, tools.Undo); state.State != toolstui.NeedsApproval || !strings.Contains(state.Detail, "/hooks") {
		t.Fatalf("before the user trusts it: %+v", state)
	}
	trustCodexTools(t, home)
	if err := setup.Switch(tools.Codex, tools.SecretGuard, true); err != nil {
		t.Fatal(err)
	}
	if calls := codexCalls(t, home); !slices.Equal(calls, installed) {
		t.Fatalf("the second tool installed the plugin again: %q", calls)
	}
	for id, want := range map[string]toolstui.State{tools.Undo: toolstui.On, tools.SecretGuard: toolstui.On, tools.TurnTests: toolstui.Off, tools.CopyButton: toolstui.BuiltIn, tools.Statusline: toolstui.NotAvailable} {
		if state := codexStateOf(t, home, id); state.State != want {
			t.Errorf("%s: %+v, want %s", id, state, want)
		}
	}
	if isSwitchedOn(t, home, tools.Undo) {
		t.Error("switched on for Claude Code too")
	}
	if err := os.Remove(filepath.Join(home, "codex-hooks")); err != nil {
		t.Fatal(err)
	}
	if state := codexStateOf(t, home, tools.Undo); state.State != toolstui.Off || state.Detail == "" {
		t.Errorf("after the plugin was removed in Codex: %+v", state)
	}
}

func TestACodexToolStaysOffWhenItCannotWork(t *testing.T) {
	for name, test := range map[string]struct {
		arrange func(home string)
		id      string
		reason  string
	}{
		"install refused": {func(string) { t.Setenv("FAKE_CODEX_REFUSES", "1") }, tools.Undo, "codex says no"},
		"no codex":        {func(home string) { _ = os.Remove(filepath.Join(home, "bin", "codex")) }, tools.Undo, "codex command is not on PATH"},
		"no hunkyard":     {func(home string) { _ = os.Remove(filepath.Join(home, "bin", "hunkyard")) }, tools.Undo, "hunkyard command is not on PATH"},
		"no switch":       {func(string) {}, tools.CopyButton, "no switch in Codex"},
	} {
		home := codexToolsHome(t)
		test.arrange(home)
		if err := (toolsSetup{home}).Switch(tools.Codex, test.id, true); err == nil || !strings.Contains(err.Error(), test.reason) {
			t.Errorf("%s: err = %v", name, err)
		}
		if switches, _ := tools.Read(tools.File(home)); switches.IsOn(tools.Codex, test.id) {
			t.Errorf("%s: switched on", name)
		}
		if name == "no codex" && codexStateOf(t, home, tools.Undo).State != toolstui.NotAvailable {
			t.Errorf("%s: %+v", name, codexStateOf(t, home, tools.Undo))
		}
	}
}

func TestAnUpdateRefreshesTheCodexPluginOnlyWhereItIsInstalled(t *testing.T) {
	home := codexToolsHome(t)
	var out bytes.Buffer
	if err := refreshCodexTools(home, &out); err != nil || len(codexCalls(t, home)) != 0 {
		t.Fatalf("without a Codex tool, codex ran %q, %v", codexCalls(t, home), err)
	}
	if err := (toolsSetup{home}).Switch(tools.Codex, tools.Undo, true); err != nil {
		t.Fatal(err)
	}
	hooks := filepath.Join(codexMarketplaceDir(home), "hunkyard-tools", "hooks", "hooks.json")
	if err := os.WriteFile(hooks, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := refreshCodexTools(home, &out); err != nil {
		t.Fatal(err)
	}
	if refreshed, _ := os.ReadFile(hooks); !strings.Contains(string(refreshed), "_tools-hook") || len(codexCalls(t, home)) != 3 {
		t.Fatalf("hooks are %q, codex ran %q", refreshed, codexCalls(t, home))
	}
	if !strings.Contains(out.String(), "/hooks") {
		t.Errorf("said %q", out.String())
	}
	if err := os.Remove(filepath.Join(home, "codex-hooks")); err != nil {
		t.Fatal(err)
	}
	if err := refreshCodexTools(home, &out); err != nil || len(codexCalls(t, home)) != 3 {
		t.Errorf("a plugin the user removed was added again: %q, %v", codexCalls(t, home), err)
	}
}

func TestDoctorFollowsTheCodexPlugin(t *testing.T) {
	home := codexToolsHome(t)
	if checks := codexToolsChecks(home); len(checks) != 0 {
		t.Fatalf("without a Codex tool: %+v", checks)
	}
	if err := tools.Switch(tools.File(home), tools.Codex, tools.Undo, true); err != nil {
		t.Fatal(err)
	}
	check := func(want doctortui.State, detail string) {
		t.Helper()
		if got := codexToolsChecks(home); len(got) != 1 || got[0].State != want || !strings.Contains(got[0].Detail, detail) {
			t.Fatalf("checks = %+v, want %s with %q", got, want, detail)
		}
	}
	check(doctortui.Broken, "not enabled")
	if err := (machineSetup{home: home}).Fix(checkCodexTools); err != nil {
		t.Fatal(err)
	}
	check(doctortui.Reminder, "/hooks")
	trustCodexTools(t, home)
	check(doctortui.Working, "trusts")
}

// TestTheRealCodexTakesThePlugin needs neither a login nor the network.
func TestTheRealCodexTakesThePlugin(t *testing.T) {
	codex, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("codex is not on PATH")
	}
	path := os.Getenv("PATH")
	home := codexToolsHome(t)
	if err := os.Remove(filepath.Join(home, "bin", "codex")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(home, "bin")+string(os.PathListSeparator)+filepath.Dir(codex)+string(os.PathListSeparator)+path)
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := (toolsSetup{home}).Switch(tools.Codex, tools.Undo, true); err != nil {
		t.Fatal(err)
	}
	if state := codexStateOf(t, home, tools.Undo); state.State != toolstui.NeedsApproval {
		t.Fatalf("%+v", state)
	}
	if err := refreshCodexTools(home, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
}
