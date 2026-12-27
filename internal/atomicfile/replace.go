package atomicfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Replace gives target new content by renaming a finished file over it. An
// error means target was not replaced. The folder must exist, and a symlink at
// target is itself replaced: some callers refuse links, so following one is
// left to LinkTarget.
func Replace(target string, data []byte, perm os.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+"*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	if err := fillAndRename(temp, target, data, perm); err != nil {
		os.Remove(temp.Name())
		return err
	}
	return nil
}

func fillAndRename(temp *os.File, target string, data []byte, perm os.FileMode) error {
	_, err := temp.Write(data)
	if err == nil {
		err = temp.Sync()
	}
	if err := errors.Join(err, temp.Close()); err != nil {
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := os.Chmod(temp.Name(), perm); err != nil {
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := rename(temp.Name(), target); err != nil {
		return fmt.Errorf("rename temp file to target: %w", err)
	}
	return nil
}

// ReplaceDurably also makes the rename survive a power loss. An error from
// that last step comes after target was replaced.
func ReplaceDurably(target string, data []byte, perm os.FileMode) error {
	if err := Replace(target, data, perm); err != nil {
		return err
	}
	return SyncDir(filepath.Dir(target))
}
