package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/BSH2409/hunkyard/internal/clicmd"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/selfupdate"
)

const updateUsage = `Usage: hunkyard update [--check [--json]] [--to vX.Y.Z] [--yes]

Install the latest Hunkyard release in place, then upgrade the preference
store and refresh installed agent integrations. The previous binary is kept
beside the new one as hunkyard.old until the next update (on Windows,
hunkyard.old.exe until the next run).

Options:
      --check       Report whether an update exists; install nothing
      --json        With --check, print the report as JSON
      --to <tag>    Install a specific release (the store is never downgraded)
  -y, --yes         Do not ask before an update that changes the preference store

Exit codes: 0 updated or already current, 1 failed (nothing changed),
2 not a release install (prints the command for go install, Nix or a checkout).`

func runUpdate(args []string) {
	opts, err := parseUpdateArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, updateUsage)
		clicmd.ExitCode(1)
	}
	clicmd.ExitCode(selfupdate.RunUpdate(opts, os.Stdin, os.Stdout, os.Stderr))
}

func parseUpdateArgs(args []string) (selfupdate.UpdateOptions, error) {
	var opts selfupdate.UpdateOptions
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--check":
			opts.CheckOnly = true
		case arg == "--json":
			opts.JSON = true
		case arg == "--yes" || arg == "-y":
			opts.AssumeYes = true
		case arg == "--to":
			if i+1 >= len(args) {
				return opts, errors.New("--to needs a release tag such as v2.1.0")
			}
			i++
			opts.ToVersion = args[i]
		case strings.HasPrefix(arg, "--to="):
			opts.ToVersion = strings.TrimPrefix(arg, "--to=")
		default:
			return opts, fmt.Errorf("unknown argument %q", arg)
		}
	}
	if opts.JSON && !opts.CheckOnly {
		return opts, errors.New("--json works only with --check")
	}
	return opts, nil
}

// The previous binary runs this right after swapping this one in. A non-zero
// exit makes it put itself back.
func runPostUpdate(args []string) {
	if len(args) != 2 || args[0] != "--from" {
		fmt.Fprintln(os.Stderr, "Usage: hunkyard _post-update --from VERSION")
		clicmd.ExitCode(1)
	}
	if err := finishUpdate(args[1], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		clicmd.ExitCode(1)
	}
}

func finishUpdate(from string, out io.Writer) error {
	fmt.Fprintf(out, "Updated Hunkyard %s → %s\n", from, buildinfo.Version)
	if preferences.SupportedPlatform {
		upgrade, err := preferences.UpgradeStore("")
		if err != nil {
			return fmt.Errorf("upgrading the preference store: %w", err)
		}
		fmt.Fprint(out, upgrade.Report())
		if upgrade.ToFormat == 0 {
			if err := preferences.RemoveMovedStoreNotice(); err != nil {
				fmt.Fprintf(out, "Could not remove the note where the preference store was: %v\n", err)
			}
		}
	}
	refreshed, hints, err := refreshGlobalIntegrations()
	if err != nil {
		fmt.Fprintf(out, "Could not refresh integrations: %v. Run: hunkyard check\n", err)
	}
	if len(refreshed) > 0 {
		fmt.Fprintf(out, "Refreshed integrations: %s\n", strings.Join(refreshed, ", "))
	} else if err == nil && len(hints) == 0 {
		fmt.Fprintln(out, "Integrations already current")
	}
	for _, hint := range hints {
		fmt.Fprintln(out, hint)
	}
	if home, err := os.UserHomeDir(); err == nil {
		if err := refreshClaudeTools(home, out); err != nil {
			fmt.Fprintf(out, "Could not update Hunkyard tools for Claude Code: %v\n", err)
		}
		if err := refreshCodexTools(home, out); err != nil {
			fmt.Fprintf(out, "Could not update Hunkyard tools for Codex: %v\n", err)
		}
	}
	fmt.Fprintf(out, "Release notes: %s\n", selfupdate.BuildReleaseManifest().NotesURL)
	return nil
}

type installTarget struct{ agent, claudeDir string }

// An integration with a skill folder the user symlinked, and host-managed
// plugins, are left to the user with a hint: a forced install would replace
// the link with a copy.
func refreshGlobalIntegrations() (refreshed, hints []string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil, err
	}
	configured, isConfigured := os.LookupEnv("CLAUDE_CONFIG_DIR")
	defer func() {
		if isConfigured {
			_ = os.Setenv("CLAUDE_CONFIG_DIR", configured)
		} else {
			_ = os.Unsetenv("CLAUDE_CONFIG_DIR")
		}
	}()
	targets, hints, err := outdatedIntegrations(home)
	if err != nil || len(targets) == 0 {
		return nil, hints, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, hints, err
	}
	if err := os.Chdir(home); err != nil {
		return nil, hints, err
	}
	defer func() { _ = os.Chdir(cwd) }()
	for _, target := range targets {
		if target.claudeDir != "" {
			if err := os.Setenv("CLAUDE_CONFIG_DIR", target.claudeDir); err != nil {
				return refreshed, hints, err
			}
		}
		if hasSymlinkedSkill(target.agent, home) {
			removeRetiredSkills(target.agent, true, home)
			continue
		}
		if err := installIntegration(target.agent, true); err != nil {
			return refreshed, hints, fmt.Errorf("%s: %w", target.agent, err)
		}
		if !slices.Contains(refreshed, target.agent) {
			refreshed = append(refreshed, target.agent)
		}
	}
	return refreshed, hints, nil
}

