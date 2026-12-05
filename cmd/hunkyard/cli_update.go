package main

import (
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

// runPostUpdate is `hunkyard _post-update --from VERSION`, which the previous
// binary runs right after swapping this one in. A non-zero exit makes it put
// itself back.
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
		if upgrade.ToFormat != 0 {
			fmt.Fprintf(out, "Preference store upgraded to format %d (backup: %s)\n", upgrade.ToFormat, upgrade.BackupDir)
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
	fmt.Fprintf(out, "Release notes: %s\n", selfupdate.BuildReleaseManifest().NotesURL)
	return nil
}

// refreshGlobalIntegrations reinstalls the out-of-date integrations installed
// in the home directory, as `cd ~ && hunkyard install <agent> --force` does.
// It never installs one the user has not set up. An integration with a skill
// folder the user symlinked, and editor-managed plugins, are left to the
// user with a hint: a forced install would replace the link with a copy.
func refreshGlobalIntegrations() (refreshed, hints []string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil, err
	}
	var agents []string
	for _, stale := range checkInstalledIntegrations(home, home) {
		switch {
		case stale.location != locationProject && stale.location != locationHome,
			hasSymlinkedSkill(stale.agent, home):
			if hint := stale.updateHint(); !slices.Contains(hints, hint) {
				hints = append(hints, hint)
			}
		case !slices.Contains(agents, stale.agent):
			agents = append(agents, stale.agent)
		}
	}
	if len(agents) == 0 {
		return nil, hints, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, hints, err
	}
	if err := os.Chdir(home); err != nil {
		return nil, hints, err
	}
	defer func() { _ = os.Chdir(cwd) }()
	slices.Sort(agents)
	for _, agent := range agents {
		if err := installIntegration(agent, true); err != nil {
			return refreshed, hints, fmt.Errorf("%s: %w", agent, err)
		}
		refreshed = append(refreshed, agent)
	}
	return refreshed, hints, nil
}

// hasSymlinkedSkill reports whether any skill folder agent installs in home
// is a symlink.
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

// runReleaseInfo is `hunkyard _release-info`: the release workflow writes its
// output to release.json.
func runReleaseInfo([]string) {
	if err := writeReleaseInfo(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		clicmd.ExitCode(1)
	}
}

func writeReleaseInfo(out io.Writer) error {
	return json.NewEncoder(out).Encode(selfupdate.BuildReleaseManifest())
}

// noticeCommand names the command args run, in the terms
// selfupdate.ShowUpdateNotice gates on.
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

// beforeCommand shows the update notice for the commands a person runs at
// a terminal. On Windows it also removes the binary an earlier update kept,
// which Windows locked while that update ran; elsewhere hunkyard.old stays
// until the next update, so going back by hand stays possible.
func beforeCommand(args []string) {
	command := noticeCommand(args)
	if runtime.GOOS == "windows" && (command == "update" || selfupdate.IsNoticeCommand(command)) {
		if executable, err := os.Executable(); err == nil {
			selfupdate.RemovePreviousBinary(executable)
		}
	}
	selfupdate.ShowUpdateNotice(command, args, os.Stderr)
}

func runUpdateCheck([]string) { clicmd.ExitCode(selfupdate.RefreshUpdateCheck()) }
