package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/term"

	integrationassets "github.com/BSH2409/hunkyard/integrations"
	"github.com/BSH2409/hunkyard/internal/preferences"
)

const (
	claudeStatuslineTarget = "claude-statusline"
	claudeStatuslineSource = "integrations/claude-code-statusline"
	claudeStatuslineMod    = "hunkyard-statusline"
	claudeModMarketplace   = "hunkyard-local"
)

// claudeModMarketplaceDir is the folder Claude Code reads the mod from. It
// reads a folder marketplace in place, so new files there update the mod.
func claudeModMarketplaceDir(home string) string {
	return filepath.Join(home, ".hunkyard", "claude-code-mods")
}

// installClaudeStatusline adds the mod that animates Hunkyard's status line to
// the Claude Code profile in use. root is the preference root, empty for the
// default one.
func installClaudeStatusline(root string, out io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	store, err := preferences.Open(preferences.Config{Root: root})
	if err != nil {
		return err
	}
	if _, err := exec.LookPath("claude"); err != nil {
		return errors.New("the claude command is not on PATH")
	}
	if err := writeClaudeStatusline(home); err != nil {
		return err
	}
	install := exec.Command("claude", "plugin", "install", claudeStatuslineMod, "--marketplace", claudeModMarketplaceDir(home), "--config", "signalDir="+store.StatuslineDir())
	if output, err := install.CombinedOutput(); err != nil {
		return fmt.Errorf("claude plugin install failed (the animated status line needs Claude Code 2.1.287 or later): %w\n%s", err, strings.TrimSpace(string(output)))
	}
	fmt.Fprintf(out, "Added the animated status line to Claude Code. New sessions show it.\nRemove it with: claude plugin uninstall %s@%s\n", claudeStatuslineMod, claudeModMarketplace)
	return nil
}

// writeClaudeStatusline writes the embedded mod and the marketplace that
// lists it.
func writeClaudeStatusline(home string) error {
	files := map[string][]byte{}
	for _, name := range []string{".claude-plugin/plugin.json", "hooks/hooks.json", "hooks/register.tsx", "hooks/animation.ts"} {
		data, err := integrationassets.FS.ReadFile(claudeStatuslineSource + "/" + name)
		if err != nil {
			return err
		}
		files[claudeStatuslineMod+"/"+name] = data
	}
	marketplace, err := json.MarshalIndent(map[string]any{
		"name":    claudeModMarketplace,
		"owner":   map[string]any{"name": "Hunkyard"},
		"plugins": []any{map[string]any{"name": claudeStatuslineMod, "source": "./" + claudeStatuslineMod}},
	}, "", "  ")
	if err != nil {
		return err
	}
	files[".claude-plugin/marketplace.json"] = marketplace
	for name, data := range files {
		path := filepath.Join(claudeModMarketplaceDir(home), filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// refreshClaudeStatusline brings an installed mod to this version.
func refreshClaudeStatusline(home string) error {
	if _, err := os.Stat(claudeModMarketplaceDir(home)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return writeClaudeStatusline(home)
}

// offerClaudeStatusline asks, after `preferences install-hook --host claude`,
// whether to add the mod: it is code that runs inside Claude Code. A script
// or an agent is not asked; the command is in the output of install-hook.
func offerClaudeStatusline(args []string, stdin *os.File, stderr *os.File) {
	if len(args) == 0 || args[0] != "install-hook" {
		return
	}
	parser := flag.NewFlagSet("install-hook", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	host, root, asJSON := parser.String("host", "", ""), parser.String("root", "", ""), parser.Bool("json", false, "")
	if parser.Parse(args[1:]) != nil || *host != "claude" || *asJSON ||
		!term.IsTerminal(int(stdin.Fd())) || !term.IsTerminal(int(stderr.Fd())) || hasClaudeStatusline(claudeProfileInUse()) {
		return
	}
	fmt.Fprint(stderr, "Hunkyard's status line shows each event for one second.\nAdd the animated status line to Claude Code? It installs a small mod. [Y/n] ")
	answer, err := bufio.NewReader(stdin).ReadString('\n')
	if answer = strings.ToLower(strings.TrimSpace(answer)); err != nil || answer != "" && answer != "y" && answer != "yes" {
		return
	}
	if err := installClaudeStatusline(*root, stderr); err != nil {
		fmt.Fprintf(stderr, "Could not add it: %v\nThe plain status line works without it.\n", err)
	}
}

func claudeProfileInUse() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); strings.TrimSpace(dir) != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

// hasClaudeStatusline reports whether a Claude Code profile has the mod, on
// or turned off by the user.
func hasClaudeStatusline(profile string) bool {
	var settings struct {
		EnabledPlugins map[string]any `json:"enabledPlugins"`
	}
	data, err := os.ReadFile(filepath.Join(profile, "settings.json"))
	if err != nil || json.Unmarshal(data, &settings) != nil {
		return false
	}
	_, exists := settings.EnabledPlugins[claudeStatuslineMod+"@"+claudeModMarketplace]
	return exists
}

// claudeStatuslineHint tells someone who updates with Hunkyard's hooks in
// Claude Code how to turn on status line events, once. An update runs outside
// the terminal's foreground, so it cannot ask.
func claudeStatuslineHint(home string) string {
	shown := filepath.Join(home, ".hunkyard", "claude-statusline-hint-shown")
	if _, err := os.Stat(shown); err == nil {
		return ""
	}
	for _, profile := range claudeProfiles(home) {
		settings, err := os.ReadFile(filepath.Join(profile, "settings.json"))
		if err != nil || !strings.Contains(string(settings), " preferences hook ") || strings.Contains(string(settings), "preferences statusline --events") || hasClaudeStatusline(profile) {
			continue
		}
		if os.MkdirAll(filepath.Dir(shown), 0o755) != nil || os.WriteFile(shown, nil, 0o644) != nil {
			return ""
		}
		return "Claude Code's status line can show what Hunkyard just did. Turn it on with: hunkyard preferences install-hook --host claude"
	}
	return ""
}
