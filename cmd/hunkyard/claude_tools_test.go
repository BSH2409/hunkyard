//go:build !windows

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/tools"
)

// TestFakeClaude stands in for the claude command: claudeHome puts a script on
// PATH that runs this test with claude's arguments.
func TestFakeClaude(t *testing.T) {
	log := os.Getenv("FAKE_CLAUDE_LOG")
	if log == "" {
		return
	}
	args := os.Args[slices.Index(os.Args, "--")+1:]
	// TestMain has replaced the home folder by now.
	profile := os.Getenv("FAKE_CLAUDE_PROFILE")
	calls, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(calls, "%s %s\n", filepath.Base(profile), strings.Join(args[1:], " "))
	_ = calls.Close()
	if refused := os.Getenv("FAKE_CLAUDE_REFUSES"); refused != "" && args[1] == refused {
		fmt.Fprintln(os.Stderr, "claude says no")
		os.Exit(1)
	}
	path := filepath.Join(profile, "settings.json")
	settings := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &settings); err != nil {
			t.Fatal(err)
		}
	}
	plugins, _ := settings["enabledPlugins"].(map[string]any)
	if plugins == nil {
		plugins = map[string]any{}
	}
	switch args[1] {
	case "install":
		plugins[args[2]+"@hunkyard-local"] = true
	case "uninstall":
		delete(plugins, args[2])
	}
	settings["enabledPlugins"] = plugins
	data, _ := json.Marshal(settings)
	if err := os.MkdirAll(profile, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func claudeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("HUNKYARD_PREFERENCES_HOME", "")
	t.Setenv("FAKE_CLAUDE_REFUSES", "")
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nFAKE_CLAUDE_PROFILE=\"${CLAUDE_CONFIG_DIR:-$HOME/.claude}\" FAKE_CLAUDE_LOG='%s' exec '%s' -test.run '^TestFakeClaude$' -- \"$@\"\n", filepath.Join(home, "claude.log"), os.Args[0])
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return home
}

func claudeCalls(t *testing.T, home string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "claude.log"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var calls []string
	for line := range strings.Lines(string(data)) {
		call, _, _ := strings.Cut(strings.TrimSpace(line), " --")
		calls = append(calls, call)
	}
	return calls
}

