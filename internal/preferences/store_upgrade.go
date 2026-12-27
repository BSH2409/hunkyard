package preferences

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
)

// storeUpgradeStep moves a store from fromFormat to fromFormat+1. upgrade
// returns nil when no document changes. cleanup, when set, removes files the
// new format no longer has; it runs after the upgraded generation is
// published and before the marker is written, so a run that stops before
// the marker repeats it.
type storeUpgradeStep struct {
	fromFormat int
	upgrade    func(current *generation) (*generation, error)
	cleanup    func(s *Store) error
}

// Format 2 only adds fields 2.0 reads alongside 1.x data, so 1 to 2 changes
// no document. Format 3 drops the rules of the retired source pack, which
// the loader already leaves out, so 2 to 3 republishes the generation as
// loaded and removes the source pack's files. Format 4 is the store in its
// place under ~/.hunkyard, where upgrade has already moved it; the cleanup
// brings what points at it in line.
var storeUpgradeSteps = []storeUpgradeStep{
	{fromFormat: 1, upgrade: func(*generation) (*generation, error) { return nil, nil }},
	{fromFormat: 2, upgrade: republishWithoutUnsupportedRules, cleanup: removeSourcePackFiles},
	{fromFormat: 3, upgrade: func(*generation) (*generation, error) { return nil, nil }, cleanup: (*Store).settleMovedStore},
}

func republishWithoutUnsupportedRules(current *generation) (*generation, error) {
	next := *current
	files, rendered := renderPersona(current.Rules.rules)
	next.PersonaFiles = files
	next.Manifest = cloneMap(current.Manifest)
	for key, value := range rendered {
		next.Manifest[key] = value
	}
	return &next, nil
}

// removeSourcePackFiles removes the retired source pack's folder and the
// mirror of its metadata.
func removeSourcePackFiles(s *Store) error {
	if err := os.RemoveAll(s.dataPath("sources")); err != nil {
		return err
	}
	if err := s.interrupt("source_pack_folder_removed"); err != nil {
		return err
	}
	return os.RemoveAll(s.dataPath("source-packs.yml"))
}

// StoreUpgrade describes a completed upgrade; the zero value means the store
// was already current.
type StoreUpgrade struct {
	FromFormat int
	ToFormat   int
	BackupDir  string
	MovedTo    string // set when the store moved to another folder
	Problem    string // what the user has to finish by hand
}

// Report is the upgrade in lines for the user, "" for none.
func (u StoreUpgrade) Report() string {
	if u.ToFormat == 0 {
		return ""
	}
	report := fmt.Sprintf("Upgraded the preference store to format %d (backup: %s).\n", u.ToFormat, cmp.Or(u.BackupDir, "none needed"))
	if u.MovedTo != "" {
		report += "Your preferences are now in " + u.MovedTo + ".\n"
	}
	if u.Problem != "" {
		report += "Finish by hand: " + u.Problem + "\n"
	}
	return report
}

// Not copied into a backup: other backups, per-session and log state, and
// locks.
var backupSkipped = map[string]bool{"backups": true, "sessions": true, "logs": true, "runs": true, "reports": true, "activity.jsonl": true, "hook-health.json": true}

// UpgradeStore brings the store under root ("" for the default root) to
// CurrentStoreFormat.
func UpgradeStore(root string) (StoreUpgrade, error) {
	s, err := Open(Config{Root: root})
	if err != nil {
		return StoreUpgrade{}, err
	}
	return s.upgrade()
}

// upgrade moves the store to its place and brings it to CurrentStoreFormat.
// When the format cannot be upgraded, the store goes back where it was.
func (s *Store) upgrade() (StoreUpgrade, error) {
	from := s.dir
	moved, err := s.relocate()
	if err != nil {
		return StoreUpgrade{}, err
	}
	result, err := s.upgradeFormat()
	if err != nil {
		if moved {
			err = errors.Join(err, s.undoRelocation(from))
		}
		return StoreUpgrade{}, err
	}
	if moved {
		if result.ToFormat == 0 { // it held no rules, so it had no format to upgrade
			result = StoreUpgrade{FromFormat: CurrentStoreFormat, ToFormat: CurrentStoreFormat}
			if err := s.settleMovedStore(); err != nil {
				return result, err
			}
		}
		result.MovedTo = s.dir
	}
	if s.moveProblem != nil {
		result.Problem = strings.ReplaceAll(s.moveProblem.Error(), "\n", "; ")
	}
	return result, nil
}

