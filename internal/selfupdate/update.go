package selfupdate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"golang.org/x/term"
)

// UpdateOptions are the flags of `hunkyard update`.
type UpdateOptions struct {
	CheckOnly bool
	JSON      bool
	AssumeYes bool
	ToVersion string
}

// updateEnvironment is what the running process tells the update about
// itself.
type updateEnvironment struct {
	installSource   string
	binaryPath      string
	lockDir         string
	preferencesRoot string
	interactive     bool
	underSudo       bool
}

// newUpdateContext is cancelled by Ctrl+C or SIGTERM, so an interrupted
// download is cleaned up instead of killing the process mid-way.
func newUpdateContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// RunUpdate is `hunkyard update`. Exit codes: 0 updated or already current,
// 1 failed with nothing changed, 2 not a release install.
func RunUpdate(opts UpdateOptions, stdin *os.File, stdout, stderr io.Writer) int {
	binary, err := os.Executable()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	env := updateEnvironment{
		installSource: buildinfo.InstallSource(),
		binaryPath:    binary,
		lockDir:       hunkyardHome(),
		interactive:   term.IsTerminal(int(stdin.Fd())),
		underSudo:     os.Geteuid() == 0 && os.Getenv("SUDO_USER") != "",
	}
	ctx, stop := newUpdateContext()
	defer stop()
	return githubReleases().runUpdate(ctx, opts, env, stdin, stdout, stderr)
}

func hunkyardHome() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".hunkyard")
}