func writeClaudeProfile(t *testing.T, home, name string, plugins map[string]bool, hooked bool) string {
	t.Helper()
	enabled := map[string]bool{}
	for plugin, on := range plugins {
		enabled[plugin+"@hunkyard-local"] = on
	}
	settings := map[string]any{"enabledPlugins": enabled}
	if hooked {
		root := filepath.Join(home, "rules")
		settings["hooks"] = map[string]any{"Stop": []any{map[string]any{"hooks": []any{map[string]any{"command": "'/x/hunkyard' preferences hook --event Stop --host claude --root '" + root + "'"}}}}}
		settings["statusLine"] = map[string]any{"type": "command", "command": "'/x/hunkyard' preferences statusline --root '" + root + "'"}
	}
	profile := filepath.Join(home, name)
	data, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(profile, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "settings.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return profile
}

func isSwitchedOn(t *testing.T, home, id string) bool {
	t.Helper()
	switches, err := tools.Read(tools.File(home))
	if err != nil {
		t.Fatal(err)
	}
	return switches.IsOn(tools.Claude, id)
}

func TestSwitchingAToolOnInstallsThePluginInEveryHookedProfile(t *testing.T) {
	home := claudeHome(t)
	writeClaudeProfile(t, home, ".claude", nil, true)
	writeClaudeProfile(t, home, ".claude-work", nil, true)
	writeClaudeProfile(t, home, ".claude-plain", nil, false)
	writeClaudeProfile(t, home, ".claude-declined", map[string]bool{claudeToolsPlugin: false}, true)
	if err := switchClaudeTool(home, tools.CopyButton, true); err != nil {
		t.Fatal(err)
	}
	if calls := claudeCalls(t, home); !slices.Equal(calls, []string{".claude install hunkyard-tools", ".claude-work install hunkyard-tools"}) {
		t.Fatalf("claude ran %q", calls)
	}
	log, _ := os.ReadFile(filepath.Join(home, "claude.log"))
	for _, option := range []string{"signalDir=" + filepath.Join(home, "rules", "preferences", "statusline"), "switchesFile=" + tools.File(home), "hunkyardBin="} {
		if !strings.Contains(string(log), "--config "+option) {
			t.Errorf("%s is missing from %s", option, log)
		}
	}
	if err := switchClaudeTool(home, tools.CopyButton, true); err != nil || len(claudeCalls(t, home)) != 2 {
		t.Fatalf("switching it on again installed the plugin again: %v", err)
	}
	if !isSwitchedOn(t, home, tools.CopyButton) {
		t.Fatal("the tool is off")
	}
	if _, err := os.Stat(filepath.Join(claudeModMarketplaceDir(home), claudeToolsPlugin, "yard", "hooks", "client.tsx")); err != nil {
		t.Fatal(err)
	}
	if err := switchClaudeTool(home, tools.CopyButton, false); err != nil || isSwitchedOn(t, home, tools.CopyButton) {
		t.Fatalf("still on, %v", err)
	}
}

func TestSwitchingAToolOnRefreshesAnInstalledPlugin(t *testing.T) {
	home := claudeHome(t)
	writeClaudeProfile(t, home, ".claude", nil, true)
	if err := switchClaudeTool(home, tools.CopyButton, true); err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(claudeModMarketplaceDir(home), claudeToolsPlugin, "hooks", "register.tsx")
	if err := os.WriteFile(module, []byte("from an older Hunkyard"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := switchClaudeTool(home, tools.Usage, true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(module); err != nil || strings.Contains(string(data), "older") {
		t.Errorf("the plugin kept its old files: %q, %v", data, err)
	}
}

func TestAFailedInstallLeavesTheToolOff(t *testing.T) {
	home := claudeHome(t)
	t.Setenv("FAKE_CLAUDE_REFUSES", "install")
	if err := switchClaudeTool(home, tools.CopyButton, true); err == nil || !strings.Contains(err.Error(), "claude says no") {
		t.Fatalf("err = %v", err)
	}
	if isSwitchedOn(t, home, tools.CopyButton) {
		t.Fatal("shown as on")
	}
}

func TestAnAlwaysOnToolCannotBeSwitched(t *testing.T) {
	home := claudeHome(t)
	for _, id := range []string{tools.Yard, tools.Statusline} {
		if err := switchClaudeTool(home, id, false); err == nil || !strings.Contains(err.Error(), "always on") {
			t.Errorf("%s: err = %v", id, err)
		}
	}
	if _, err := os.Stat(tools.File(home)); !os.IsNotExist(err) {
		t.Errorf("the switches were written: %v", err)
	}
}

func TestTheOldStatuslinePluginMoves(t *testing.T) {
	home := claudeHome(t)
	inUse := writeClaudeProfile(t, home, ".claude", map[string]bool{claudeStatuslinePlugin: true}, true)
	declined := writeClaudeProfile(t, home, ".claude-work", map[string]bool{claudeStatuslinePlugin: false}, true)
	old := filepath.Join(claudeModMarketplaceDir(home), claudeStatuslinePlugin)
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("FAKE_CLAUDE_REFUSES", "install")
	if err := refreshClaudeTools(home, &bytes.Buffer{}); err == nil {
		t.Fatal("a failed move was silent")
	}
	if !pluginIsEnabled(inUse, claudeStatuslinePlugin) {
		t.Fatal("a failed move took the old plugin away")
	}
	if listed, _ := os.ReadFile(filepath.Join(claudeModMarketplaceDir(home), ".claude-plugin", "marketplace.json")); !strings.Contains(string(listed), claudeStatuslinePlugin) {
		t.Fatalf("the old plugin is still in use but not listed: %s", listed)
	}

	t.Setenv("FAKE_CLAUDE_REFUSES", "")
	if err := refreshClaudeTools(home, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if pluginIsKnown(inUse, claudeStatuslinePlugin) || !pluginIsEnabled(inUse, claudeToolsPlugin) {
		t.Fatalf("not moved; claude ran %q", claudeCalls(t, home))
	}
	if pluginIsKnown(declined, claudeToolsPlugin) {
		t.Fatal("added to a profile that had turned the old plugin off")
	}
	if err := switchClaudeTool(home, tools.CopyButton, true); err != nil || pluginIsKnown(declined, claudeToolsPlugin) {
		t.Fatalf("a later switch added it there, %v", err)
	}
	writeClaudeProfile(t, home, ".claude-work", nil, false)
	if err := refreshClaudeTools(home, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the old plugin's files are left behind: %v", err)
	}
}

func TestAnUpdateRefreshesThePluginsFiles(t *testing.T) {
	home := claudeHome(t)
	if err := refreshClaudeTools(home, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(claudeModMarketplaceDir(home)); !os.IsNotExist(err) {
		t.Fatalf("plugin files were written: %v", err)
	}
	if err := switchClaudeTool(home, tools.CopyButton, true); err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(claudeModMarketplaceDir(home), claudeToolsPlugin, "hooks", "register.tsx")
	if err := os.WriteFile(module, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := refreshClaudeTools(home, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if refreshed, _ := os.ReadFile(module); !strings.Contains(string(refreshed), "session.start") {
		t.Fatalf("an update left the plugin at %q", refreshed)
	}
}

func TestAnUpdateAddsThePluginWhereverTheHooksAre(t *testing.T) {
	home := claudeHome(t)
	hooked := []string{writeClaudeProfile(t, home, ".claude", nil, true), writeClaudeProfile(t, home, ".claude-work", nil, true)}
	plain := writeClaudeProfile(t, home, ".claude-plain", nil, false)
	declined := writeClaudeProfile(t, home, ".claude-declined", map[string]bool{claudeToolsPlugin: false}, true)
	var out bytes.Buffer
	if err := refreshClaudeTools(home, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != claudeToolsAdded {
		t.Errorf("said %q", out.String())
	}
	for _, profile := range hooked {
		data, _ := os.ReadFile(filepath.Join(profile, "settings.json"))
		if !pluginIsEnabled(profile, claudeToolsPlugin) || !strings.Contains(string(data), "preferences statusline --events --root") {
			t.Errorf("%s is left at %s", profile, data)
		}
	}
	if pluginIsKnown(plain, claudeToolsPlugin) || pluginIsEnabled(declined, claudeToolsPlugin) {
		t.Errorf("added without the hooks or against the user's choice; claude ran %q", claudeCalls(t, home))
	}
	out.Reset()
	if err := refreshClaudeTools(home, &out); err != nil || out.Len() > 0 {
		t.Errorf("the next update said %q, %v", out.String(), err)
	}
}

func TestInstallingClaudesHooksAddsThePlugin(t *testing.T) {
	home := claudeHome(t)
	profile := writeClaudeProfile(t, home, ".claude", nil, true)
	for _, args := range [][]string{{}, {"list"}} {
		finishHookInstall(args, os.Stdin, os.Stderr)
	}
	addToolsAfterHooks([]string{"--host", "codex"}, &bytes.Buffer{})
	if calls := claudeCalls(t, home); len(calls) != 0 {
		t.Fatalf("claude ran %q", calls)
	}
	var said bytes.Buffer
	addToolsAfterHooks([]string{"--host", "claude", "--json"}, &said)
	if !pluginIsEnabled(profile, claudeToolsPlugin) || said.String() != claudeToolsAdded {
		t.Fatalf("said %q, claude ran %q", said.String(), claudeCalls(t, home))
	}
}
