package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	integrationassets "github.com/BSH2409/hunkyard/integrations"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/tools"
)

const (
	claudeToolsPlugin = "hunkyard-tools"
	// claudeStatuslinePlugin animated the status line until hunkyard-tools took it in.
	claudeStatuslinePlugin = "hunkyard-statusline"
	claudeModMarketplace   = "hunkyard-local"
)

// Claude Code reads a folder marketplace in place, so new files there update
// the plugin.
func claudeModMarketplaceDir(home string) string {
	return filepath.Join(home, ".hunkyard", "claude-code-mods")
}

const claudeToolsAdded = "Added Hunkyard tools to Claude Code. New sessions have the Yard and the animated status line; hunkyard tools lists the rest.\n"

func switchClaudeTool(home, id string, on bool) error {
	tool := tools.Find(id)
	if !tool.IsOptional {
		return fmt.Errorf("%s is always on", tool.Name)
	}
	if on && !tool.IsInPreferenceHooks {
		if err := installClaudeTools(home); err != nil {
			return err
		}
	}
	return tools.Switch(tools.File(home), tools.Claude, id, on)
}

// installClaudeTools also turns the plugin back on in the profile in use.
func installClaudeTools(home string) error {
	if _, err := addClaudeToolsToHookedProfiles(home); err != nil {
		return err
	}
	inUse := claudeHooks{profile: claudeProfileInUse()}
	if pluginIsEnabled(inUse.profile, claudeToolsPlugin) {
		return writeClaudeTools(home)
	}
	for _, hooks := range claudeHookProfiles(home) {
		if hooks.profile == inUse.profile {
			inUse = hooks
		}
	}
	return addClaudeTools(home, inUse)
}

// addClaudeToolsToHookedProfiles leaves a profile alone whose user turned the
// plugin off in Claude Code.
func addClaudeToolsToHookedProfiles(home string) (isAdded bool, err error) {
	if err := replaceClaudeStatuslinePlugin(home); err != nil {
		return false, err
	}
	for _, hooks := range claudeHookProfiles(home) {
		if pluginIsKnown(hooks.profile, claudeStatuslinePlugin) || pluginIsKnown(hooks.profile, claudeToolsPlugin) {
			continue
		}
		if err := addClaudeTools(home, hooks); err != nil {
			return isAdded, err
		}
		isAdded = true
	}
	return isAdded, nil
}

func addClaudeTools(home string, hooks claudeHooks) error {
	if err := writeClaudeTools(home); err != nil {
		return err
	}
	store, err := preferences.Open(preferences.Config{Root: hooks.root})
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	if err := runClaudePlugin(home, hooks.profile, "install", claudeToolsPlugin, "--marketplace", claudeModMarketplaceDir(home),
		"--config", "signalDir="+store.StatuslineDir(), "--config", "switchesFile="+tools.File(home), "--config", "hunkyardBin="+executable); err != nil {
		return fmt.Errorf("%w (Hunkyard tools need Claude Code 2.1.287 or later)", err)
	}
	if !pluginIsEnabled(hooks.profile, claudeToolsPlugin) {
		return fmt.Errorf("claude installed %s, but %s does not enable it", claudeToolsPlugin, session.UnderHome(claudeSettings(hooks.profile)))
	}
	return nil
}

func runClaudePlugin(home, profile string, args ...string) error {
	if _, err := exec.LookPath("claude"); err != nil {
		return errors.New("the claude command is not on PATH")
	}
	command := exec.Command("claude", append([]string{"plugin"}, args...)...)
	command.Env = slices.DeleteFunc(os.Environ(), func(variable string) bool { return strings.HasPrefix(variable, "CLAUDE_CONFIG_DIR=") })
	if profile != filepath.Join(home, ".claude") {
		command.Env = append(command.Env, "CLAUDE_CONFIG_DIR="+profile)
	}
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("claude plugin %s failed: %w: %s", args[0], err, strings.TrimSpace(string(output)))
	}
	return nil
}

// writeClaudeTools lists the old status line plugin for as long as its files are
// there: a profile may still use it.
func writeClaudeTools(home string) error {
	files, err := integrationassets.ClaudeTools()
	if err != nil {
		return err
	}
	dir := claudeModMarketplaceDir(home)
	for name, data := range files {
		if err := config.AtomicWriteFile(filepath.Join(dir, claudeToolsPlugin, filepath.FromSlash(name)), data, 0o644); err != nil {
			return err
		}
	}
	listed := []map[string]any{{"name": claudeToolsPlugin, "source": "./" + claudeToolsPlugin}}
	if _, err := os.Stat(filepath.Join(dir, claudeStatuslinePlugin)); err == nil {
		listed = append(listed, map[string]any{"name": claudeStatuslinePlugin, "source": "./" + claudeStatuslinePlugin})
	}
	marketplace, err := json.MarshalIndent(map[string]any{"name": claudeModMarketplace, "owner": map[string]any{"name": "Hunkyard"}, "plugins": listed}, "", "  ")
	if err != nil {
		return err
	}
	return config.AtomicWriteFile(filepath.Join(dir, ".claude-plugin", "marketplace.json"), marketplace, 0o644)
}

