package preferences

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
)

// storeDirName is the store's folder under the preference root, and
// legacyStoreDirNames its earlier names, newest first. Until format 4 the
// default root was ~/.agents.
const storeDirName = "preferences"

var legacyStoreDirNames = []string{"hunkyard-preferences", "learn-preferences"}

func (c Config) storeDir() string { return filepath.Join(c.Root, storeDirName) }

// locateStore is the folder the store is in: an earlier one until an upgrade
// moves it, so that hooks, which never upgrade, keep reading the rules.
func (c Config) locateStore() string {
	if _, err := os.Lstat(c.storeDir()); os.IsNotExist(err) {
		if legacy := c.legacyStore(); legacy != "" {
			return legacy
		}
	}
	return c.storeDir()
}

// legacyStore is the earlier folder that holds a store, or "".
func (c Config) legacyStore() string {
	for _, name := range legacyStoreDirNames {
		dir := filepath.Join(c.agentsRoot, name)
		if entries, _ := os.ReadDir(dir); len(entries) > 0 {
			return dir
		}
	}
	return ""
}

// StoreDirOfFormat is where a release that writes format looks for the store
// under root ("" for the default root).
func StoreDirOfFormat(root string, format int) (string, error) {
	config, err := resolveConfig(Config{Root: root})
	if err != nil {
		return "", err
	}
	if format < 4 {
		return filepath.Join(config.agentsRoot, legacyStoreDirNames[0]), nil
	}
	return config.storeDir(), nil
}

// relocate moves a store in an earlier folder to its place under the root and
// reports whether it did. The rename is the only step that changes anything,
// so a failure leaves the store as it was.
func (s *Store) relocate() (moved bool, err error) {
	from, to := s.dir, s.config.storeDir()
	if from == to {
		return false, nil
	}
	if _, err := s.loadStoreFormat(); err != nil {
		return false, err
	}
	lock, err := os.OpenFile(filepath.Join(from, ".generation.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if os.IsNotExist(err) {
		s.dir = to // another process moved it
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer lock.Close()
	if err := lockFile(lock, false); err != nil {
		return false, err
	}
	defer unlockFile(lock)
	if _, err := os.Lstat(to); err == nil {
		s.dir = to
		return false, nil
	}
	if err := ensureDirectory(s.config.Root); err != nil {
		return false, err
	}
	if err := moveDirectory(from, to); err != nil {
		return false, fmt.Errorf("moving the preference store from %s to %s: %w", from, to, err)
	}
	s.dir = to
	// A hook that opened the store before the move would otherwise start the
	// old folder again. settleMovedStore reports a notice that is missing.
	_ = s.leaveMovedNotice()
	return true, nil
}

// undoRelocation puts a store whose upgrade failed back at from, where the
// Hunkyard that `hunkyard update` restores looks for it.
func (s *Store) undoRelocation(from string) error {
	if err := removeMovedNotice(s.config.movedNotice()); err != nil {
		return err
	}
	if err := moveDirectory(s.dir, from); err != nil {
		return err
	}
	s.dir = from
	return nil
}

// moveDirectory renames from to to, so to appears complete or not at all.
func moveDirectory(from, to string) error {
	err := os.Rename(from, to)
	if errors.Is(err, syscall.EXDEV) {
		return fmt.Errorf("they are on different file systems; move it yourself with: mv %s %s", shellQuote(from), shellQuote(to))
	}
	return errors.Join(err, atomicfile.SyncDir(filepath.Dir(to)))
}

const movedNoticeStart = "Hunkyard's preferences moved to "

// movedNotice is where versions before format 4 look for the store.
func (c Config) movedNotice() string {
	return filepath.Join(c.agentsRoot, legacyStoreDirNames[0])
}

// leaveMovedNotice leaves a text file where the store was. A Hunkyard from
// before the move, such as a review server still running, cannot open a store
// there and refuses, instead of starting a second one. Hooks that opened the
// store before the move may have started the folder again with the state of
// their session; that goes to the backups, more than once if need be.
func (s *Store) leaveMovedNotice() error {
	name := s.config.movedNotice()
	if isMovedNotice(name) {
		return nil
	}
	if err := errors.Join(ensureDirectory(filepath.Dir(name)), ensureDirectory(s.dataPath("backups"))); err != nil {
		return err
	}
	staged := s.dataPath(".moved-notice-" + randomID())
	if err := writeNewFile(staged, []byte(movedNoticeStart+s.config.storeDir()+".\nThis file stops older versions from starting a second store here. The next hunkyard update removes it.\n")); err != nil {
		return err
	}
	defer os.Remove(staged)
	var err error
	for range 10 {
		if err = os.Rename(staged, name); err == nil {
			return atomicfile.SyncDir(filepath.Dir(name))
		}
		for _, kept := range []string{"current", "observations"} {
			if _, statErr := os.Lstat(filepath.Join(name, kept)); statErr == nil {
				return fmt.Errorf("%s holds preferences an older Hunkyard wrote", name)
			}
		}
		if asideErr := os.Rename(name, s.dataPath("backups", "after-move-"+randomID())); asideErr != nil && !os.IsNotExist(asideErr) {
			return asideErr
		}
	}
	return err
}

// removeMovedNotice removes the file leaveMovedNotice left, and nothing else.
func removeMovedNotice(name string) error {
	if !isMovedNotice(name) {
		return nil
	}
	return os.Remove(name)
}

func isMovedNotice(name string) bool {
	content, err := regularFile(name)
	return err == nil && strings.HasPrefix(string(content), movedNoticeStart)
}

// RemoveMovedStoreNotice removes the file an earlier update left where the
// store used to be. An update that finds the store in place calls it: the
// Hunkyard it replaces already knew the new place.
func RemoveMovedStoreNotice() error {
	config, err := resolveConfig(Config{})
	if err != nil {
		return err
	}
	return removeMovedNotice(config.movedNotice())
}

// removePersonaCopies removes the generated persona files earlier versions
// kept beside the store; current/persona holds the same text. Files Hunkyard
// did not generate stay.
func (s *Store) removePersonaCopies() error {
	var folders []string
	err := filepath.WalkDir(filepath.Join(s.config.agentsRoot, "persona"), func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if entry.IsDir() {
			folders = append(folders, name)
			return nil
		}
		if !entry.Type().IsRegular() || filepath.Ext(name) != ".md" {
			return nil
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		for _, header := range []string{generatedHeader, "<!-- Generated by learn-preferences; do not edit. -->"} {
			if strings.HasPrefix(string(data), header) {
				return os.Remove(name)
			}
		}
		return nil
	})
	for i := len(folders) - 1; i >= 0; i-- {
		_ = os.Remove(folders[i]) // fails, as it should, when files are left
	}
	return err
}