//nolint:gocyclo // Each recovery branch of an interrupted upgrade runs under the one generation lock.
func (s *Store) upgradeFormat() (StoreUpgrade, error) {
	from, err := s.loadStoreFormat()
	if err != nil || from == CurrentStoreFormat {
		return StoreUpgrade{}, err
	}
	var result StoreUpgrade
	err = s.withGenerationLock(func() error {
		if from, err = s.loadStoreFormat(); err != nil || from == CurrentStoreFormat {
			return err
		}
		current, err := s.loadCurrent()
		if err != nil {
			return err
		}
		var backup string
		if current == nil {
			// Nothing to carry forward; only the marker is out of date.
		} else if published, ok := integer(current.Manifest["store_format"]); ok && published == CurrentStoreFormat {
			// An earlier run published the upgraded generation and stopped
			// before the marker: its backup holds the store before it.
			backup = latestBackup(s.dataPath("backups"), from)
		} else {
			if backup, err = s.backupForUpgrade(from); err != nil {
				return err
			}
			next, err := applyUpgradeSteps(from, current)
			if err != nil {
				return err
			}
			if next != nil {
				next.Manifest = cloneMap(next.Manifest)
				delete(next.Manifest, "generation_id")
				next.Manifest["store_format"] = CurrentStoreFormat
				if _, err := s.publishLocked(*next); err != nil {
					return err
				}
			}
		}
		if err := s.cleanUpAfterUpgradeSteps(from); err != nil {
			return err
		}
		if err := s.interrupt("before_marker"); err != nil {
			return err
		}
		if err := s.writeStoreFormat(CurrentStoreFormat); err != nil {
			return err
		}
		result = StoreUpgrade{FromFormat: from, ToFormat: CurrentStoreFormat, BackupDir: backup}
		return nil
	})
	return result, err
}

// applyUpgradeSteps runs the steps from format from up to
// CurrentStoreFormat in order, returning nil when no document changed.
func applyUpgradeSteps(from int, current *generation) (*generation, error) {
	var upgraded *generation
	next := current
	for _, step := range storeUpgradeSteps {
		if step.fromFormat < from || step.fromFormat >= CurrentStoreFormat {
			continue
		}
		changed, err := step.upgrade(next)
		if err != nil {
			return nil, fmt.Errorf("upgrading the preference store from format %d: %w", step.fromFormat, err)
		}
		if changed != nil {
			next, upgraded = changed, changed
		}
	}
	return upgraded, nil
}

// cleanUpAfterUpgradeSteps runs the cleanup of each step from format from up
// to CurrentStoreFormat in order.
func (s *Store) cleanUpAfterUpgradeSteps(from int) error {
	for _, step := range storeUpgradeSteps {
		if step.cleanup == nil || step.fromFormat < from || step.fromFormat >= CurrentStoreFormat {
			continue
		}
		if err := step.cleanup(s); err != nil {
			return fmt.Errorf("cleaning up after the upgrade from format %d: %w", step.fromFormat, err)
		}
	}
	return nil
}

// latestBackup is the newest backups/*-format-<format> directory.
func latestBackup(backups string, format int) string {
	matches, _ := filepath.Glob(filepath.Join(backups, fmt.Sprintf("*-format-%d", format)))
	if len(matches) == 0 {
		return ""
	}
	sort.Strings(matches)
	return matches[len(matches)-1]
}

// backupStagingPattern names the folders a backup is copied into before it
// is renamed into place.
const backupStagingPattern = ".format-*"

