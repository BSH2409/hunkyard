package session

import (
	"fmt"
	"os"
	"path/filepath"
)

func EnsureReviewFolder(identity string) error {
	return openReviewFolder(identity)
}

// It does not look for a migration underway: whoever saves a review has
// opened it first, with openReviewFolder.
func ensureReviewFolder(identity string) error {
	info, err := os.Stat(identity)
	if (err == nil && info.IsDir()) || (os.IsNotExist(err) && isMissing(identity+".json")) {
		return nil
	}
	return migrateUnderLock(identity)
}

func openReviewFolder(identity string) error {
	// The old file goes through the temp folder on its way into place, so the
	// temp folder is looked at last.
	if isDir(identity) || isMissing(identity) && isMissing(identity+".json") && isMissing(identity+migrateTmpSuffix) {
		return nil
	}
	return migrateUnderLock(identity)
}

func migrateUnderLock(identity string) error {
	// A lock of its own: a caller may hold the review's lock already.
	lock, err := acquireReviewLock(identity + migrateTmpSuffix)
	if err != nil {
		return fmt.Errorf("locking review migration: %w", err)
	}
	defer releaseReviewLock(lock)
	return migrateToFolder(identity)
}

func recoverInterruptedMigration(identity string) bool {
	if !isMissing(filepath.Join(identity+migrateTmpSuffix, "review.json")) {
		if err := openReviewFolder(identity); err != nil {
			fmt.Fprintf(os.Stderr, "hunkyard: could not recover interrupted review migration of %s: %v\n", identity, err)
		}
	}
	return isDir(identity)
}

func isMissing(path string) bool {
	_, err := os.Stat(path)
	return os.IsNotExist(err)
}

func migrateToFolder(identity string) error {
	if info, err := os.Stat(identity); err == nil {
		if info.IsDir() {
			return nil
		}
		// Defense-in-depth: a flat file showed up at the v4 identity path (e.g.
		// an external tool, or a downgrade).
		return migrateFlatToFolder(identity, identity)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat review identity: %w", err)
	}

	legacy := identity + ".json"
	info, err := os.Stat(legacy)
	switch {
	case err == nil && info.IsDir():
		return renameLegacyJSONFolder(legacy, identity)
	case err == nil && !info.IsDir():
		return migrateFlatToFolder(legacy, identity)
	case os.IsNotExist(err):
		return finishMigration(legacy, identity)
	default:
		return fmt.Errorf("stat legacy review identity: %w", err)
	}
}

func renameLegacyJSONFolder(legacyFolder, identity string) error {
	if err := os.Rename(legacyFolder, identity); err != nil {
		return fmt.Errorf("renaming legacy .json folder: %w", err)
	}
	fmt.Fprintf(os.Stderr, "hunkyard: renamed legacy .json review folder to %s\n", identity)
	return nil
}

const migrateTmpSuffix = ".hunkyard-migrate.tmp"

func migrateFlatToFolder(flatPath, identity string) error {
	tmp := identity + migrateTmpSuffix
	// A previous crash may have left tmp/ behind. Wipe it only when it does
	// not hold a review: that one may be the only copy left.
	if _, err := os.Stat(filepath.Join(tmp, "review.json")); err == nil {
		return fmt.Errorf("migration temp folder %s holds a review; move it into place by hand", tmp)
	}
	_ = os.RemoveAll(tmp)

	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return fmt.Errorf("creating migration tmp dir: %w", err)
	}

	if err := os.Rename(flatPath, filepath.Join(tmp, "review.json")); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("moving review file into folder: %w", err)
	}

	return finishMigration(flatPath, identity)
}

func finishMigration(flatPath, identity string) error {
	tmp := identity + migrateTmpSuffix
	if isMissing(filepath.Join(tmp, "review.json")) {
		return nil
	}
	flatSidecar := flatPath + ".snapshots.json"
	if _, err := os.Stat(flatSidecar); err == nil {
		if err := os.Rename(flatSidecar, filepath.Join(tmp, "snapshots.json")); err != nil {
			fmt.Fprintf(os.Stderr, "hunkyard: warning: could not move snapshot sidecar during migration: %v\n", err)
		}
	}
	if err := os.Rename(tmp, identity); err != nil {
		return fmt.Errorf("finalizing folder migration: %w", err)
	}
	fmt.Fprintf(os.Stderr, "hunkyard: migrated review storage to folder format: %s\n", identity)
	return nil
}
