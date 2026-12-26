//go:build !windows

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// statuslineHome is an empty home folder whose claude command records its
// arguments.
func statuslineHome(t *testing.T, claude string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("HUNKYARD_PREFERENCES_HOME", "")
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\n"+claude), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return home
}

func writeClaudeSettings(t *testing.T, home, settings string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestInstallClaudeStatuslineWritesTheModAndInstallsIt(t *testing.T) {
	home := statuslineHome(t, `printf '%s\n' "$@" > "$HOME/args"`)
	var out bytes.Buffer
	if err := installClaudeStatusline("", &out); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(filepath.Join(home, "args"))
	marketplace := claudeModMarketplaceDir(home)
	want := strings.Join([]string{"plugin", "install", claudeStatuslineMod, "--marketplace", marketplace, "--config", "signalDir=" + filepath.Join(home, ".agents", "hunkyard-preferences", "statusline")}, "\n") + "\n"
	if string(args) != want {
		t.Fatalf("claude ran with\n%swant\n%s", args, want)
	}
	var listed struct {
		Plugins []struct{ Name, Source string }
	}
	data, _ := os.ReadFile(filepath.Join(marketplace, ".claude-plugin", "marketplace.json"))
	if err := json.Unmarshal(data, &listed); err != nil || len(listed.Plugins) != 1 {
		t.Fatalf("marketplace %s: %v", data, err)
	}
	module := filepath.Join(marketplace, listed.Plugins[0].Source, "hooks", "register.tsx")
	if err := os.WriteFile(module, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := refreshClaudeStatusline(home); err != nil {
		t.Fatal(err)
	}
	if refreshed, _ := os.ReadFile(module); !strings.Contains(string(refreshed), "ui.render") {
		t.Fatalf("an update left the mod at %q", refreshed)
	}
}

func TestInstallClaudeStatuslineReportsWhatClaudeSaid(t *testing.T) {
	statuslineHome(t, "echo 'unknown option --marketplace' >&2; exit 1\n")
	if err := installClaudeStatusline("", &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "unknown option --marketplace") {
		t.Fatalf("err = %v", err)
	}
}

func TestUpdateNeverAddsTheClaudeStatusline(t *testing.T) {
	home := statuslineHome(t, "exit 1\n")
	if err := refreshClaudeStatusline(home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(claudeModMarketplaceDir(home)); !os.IsNotExist(err) {
		t.Fatalf("mod files were written: %v", err)
	}
}

func TestAgentsAreNeverAskedAboutTheStatusline(t *testing.T) {
	home := statuslineHome(t, `touch "$HOME/ran"`)
	stderr, err := os.Create(filepath.Join(home, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	for _, args := range [][]string{{}, {"list"}, {"install-hook", "--host", "claude"}, {"install-hook", "--host", "claude", "--json"}} {
		offerClaudeStatusline(args, os.Stdin, stderr)
	}
	if said, _ := os.ReadFile(stderr.Name()); len(said) > 0 {
		t.Errorf("said %q", said)
	}
	if _, err := os.Stat(filepath.Join(home, "ran")); err == nil {
		t.Error("claude ran without a yes")
	}
}

func TestStatuslineModTurnedOffCountsAsAnswered(t *testing.T) {
	home := statuslineHome(t, "")
	profile := filepath.Join(home, ".claude")
	if hasClaudeStatusline(profile) {
		t.Fatal("found in an empty profile")
	}
	writeClaudeSettings(t, home, `{"enabledPlugins":{"hunkyard-statusline@hunkyard-local":false}}`)
	if !hasClaudeStatusline(profile) {
		t.Fatal("would ask again after the user turned it off")
	}
}

func TestUpdateAsksOnceAndAddsTheStatuslineToEveryProfileWithHooks(t *testing.T) {
	home := statuslineHome(t, `printf '%s %s\n' "${CLAUDE_CONFIG_DIR-default}" "$7" >> "$HOME/installs"`)
	asked := 0
	update := func(yes, answered bool) string {
		var out bytes.Buffer
		if err := updateClaudeStatusline(home, &out, func(string) (bool, bool) { asked++; return yes, answered }); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if said := update(true, true); said != "" || asked != 0 {
		t.Fatalf("asked %d times without Claude Code hooks, said %q", asked, said)
	}
	root := filepath.Join(home, "rules")
	settings := `{"hooks":{"Stop":[{"hooks":[{"command":"'/x/hunkyard' preferences hook --event Stop --host claude --root '` + root + `'"}]}]},"statusLine":{"type":"command","command":"'/x/hunkyard' preferences statusline --root '` + root + `'"}}`
	writeClaudeSettings(t, home, settings)
	work := filepath.Join(home, ".claude-work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	if said := update(false, false); !strings.Contains(said, "hunkyard install claude-statusline") {
		t.Fatalf("said %q when nobody could answer", said)
	}
	for _, profile := range []string{filepath.Join(home, ".claude"), work} {
		if data, _ := os.ReadFile(filepath.Join(profile, "settings.json")); !strings.Contains(string(data), "preferences statusline --events --root") || !strings.Contains(string(data), `"refreshInterval": 1`) {
			t.Errorf("events are off in %s: %s", profile, data)
		}
	}
	if said := update(true, true); asked != 2 || !strings.Contains(said, "Added the animated status line") {
		t.Fatalf("asked %d times, said %q", asked, said)
	}
	signals := "signalDir=" + filepath.Join(root, "hunkyard-preferences", "statusline")
	if installs, _ := os.ReadFile(filepath.Join(home, "installs")); string(installs) != "default "+signals+"\n"+work+" "+signals+"\n" {
		t.Fatalf("installs:\n%s", installs)
	}
	if said := update(true, true); asked != 2 || said != "" {
		t.Fatalf("asked again after an answer (%d), said %q", asked, said)
	}
}

func TestUpdateAddsNothingAfterANo(t *testing.T) {
	home := statuslineHome(t, `touch "$HOME/ran"`)
	writeClaudeSettings(t, home, `{"hooks":{"Stop":[{"hooks":[{"command":"'/x/hunkyard' preferences hook --event Stop --host claude --root '`+home+`/rules'"}]}]},"statusLine":{"type":"command","command":"mine"}}`)
	asked := 0
	for range 2 {
		if err := updateClaudeStatusline(home, &bytes.Buffer{}, func(string) (bool, bool) { asked++; return false, true }); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "ran")); err == nil || asked != 1 {
		t.Fatalf("claude ran, or asked %d times", asked)
	}
	if data, _ := os.ReadFile(filepath.Join(home, ".claude", "settings.json")); !strings.Contains(string(data), `"command":"mine"`) {
		t.Fatalf("the user's own status line changed: %s", data)
	}
}