// replaceClaudeStatuslinePlugin removes the old plugin last, so a step that fails
// leaves the animation working. A profile whose user turned it off keeps it that way.
func replaceClaudeStatuslinePlugin(home string) error {
	roots := map[string]string{}
	for _, hooks := range claudeHookProfiles(home) {
		roots[hooks.profile] = hooks.root
	}
	isLeft := false
	for _, profile := range preferences.ClaudeProfiles(home) {
		if !pluginIsEnabled(profile, claudeStatuslinePlugin) {
			isLeft = isLeft || pluginIsKnown(profile, claudeStatuslinePlugin)
			continue
		}
		if err := addClaudeTools(home, claudeHooks{profile, roots[profile]}); err != nil {
			return err
		}
		if err := runClaudePlugin(home, profile, "uninstall", claudeStatuslinePlugin+"@"+claudeModMarketplace); err != nil {
			return err
		}
	}
	old := filepath.Join(claudeModMarketplaceDir(home), claudeStatuslinePlugin)
	if _, err := os.Stat(old); err == nil && !isLeft {
		if err := os.RemoveAll(old); err != nil {
			return err
		}
		return writeClaudeTools(home)
	}
	return nil
}

// refreshClaudeTools brings the plugin up to date and adds it wherever Hunkyard's
// hooks are.
func refreshClaudeTools(home string, out io.Writer) error {
	if _, err := os.Stat(claudeModMarketplaceDir(home)); err == nil {
		if err := writeClaudeTools(home); err != nil {
			return err
		}
	}
	for _, hooks := range claudeHookProfiles(home) {
		store, err := preferences.Open(preferences.Config{Root: hooks.root})
		if err != nil {
			return err
		}
		if err := store.EnableStatuslineEvents(claudeSettings(hooks.profile)); err != nil {
			return fmt.Errorf("%s: %w", hooks.profile, err)
		}
	}
	if _, err := exec.LookPath("claude"); err != nil {
		return nil //nolint:nilerr // doctor reports a missing claude
	}
	isAdded, err := addClaudeToolsToHookedProfiles(home)
	if isAdded {
		fmt.Fprint(out, claudeToolsAdded)
	}
	return err
}

// finishHookInstall follows every successful hunkyard preferences command. The hooks
// work without what it adds, so a failure is only reported.
func finishHookInstall(args []string, stdin, stderr *os.File) {
	if len(args) == 0 || args[0] != "install-hook" {
		return
	}
	addToolsAfterHooks(args[1:], stderr)
	if areTerminals(stdin, stderr) {
		if err := preferences.OfferLearning(stdin, stderr); err != nil {
			fmt.Fprintf(stderr, "Could not save your answer: %v\n", err)
		}
	}
}

func addToolsAfterHooks(args []string, stderr io.Writer) {
	parser := flag.NewFlagSet("install-hook", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	host := parser.String("host", "", "")
	parser.Bool("json", false, "")
	parser.String("root", "", "")
	if parser.Parse(args) != nil || *host != "claude" {
		return
	}
	home, err := os.UserHomeDir()
	if err == nil {
		err = refreshClaudeTools(home, stderr)
	}
	if err != nil {
		fmt.Fprintf(stderr, "Could not add Hunkyard tools to Claude Code: %v\n", err)
	}
}

func claudeProfileInUse() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); strings.TrimSpace(dir) != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

func claudeSettings(profile string) string { return filepath.Join(profile, "settings.json") }

func claudePlugins(profile string) map[string]any {
	var settings struct {
		EnabledPlugins map[string]any `json:"enabledPlugins"`
	}
	data, err := os.ReadFile(claudeSettings(profile))
	if err != nil || json.Unmarshal(data, &settings) != nil {
		return nil
	}
	return settings.EnabledPlugins
}

func pluginIsEnabled(profile, plugin string) bool {
	return claudePlugins(profile)[plugin+"@"+claudeModMarketplace] == true
}

// pluginIsKnown is also true for a plugin its user turned off.
func pluginIsKnown(profile, plugin string) bool {
	_, exists := claudePlugins(profile)[plugin+"@"+claudeModMarketplace]
	return exists
}

type claudeHooks struct{ profile, root string }

var claudeHookRoot = regexp.MustCompile(` preferences hook --event \w+ --host claude --root '([^']*)'`)

func claudeHookProfiles(home string) []claudeHooks {
	var found []claudeHooks
	for _, profile := range preferences.ClaudeProfiles(home) {
		settings, err := os.ReadFile(claudeSettings(profile))
		if err != nil {
			continue
		}
		if root := claudeHookRoot.FindSubmatch(settings); root != nil {
			found = append(found, claudeHooks{profile, string(root[1])})
		}
	}
	return found
}