// The shared ~/.agents copies come before the Claude Code profiles, where a
// skill may be a symlink to one.
func outdatedIntegrations(home string) (targets []installTarget, hints []string, err error) {
	for _, agent := range []string{"codex", "codex-plugin"} {
		if hasRetiredSkill(agent, home) {
			targets = append(targets, installTarget{agent: agent})
		}
	}
	for _, profile := range preferences.ClaudeProfiles(home) {
		if err := os.Setenv("CLAUDE_CONFIG_DIR", profile); err != nil {
			return nil, nil, err
		}
		if hasRetiredSkill("claude-code", home) {
			targets = append(targets, installTarget{"claude-code", profile})
		}
		for _, stale := range checkInstalledIntegrations(home, home) {
			if stale.location != locationProject && stale.location != locationHome || hasSymlinkedSkill(stale.agent, home) {
				hints = append(hints, stale.updateHint())
				continue
			}
			target := installTarget{agent: stale.agent}
			if stale.agent == "claude-code" {
				target.claudeDir = profile
			}
			targets = append(targets, target)
		}
	}
	slices.SortFunc(targets, func(a, b installTarget) int {
		return cmp.Or(-cmp.Compare(a.agent, b.agent), cmp.Compare(a.claudeDir, b.claudeDir))
	})
	slices.Sort(hints)
	return slices.Compact(targets), slices.Compact(hints), nil
}

func hasRetiredSkill(agent, home string) bool {
	return slices.ContainsFunc(retiredSkillPaths(agent, true, home), func(retired retiredPath) bool {
		_, err := os.Stat(retired.path)
		return err == nil
	})
}

func hasSymlinkedSkill(agent, home string) bool {
	for _, f := range integrationMap[agent] {
		dest := destFor(f, true, home, agent)
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(home, dest)
		}
		if symlinkedSkillDir(dest) != "" {
			return true
		}
	}
	return false
}

// The release workflow writes its output to release.json.
func runReleaseInfo([]string) {
	if err := writeReleaseInfo(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		clicmd.ExitCode(1)
	}
}

func writeReleaseInfo(out io.Writer) error {
	return json.NewEncoder(out).Encode(selfupdate.BuildReleaseManifest())
}

func noticeCommand(args []string) string {
	if len(args) == 0 {
		return "review"
	}
	switch args[0] {
	case "--version", "-v":
		return "--version"
	case "help", "--help", "-h":
		return "help"
	case "preferences":
		if len(args) > 1 && args[1] == "yard" {
			return "preferences yard"
		}
	}
	if command, ok := findCommand(commandRegistry, args[0]); ok {
		return command.name
	}
	return "review"
}

// On Windows it also removes the binary an earlier update kept, which Windows
// locked while that update ran; elsewhere hunkyard.old stays until the next
// update, so going back by hand stays possible.
func beforeCommand(args []string) {
	command := noticeCommand(args)
	if runtime.GOOS == "windows" && (command == "update" || selfupdate.IsNoticeCommand(command)) {
		if executable, err := os.Executable(); err == nil {
			selfupdate.RemovePreviousBinary(executable)
		}
	}
	selfupdate.ShowUpdateNotice(command, args, os.Stderr)
}

func runUpdateCheck(args []string) {
	if !slices.Equal(args, []string{"--daily"}) {
		clicmd.ExitCode(selfupdate.CheckAndUpdate())
	}
	if err := json.NewEncoder(os.Stdout).Encode(dailyUpdates()); err != nil {
		clicmd.ExitCode(1)
	}
}

// availableUpdates is read by integrations/claude-code-tools/hooks/updates.ts.
type availableUpdates struct {
	Release string                   `json:"available"`
	Packs   []preferences.PackUpdate `json:"packs"`
}

func dailyUpdates() availableUpdates {
	found := availableUpdates{Release: selfupdate.RunDailyCheck(), Packs: []preferences.PackUpdate{}}
	if selfupdate.ChecksOff() {
		return found
	}
	store, err := preferences.Open(preferences.Config{})
	if err != nil {
		return found
	}
	if packs, err := store.CheckPackUpdates(); err == nil {
		found.Packs = append(found.Packs, packs...)
	}
	return found
}