//nolint:gocyclo // The update steps read top to bottom, each with its own exit.
func (r releaseServer) runUpdate(ctx context.Context, opts UpdateOptions, env updateEnvironment, stdin io.Reader, stdout, stderr io.Writer) int {
	if env.installSource != buildinfo.SourceRelease {
		fmt.Fprintln(stderr, sourceUpdateInstructions(env.installSource))
		return 2
	}
	if env.underSudo {
		fmt.Fprintln(stderr, "Run hunkyard update as yourself, not with sudo: it upgrades your preference store and agent integrations. If the binary sits in a folder only root can write, reinstall it into one you own:\n  curl -fsSL https://raw.githubusercontent.com/BSH2409/hunkyard/main/install.sh | HUNKYARD_INSTALL_DIR=\"$HOME/.local/bin\" bash")
		return 1
	}
	current := buildinfo.Version
	toVersion := opts.ToVersion
	if toVersion != "" && !releaseTagPattern.MatchString(toVersion) {
		fmt.Fprintf(stderr, "Invalid release version %q; use a tag such as v2.1.0.\n", toVersion)
		return 1
	}
	action, outcome := "install", "error"
	if opts.CheckOnly {
		action = "check"
	}
	// An update the user declines is not an event.
	defer func() {
		if outcome != "" {
			recordUpdate(action, outcome, toVersion)
		}
	}()
	if toVersion == "" {
		latest, err := r.resolveLatestVersion(ctx)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		toVersion = latest
		_ = saveUpdateCheck(newUpdateCheck(latest))
	}
	if toVersion == current || opts.ToVersion == "" && !IsNewerVersion(toVersion, current) {
		action, outcome = "check", "current"
		if opts.CheckOnly && opts.JSON {
			_ = json.NewEncoder(stdout).Encode(map[string]any{"current": current, "latest": toVersion, "update_available": false})
		} else {
			fmt.Fprintf(stdout, "Hunkyard %s is up to date.\n", current)
		}
		return 0
	}
	target, err := r.prepareUpdate(ctx, toVersion, env.binaryPath)
	var beforeSelfUpdate *releaseBeforeSelfUpdateError
	if errors.As(err, &beforeSelfUpdate) {
		if !refuseUnreadableStore(beforeSelfUpdate.manifest(), storeFormatAt(env.preferencesRoot), env.preferencesRoot, stderr) {
			fmt.Fprintf(stderr, "%s Install it with:\n  %s\n", err, installScriptCommand(toVersion))
		}
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if opts.CheckOnly {
		outcome = "newer"
		if opts.JSON {
			_ = json.NewEncoder(stdout).Encode(map[string]any{"current": current, "latest": toVersion, "update_available": true, "store_format": target.Manifest.StoreFormat, "notes_url": target.Manifest.NotesURL})
		} else {
			fmt.Fprintf(stdout, "Hunkyard %s is available (you have %s). Run \"hunkyard update\".\nRelease notes: %s\n", toVersion, current, target.Manifest.NotesURL)
		}
		return 0
	}
	if !confirmStoreChange(target, env, stdin, stderr, opts.AssumeYes) {
		outcome = ""
		return 1
	}
	fmt.Fprintf(stdout, "Updating Hunkyard %s → %s\nRelease notes: %s\n", current, toVersion, target.Manifest.NotesURL)
	err = withUpdateLock(env.lockDir, func() error {
		rollback, err := r.installBinary(ctx, target)
		if err != nil {
			return err
		}
		// The new binary finishes even if Ctrl+C arrives now: a store upgrade
		// it starts runs to the end rather than being rolled back half-way.
		finish := exec.Command(target.BinaryPath, "_post-update", "--from", current)
		finish.Stdout, finish.Stderr = stdout, stderr
		shieldFromTerminalSignals(finish)
		if err := finish.Run(); err != nil {
			if rollbackErr := rollback(); rollbackErr != nil {
				return fmt.Errorf("finishing the update failed (%w), and restoring %s failed: %w; the previous binary is %s", err, current, rollbackErr, previousBinaryPath(target.BinaryPath))
			}
			return fmt.Errorf("finishing the update failed (%w). Update failed; restored %s%s", err, current, storeRestoreAdvice(env.preferencesRoot))
		}
		return nil
	})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	outcome = "ok"
	return 0
}

// confirmStoreChange refuses an update that cannot read the store and asks
// before one the running version cannot read afterwards.
func confirmStoreChange(target updateTarget, env updateEnvironment, stdin io.Reader, stderr io.Writer, assumeYes bool) bool {
	manifest := target.Manifest
	storeFormat := storeFormatAt(env.preferencesRoot)
	if storeFormat == 0 {
		return true // no store, or none this binary can open: nothing to protect
	}
	if refuseUnreadableStore(manifest, storeFormat, env.preferencesRoot, stderr) {
		return false
	}
	if slices.Contains(preferences.ReadableStoreFormats(), manifest.StoreFormat) {
		return true
	}
	fmt.Fprintf(stderr, "This update changes the preference store; %s cannot read it afterwards. A backup is taken first.\n", target.FromVersion)
	if assumeYes {
		return true
	}
	if !env.interactive {
		fmt.Fprintln(stderr, "Rerun with --yes to continue.")
		return false
	}
	fmt.Fprint(stderr, "Continue? [y/N] ")
	answer, _ := bufio.NewReader(stdin).ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}

// storeFormatAt is the format of the store under root, including one newer
// than this binary reads, or 0 when there is no store this binary can open.
func storeFormatAt(root string) int {
	format, err := preferences.StoreFormatAt(root)
	var tooNew *preferences.StoreTooNewError
	if errors.As(err, &tooNew) {
		return tooNew.Format
	}
	if err != nil {
		return 0
	}
	return format
}

// refuseUnreadableStore reports whether release cannot read the store under
// root, in storeFormat, and when it cannot, explains how to go back to it.
func refuseUnreadableStore(release ReleaseManifest, storeFormat int, root string, stderr io.Writer) bool {
	if storeFormat == 0 || slices.Contains(release.ReadsStoreFormats, storeFormat) || storeFormat <= release.StoreFormat {
		return false
	}
	fmt.Fprintf(stderr, "Hunkyard %s cannot read this preference store (format %d).\n", release.Version, storeFormat)
	if backup := newestBackup(root, release.ReadsStoreFormats); backup != "" {
		storeDir, _ := preferences.StoreDirOfFormat(root, release.StoreFormat)
		fmt.Fprintf(stderr, "To go back, restore %s over %s, then install the release:\n  %s\n", backup, storeDir, installScriptCommand(release.Version))
	} else {
		fmt.Fprintln(stderr, "No backup of an older store format exists to restore.")
	}
	return true
}

// storeRestoreAdvice explains how to restore the store when a rolled-back
// update had already upgraded it beyond what this binary reads.
func storeRestoreAdvice(root string) string {
	var tooNew *preferences.StoreTooNewError
	if _, err := preferences.StoreFormatAt(root); !errors.As(err, &tooNew) {
		return ""
	}
	storeDir, _ := preferences.StoreDir(root)
	backup := newestBackup(root, preferences.ReadableStoreFormats())
	if backup == "" {
		return fmt.Sprintf(".\nThe preference store was already upgraded to format %d, which this version cannot read, and no backup was found.", tooNew.Format)
	}
	return fmt.Sprintf(".\nThe preference store was already upgraded to format %d, which this version cannot read. Restore %s over %s, or run hunkyard update again.", tooNew.Format, backup, storeDir)
}

// newestBackup returns the newest store backup in one of formats.
func newestBackup(root string, formats []int) string {
	storeDir, err := preferences.StoreDir(root)
	if err != nil {
		return ""
	}
	var found []string
	for _, format := range formats {
		matches, _ := filepath.Glob(filepath.Join(storeDir, "backups", fmt.Sprintf("*-format-%d", format)))
		found = append(found, matches...)
	}
	if len(found) == 0 {
		return ""
	}
	sort.Slice(found, func(i, j int) bool { return filepath.Base(found[i]) > filepath.Base(found[j]) })
	return found[0]
}

func sourceUpdateInstructions(source string) string {
	switch source {
	case buildinfo.SourceGoInstall:
		return "Hunkyard was installed with go install. Update it with:\n  go install github.com/BSH2409/hunkyard/cmd/hunkyard@latest"
	case buildinfo.SourceNix:
		return "Hunkyard was installed with Nix. Update the Nix profile or flake that provides Hunkyard."
	case buildinfo.SourceCheckout:
		return "Hunkyard was built from a checkout. From the checkout, run:\n  git pull && go build -o \"$(command -v hunkyard)\" ./cmd/hunkyard"
	}
	return "Hunkyard cannot tell how it was installed. Reinstall a release with install.sh, then use hunkyard update."
}
