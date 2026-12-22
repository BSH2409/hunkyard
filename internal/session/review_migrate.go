package session

import (
	"fmt"
	"os"
	"path/filepath"
)

// EnsureReviewFolder migrates legacy flat review files into the v4 folder layout.
func EnsureReviewFolder(identity string) error {
	return openReviewFolder(identity)
}

// MIGRATION-REMOVAL: TODO remove this function and its call from LoadHunkyardJSON
// in the release after v4-folder-format ships. Tracked in follow-up issue (see
// plan v4 §"Follow-up issue draft").
//
// ensureReviewFolder migrates legacy review-file shapes into the v4 folder
// layout at <identity>/. It handles three pre-v4 states, all idempotent and
// crash-tolerant:
//
//  1. <identity> is already a folder: no-op (steady state).
//  2. <identity>.json/ exists as a folder (early-v4 wrong-shape mid-state with
//     `.json` accidentally kept on the folder name): rename to <identity>/.
//  3. <identity>.json exists as a flat file (v3 layout): move into
//     <identity>/review.json, plus any sibling <identity>.json.snapshots.json
//     sidecar into <identity>/snapshots.json.
//
// No-op when there's nothing to migrate.
//
// It does not look for a migration underway: whoever saves a review has opened
// it first, with openReviewFolder.
func ensureReviewFolder(identity string) error {
	info, err := os.Stat(identity)
	if (err == nil && info.IsDir()) || (os.IsNotExist(err) && isMissing(identity+".json")) {
		return nil
	}
	return migrateUnderLock(identity)
}

// openReviewFolder is ensureReviewFolder for opening a review. It also waits
// for a migration underway in another process and finishes an interrupted one.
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

// recoverInterruptedMigration finishes a folder migration that stopped after
// moving review.json into its temp folder, which left the review only there.
// It runs where an existing review is opened and found missing, and reports
// whether the review folder is in place now, which another process may have
// finished meanwhile.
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
		// Defense-in-depth: a flat file showed up at the v4 identity path
		// (e.g. an external tool, or a downgrade). Treat as v3-shaped at
		// this same path and migrate in place.
		return migrateFlatToFolder(identity, identity)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat review identity: %w", err)
	}

	// Legacy <identity>.json path (folder or flat). The v4 identity does not
	// carry the .json extension; both shapes are pre-v4 and need renaming.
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

// MIGRATION-REMOVAL: TODO delete with ensureReviewFolder.
//
// renameLegacyJSONFolder fixes the early-v4 mid-state where the review folder
// was created with a stray `.json` extension (`<identity>.json/`). It renames
// it to the correct `<identity>/`.
func renameLegacyJSONFolder(legacyFolder, identity string) error {
	if err := os.Rename(legacyFolder, identity); err != nil {
		return fmt.Errorf("renaming legacy .json folder: %w", err)
	}
	fmt.Fprintf(os.Stderr, "hunkyard: renamed legacy .json review folder to %s\n", identity)
	return nil
}

// MIGRATION-REMOVAL: TODO delete with ensureReviewFolder.
//
// migrateFlatToFolder converts a v3 flat-file review at flatPath into a v4
// folder at identity, moving any sibling .snapshots.json sidecar inside.
// flatPath and identity may be equal (legacy in-place migration) or differ
// (legacy <identity>.json -> v4 <identity>).
//
// This intentionally does NOT route through AtomicWriteFile. AtomicWriteFile
// writes a single byte buffer to a single target file (mkdir + tmpfile +
// fsync + rename). The migration moves an *existing* file into a freshly
// created tmp directory and atomically renames the directory into place —
// no byte writes happen, the original on-disk content is reused via
// os.Rename. The shapes only superficially overlap (both end in
// rename-into-place); the migration's atomicity guarantee is "either the
// flat file or the folder exists", not "the file is fully written or not at
// all". Reusing AtomicWriteFile would require re-reading and re-writing the
// review JSON for no benefit. (review W6)
// migrateTmpSuffix names the folder a migration builds before renaming it
// into place.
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

// finishMigration moves the temp folder into place if it holds the review,
// together with the snapshots stored beside the flat file.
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
