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
	"regexp"
	"slices"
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

const claudeStatuslineQuestion = "Hunkyard's status line shows each event for one second.\nAdd the animated status line to Claude Code? It installs a small mod. [Y/n] "

const claudeStatuslineAdded = "Added the animated status line to Claude Code. New sessions show it.\nRemove it with: claude plugin uninstall " + claudeStatuslineMod + "@" + claudeModMarketplace + "\n"

// installClaudeStatusline adds the mod that animates Hunkyard's status line to
// the Claude Code profile in use. root is the preference root, empty for the
// default one.
func installClaudeStatusline(root string, out io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if err := addClaudeStatusline(home, claudeHooks{claudeProfileInUse(), root}); err != nil {
		return err
	}
	fmt.Fprint(out, claudeStatuslineAdded)
	return nil
}

func addClaudeStatusline(home string, hooks claudeHooks) error {
	store, err := preferences.Open(preferences.Config{Root: hooks.root})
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
	if hooks.profile != filepath.Join(home, ".claude") {
		install.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+hooks.profile)
	} else {
		install.Env = slices.DeleteFunc(os.Environ(), func(variable string) bool { return strings.HasPrefix(variable, "CLAUDE_CONFIG_DIR=") })
	}
	if output, err := install.CombinedOutput(); err != nil {
		return fmt.Errorf("claude plugin install failed (the animated status line needs Claude Code 2.1.287 or later): %w\n%s", err, strings.TrimSpace(string(output)))
	}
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
	fmt.Fprint(stderr, claudeStatuslineQuestion)
	answer, err := bufio.NewReader(stdin).ReadString('\n')
	if home, homeErr := os.UserHomeDir(); homeErr == nil {
		_ = rememberClaudeStatuslineAnswer(home)
	}
	if err != nil || !isYes(answer) {
		return
	}
	if err := installClaudeStatusline(*root, stderr); err != nil {
		fmt.Fprintf(stderr, "Could not add it: %v\nThe plain status line works without it.\n", err)
	}
}

// claudeStatuslineAnswered exists once the user has answered whether to add
// the mod, so that an update does not ask again.
func claudeStatuslineAnswered(home string) string {
	return filepath.Join(home, ".hunkyard", "claude-statusline-asked")
}

func rememberClaudeStatuslineAnswer(home string) error {
	answered := claudeStatuslineAnswered(home)
	if err := os.MkdirAll(filepath.Dir(answered), 0o755); err != nil {
		return err
	}
	return os.WriteFile(answered, nil, 0o644)
}

// isYes reads the answer to a [Y/n] question.
func isYes(answer string) bool {
	return slices.Contains([]string{"", "y", "yes"}, strings.ToLower(strings.TrimSpace(answer)))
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

// claudeHooks is a Claude Code profile with Hunkyard's hooks and the
// preference root they use.
type claudeHooks struct{ profile, root string }

var claudeHookRoot = regexp.MustCompile(` preferences hook --event \w+ --host claude --root '([^']*)'`)

func claudeHookProfiles(home string) []claudeHooks {
	var found []claudeHooks
	for _, profile := range preferences.ClaudeProfiles(home) {
		settings, err := os.ReadFile(filepath.Join(profile, "settings.json"))
		if err != nil {
			continue
		}
		if root := claudeHookRoot.FindSubmatch(settings); root != nil {
			found = append(found, claudeHooks{profile, string(root[1])})
		}
	}
	return found
}

// updateClaudeStatusline is the status line's part of an update: it refreshes
// an installed mod, turns on events in the line Hunkyard set up, and asks once
// whether to add the mod to the profiles that have Hunkyard's hooks. ask
// reports the answer, and whether there was one.
func updateClaudeStatusline(home string, out io.Writer, ask func(question string) (yes, answered bool)) error {
	if err := refreshClaudeStatusline(home); err != nil {
		return err
	}
	var without []claudeHooks
	for _, hooks := range claudeHookProfiles(home) {
		store, err := preferences.Open(preferences.Config{Root: hooks.root})
		if err != nil {
			return err
		}
		if err := store.EnableStatuslineEvents(filepath.Join(hooks.profile, "settings.json")); err != nil {
			return fmt.Errorf("%s: %w", hooks.profile, err)
		}
		if !hasClaudeStatusline(hooks.profile) {
			without = append(without, hooks)
		}
	}
	claude, _ := exec.LookPath("claude")
	if _, err := os.Stat(claudeStatuslineAnswered(home)); err == nil || claude == "" || len(without) == 0 {
		return nil
	}
	yes, answered := ask(claudeStatuslineQuestion)
	if !answered {
		fmt.Fprintf(out, "To animate Hunkyard's status line in Claude Code, run: hunkyard install %s\n", claudeStatuslineTarget)
		return nil
	}
	if err := rememberClaudeStatuslineAnswer(home); err != nil || !yes {
		return err
	}
	for _, hooks := range without {
		if err := addClaudeStatusline(home, hooks); err != nil {
			return fmt.Errorf("%s: %w", hooks.profile, err)
		}
	}
	fmt.Fprint(out, claudeStatuslineAdded)
	return nil
}