// backupForUpgrade copies the store to backups/<time>-format-<from>/, or
// returns the backup an interrupted upgrade of the same generation left.
// It runs under the generation lock, so any staging folder it finds was left
// by an upgrade that was killed, and is removed.
func (s *Store) backupForUpgrade(from int) (string, error) {
	abandoned, err := filepath.Glob(s.dataPath("backups", backupStagingPattern))
	if err != nil {
		return "", err
	}
	for _, dir := range abandoned {
		if err := os.RemoveAll(dir); err != nil {
			return "", err
		}
	}
	currentTarget, err := os.Readlink(s.dataPath("current"))
	if err != nil {
		return "", err
	}
	suffix := fmt.Sprintf("-format-%d", from)
	existing, err := filepath.Glob(s.dataPath("backups", "*"+suffix))
	if err != nil {
		return "", err
	}
	for _, dir := range existing {
		if target, err := os.Readlink(filepath.Join(dir, "current")); err == nil && target == currentTarget {
			return dir, nil
		}
	}
	if err := ensureDirectory(s.dataPath("backups")); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(s.dataPath("backups"), backupStagingPattern)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	if err := copyStoreTree(s.dataPath(), stage, filepath.FromSlash(currentTarget)); err != nil {
		return "", err
	}
	target := s.dataPath("backups", s.config.Clock().UTC().Format("20060102T150405Z")+suffix)
	if err := os.Rename(stage, target); err != nil {
		return "", err
	}
	return target, atomicfile.SyncDir(s.dataPath("backups"))
}

func copyStoreTree(source, dest, currentGeneration string) error {
	return filepath.WalkDir(source, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, name)
		if err != nil || relative == "." {
			return err
		}
		if backupSkipped[relative] || strings.HasSuffix(relative, ".lock") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if dir := filepath.Dir(relative); dir == "generations" && relative != currentGeneration {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dest, relative)
		switch {
		case entry.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(name)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case entry.IsDir():
			return os.Mkdir(target, 0700)
		case entry.Type().IsRegular():
			data, err := regularFile(name)
			if err != nil {
				return err
			}
			return writeNewFile(target, data)
		}
		return nil
	})
}

// UpgradeStoreWithNotice upgrades the store under root and tells the user,
// on notice, when it did.
func UpgradeStoreWithNotice(root string, notice io.Writer) error {
	result, err := UpgradeStore(root)
	fmt.Fprint(notice, result.Report())
	return err
}

// upgradeBeforeCommand brings the store a user-run command works on to the
// current format first. Hooks, the status line and guard checks never
// upgrade, and neither does a --dry-run, which promises to leave the store as
// it is. A store from a newer Hunkyard stops the command, except doctor,
// which reports it.
func upgradeBeforeCommand(args []string, stderr io.Writer) (code int, stop bool) {
	if len(args) == 0 || slices.Contains([]string{"hook", "statusline", "guard", "allow", "check"}, args[0]) {
		return 0, false
	}
	if slices.ContainsFunc(args[1:], func(arg string) bool { return arg == "--dry-run" || arg == "-dry-run" }) {
		return 0, false
	}
	err := UpgradeStoreWithNotice(rootFlagValue(args[1:]), stderr)
	var tooNew *StoreTooNewError
	switch {
	case errors.As(err, &tooNew) && args[0] != "doctor":
		fmt.Fprintln(stderr, err)
		return 3, true
	case err != nil && !errors.As(err, &tooNew):
		fmt.Fprintln(stderr, err)
	}
	return 0, false
}

// rootFlagValue reads --root as the commands' flag parsers do: one or two
// dashes, a separate or = value, and the last occurrence wins.
func rootFlagValue(args []string) string {
	root := ""
	for i, arg := range args {
		name, value, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		if !strings.HasPrefix(arg, "-") || name != "root" {
			continue
		}
		if hasValue {
			root = value
		} else if i+1 < len(args) {
			root = args[i+1]
		}
	}
	return root
}
